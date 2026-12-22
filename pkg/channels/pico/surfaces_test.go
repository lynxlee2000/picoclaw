package pico

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sipeed/picoclaw/pkg/mcpapp"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/memory"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

func TestPicoChannel_A2UIWebSocketRoundTrip(t *testing.T) {
	msgBus := bus.NewMessageBus()
	bc := &config.Channel{Type: config.ChannelPico, Enabled: true}
	cfg := &config.PicoSettings{}
	cfg.Streaming.Enabled = true
	cfg.SetToken("test-token")
	ch, err := NewPicoChannel(bc, cfg, msgBus)
	if err != nil {
		t.Fatalf("NewPicoChannel: %v", err)
	}
	if startErr := ch.Start(context.Background()); startErr != nil {
		t.Fatalf("Start: %v", startErr)
	}
	defer ch.Stop(context.Background())

	server := httptest.NewServer(ch)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/pico/ws?session_id=sess-1"
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, http.Header{
		"Authorization": {"Bearer test-token"},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer resp.Body.Close()
	defer conn.Close()

	handshake(t, conn, protocol.NativeClientCapabilities())
	out := testPresentation(t, `{"version":"1.0","createSurface":{"surfaceId":"card-1","components":[{"component":"Button","id":"root","child":"label","action":{"event":{"name":"submit_booking","context":{"guest":{"@path":"/guest"}}}}},{"component":"Text","id":"label","text":"Book"}]}}`)
	ids, err := ch.Send(context.Background(), bus.OutboundMessage{
		Channel:      "pico",
		ChatID:       "pico:sess-1",
		Content:      "[Interactive UI: card-1]",
		Presentation: out,
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("expected 1 message ID, got %v", ids)
	}

	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var gotMsg protocol.StreamFrame
	if readErr := conn.ReadJSON(&gotMsg); readErr != nil {
		t.Fatalf("ReadJSON outbound: %v", readErr)
	}
	if gotMsg.Type != protocol.EventActivitySnapshot ||
		decode[protocol.ActivitySnapshotPayload](t, gotMsg).ActivityType != protocol.ActivityA2UISurface {
		t.Fatalf("unexpected outbound frame: %+v", gotMsg)
	}
	revision := surface[protocol.A2UISurfaceContent](t, gotMsg).Revision
	if revision == "" {
		t.Fatal("missing revision")
	}
	action := actionEvent("card-1", "submit_booking", map[string]any{"guest": "Alice"})
	makeAction := func(id string) protocol.StreamFrame {
		return testInput(protocol.FrameInteractionSubmit, id, "sess-1", protocol.InteractionSubmitPayload{ClientMessageID: id, Kind: "a2ui", Event: action, Revision: revision})
	}
	actionFrame := makeAction("act-1")
	if err := conn.WriteJSON(actionFrame); err != nil {
		t.Fatalf("WriteJSON interaction.submit: %v", err)
	}

	var ack protocol.StreamFrame
	if err := conn.ReadJSON(&ack); err != nil {
		t.Fatalf("ReadJSON ack: %v", err)
	}
	if ack.Type != protocol.FrameInputAck || decode[protocol.InputAckPayload](t, ack).ClientMessageID != "act-1" {
		t.Fatalf("unexpected ack: %+v", ack)
	}

	var ref bus.Interaction
	select {
	case inbound := <-msgBus.InboundChan():
		if inbound.Context.Stream == nil || !*inbound.Context.Stream {
			t.Fatal("action lost streaming preference")
		}
		if !strings.Contains(inbound.Content, `[A2UI] surface="card-1" source="root" event="submit_booking"`) {
			t.Fatalf("unexpected inbound content: %q", inbound.Content)
		}
		if !strings.Contains(inbound.Content, `"guest":"Alice"`) {
			t.Fatalf("expected context JSON in inbound content: %q", inbound.Content)
		}
		if inbound.Context.Interaction == nil || inbound.Context.Interaction.SurfaceID != "card-1" {
			t.Fatalf("unexpected inbound metadata: %+v", inbound.Context.Interaction)
		}
		ref = *inbound.Context.Interaction
		if current, checkErr := ch.InteractionCurrent(
			t.Context(),
			inbound.Context.ChatID,
			ref,
		); checkErr != nil ||
			!current {
			t.Fatalf("fresh action was rejected: %v", checkErr)
		}
	case <-time.After(time.Second):
		t.Fatal("expected inbound message from interaction.submit")
	}

	// A subscriber joining after the ACK must see the running request,
	// including when the original connection missed its end.
	second, response, dialErr := websocket.DefaultDialer.Dial(
		wsURL,
		http.Header{"Authorization": {"Bearer test-token"}},
	)
	if dialErr != nil {
		t.Fatal(dialErr)
	}
	response.Body.Close()
	defer second.Close()
	second.SetReadDeadline(time.Now().Add(3 * time.Second))
	handshake(t, second, protocol.NativeClientCapabilities())
	var joined protocol.StreamFrame
	if readErr := second.ReadJSON(&joined); readErr != nil || joined.Type != protocol.EventActivitySnapshot {
		t.Fatalf("second subscriber: %v %v", joined, readErr)
	}
	if pending := surface[protocol.A2UISurfaceContent](t, joined).PendingActions; len(pending) != 1 || pending[0] != "act-1" {
		t.Fatalf("missing outstanding request in snapshot: %v", joined.Payload)
	}
	ch.FinishInteraction("pico:sess-1", "act-1")
	for _, client := range []*websocket.Conn{conn, second} {
		var done protocol.StreamFrame
		if readErr := client.ReadJSON(
			&done,
		); readErr != nil || done.Type != protocol.FrameInteractionDone ||
			decode[protocol.InteractionDonePayload](t, done).RequestID != "act-1" {
			t.Fatalf("completion: %v %v", done, readErr)
		}
	}
	ch.FinishInteraction("pico:sess-1", "act-1")
	if len(ch.messageIDs.pendingActions("sess-1")) != 0 {
		t.Fatal("finished action still pending")
	}

	// Replace the revision and retry the old action.
	if _, err := ch.Send(
		t.Context(),
		bus.OutboundMessage{Channel: "pico", ChatID: "pico:sess-1", Content: "new form", Presentation: testPresentation(t, `{"version":"1.0","updateDataModel":{"surfaceId":"card-1","path":"/guest","value":"Bob"}}`)},
	); err != nil {
		t.Fatal(err)
	}
	if err := conn.ReadJSON(&gotMsg); err != nil {
		t.Fatal(err)
	}
	if current, checkErr := ch.InteractionCurrent(t.Context(), "pico:sess-1", ref); checkErr != nil || current {
		t.Fatalf("replaced card accepted a queued action: %v", checkErr)
	}
	if err := conn.WriteJSON(actionFrame); err != nil {
		t.Fatal(err)
	}
	var duplicate protocol.StreamFrame
	if err := conn.ReadJSON(
		&duplicate,
	); err != nil || duplicate.Type != protocol.FrameInputAck ||
		decode[protocol.InputAckPayload](t, duplicate).Deduplicated != true {
		t.Fatalf("retry after replacement: %+v %v", duplicate, err)
	}
	var doneAgain protocol.StreamFrame
	if readErr := conn.ReadJSON(
		&doneAgain,
	); readErr != nil || doneAgain.Type != protocol.FrameInteractionDone ||
		decode[protocol.InteractionDonePayload](t, doneAgain).RequestID != "act-1" {
		t.Fatalf("retry missing completion: %v %v", doneAgain, readErr)
	}
	actionFrame.ID = "act-2"
	actionFrame = makeAction(actionFrame.ID)
	if err := conn.WriteJSON(actionFrame); err != nil {
		t.Fatal(err)
	}
	var stale protocol.StreamFrame
	if err := conn.ReadJSON(
		&stale,
	); err != nil || stale.Type != protocol.FrameInputRejected || decode[protocol.InputRejectedPayload](t, stale).Code != "stale_action" ||
		decode[protocol.InputRejectedPayload](t, stale).RequestID != "act-2" {
		t.Fatalf("expected stale action rejection, got %+v %v", stale, err)
	}
	select {
	case m := <-msgBus.InboundChan():
		t.Fatalf("retry or stale action started another turn: %+v", m)
	default:
	}
}

func TestPicoCardOfflineUpdatesAndRestart(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	start := func() (*PicoChannel, *memory.JSONLStore) {
		t.Helper()
		sessions, err := memory.NewJSONLStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		ch := newTestPicoChannel(t)
		ch.SetSessionView(
			func(ctx context.Context, msg bus.InboundMessage, out *transcript.Output) (transcript.Commit, error) {
				return sessions.Present(ctx, SessionID(msg.ChatID), nil, out)
			},
		)
		if err := ch.Start(ctx); err != nil {
			t.Fatal(err)
		}
		return ch, sessions
	}
	send := func(ch *PicoChannel, body string) error {
		_, err := ch.Send(
			ctx,
			bus.OutboundMessage{
				Channel:      "pico",
				ChatID:       "pico:room",
				Content:      "fallback",
				Presentation: testPresentation(t, body),
			},
		)
		return err
	}
	initial, _ := start()
	if err := send(initial, `{"version":"1.0","createSurface":{"surfaceId":"panel","components":[{"id":"root","component":"Text","text":{"@path":"/title"}}],"dataModel":{"title":"first"}}}`); err != nil {
		t.Fatal(err)
	}
	if err := initial.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	ch, sessions := start()
	defer ch.Stop(context.Background())
	server := httptest.NewServer(ch)
	defer server.Close()
	connect := func(id string) *websocket.Conn {
		url := "ws" + strings.TrimPrefix(server.URL, "http") + "/pico/ws?session_id=" + id
		conn, resp, err := websocket.DefaultDialer.Dial(url, http.Header{"Authorization": {"Bearer test-token"}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		t.Cleanup(func() { conn.Close() })
		handshake(t, conn, protocol.NativeClientCapabilities())
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		return conn
	}
	read := func(c *websocket.Conn) protocol.A2UISurfaceContent {
		var f protocol.StreamFrame
		if err := c.ReadJSON(&f); err != nil || f.Type != protocol.EventActivitySnapshot {
			t.Fatal(err, f)
		}
		return surface[protocol.A2UISurfaceContent](t, f)
	}
	if e := send(ch, `{"version":"1.0","updateDataModel":{"surfaceId":"panel","path":"/title","value":"offline"}}`); e != nil {
		t.Fatal(e)
	}
	conn := connect("room")
	snapshot, e := a2ui.DecodeSurface(read(conn).Operations)
	if e != nil || snapshot.DataModel()["title"] != "offline" {
		t.Fatal(snapshot, e)
	}
	other := connect("other")
	if e := other.WriteJSON(protocol.StreamFrame{Type: protocol.FramePing}); e != nil {
		t.Fatal(e)
	}
	var pong protocol.StreamFrame
	if e := other.ReadJSON(&pong); e != nil || pong.Type != protocol.FramePong || len(sessions.ListSessions()) != 1 {
		t.Fatal("session isolation", pong, e)
	}
	other.Close()
	const updates = 6
	done := make(chan error, updates)
	for i := range updates {
		go func() {
			done <- send(ch, fmt.Sprintf(`{"version":"1.0","updateDataModel":{"surfaceId":"panel","path":"/count","value":%d}}`, i))
		}()
	}
	seen := map[any]bool{}
	var last string
	for range updates {
		if e := <-done; e != nil {
			t.Fatal(e)
		}
		f := read(conn)
		last = f.Revision
		v, e := a2ui.DecodeSurface(f.Operations)
		if e != nil {
			t.Fatal(e)
		}
		seen[v.DataModel()["count"]] = true
	}
	if len(seen) != updates || read(connect("room")).Revision != last {
		t.Fatal("lost or reordered concurrent updates")
	}
	if err := send(ch, `{"version":"1.0","deleteSurface":{"surfaceId":"panel"}}`); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(read(conn).Operations[0]), "deleteSurface") {
		t.Fatal("delete missing")
	}
	if err := send(ch, `{"version":"1.0","createSurface":{"surfaceId":"new"}}`); err != nil {
		t.Fatal(err)
	}
	read(conn)
	if err := sessions.SetHistory(ctx, "room", nil); err != nil {
		t.Fatal(err)
	}
	ch.RefreshSessionView(ctx, "pico:room")
	if !strings.Contains(string(read(conn).Operations[0]), "deleteSurface") {
		t.Fatal("reset missing")
	}
	if view, e := ch.present(ctx, "room", nil); e != nil || view.Epoch != "" || len(view.Surfaces) != 0 {
		t.Fatal(view, e)
	}
}
func TestPicoPresentationCapabilityFollowsSendingConnection(t *testing.T) {
	mb := bus.NewMessageBus()
	defer mb.Close()
	ch := newPicoChannel(&config.Channel{Enabled: true, Type: config.ChannelPico}, &config.PicoSettings{}, mb)
	ch.ctx = t.Context()
	native := &picoConn{id: "native", sessionID: "room", caps: protocol.NativeClientCapabilities()}
	plain := &picoConn{id: "plain", sessionID: "room"}
	for i, tc := range []struct {
		from   *picoConn
		target string
		want   bool
	}{
		{native, "room", true}, {plain, "room", false}, {native, "other", false}, {native, "room", true},
	} {
		msg := testInput(protocol.FrameRun, fmt.Sprintf("hello-%d", i), tc.target, protocol.UserInput{Content: "hello"})
		ch.handleMessageSend(tc.from, msg)
		select {
		case inbound := <-mb.InboundChan():
			if inbound.Context.Capabilities.HasA2UI() != tc.want {
				t.Fatalf(
					"client=%s chat=%s supports UI=%t, want %t",
					tc.from.id,
					tc.target,
					inbound.Context.Capabilities.HasA2UI(),
					tc.want,
				)
			}
		case <-time.After(time.Second):
			t.Fatal("missing inbound request")
		}
	}
}

func TestPicoCardLimitNeverPublishesFailedAttempt(t *testing.T) {
	ch := newTestPicoChannel(t)
	if err := ch.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer ch.Stop(t.Context())
	server := httptest.NewServer(ch)
	defer server.Close()
	conn, resp, err := websocket.DefaultDialer.Dial(
		"ws"+strings.TrimPrefix(server.URL, "http")+"/pico/ws?session_id=room",
		http.Header{"Authorization": {"Bearer test-token"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	resp.Body.Close()
	handshake(t, conn, protocol.NativeClientCapabilities())
	read := func() protocol.StreamFrame {
		t.Helper()
		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		var frame protocol.StreamFrame
		if err := conn.ReadJSON(&frame); err != nil {
			t.Fatal(err)
		}
		return frame
	}
	send := func(text, raw string) error {
		_, err := ch.Send(
			t.Context(),
			bus.OutboundMessage{
				Channel:      "pico",
				ChatID:       "pico:room",
				Content:      text,
				Presentation: testPresentation(t, raw),
			},
		)
		return err
	}
	raw := `{"version":"1.0","createSurface":{"surfaceId":"s","components":[` + strings.Repeat(`{"id":"test","component":"Divider"},`, a2ui.MaxComponents) + `{"id":"root","component":"Divider"}]}}`
	if err := send("failed card", raw); err == nil {
		t.Fatal("accepted oversized card")
	}
	if err := send("explicit fallback", ""); err != nil {
		t.Fatal(err)
	}
	if read().Type != protocol.EventTextMessageStart {
		t.Fatal("missing start")
	}
	if frame := read(); decode[protocol.TextMessageContentPayload](t, frame).Delta != "explicit fallback" || read().Type != protocol.EventTextMessageEnd {
		t.Fatalf("unexpected delivery %v", frame)
	}
	if err := send(
		"recovered",
		`{"version":"1.0","createSurface":{"surfaceId":"s","components":[{"id":"root","component":"Divider"}]}}`,
	); err != nil {
		t.Fatal(err)
	}
	if frame := read(); surface[protocol.A2UISurfaceContent](t, frame).Revision == "" {
		t.Fatalf("failed attempt changed sequence: %v", frame)
	}
}

func testPresentation(t *testing.T, raw string) *a2ui.Delivery {
	t.Helper()
	if raw == "" {
		return &a2ui.Delivery{}
	}
	return &a2ui.Delivery{Messages: []a2ui.Message{[]byte(raw)}}
}
func actionEvent(id, name string, ctx map[string]any) json.RawMessage {
	return rawJSON(map[string]any{"version": "1.0", "action": map[string]any{"surfaceId": id, "name": name, "sourceComponentId": "root", "context": ctx, "timestamp": time.Now().UTC().Format(time.RFC3339Nano)}})
}
func TestCardDeliveryUsesOneJournalForNativeAndTextClients(t *testing.T) {
	dir := t.TempDir()
	store, openErr := memory.NewJSONLStore(dir)
	if openErr != nil {
		t.Fatal(openErr)
	}
	defer store.Close()
	ch := newTestPicoChannel(t)
	ch.SetSessionView(
		func(ctx context.Context, msg bus.InboundMessage, out *transcript.Output) (transcript.Commit, error) {
			return store.Present(ctx, SessionID(msg.ChatID), nil, out)
		},
	)
	if err := ch.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer ch.Stop(t.Context())
	server := httptest.NewServer(ch)
	defer server.Close()
	dial := func(native bool) *websocket.Conn {
		t.Helper()
		conn, resp, err := websocket.DefaultDialer.Dial(
			"ws"+strings.TrimPrefix(server.URL, "http")+"/pico/ws?session_id=shared",
			http.Header{"Authorization": {"Bearer test-token"}},
		)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		t.Cleanup(func() { conn.Close() })
		caps := protocol.WebClientCapabilities().WithoutA2UI()
		if native {
			caps = protocol.NativeClientCapabilities()
		}
		handshake(t, conn, caps)
		return conn
	}
	read := func(conn *websocket.Conn) protocol.StreamFrame {
		t.Helper()
		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		var f protocol.StreamFrame
		if err := conn.ReadJSON(&f); err != nil {
			t.Fatal(err)
		}
		if f.Type == protocol.EventTextMessageStart {
			var end protocol.StreamFrame
			if conn.ReadJSON(&f) != nil || f.Type != protocol.EventTextMessageContent || conn.ReadJSON(&end) != nil || end.Type != protocol.EventTextMessageEnd {
				t.Fatal("incomplete fallback")
			}
		}
		return f
	}
	native, web := dial(true), dial(false)
	if err := web.WriteJSON(protocol.StreamFrame{Type: protocol.FramePing}); err != nil {
		t.Fatal(err)
	}
	if f := read(web); f.Type != protocol.FramePong {
		t.Fatalf("web handshake: %v", f)
	}
	send := func(text, ops string) (protocol.StreamFrame, protocol.StreamFrame) {
		t.Helper()
		if _, err := ch.Send(
			t.Context(),
			bus.OutboundMessage{
				Channel:      "pico",
				ChatID:       "pico:shared",
				Content:      text,
				Presentation: testPresentation(t, ops),
			},
		); err != nil {
			t.Fatal(err)
		}
		card, plain := read(native), read(web)
		if plain.Type == protocol.EventActivitySnapshot {
			t.Fatal("client received a tree it did not request")
		}
		return card, plain
	}
	ctx := t.Context()
	if err := store.AddModelMessage(
		ctx,
		"shared",
		providers.Message{Role: "user", Content: "initial request"},
	); err != nil {
		t.Fatal(err)
	}
	card, plain := send(
		"first",
		`{"version":"1.0","createSurface":{"surfaceId":"trip","components":[{"component":"Divider","id":"root"}]}}`,
	)
	id := textID(t, plain)
	if id == "" || plain.Type != protocol.EventTextMessageContent || card.Type != protocol.EventActivitySnapshot {
		t.Fatalf("creation: %v %v", card, plain)
	}
	history, readErr := store.GetHistory(ctx, "shared")
	if readErr != nil {
		t.Fatal(readErr)
	}
	if err := store.AddModelMessage(
		ctx,
		"shared",
		providers.Message{Role: "user", Content: "abandoned edit"},
	); err != nil {
		t.Fatal(err)
	}
	_, plain = send(
		"latest",
		`{"version":"1.0","updateComponents":{"surfaceId":"trip","components":[{"component":"Divider","id":"root"}]}}`,
	)
	if plain.Type != protocol.EventCustom || textID(t, plain) != id {
		t.Fatal("plain client appended update")
	}
	rows, ok, err := memory.ReadTranscript(dir, "shared", 0)
	if err != nil || !ok || len(rows) != 1 || rows[0].ID != id || rows[0].Content != "latest" {
		t.Fatalf("refresh lost anchors: %v %v", rows, err)
	}
	if err = store.SetHistory(ctx, "shared", history); err != nil {
		t.Fatal(err)
	}
	ch.RefreshSessionView(ctx, "pico:shared")
	restored, caption := read(native), read(web)
	change := decode[protocol.CustomEventPayload](t, caption)
	body := decode[protocol.MessageReplaceEventValue](t, protocol.StreamFrame{Payload: change.Value})
	if restored.Type != protocol.EventActivitySnapshot || change.Name != protocol.CustomMessageReplace ||
		body.MessageID != id || body.Content != "first" {
		t.Fatalf("rollback out of sync: %v %v", restored, caption)
	}
	_, plain = send("removed", `{"version":"1.0","deleteSurface":{"surfaceId":"trip"}}`)
	if plain.Type != protocol.EventCustom || textID(t, plain) != id {
		t.Fatal("delete lost anchor")
	}
	_, plain = send("text only", "")
	rows, _, err = memory.ReadTranscript(dir, "shared", 0)
	if err != nil || len(rows) != 1 || rows[0].Content != "text only" ||
		rows[0].ID != textID(t, plain) {
		t.Fatalf("text-only delivery or delete missing after reopen: %v %v", rows, err)
	}
}

func TestActionReceiptExpiresWithoutWorkerCallback(t *testing.T) {
	c := &PicoChannel{}
	entry, _ := c.messageIDs.reserve("session", "action", true)
	entry.accepted = true
	c.finishReceipt("session", "action", entry)
	if entry.timeout == nil || !entry.timeout.Reset(0) {
		t.Fatal("accepted interaction has no expiry")
	}
	deadline := time.After(2 * time.Second)
	for len(c.messageIDs.pendingActions("session")) != 0 {
		select {
		case <-deadline:
			t.Fatal("lost callback kept the action pending")
		case <-time.After(time.Millisecond):
		}
	}
	if _, duplicate := c.messageIDs.reserve("session", "action", true); !duplicate {
		t.Fatal("expired action lost its retry window")
	}
	c.FinishInteraction("pico:session", "action")
}

func TestActionReceiptCompletionBeforeAck(t *testing.T) {
	c := &PicoChannel{}
	entry, _ := c.messageIDs.reserve("session", "action", true)
	c.FinishInteraction("pico:session", "action")
	entry.accepted = true
	c.finishReceipt("session", "action", entry)
	if entry.timeout != nil || entry.expires.IsZero() {
		t.Fatal("completion raced with ack")
	}
}

func TestActionReceiptResetDuringDelivery(t *testing.T) {
	c := &PicoChannel{}
	old, _ := c.messageIDs.reserve("chat", "one", true)
	old.accepted = true
	c.messageIDs.reset()
	current, duplicate := c.messageIDs.reserve("chat", "one", true)
	if duplicate {
		t.Fatal("new channel inherited a pending action")
	}
	c.finishReceipt("chat", "one", old)
	if old.timeout != nil || c.messageIDs.completeAction("chat", "one", old) {
		t.Fatal("stale completion affected a new receipt")
	}
	select {
	case <-old.done:
	default:
		t.Fatal("old delivery was left waiting")
	}
	current.accepted = true
	c.finishReceipt("chat", "one", current)
	timer := current.timeout
	c.messageIDs.reset()
	if timer == nil || timer.Stop() {
		t.Fatal("channel reset retained its action timer")
	}
}

func rawJSON(v any) json.RawMessage {
	data, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return data
}

func handshake(t *testing.T, conn *websocket.Conn, caps protocol.ClientCapabilities) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := conn.WriteJSON(protocol.MustStreamFrame(protocol.FrameClientHello, "", "", protocol.ClientHelloPayload{
		ProtocolVersion: protocol.StreamProtocolVersion,
		Capabilities:    caps,
	})); err != nil {
		t.Fatal(err)
	}
	var f protocol.StreamFrame
	if err := conn.ReadJSON(&f); err != nil || f.Type != protocol.FrameServerHello {
		t.Fatalf("handshake %v %v", f, err)
	}
	if decode[protocol.ServerHelloPayload](t, f).ProtocolVersion != protocol.StreamProtocolVersion {
		t.Fatal("bad version")
	}
}

func surface[T any](t *testing.T, f protocol.StreamFrame) T {
	a, err := protocol.ActivityUpdate(f)
	if err != nil {
		t.Fatal(err)
	}
	return decode[T](t, protocol.StreamFrame{Payload: a.Content})
}

func textID(t *testing.T, f protocol.StreamFrame) string {
	if f.Type == protocol.EventCustom {
		c := decode[protocol.CustomEventPayload](t, f)
		if c.Name != protocol.CustomMessageRetract && c.Name != protocol.CustomMessageReplace {
			t.Fatal(c.Name)
		}
		return decode[protocol.MessageRetractEventValue](t, protocol.StreamFrame{Payload: c.Value}).MessageID
	}
	return decode[protocol.TextMessageContentPayload](t, f).MessageID
}

func TestAppReplyOnlyReachesCaller(t *testing.T) {
	b := bus.NewMessageBus()
	defer b.Close()
	cfg := &config.PicoSettings{}
	cfg.SetToken("test-token")
	ch, err := NewPicoChannel(&config.Channel{Type: config.ChannelPico, Enabled: true}, cfg, b)
	if err != nil {
		t.Fatal(err)
	}
	if err = ch.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer ch.Stop(context.Background())
	server := httptest.NewServer(ch)
	defer server.Close()
	read := func(conn *websocket.Conn, want string) protocol.StreamFrame {
		t.Helper()
		var f protocol.StreamFrame
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		if err := conn.ReadJSON(&f); err != nil || f.Type != want {
			t.Fatal(f, err)
		}
		return f
	}
	dial := func() *websocket.Conn {
		conn, resp, e := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/pico/ws?session_id=demo", http.Header{"Authorization": {"Bearer test-token"}})
		if e != nil {
			t.Fatal(e)
		}
		resp.Body.Close()
		handshake(t, conn, protocol.NativeClientCapabilities())

		return conn
	}
	first := dial()
	defer first.Close()
	other := dial()
	defer other.Close()
	batch := testPresentation(t, `{"version":"1.0","createSurface":{"surfaceId":"app","components":[{"id":"root","component":"McpApp","@catalogId":"https://a2ui.org/specification/v1_0/catalogs/mcp/catalog.json","htmlContent":"<main/>","allowedTools":["read"]}]}}`)
	batch.MCP = &a2ui.MCPResource{Server: "local", Tool: "view", URI: "ui://app/view", AllowedTools: []string{"read"}}
	if _, e := ch.Send(t.Context(), bus.OutboundMessage{Channel: "pico", ChatID: "pico:demo", Content: "App", Presentation: batch}); e != nil {
		t.Fatal(e)
	}
	rev := surface[protocol.A2UISurfaceContent](t, read(first, protocol.EventActivitySnapshot)).Revision
	read(other, protocol.EventActivitySnapshot)
	ev := actionEvent("app", "read", map[string]any{})
	update := actionEvent("app", "ui/update-model-context", map[string]any{"text": "private-data"})
	if err := first.WriteJSON(testInput(protocol.FrameInteractionSubmit, "context-1", "demo", protocol.InteractionSubmitPayload{ClientMessageID: "context-1", Kind: "a2ui", Revision: rev, Event: update})); err != nil {
		t.Fatal(err)
	}
	read(first, protocol.FrameInputAck)
	read(first, protocol.FrameInteractionDone)
	read(other, protocol.FrameInteractionDone)
	// Control replies must NOT consume or attach the pending app model context.
	for _, command := range []string{"approve", "deny", "/stop"} {
		if err := first.WriteJSON(
			testInput(
				protocol.FrameRun,
				command,
				"demo",
				protocol.UserInput{ClientMessageID: command, Content: command},
			),
		); err != nil {
			t.Fatal(err)
		}
		read(first, protocol.FrameInputAck)
		select {
		case in := <-b.InboundChan():
			if in.Content != command || in.Context.AppContext != nil {
				t.Fatalf("control reply %q unexpectedly consumed app context: %+v", command, in.Context.AppContext)
			}
		case <-time.After(time.Second):
			t.Fatal("missing input")
		}
	}
	// The next real user turn receives and consumes the preserved app model context.
	if err := first.WriteJSON(
		testInput(protocol.FrameRun, "hello", "demo", protocol.UserInput{ClientMessageID: "hello", Content: "hello"}),
	); err != nil {
		t.Fatal(err)
	}
	read(first, protocol.FrameInputAck)
	select {
	case in := <-b.InboundChan():
		wire, _ := json.Marshal(in)
		if in.Content != "hello" || in.Context.AppContext == nil || in.Context.AppContext.SurfaceID != "app" || !strings.Contains(in.Context.AppContext.Content, "private-data") || strings.Contains(string(wire), "private-data") {
			t.Fatal(in, string(wire))
		}
	case <-time.After(time.Second):
		t.Fatal("missing input")
	}
	if e := first.WriteJSON(testInput(protocol.FrameInteractionSubmit, "call", "demo", protocol.InteractionSubmitPayload{ClientMessageID: "call", Kind: "a2ui", Revision: rev, Event: ev})); e != nil {
		t.Fatal(e)
	}
	read(first, protocol.FrameInputAck)
	select {
	case msg := <-b.InboundChan():
		ch.ReplyApp(msg, map[string]any{"content": "private"})
		ch.FinishInteraction(msg.ChatID, msg.MessageID)
	case <-time.After(time.Second):
		t.Fatal("missing callback")
	}
	f := read(first, protocol.EventCustom)
	if !strings.Contains(string(f.Payload), "private") || !strings.Contains(string(f.Payload), `"requestId":"call"`) {
		t.Fatal(string(f.Payload))
	}
	read(first, protocol.FrameInteractionDone)
	read(other, protocol.FrameInteractionDone)
}

func TestSurfacePermissionAndSource(t *testing.T) {
	c := newTestPicoChannel(t)
	pc := &picoConn{sessionID: "owner", caps: protocol.NativeClientCapabilities(), visible: map[string]string{}}
	var state a2ui.State
	c.SetSessionView(func(ctx context.Context, msg bus.InboundMessage, out *transcript.Output) (transcript.Commit, error) {
		if SessionID(msg.ChatID) != "owner" {
			return transcript.Commit{}, nil
		}
		return transcript.Commit{State: state}, nil
	})
	app, err := mcpapp.Build("local", "display", mcpapp.UI{ResourceURI: "ui://app/panel"}, nil, nil, &mcp.CallToolResult{}, &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: "ui://app/panel", MIMEType: "text/html;profile=mcp-app", Text: "<main>Safe</main>"}}}, "read")
	if err != nil {
		t.Fatal(err)
	}
	state = a2ui.State{Surfaces: []a2ui.Surface{app}}
	changes := []a2ui.Message{
		rawJSON(map[string]any{"version": "1.0", "updateComponents": map[string]any{"surfaceId": app.SurfaceID, "components": []any{
			map[string]any{"id": "root", "component": "Column", "children": []string{"name", "chart", "app"}},
			map[string]any{"id": "name", "component": "Text", "text": map[string]string{"@path": "/shared/title"}},
			map[string]any{"id": "chart", "component": "Chart", "@catalogId": a2ui.CustomCatalog, "kind": "bar", "data": []int{1, 2}},
		}}}),
		rawJSON(map[string]any{"version": "1.0", "updateDataModel": map[string]any{"surfaceId": app.SurfaceID, "path": "/shared/title", "value": "Order"}}),
	}
	state, err = state.Apply(changes, "summary", nil)
	if err != nil {
		t.Fatal(err)
	}
	live := state.Surfaces[0]
	if len(live.CatalogIDs()) != 3 || len(live.Versions) != 0 || !supported(pc.caps, live) {
		t.Fatal("mixed catalog lost")
	}
	pc.visible[live.SurfaceID] = live.Revision
	for i, tc := range []struct {
		session, source, name, revision string
		timestamp                       time.Time
		want                            bool
	}{
		{"owner", "app", "read", live.Revision, time.Now(), true},
		{"owner", "chart", "read", live.Revision, time.Now(), false},
		{"other", "app", "read", live.Revision, time.Now(), false},
		{"owner", "app", "write", live.Revision, time.Now(), false},
		{"owner", "app", "read", app.Revision, time.Now(), false},
		{"owner", "app", "read", live.Revision, time.Now().Add(-time.Hour), false},
	} {
		pc.sessionID = tc.session
		event := rawJSON(map[string]any{"version": "1.0", "action": map[string]any{"surfaceId": live.SurfaceID, "sourceComponentId": tc.source, "name": tc.name, "timestamp": tc.timestamp.UTC().Format(time.RFC3339Nano), "context": map[string]any{}}})
		inbound := bus.InboundMessage{}
		code, _ := c.prepareConnectionInteraction(pc, protocol.InteractionSubmitPayload{Kind: "a2ui", Event: event, Revision: tc.revision, ClientMessageID: "rpc"}, &inbound)
		if (code == "") != tc.want {
			t.Fatalf("case %d: %s", i, code)
		}
		if tc.want && inbound.Context.Interaction.MCPServer != "local" {
			t.Fatal("wrong server")
		}
	}
	pc.caps.A2UI.V1.SupportedCatalogIDs = []string{a2ui.BasicCatalog, a2ui.CustomCatalog}
	if supported(pc.caps, live) {
		t.Fatal("missing MCP capability")
	}
}

func TestVersionHistoryAfterReconnect(t *testing.T) {
	var state a2ui.State
	var replay transcript.Replay
	var index transcript.DeliveryIndex
	for i := range 8 {
		raw := fmt.Sprintf(`{"version":"1.0","updateDataModel":{"surfaceId":"test","path":"/n","value":%d}}`, i)
		if i == 0 {
			raw = `{"version":"1.0","createSurface":{"surfaceId":"test","components":[{"id":"root","component":"Divider"}]}}`
		}
		next, r, err := (transcript.Output{Messages: []a2ui.Message{[]byte(raw)}, Text: "test"}).Apply(state)
		if err != nil {
			t.Fatal(err)
		}
		state = next
		var stored transcript.Activity
		b := rawJSON(r.Presentation)
		if strings.Contains(string(b), "versions") || json.Unmarshal(b, &stored) != nil {
			t.Fatal(string(b))
		}
		if err = replay.Append(&stored); err != nil {
			t.Fatal(err)
		}
		if err = index.Append(i, transcript.Record{Presentation: &stored}); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []a2ui.Surface{state.Surfaces[0], replay.State().Surfaces[0], *index.Rows[0].Surface} {
		if len(s.Versions) != 4 {
			t.Fatal(len(s.Versions))
		}
		for i, v := range s.Versions {
			version, err := a2ui.DecodeSurface(v.Messages)
			if err != nil || version.DataModel()["n"] != float64(6-i) || v.Revision == s.Revision {
				t.Fatal(i, err)
			}
		}
	}
}

func TestReconnectOnlyBlocksMatchingSurfaceRevision(t *testing.T) {
	var ids messageIDs
	a, _ := ids.reserve("chat", "submit", true)
	ids.bindSurface(a, "form", "rev")
	ids.reserve("chat", "rpc", true)
	ids.reserve("other", "submit", true)
	for _, tc := range []struct {
		session, id, rev string
		want             int
	}{
		{"chat", "form", "rev", 1}, {"chat", "form", "new", 0}, {"chat", "other", "rev", 0}, {"other", "form", "rev", 0},
	} {
		got := ids.pendingFor(tc.session, tc.id, tc.rev)
		if len(got) != tc.want || len(got) > 0 && got[0] != "submit" {
			t.Fatal(tc, got)
		}
	}
}

func TestDeclaredItemActions(t *testing.T) {
	for _, tc := range []struct{ kind, field string }{{"Comparison", "columns"}, {"MediaList", "items"}} {
		c := a2ui.Component{"component": tc.kind, tc.field: []any{map[string]any{"action": map[string]any{"event": map[string]any{"name": "select"}}}}}
		if !declaresAction(c, a2ui.Surface{}, "select") || declaresAction(c, a2ui.Surface{}, "other") {
			t.Fatal(tc)
		}
		c["component"] = "Text"
		if declaresAction(c, a2ui.Surface{}, "select") {
			t.Fatal("unrelated property authorized a handler")
		}
	}
}

func TestSharedCatalogFixture(t *testing.T) {
	raw, err := os.ReadFile("../../../testdata/protocol-fixtures/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := a2ui.DecodeSurface([]a2ui.Message{raw})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Components()) != 6 || len(s.CatalogIDs()) != 2 {
		t.Fatal(s)
	}
	for _, c := range s.Components() {
		expected := map[string]string{"plans": "choose", "media": "select"}[c["id"].(string)]
		if expected != "" && !declaresAction(c, s, expected) {
			t.Fatal(c)
		}
		if declaresAction(c, s, "notDeclared") {
			t.Fatal(c)
		}
	}
}
