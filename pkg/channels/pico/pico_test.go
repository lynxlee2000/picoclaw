package pico

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/media"
	"github.com/sipeed/picoclaw/pkg/wsutil"
)

func newTestPicoChannel(t *testing.T) *PicoChannel {
	t.Helper()

	bc := &config.Channel{Type: config.ChannelPico, Enabled: true}
	cfg := &config.PicoSettings{}
	cfg.SetToken("test-token")
	ch, err := NewPicoChannel(bc, cfg, bus.NewMessageBus())
	if err != nil {
		t.Fatalf("NewPicoChannel: %v", err)
	}

	ch.ctx = context.Background()
	return ch
}

func TestHandleMessageSend_ForwardsMessageMetadata(t *testing.T) {
	msgBus := bus.NewMessageBus()
	bc := &config.Channel{Type: config.ChannelPico, Enabled: true}
	cfg := &config.PicoSettings{}
	cfg.SetToken("test-token")
	ch, err := NewPicoChannel(bc, cfg, msgBus)
	if err != nil {
		t.Fatalf("NewPicoChannel: %v", err)
	}
	ch.ctx = context.Background()

	ch.handleMessageSend(
		&picoConn{id: "conn-1", sessionID: "sess-1"},
		testInput(protocol.FrameRun, "msg-1", "sess-1", map[string]any{
			"content": "hello",
		}),
	)

	select {
	case inbound := <-msgBus.InboundChan():
		if inbound.Content != "hello" {
			t.Fatalf("content = %q, want hello", inbound.Content)
		}
		if got := inbound.Context.Raw["session_id"]; got != "sess-1" {
			t.Fatalf("session_id raw = %q, want sess-1", got)
		}
		if inbound.Context.Stream == nil || *inbound.Context.Stream {
			t.Fatal("text-only connections must not request streaming")
		}
	case <-time.After(time.Second):
		t.Fatal("expected inbound pico message")
	}
}

func TestRunsHaveDistinctTurnIdentities(t *testing.T) {
	mb := bus.NewMessageBus()
	defer mb.Close()
	ch := newPicoChannel(&config.Channel{Enabled: true, Type: config.ChannelPico}, &config.PicoSettings{}, mb)
	ch.ctx = t.Context()
	pc := &picoConn{id: "conn", sessionID: "room"}
	var previous string
	for i := range 2 {
		ch.handleMessageSend(
			pc,
			testInput(protocol.FrameRun, fmt.Sprint(i), "room", protocol.UserInput{Content: "hello"}),
		)
		select {
		case received := <-mb.InboundChan():
			ctx := received.Context
			if ctx.UserRecordID == "" || ctx.UserRecordID == previous || ctx.ReplyRecordID == "" {
				t.Fatalf("missing or reused turn identity: %+v", ctx)
			}
			previous = ctx.UserRecordID
		case <-time.After(time.Second):
			t.Fatal("missing message")
		}
	}
}

func TestPicoWorkspaceUploadKeepsBodySeparate(t *testing.T) {
	mb := bus.NewMessageBus()
	defer mb.Close()
	ch := newPicoChannel(&config.Channel{Enabled: true, Type: config.ChannelPico}, &config.PicoSettings{}, mb)
	ch.ctx = t.Context()
	ch.workspace = t.TempDir()
	pc := &picoConn{id: "cx", sessionID: "uploads"}
	payload := map[string]any{"attachments": []any{map[string]any{
		"type": "file", "filename": "report.txt", "url": "data:text/plain;base64,SGVsbG8=",
	}}}
	msg := testInput(protocol.FrameRun, "upload", "uploads", payload)
	ch.handleMessageSend(pc, msg)
	ch.handleMessageSend(pc, msg)
	select {
	case received := <-mb.InboundChan():
		if received.Content != "" || len(received.Attachments) != 1 || len(received.Media) > 0 {
			t.Fatalf("unexpected upload: %+v", received)
		}
		file := received.Attachments[0]
		data, err := os.ReadFile(file.Ref)
		if err != nil || string(data) != "Hello" || file.Type != "file" || file.Filename != "report.txt" {
			t.Fatalf("stored file: %+v, %v", file, err)
		}
		entries, err := os.ReadDir(filepath.Dir(filepath.Dir(file.Ref)))
		if err != nil || len(entries) != 1 {
			t.Fatalf("retry saved a second copy: %v, %v", entries, err)
		}
	case <-time.After(time.Second):
		t.Fatal("attachment-only message not published")
	}
}

