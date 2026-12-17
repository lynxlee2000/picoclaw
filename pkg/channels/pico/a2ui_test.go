package pico

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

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
	var firstFrame protocol.StreamFrame
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err = conn.ReadJSON(&firstFrame); err != nil || firstFrame.Type != protocol.EventActivitySnapshot {
		t.Fatal(firstFrame, err)
	}
	// 1. Outbound A2UI message from agent -> client WebSocket.
	rawA2UI := `[
        {"version":"1.0","createSurface":{"surfaceId":"card-1","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"}},
        {"version":"1.0","updateComponents":{"surfaceId":"card-1","components":[
            {"id":"root","component":"Button","action":{"event":{"name":"submit_booking"}}}
        ]}}
    ]`
	out := testPresentation(t, rawA2UI)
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
	if gotMsg.Type != protocol.EventActivityDelta || decode[protocol.ActivityDeltaPayload](t, gotMsg).ActivityType != protocol.ActivityA2UISurface {
		t.Fatalf("unexpected outbound frame: %+v", gotMsg)
	}
	rawPayload := surface[protocol.A2UISurfaceDeltaContent](t, gotMsg).Operations
	parsed, err := a2ui.ParseMessages(rawPayload)
	if err != nil || len(parsed) != 2 || parsed[0].SurfaceID() != "card-1" || parsed[0].CreateSurface.InstanceID == "" {
		t.Fatalf("unexpected a2ui payload: %s err=%v", string(rawPayload), err)
	}

	// 2. Inbound interaction.submit from client WebSocket -> message bus + input.ack.
	action := a2ui.ClientMessage{
		Version: a2ui.Version,
		Action: &a2ui.ClientAction{
			Name:              "submit_booking",
			InstanceID:        parsed[0].CreateSurface.InstanceID,
			Revision:          1,
			SurfaceID:         "card-1",
			SourceComponentID: "root",
			Timestamp:         "2026-12-13T05:30:00Z",
			Context:           map[string]any{"guest": "Alice"},
		}}
	makeAction := func(id string) protocol.StreamFrame {
		return testInput(protocol.FrameInteractionSubmit, id, "sess-1", protocol.InteractionSubmitPayload{ClientMessageID: id, Kind: "a2ui", A2UI: rawJSON(action)})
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
		if !strings.Contains(inbound.Content, `[A2UI Action] surface="card-1" action="submit_booking"`) {
			t.Fatalf("unexpected inbound content: %q", inbound.Content)
		}
		if !strings.Contains(inbound.Content, `"guest":"Alice"`) {
			t.Fatalf("expected context JSON in inbound content: %q", inbound.Content)
		}
		if inbound.Context.Interaction == nil || inbound.Context.Interaction.TargetID != "card-1" {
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
	if pending := surface[protocol.A2UISurfaceSnapshotContent](t, joined).PendingActions; len(pending) != 1 || pending[0] != "act-1" {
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

	// Recreate the same ID. A retransmission of the accepted action must still
	// receive its ACK, but a new request from the retired instance must fail.
	out.Operations = append(
		[]a2ui.ServerMessage{{Version: a2ui.Version, DeleteSurface: &a2ui.DeleteSurface{SurfaceID: "card-1"}}},
		out.Operations...)
	if _, err := ch.Send(
		t.Context(),
		bus.OutboundMessage{Channel: "pico", ChatID: "pico:sess-1", Content: "new form", Presentation: out},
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
		// Match Gateway startup, including the legacy session scan on restart.
		if n, err := memory.MigrateFromJSON(ctx, dir, sessions); err != nil {
			t.Fatal(err)
		} else if n != 0 {
			t.Fatalf("unexpectedly migrated %d sessions from a JSONL-only directory", n)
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
	if err := send(initial, `[
        {"version":"1.0","createSurface":{"surfaceId":"panel","catalogId":"https://picoclaw.dev/a2ui/v1_0/catalog.json"}},
        {"version":"1.0","updateComponents":{"surfaceId":"panel","components":[{"id":"root","component":"Text","text":{"@path":"/title"}}]}},
        {"version":"1.0","updateDataModel":{"surfaceId":"panel","path":"/title","value":"first"}}
    ]`); err != nil {
		t.Fatal(err)
	}
	if err := initial.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	ch, sessions := start()
	defer ch.Stop(context.Background())
	server := httptest.NewServer(ch)
	defer server.Close()
	connect := func(id string) (*websocket.Conn, a2ui.Snapshot) {
		t.Helper()
		url := "ws" + strings.TrimPrefix(server.URL, "http") + "/pico/ws?session_id=" + id
		conn, resp, err := websocket.DefaultDialer.Dial(url, http.Header{"Authorization": {"Bearer test-token"}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		t.Cleanup(func() { conn.Close() })
		handshake(t, conn, protocol.NativeClientCapabilities())
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var frame protocol.StreamFrame
		if err = conn.ReadJSON(&frame); err != nil || frame.Type != protocol.EventActivitySnapshot ||
			frame.SessionID != id {
			t.Fatalf("initial snapshot: %+v %v", frame, err)
		}
		raw, err := json.Marshal(surface[protocol.A2UISurfaceSnapshotContent](t, frame).Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		snapshot, err := a2ui.DecodeSnapshot(raw)
		if err != nil {
			t.Fatal(err)
		}
		return conn, snapshot
	}
	if err := send(
		ch,
		`{"version":"1.0","updateDataModel":{"surfaceId":"panel","path":"/title","value":"offline"}}`,
	); err != nil {
		t.Fatal(err)
	}
	conn, snapshot := connect("room")
	if snapshot.Sequence != 2 || len(snapshot.Cards) != 1 ||
		snapshot.Cards[0].Surface.ResolveString(map[string]any{"@path": "/title"}, "/") != "offline" {
		t.Fatalf("offline commit missing: %+v", snapshot)
	}
	other, empty := connect("other")
	other.Close()
	if len(empty.Cards) != 0 || len(sessions.ListSessions()) != 1 {
		t.Fatal("connecting created or exposed a different session")
	}
	// Commit order must be the same as wire order for concurrent tool calls.
	const updates = 6
	done := make(chan error, updates)
	for i := range updates {
		go func() {
			done <- send(ch, fmt.Sprintf(`{"version":"1.0","updateDataModel":{"surfaceId":"panel","path":"/count","value":%d}}`, i))
		}()
	}
	for i := range updates {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		var frame protocol.StreamFrame
		if err := conn.ReadJSON(
			&frame,
		); err != nil || surface[protocol.A2UISurfaceDeltaContent](t, frame).Sequence != uint64(i+3) ||
			surface[protocol.A2UISurfaceDeltaContent](t, frame).Epoch != snapshot.Epoch {
			t.Fatalf("update %d was reordered: %+v, %v", i, frame, err)
		}
	}
	conn.Close()
	if err := send(ch, `{"version":"1.0","deleteSurface":{"surfaceId":"panel"}}`); err != nil {
		t.Fatal(err)
	}
	again, deleted := connect("room")
	if len(deleted.Cards) != 0 || deleted.Sequence != updates+3 {
		t.Fatalf("deletion was lost: %+v", deleted)
	}
	if err := sessions.SetHistory(ctx, "room", nil); err != nil {
		t.Fatal(err)
	}
	ch.RefreshSessionView(ctx, "pico:room")
	var resetFrame protocol.StreamFrame
	if err := again.ReadJSON(&resetFrame); err != nil || resetFrame.Type != protocol.EventActivitySnapshot {
		t.Fatalf("connected client missed clear: %+v %v", resetFrame, err)
	}
	again.Close()
	cleared, reset := connect("room")
	cleared.Close()
	if reset.Sequence != 0 || reset.Epoch != "" {
		t.Fatalf("view survived history clearing: %+v", reset)
	}
}

func TestPicoPresentationCapabilityFollowsSendingConnection(t *testing.T) {
	mb := bus.NewMessageBus()
	defer mb.Close()
	ch := newPicoChannel(&config.Channel{Enabled: true, Type: config.ChannelPico}, &config.PicoSettings{}, mb)
	ch.ctx = t.Context()
	native := &picoConn{id: "native", sessionID: "room", caps: protocol.NativeClientCapabilities()}
	plain := &picoConn{id: "plain", sessionID: "room"}
	for _, tc := range []struct {
		from   *picoConn
		target string
		want   bool
	}{
		{native, "room", true}, {plain, "room", false}, {native, "other", false}, {native, "room", true},
	} {
		msg := protocol.MustStreamFrame(protocol.FrameInputSend, "", "", protocol.InputSendPayload{Content: "hello"})
		msg.SessionID = tc.target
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

func TestA2UILayoutActionScope(t *testing.T) {
	ch := newTestPicoChannel(t)
	for _, event := range []string{a2ui.SubmitLayout, "save_custom"} {
		msgs, err := a2ui.ParseMessages(
			[]byte(
				fmt.Sprintf(
					`{"version":"1.0","createSurface":{"surfaceId":"sheet","catalogId":%q,"components":[{"id":"root","component":"Button","action":{"event":{"name":%q}}}]}}`,
					a2ui.PicoClawCatalogID,
					event,
				),
			),
		)
		if err != nil {
			t.Fatal(err)
		}
		snap, _, err := (a2ui.Snapshot{}).Apply(msgs, "", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		ch.SetSessionView(
			func(_ context.Context, _ bus.InboundMessage, _ *transcript.Output) (transcript.Commit, error) {
				return transcript.Commit{Snapshot: snap}, nil
			},
		)
		s := snap.Cards[0].Surface
		action := s.BuildAction(
			"root",
			&a2ui.EventAction{
				Name:    event,
				Context: map[string]any{"button": "Apply", "fields": map[string]any{"name": "June"}},
			},
			"/",
		)
		inbound := bus.InboundMessage{Context: bus.InboundContext{Raw: map[string]string{"session_id": "room"}}}
		if code, _ := ch.prepareAction(rawJSON(action), &inbound); code != "" {
			t.Fatal(code)
		}
		if inbound.Context.Interaction == nil || inbound.Context.Interaction.Name != event ||
			inbound.Context.Interaction.InstanceID != s.InstanceID ||
			!strings.Contains(inbound.Content, `"name":"June"`) {
			t.Fatalf("wrong event scope %+v", inbound)
		}
		action.Action.InstanceID = "retired"
		if code, _ := ch.prepareAction(rawJSON(action), &inbound); code != "stale_action" {
			t.Errorf("stale action: %s", code)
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
	if read().Type != protocol.EventActivitySnapshot {
		t.Fatal("missing snapshot")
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
	raw := fmt.Sprintf(
		`{"version":"1.0","createSurface":{"surfaceId":"s","catalogId":%q,"components":[{"id":"root","component":"Table","columns":["a","b"],"rows":[%s]}]}}`,
		a2ui.PicoClawCatalogID,
		strings.Repeat("[],", 1023)+"[]",
	)
	if err := send("failed card", raw); !errors.Is(err, a2ui.ErrLimit) || !strings.Contains(err.Error(), "Table") {
		t.Fatalf("missing typed limit error: %v", err)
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
		fmt.Sprintf(
			`{"version":"1.0","createSurface":{"surfaceId":"s","catalogId":%q,"components":[{"id":"root","component":"Text","text":"ok"}]}}`,
			a2ui.BasicCatalogID,
		),
	); err != nil {
		t.Fatal(err)
	}
	if frame := read(); surface[protocol.A2UISurfaceDeltaContent](t, frame).Sequence != uint64(1) {
		t.Fatalf("failed attempt changed sequence: %v", frame)
	}
}

func testPresentation(t *testing.T, raw string) *a2ui.Batch {
	t.Helper()
	out := &a2ui.Batch{}
	if raw != "" {
		ops, err := a2ui.ParseMessages([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		out.Operations = ops
	}
	return out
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
		caps := protocol.WebClientCapabilities()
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
	if read(native).Type != protocol.EventActivitySnapshot {
		t.Fatal("no initial presentation")
	}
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
		if plain.Type == protocol.EventActivityDelta {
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
		fmt.Sprintf(
			`{"version":"1.0","createSurface":{"surfaceId":"trip","catalogId":%q,"components":[{"id":"root","component":"Text","text":"body"}]}}`,
			a2ui.BasicCatalogID,
		),
	)
	id := textID(t, plain)
	if id == "" || plain.Type != protocol.EventTextMessageContent || card.Type != protocol.EventActivityDelta {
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
		`{"version":"1.0","updateComponents":{"surfaceId":"trip","components":[{"id":"root","component":"Text","text":"next"}]}}`,
	)
	if plain.Type != protocol.EventTextMessageContent || textID(t, plain) != id {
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
	if restored.Type != protocol.EventActivitySnapshot || caption.Type != protocol.EventTextMessageContent ||
		textID(t, caption) != id || decode[protocol.TextMessageContentPayload](t, caption).Delta != "first" {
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
	a := decode[protocol.ActivitySnapshotPayload](t, f)
	return decode[T](t, protocol.StreamFrame{Payload: a.Content})
}

func textID(t *testing.T, f protocol.StreamFrame) string {
	if f.Type == protocol.EventCustom {
		c := decode[protocol.CustomEventPayload](t, f)
		if c.Name != protocol.CustomMessageRetract {
			t.Fatal(c.Name)
		}
		return decode[protocol.MessageRetractEventValue](t, protocol.StreamFrame{Payload: c.Value}).MessageID
	}
	return decode[protocol.TextMessageContentPayload](t, f).MessageID
}