func TestHandleMessageSend_StreamIsPerRequest(t *testing.T) {
	msgBus := bus.NewMessageBus()
	defer msgBus.Close()
	settings := &config.PicoSettings{}
	settings.SetToken("test-token")
	ch, err := NewPicoChannel(&config.Channel{Type: config.ChannelPico, Enabled: true}, settings, msgBus)
	if err != nil {
		t.Fatal(err)
	}
	ch.ctx = t.Context()
	conn, received, cleanup := newTestPicoWebSocket(t)
	defer cleanup()
	pc := &picoConn{id: "connection", conn: conn, sessionID: "room"}
	ch.addConnForTest(pc)
	for _, bad := range []any{"false", 0} {
		ch.handleMessageSend(pc, testInput(protocol.FrameRun, "bad", "", map[string]any{
			"content": "invalid", "stream": bad,
		}))
		frame := receiveFrame(t, received)
		if frame.Type != protocol.FrameInputRejected || decode[protocol.InputRejectedPayload](t, frame).Code != "invalid_message" ||
			decode[protocol.InputRejectedPayload](t, frame).RequestID != "bad" {
			t.Fatalf("invalid stream %v: %+v", bad, frame)
		}
		select {
		case <-msgBus.InboundChan():
			t.Fatal("invalid preference reached agent")
		default:
		}
	}
	for i, want := range []*bool{new(false), new(true), new(false), nil} {
		id := fmt.Sprintf("msg-%d", i)
		payload := map[string]any{"content": "message", "client_msg_id": id}
		if want != nil {
			payload["stream"] = *want
		}
		ch.handleMessageSend(pc, testInput(protocol.FrameRun, id, "room", payload))
		select {
		case m := <-msgBus.InboundChan():
			if m.Context.MessageID != id {
				t.Fatalf("client ID = %q, want %q", m.Context.MessageID, id)
			}
			got := m.Context.Stream
			if got == nil || *got != (want == nil || *want) {
				t.Fatalf("request %d: unexpected streaming preference", i)
			}
		case <-time.After(time.Second):
			t.Fatal("no inbound message")
		}
	}
}

func TestHandleMessageSend_StoresAudioAttachmentWithMediaStore(t *testing.T) {
	msgBus := bus.NewMessageBus()
	bc := &config.Channel{Type: config.ChannelPico, Enabled: true}
	cfg := &config.PicoSettings{}
	cfg.SetToken("test-token")
	ch, err := NewPicoChannel(bc, cfg, msgBus)
	if err != nil {
		t.Fatalf("NewPicoChannel: %v", err)
	}
	ch.ctx = context.Background()

	store := media.NewFileMediaStore()
	ch.SetMediaStore(store)

	audioBytes := []byte("fake webm audio")
	dataURL := "data:audio/webm;base64," + base64.StdEncoding.EncodeToString(audioBytes)

	ch.handleMessageSend(
		&picoConn{id: "conn-audio", sessionID: "sess-audio"},
		testInput(protocol.FrameRun, "msg-audio", "sess-audio", map[string]any{
			"content": "",
			"attachments": []any{
				map[string]any{
					"type":         "audio",
					"filename":     "voice.webm",
					"content_type": "audio/webm",
					"url":          dataURL,
				},
			},
		}),
	)

	select {
	case inbound := <-msgBus.InboundChan():
		if !strings.Contains(inbound.Content, "[audio: voice.webm]") {
			t.Fatalf("content = %q, want audio annotation", inbound.Content)
		}
		if len(inbound.Media) != 1 || !strings.HasPrefix(inbound.Media[0], "media://") {
			t.Fatalf("media = %#v, want one media ref", inbound.Media)
		}

		localPath, meta, err := store.ResolveWithMeta(inbound.Media[0])
		if err != nil {
			t.Fatalf("ResolveWithMeta() error = %v", err)
		}
		data, err := os.ReadFile(localPath)
		if err != nil {
			t.Fatalf("ReadFile() error = %v", err)
		}
		if !bytes.Equal(data, audioBytes) {
			t.Fatalf("stored audio = %q, want %q", data, audioBytes)
		}
		if meta.Filename != "voice.webm" {
			t.Fatalf("filename = %q, want voice.webm", meta.Filename)
		}
		if meta.ContentType != "audio/webm" {
			t.Fatalf("content type = %q, want audio/webm", meta.ContentType)
		}
	case <-time.After(time.Second):
		t.Fatal("expected inbound pico audio message")
	}
}

func TestPicoAudioFilename(t *testing.T) {
	tests := []struct {
		name        string
		raw         string
		contentType string
		want        string
	}{
		{name: "keeps webm", raw: "voice.webm", contentType: "audio/webm", want: "voice.webm"},
		{name: "maps mp4 to m4a", raw: "voice.mp4", contentType: "audio/mp4", want: "voice.m4a"},
		{name: "defaults empty name", raw: "", contentType: "audio/ogg", want: "voice.ogg"},
		{name: "strips path and brackets", raw: "../evil[1].mp3", contentType: "audio/mpeg", want: "evil_1_.mp3"},
		{name: "strips control characters", raw: "voice\nname", contentType: "audio/wav", want: "voice_name.wav"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := picoAudioFilename(tt.raw, tt.contentType); got != tt.want {
				t.Fatalf("picoAudioFilename(%q, %q) = %q, want %q", tt.raw, tt.contentType, got, tt.want)
			}
		})
	}
}

func TestDismissTrackedToolFeedbackMessage_DeletesProgressMessage(t *testing.T) {
	ch := &PicoChannel{
		ToolFeedbackTracker: channels.NewToolFeedbackTracker(channels.NewToolFeedbackAnimator(nil), nil),
	}
	ch.RecordToolFeedbackMessage("pico:chat-1", "msg-1", "🔧 `read_file`")

	var deleted struct {
		chatID    string
		messageID string
	}
	ch.deleteMessageFn = func(_ context.Context, chatID string, messageID string) error {
		deleted.chatID = chatID
		deleted.messageID = messageID
		return nil
	}

	ch.DismissToolFeedbackMessage(context.Background(), "pico:chat-1")

	if deleted.chatID != "pico:chat-1" || deleted.messageID != "msg-1" {
		t.Fatalf("unexpected delete target: %+v", deleted)
	}
	if _, ok := ch.CurrentToolFeedbackMessage("pico:chat-1"); ok {
		t.Fatal("expected tracked tool feedback to be cleared after dismissal")
	}
}

func TestCreateAndAddConnection_RespectsMaxConnectionsConcurrently(t *testing.T) {
	ch := newTestPicoChannel(t)

	const (
		maxConns   = 5
		goroutines = 64
		sessionID  = "session-a"
	)

	var wg sync.WaitGroup
	var mu sync.Mutex
	successCount := 0
	errCount := 0

	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()

			pc, err := ch.createAndAddConnection(nil, sessionID, maxConns, protocol.ClientCapabilities{}, eventStream{})
			mu.Lock()
			defer mu.Unlock()

			if err == nil {
				successCount++
				if pc == nil {
					t.Errorf("pc is nil on success")
				}
				return
			}
			if !errors.Is(err, channels.ErrTemporary) {
				t.Errorf("unexpected error: %v", err)
				return
			}
			errCount++
		}()
	}
	wg.Wait()

	if successCount > maxConns {
		t.Fatalf("successCount=%d > maxConns=%d", successCount, maxConns)
	}
	if successCount+errCount != goroutines {
		t.Fatalf("success=%d err=%d total=%d want=%d", successCount, errCount, successCount+errCount, goroutines)
	}
	ch.connsMu.RLock()
	got := len(ch.connections)
	ch.connsMu.RUnlock()
	if got != maxConns {
		t.Fatalf("connections=%d want=%d", got, maxConns)
	}
}

func TestRemoveConnection_CleansBothIndexes(t *testing.T) {
	ch := newTestPicoChannel(t)

	pc, err := ch.createAndAddConnection(nil, "session-cleanup", 10, protocol.ClientCapabilities{}, eventStream{})
	if err != nil {
		t.Fatalf("createAndAddConnection: %v", err)
	}

	removed := ch.removeConnection(pc.id)
	if removed == nil {
		t.Fatal("removeConnection returned nil")
	}

	ch.connsMu.RLock()
	defer ch.connsMu.RUnlock()

	if _, ok := ch.connections[pc.id]; ok {
		t.Fatalf("connID %s still exists in connections", pc.id)
	}
	if _, ok := ch.sessionConnections[pc.sessionID]; ok {
		t.Fatalf("session %s still exists in sessionConnections", pc.sessionID)
	}
	if got := len(ch.connections); got != 0 {
		t.Fatalf("len(connections)=%d want=0", got)
	}
}

func TestSendMedia_ResolvesMediaBeforeDelivery(t *testing.T) {
	ch := newTestPicoChannel(t)
	store := media.NewFileMediaStore()
	ch.SetMediaStore(store)

	if err := ch.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer ch.Stop(context.Background())

	localPath := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(localPath, []byte("attachment body"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	ref, err := store.Store(localPath, media.MediaMeta{
		Filename:    "report.txt",
		ContentType: "text/plain",
	}, "test-scope")
	if err != nil {
		t.Fatalf("Store() error = %v", err)
	}

	closedConn := &picoConn{id: "closed", sessionID: "sess-1"}
	closedConn.closed.Store(true)
	ch.addConnForTest(closedConn)

	_, err = ch.SendMedia(context.Background(), bus.OutboundMediaMessage{
		ChatID: "pico:sess-1",
		Parts: []bus.MediaPart{{
			Ref:         ref,
			Type:        "file",
			Filename:    "report.txt",
			ContentType: "text/plain",
		}},
	})
	if !errors.Is(err, channels.ErrSendFailed) {
		t.Fatalf("SendMedia() error = %v, want ErrSendFailed", err)
	}
}

func TestSendMedia_DismissesTrackedToolFeedbackMessage(t *testing.T) {
	ch := newTestPicoChannel(t)
	store := media.NewFileMediaStore()
	ch.SetMediaStore(store)

	if err := ch.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer ch.Stop(context.Background())

	clientConn, received, cleanup := newTestPicoWebSocket(t)
	defer cleanup()
	ch.addConnForTest(&picoConn{id: "conn-1", conn: clientConn, sessionID: "sess-1"})

	localPath := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(localPath, []byte("attachment body"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	ref, err := store.Store(localPath, media.MediaMeta{
		Filename:    "report.txt",
		ContentType: "text/plain",
	}, "test-scope")
	if err != nil {
		t.Fatalf("Store() error = %v", err)
	}

	ch.RecordToolFeedbackMessage("pico:sess-1", "msg-progress", "🔧 `read_file`")

	var deleted struct {
		chatID    string
		messageID string
	}
	ch.deleteMessageFn = func(_ context.Context, chatID string, messageID string) error {
		deleted.chatID = chatID
		deleted.messageID = messageID
		return nil
	}

	_, err = ch.SendMedia(context.Background(), bus.OutboundMediaMessage{
		ChatID: "pico:sess-1",
		Parts: []bus.MediaPart{{
			Ref:         ref,
			Type:        "file",
			Filename:    "report.txt",
			ContentType: "text/plain",
		}},
	})
	if err != nil {
		t.Fatalf("SendMedia() error = %v", err)
	}

	select {
	case msg := <-received:
		if msg.Type != protocol.EventCustom {
			t.Fatalf("message type = %q, want %q", msg.Type, protocol.EventCustom)
		}
	case <-time.After(time.Second):
		t.Fatal("expected media message to be delivered")
	}

	if deleted.chatID != "pico:sess-1" || deleted.messageID != "msg-progress" {
		t.Fatalf("unexpected delete target: %+v", deleted)
	}
	if _, ok := ch.CurrentToolFeedbackMessage("pico:sess-1"); ok {
		t.Fatal("expected tracked tool feedback to be cleared after media delivery")
	}
}

func TestSendMedia_IncludesCaptionAndAttachmentsInSinglePayload(t *testing.T) {
	ch := newTestPicoChannel(t)
	store := media.NewFileMediaStore()
	ch.SetMediaStore(store)

	if err := ch.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer ch.Stop(context.Background())

	clientConn, received, cleanup := newTestPicoWebSocket(t)
	defer cleanup()
	ch.addConnForTest(&picoConn{id: "conn-1", conn: clientConn, sessionID: "sess-1"})

	localPath := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(localPath, []byte("png-body"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	ref, err := store.Store(localPath, media.MediaMeta{
		Filename:    "photo.png",
		ContentType: "image/png",
	}, "test-scope")
	if err != nil {
		t.Fatalf("Store() error = %v", err)
	}

	_, err = ch.SendMedia(context.Background(), bus.OutboundMediaMessage{
		ChatID: "pico:sess-1",
		Parts: []bus.MediaPart{{
			Ref:         ref,
			Type:        "image",
			Filename:    "photo.png",
			ContentType: "image/png",
			Caption:     "recipe translation",
		}},
	})
	if err != nil {
		t.Fatalf("SendMedia() error = %v", err)
	}

	select {
	case msg := <-received:
		if msg.Type != protocol.EventCustom {
			t.Fatalf("message type = %q, want %q", msg.Type, protocol.EventCustom)
		}
		v := decode[protocol.CustomEventPayload](t, msg)
		var data protocol.MediaEventValue
		if v.Name != protocol.CustomMedia || json.Unmarshal(v.Value, &data) != nil || data.Content != "recipe translation" || len(data.Attachments) != 1 || data.Attachments[0].Filename != "photo.png" || data.Attachments[0].Type != "image" {
			t.Fatal(data)
		}
	case <-time.After(time.Second):
		t.Fatal("expected media payload to be delivered")
	}
}

func TestPicoDownloadURLForRef(t *testing.T) {
	if got := protocol.PicoMediaURL("media://attachment-1"); got != "/pico/media/attachment-1" {
		t.Fatalf("unexpected route %q", got)
	}
	for _, ref := range []string{"media://", "media://..", "media://dir/file", "file:///tmp/file"} {
		if got := protocol.PicoMediaURL(ref); got != "" {
			t.Errorf("invalid ref %q became %q", ref, got)
		}
	}
}

func TestHandleMediaDownload_ServesStoredFile(t *testing.T) {
	ch := newTestPicoChannel(t)
	dir := t.TempDir()
	store, err := media.OpenFileMediaStore(dir, media.MediaCleanerConfig{})
	if err != nil {
		t.Fatal(err)
	}

	if startErr := ch.Start(context.Background()); startErr != nil {
		t.Fatalf("Start() error = %v", startErr)
	}
	defer ch.Stop(context.Background())

	localPath := filepath.Join(t.TempDir(), "report.txt")
	if writeErr := os.WriteFile(localPath, []byte("downloadable"), 0o600); writeErr != nil {
		t.Fatalf("WriteFile() error = %v", writeErr)
	}

	ref, err := store.Store(localPath, media.MediaMeta{
		Filename:    "report.txt",
		ContentType: "text/plain",
	}, "test-scope")
	if err != nil {
		t.Fatalf("Store() error = %v", err)
	}

	// The original link must work with a freshly opened Gateway store.
	reopened, err := media.OpenFileMediaStore(dir, media.MediaCleanerConfig{})
	if err != nil {
		t.Fatal(err)
	}
	ch.SetMediaStore(reopened)
	refID := strings.TrimPrefix(ref, "media://")
	req := httptest.NewRequest("GET", "/pico/media/"+refID, nil)
	req.Header.Set("Authorization", "Bearer test-token")
	rec := httptest.NewRecorder()

	ch.ServeHTTP(rec, req)

	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if body := rec.Body.String(); body != "downloadable" {
		t.Fatalf("body = %q, want %q", body, "downloadable")
	}
	if got := rec.Header().Get("Content-Type"); got != "text/plain" {
		t.Fatalf("Content-Type = %q, want %q", got, "text/plain")
	}
}

func TestHandleMediaDownload_RejectsReplacedOrSymlinkedFile(t *testing.T) {
	ch := newTestPicoChannel(t)
	store := media.NewFileMediaStore()
	ch.SetMediaStore(store)

	if startErr := ch.Start(context.Background()); startErr != nil {
		t.Fatalf("Start() error = %v", startErr)
	}
	defer ch.Stop(context.Background())

	dir := t.TempDir()
	localPath := filepath.Join(dir, "report.txt")
	if err := os.WriteFile(localPath, []byte("original-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	secretPath := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(secretPath, []byte("top-secret-!!"), 0o600); err != nil {
		t.Fatal(err)
	}

	ref, err := store.Store(localPath, media.MediaMeta{
		Filename:    "report.txt",
		ContentType: "text/plain",
	}, "test-scope")
	if err != nil {
		t.Fatalf("Store() error = %v", err)
	}

	// Replace with symlink pointing to secret file -> must return 404.
	if err := os.Remove(localPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretPath, localPath); err != nil {
		t.Fatal(err)
	}

	refID := strings.TrimPrefix(ref, "media://")
	req := httptest.NewRequest("GET", "/pico/media/"+refID, nil)
	req.Header.Set("Authorization", "Bearer test-token")
	rec := httptest.NewRecorder()

	ch.ServeHTTP(rec, req)

	if rec.Code != 404 {
		t.Fatalf("status after symlink swap = %d (body=%q), want 404", rec.Code, rec.Body.String())
	}
}

func receiveFrame(t *testing.T, received <-chan protocol.StreamFrame) protocol.StreamFrame {
	t.Helper()
	select {
	case msg := <-received:
		return msg
	case <-time.After(time.Second):
		t.Fatal("expected pico message")
	}
	return protocol.StreamFrame{}
}

func assertNoFrame(t *testing.T, received <-chan protocol.StreamFrame) {
	t.Helper()
	select {
	case msg := <-received:
		t.Fatalf("unexpected pico message: %+v", msg)
	case <-time.After(150 * time.Millisecond):
	}
}

func (c *PicoChannel) addConnForTest(pc *picoConn) {
	c.connsMu.Lock()
	defer c.connsMu.Unlock()
	if c.connections == nil {
		c.connections = make(map[string]*picoConn)
	}
	if c.sessionConnections == nil {
		c.sessionConnections = make(map[string]map[string]*picoConn)
	}
	if _, exists := c.connections[pc.id]; exists {
		panic(fmt.Sprintf("duplicate conn id in test: %s", pc.id))
	}
	pc.caps = protocol.NativeClientCapabilities()
	if pc.conn != nil {
		pc.writer = wsutil.NewAsync(pc.conn, 128, 15*time.Second, 25*time.Second)
	}
	c.connections[pc.id] = pc
	bySession, ok := c.sessionConnections[pc.sessionID]
	if !ok {
		bySession = make(map[string]*picoConn)
		c.sessionConnections[pc.sessionID] = bySession
	}
	bySession[pc.id] = pc
}

func newTestPicoWebSocket(t *testing.T) (*wsutil.Conn, <-chan protocol.StreamFrame, func()) {
	t.Helper()

	received := make(chan protocol.StreamFrame, 4)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("Upgrade() error = %v", err)
			return
		}
		defer conn.Close()
		for {
			var msg protocol.StreamFrame
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			received <- msg
		}
	}))

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	clientConn, err := wsutil.Dial(context.Background(), wsURL, nil, 0)
	if err != nil {
		server.Close()
		t.Fatalf("Dial() error = %v", err)
	}

	cleanup := func() {
		_ = clientConn.Close()
		server.Close()
	}
	return clientConn, received, cleanup
}

func TestCommittedClearBroadcastsTheOriginatingRequest(t *testing.T) {
	ch := newTestPicoChannel(t)
	first, a, closeA := newTestPicoWebSocket(t)
	defer closeA()
	second, b, closeB := newTestPicoWebSocket(t)
	defer closeB()
	ch.addConnForTest(&picoConn{id: "first", conn: first, sessionID: "room"})
	ch.addConnForTest(&picoConn{id: "second", conn: second, sessionID: "room", caps: protocol.NativeClientCapabilities()})
	ch.NotifySessionCleared("pico:room", "msg-clear")
	for _, client := range []<-chan protocol.StreamFrame{a, b} {
		frame := receiveFrame(t, client)
		if frame.Type != protocol.FrameSessionCleared || frame.SessionID != "room" ||
			decode[protocol.SessionClearedPayload](t, frame).RequestID != "msg-clear" {
			t.Fatalf("unexpected clear event: %+v", frame)
		}
	}
}

func TestRejectedUploadOnlyRollsBackItsOwnAttempt(t *testing.T) {
	b := bus.NewMessageBus()
	c := newPicoChannel(&config.Channel{}, &config.PicoSettings{}, b)
	c.ctx, c.workspace = t.Context(), t.TempDir()
	c.SetName("work")
	root := t.TempDir()
	store, err := media.OpenFileMediaStore(root, media.MediaCleanerConfig{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetMediaStore(store)
	pc := &picoConn{id: "desktop", sessionID: "room"}
	audio := map[string]any{"type": "audio", "url": "data:audio/wav;base64,UklGRg=="}
	send := func(name string) string {
		msg := testInput(protocol.FrameRun, "msg-retry", "", map[string]any{
			"attachments": []any{
				audio,
				map[string]any{"type": "image", "url": "data:image/png;base64,AQ==", "filename": name},
			}})
		input, decodeErr := msg.Run.Input()
		if decodeErr != nil {
			t.Fatal(decodeErr)
		}
		code, _ := c.publishRequest(pc, msg, "room", nil, input, protocol.InteractionSubmitPayload{})
		return code
	}
	if code := send("original.png"); code != "" {
		t.Fatal(code)
	}
	first := <-b.InboundChan()
	if first.Channel != "work" || len(first.Attachments) != 1 || len(first.Media) != 1 {
		t.Fatal(first)
	}
	b.Close()
	if code := send("invalid:name.png"); code != "upload_failed" {
		t.Fatal(code)
	}
	if code := send("retry.png"); code != "delivery_failed" {
		t.Fatal(code)
	}
	for _, dir := range []string{filepath.Join(root, "refs"), filepath.Join(root, "files"), filepath.Join(c.workspace, ".artifacts", "uploads")} {
		entries, readErr := os.ReadDir(dir)
		if readErr != nil || len(entries) != 1 {
			t.Fatalf("after rollback %s has %d entries: %v", dir, len(entries), readErr)
		}
	}
	if _, err = store.Resolve(first.Media[0]); err != nil {
		t.Fatal("original media was released", err)
	}
	if _, err = os.Stat(first.Attachments[0].Ref); err != nil {
		t.Fatal("original upload was removed", err)
	}
}

func TestRecoveredReceiptPrecedesUploadAndActionValidation(t *testing.T) {
	b := bus.NewMessageBus()
	defer b.Close()
	c := newPicoChannel(&config.Channel{}, &config.PicoSettings{}, b)
	c.ctx = t.Context()
	c.SetName("work")
	c.SetRequestLookup(func(_ context.Context, msg bus.InboundMessage) (bool, error) {
		if msg.Channel != "work" || msg.ChatID != "pico:room" || msg.Context.UserRecordID == "" {
			t.Fatalf("missing lookup identity: %+v", msg)
		}
		return true, nil
	})
	conn, received, cleanup := newTestPicoWebSocket(t)
	defer cleanup()
	pc := &picoConn{id: "connection", conn: conn, sessionID: "room", caps: protocol.NativeClientCapabilities()}
	c.addConnForTest(pc)
	for _, kind := range []string{protocol.FrameRun, protocol.FrameInteractionSubmit} {
		c.handleMessageSend(pc, testInput(kind, "", "", map[string]any{
			"client_msg_id": "id-" + kind, "attachments": []any{map[string]any{"url": "invalid"}},
		}))
		ack := receiveFrame(t, received)
		if ack.Type != protocol.FrameInputAck || decode[protocol.InputAckPayload](t, ack).Deduplicated != true {
			t.Fatal(ack)
		}
		if kind == protocol.FrameInteractionSubmit {
			if done := receiveFrame(t, received); done.Type != protocol.FrameInteractionDone {
				t.Fatal(done)
			}
		}
	}
	select {
	case <-b.InboundChan():
		t.Fatal("retry reached the agent")
	default:
	}
}

func TestAckIdentifiesTheSameInputAcrossRetriesAndWithdrawals(t *testing.T) {
	b := bus.NewMessageBus()
	defer b.Close()
	c := newPicoChannel(&config.Channel{Enabled: true, Type: config.ChannelPico}, &config.PicoSettings{}, b)
	c.ctx = t.Context()
	conn, frames, cleanup := newTestPicoWebSocket(t)
	defer cleanup()
	pc := &picoConn{id: "one", sessionID: "room", conn: conn}
	c.addConnForTest(pc)
	defer pc.close()
	for _, id := range []string{"msg-normal", "external-uuid", "app:local:1"} {
		msg := testInput(protocol.FrameRun, id, "", map[string]any{
			"client_msg_id": id, "content": "test",
		})
		c.handleMessageSend(pc, msg)
		accepted := <-b.InboundChan()
		record := accepted.Context.UserRecordID
		c.handleMessageSend(pc, msg)
		for _, duplicate := range []bool{false, true} {
			ack := receiveFrame(t, frames)
			if ack.Type != protocol.FrameInputAck || ack.ID != id || decode[protocol.InputAckPayload](t, ack).UserRecordID != record ||
				decode[protocol.InputAckPayload](t, ack).Deduplicated != duplicate {
				t.Fatalf("could not correlate receipt for %s: %+v", id, ack)
			}
		}
		c.InputsCancelled(accepted.ChatID, []string{record})
		cancelled := receiveFrame(t, frames)
		if cancelled.Type != protocol.FrameInputCancelled || fmt.Sprint(decode[protocol.InputCancelledPayload](t, cancelled).CancelledInputIDs) != "["+record+"]" {
			t.Fatalf("wrong cancelled input: %+v", cancelled)
		}
		if len(b.InboundChan()) != 0 {
			t.Fatal("a transport retry reached the agent twice")
		}
	}
}

func TestCancellationBeforeAcknowledgementSurvivesReceiptCompletion(t *testing.T) {
	ch := newTestPicoChannel(t)
	entry, _ := ch.messageIDs.reserve("room", "custom:id", false)
	in := SessionMessage("room", "custom:id")
	ch.InputsCancelled("pico:room", []string{in.Context.UserRecordID})
	entry.accepted = true
	ch.finishReceipt("room", "custom:id", entry)
	if ids := ch.messageIDs.cancelledInputs("room"); len(ids) != 1 || ids[0] != in.Context.UserRecordID {
		t.Fatalf("lost canonical ID when ACK arrived: %v", ids)
	}
	entry.expires = time.Now().Add(-time.Second)
	if ids := ch.messageIDs.cancelledInputs("room"); len(ids) != 0 {
		t.Fatalf("replayed expired receipt: %v", ids)
	}
}

func testInput(kind, id, session string, v any) protocol.StreamFrame {
	if kind == protocol.FrameRun {
		if session == "" {
			session = "room"
		}
		input, _ := v.(protocol.UserInput)
		values, _ := v.(map[string]any)
		if values != nil {
			if id == "" {
				id, _ = values["client_msg_id"].(string)
			}
			input.Content, _ = values["content"].(string)
			raw, _ := json.Marshal(values["attachments"])
			if err := json.Unmarshal(raw, &input.Attachments); err != nil {
				panic(err)
			}
		}
		input.ClientMessageID = id
		req, err := protocol.NewRunInput(session, id, input)
		if err != nil {
			panic(err)
		}
		if stream, ok := values["stream"]; ok {
			req.ForwardedProps, _ = json.Marshal(map[string]any{"stream": stream})
		}
		return req.Frame()
	}
	f := protocol.MustStreamFrame(kind, session, "", v)
	f.ID = id
	return f
}

func decode[T any](t *testing.T, f protocol.StreamFrame) T {
	t.Helper()
	p, e := protocol.DecodePayload[T](f)
	if e != nil {
		t.Fatal(e)
	}
	return p
}
