package pico

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/memory"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

func TestPicoChannel_GenUIWebSocketRoundTrip(t *testing.T) {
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
	// 1. Outbound GenUI message from agent -> client WebSocket.
	rawGenUI := `{"kind":"upsert_card","id":"card-1","card":{"root":{"type":"Button","props":{"text":"Book"},"action":{"type":"submit","event":"submit_booking"}}}}`
	out := testPresentation(t, rawGenUI)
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
		decode[protocol.ActivitySnapshotPayload](t, gotMsg).ActivityType != protocol.ActivityGenUIDelta {
		t.Fatalf("unexpected outbound frame: %+v", gotMsg)
	}
	rawPayload := surface[protocol.GenUIDeltaContent](t, gotMsg).Operations
	var parsed []genui.Op
	if json.Unmarshal(rawPayload, &parsed) != nil || len(parsed) != 1 || parsed[0].InstanceID == "" {
		t.Fatal(string(rawPayload))
	}
	action := genui.ClientEvent{Kind: genui.KindCard, ID: "card-1", Name: "submit_booking", Revision: 1, InstanceID: parsed[0].InstanceID, Payload: map[string]any{"guest": "Alice"}}
	makeAction := func(id string) protocol.StreamFrame {
		return testInput(protocol.FrameInteractionSubmit, id, "sess-1", protocol.InteractionSubmitPayload{ClientMessageID: id, Kind: "genui", Event: rawJSON(action)})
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
		if !strings.Contains(inbound.Content, `[GenUI] card id="card-1" event="submit_booking"`) {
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
	if pending := surface[protocol.GenUISnapshotContent](t, joined).PendingActions; len(pending) != 1 || pending[0] != "act-1" {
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
	if err := send(initial, `{"kind":"upsert_card","id":"panel","card":{"root":{"type":"Text","props":{"text":{"@":"/title"}}},"data":{"title":"first"}}}`); err != nil {
		t.Fatal(err)
	}
	if err := initial.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	ch, sessions := start()
	defer ch.Stop(context.Background())
	server := httptest.NewServer(ch)
	defer server.Close()
	connect := func(id string) (*websocket.Conn, genui.Snapshot) {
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
		var snapshot genui.Snapshot
		content := surface[protocol.GenUISnapshotContent](t, frame)
		snapshot.Epoch, snapshot.Sequence = content.Epoch, content.Sequence
		if err := json.Unmarshal(content.Items, &snapshot.Items); err != nil {
			t.Fatal(err)
		}
		return conn, snapshot
	}
	if err := send(
		ch,
		`{"kind":"patch_card","id":"panel","patches":[{"path":"/title","value":"offline"}]}`,
	); err != nil {
		t.Fatal(err)
	}
	conn, snapshot := connect("room")
	if snapshot.Sequence != 2 || len(snapshot.Items) != 1 ||
		snapshot.Items[0].Card.Data["title"] != "offline" {
		t.Fatalf("offline commit missing: %+v", snapshot)
	}
	other, empty := connect("other")
	other.Close()
	if len(empty.Items) != 0 || len(sessions.ListSessions()) != 1 {
		t.Fatal("connecting created or exposed a different session")
	}
	// Commit order must be the same as wire order for concurrent tool calls.
	const updates = 6
	done := make(chan error, updates)
	for i := range updates {
		go func() {
			done <- send(ch, fmt.Sprintf(`{"kind":"patch_card","id":"panel","patches":[{"path":"/count","value":%d}]}`, i))
		}()
	}
	for i := range updates {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		var frame protocol.StreamFrame
		if err := conn.ReadJSON(
			&frame,
		); err != nil || surface[protocol.GenUIDeltaContent](t, frame).Sequence != uint64(i+3) ||
			surface[protocol.GenUIDeltaContent](t, frame).Epoch != snapshot.Epoch {
			t.Fatalf("update %d was reordered: %+v, %v", i, frame, err)
		}
	}
	conn.Close()
	if err := send(ch, `{"kind":"delete","id":"panel"}`); err != nil {
		t.Fatal(err)
	}
	again, deleted := connect("room")
	if len(deleted.Items) != 0 || deleted.Sequence != updates+3 {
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
			if inbound.Context.Capabilities.HasGenUI() != tc.want {
				t.Fatalf(
					"client=%s chat=%s supports UI=%t, want %t",
					tc.from.id,
					tc.target,
					inbound.Context.Capabilities.HasGenUI(),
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
	raw := `{"kind":"upsert_card","id":"s","card":{"root":{"type":"Stack","children":[` + strings.Repeat(`{"type":"Divider"},`, genui.MaxCardNodes) + `{"type":"Divider"}]}}}`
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
		`{"kind":"upsert_card","id":"s","card":{"root":{"type":"Divider"}}}`,
	); err != nil {
		t.Fatal(err)
	}
	if frame := read(); surface[protocol.GenUIDeltaContent](t, frame).Sequence != uint64(1) {
		t.Fatalf("failed attempt changed sequence: %v", frame)
	}
}

func testPresentation(t *testing.T, raw string) *genui.Batch {
	t.Helper()
	out := &genui.Batch{}
	if raw != "" {
		var ops []genui.Op
		err := json.Unmarshal([]byte("["+raw+"]"), &ops)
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
		caps := protocol.WebClientCapabilities().WithoutGenUI()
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
		`{"kind":"upsert_card","id":"trip","card":{"root":{"type":"Divider"}}}`,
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
		`{"kind":"upsert_card","id":"trip","card":{"root":{"type":"Divider"}}}`,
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
	_, plain = send("removed", `{"kind":"delete","id":"trip"}`)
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

func TestGenUICanvasProjectionAndAction(t *testing.T) {
	ch := newTestPicoChannel(t)
	view, _, err := (genui.Snapshot{}).Apply([]genui.Op{{ID: "demo", Kind: genui.OpUpsertCanvas, Canvas: &genui.CanvasDoc{Kind: genui.CanvasSVG, Source: "<svg/>", Interactive: true}}}, "Demo", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ch.SetSessionView(func(context.Context, bus.InboundMessage, *transcript.Output) (transcript.Commit, error) {
		return transcript.Commit{Snapshot: view}, nil
	})
	i := view.Items[0]
	ev := genui.ClientEvent{ID: i.ID, InstanceID: i.InstanceID, Kind: i.Kind, Revision: i.Revision, Name: "select", Payload: map[string]any{"row": 1}}
	for _, tc := range []struct {
		cap  bus.GenUIClientCap
		want int
	}{{bus.GenUIClientCap{Card: true}, 0}, {bus.GenUIClientCap{Canvas: []string{"html"}}, 0}, {bus.GenUIClientCap{Canvas: []string{"svg"}}, 1}} {
		caps := bus.ClientCapabilities{GenUI: &tc.cap}
		frame := ch.snapshotFrame("room", view, nil, caps)
		var items []genui.Item
		if err := json.Unmarshal(surface[protocol.GenUISnapshotContent](t, frame).Items, &items); err != nil || len(items) != tc.want {
			t.Fatal(items, err)
		}
		msg := bus.InboundMessage{Context: bus.InboundContext{Capabilities: caps, Raw: map[string]string{"session_id": "room"}}}
		code, _ := ch.prepareGenUIEvent(rawJSON(ev), &msg)
		if (code == "") != (tc.want == 1) {
			t.Fatal(tc, code)
		}
		if tc.want == 1 && (!strings.Contains(msg.Content, `payload={"row":1}`) || msg.Context.Interaction.TargetID != i.ID) {
			t.Fatal(msg.Content)
		}
	}
}

func TestAppEventScope(t *testing.T) {
	ch := newTestPicoChannel(t)
	m := &genui.MCPAppMeta{ServerName: "local", ToolName: "show", ResourceURI: "ui://local/view"}
	s, _, e := (genui.Snapshot{}).Apply([]genui.Op{{ID: "demo", Kind: genui.OpUpsertCanvas, Canvas: &genui.CanvasDoc{Kind: "html", Source: "<main/>", Origin: genui.OriginMCPApp, MCPApp: m, Interactive: true}}}, "demo", time.Now())
	if e != nil {
		t.Fatal(e)
	}
	ch.SetSessionView(func(context.Context, bus.InboundMessage, *transcript.Output) (transcript.Commit, error) {
		return transcript.Commit{Snapshot: s}, nil
	})
	i := s.Items[0]
	msg := bus.InboundMessage{Context: bus.InboundContext{Capabilities: bus.NativeClientCapabilities(), Raw: map[string]string{"session_id": "room"}}}
	params := map[string]any{"name": "read"}
	ev := genui.ClientEvent{ID: i.ID, InstanceID: i.InstanceID, Revision: i.Revision, Kind: i.Kind, Name: "tools/call", Payload: map[string]any{"jsonrpc": "2.0", "method": "tools/call", "id": 1, "params": params}}
	check := func(kind string, ok bool) {
		t.Helper()
		code, _ := ch.prepareInteraction(kind, rawJSON(ev), &msg)
		if (code == "") != ok {
			t.Fatal(kind, code)
		}
	}
	check("genui", false)
	check("mcp_app", true)
	if msg.Context.Interaction.MCPServer != "local" || msg.Context.Interaction.MCPTool != "read" {
		t.Fatal(msg)
	}
	params["serverName"] = "other"
	check("mcp_app", false)
	delete(params, "serverName")
	ev.Revision++
	check("mcp_app", false)
	ev.Revision--
	ev.InstanceID = "other"
	check("mcp_app", false)
	caps := protocol.NegotiateCapabilities(bus.ClientCapabilities{GenUI: &bus.GenUIClientCap{Protocols: []string{"a2ui/1.0"}}}, protocol.DefaultAgentCapabilities("", true))
	if !caps.A2UIOnly() || !caps.HasGenUI() {
		t.Fatal(caps)
	}
	raw := surface[protocol.GenUISnapshotContent](t, ch.snapshotFrame("room", s, nil, caps)).Items
	if !strings.Contains(string(raw), "updateComponents") || strings.Contains(string(raw), "resourceUri") {
		t.Fatal(string(raw))
	}
}

func TestA2UIDeltaAndVerifiedAction(t *testing.T) {
	ch := newTestPicoChannel(t)
	caps := protocol.NegotiateCapabilities(bus.ClientCapabilities{GenUI: &bus.GenUIClientCap{Protocols: []string{"a2ui/1.0"}}}, protocol.DefaultAgentCapabilities("", true))
	ops := testPresentation(t, `{"kind":"upsert_card","id":"book","card":{"root":{"type":"Button","props":{"text":"Book"},"action":{"type":"submit","event":"reserve"}}}}`).Operations
	s, _, err := (genui.Snapshot{}).Apply(ops, "Book", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ch.SetSessionView(func(context.Context, bus.InboundMessage, *transcript.Output) (transcript.Commit, error) {
		return transcript.Commit{Snapshot: s}, nil
	})
	i := s.Items[0]
	msg := bus.InboundMessage{Context: bus.InboundContext{Capabilities: caps, Raw: map[string]string{"session_id": "room"}}}
	if code, _ := ch.prepareInteraction("a2ui", rawJSON(map[string]any{"userAction": map[string]any{"surfaceId": i.ID, "name": "reserve"}}), &msg); code != "" || msg.Context.Interaction.InstanceID != i.InstanceID || msg.Context.Interaction.Revision != i.Revision {
		t.Fatal(code, msg.Context.Interaction)
	}
	for _, rev := range []uint64{i.Revision, i.Revision + 1} {
		event := map[string]any{"userAction": map[string]any{"surfaceId": i.ID, "instanceId": i.InstanceID, "revision": rev, "actionName": "reserve"}}
		code, _ := ch.prepareInteraction("a2ui", rawJSON(event), &msg)
		if (code == "") != (rev == i.Revision) {
			t.Fatal(code)
		}
	}
	frame, err := protocol.NewActivityFrame(
		protocol.EventActivitySnapshot,
		"room",
		"turn",
		"msg",
		protocol.ActivityGenUIDelta,
		protocol.GenUIDeltaContent{Epoch: s.Epoch, Sequence: s.Sequence, Operations: rawJSON(ops)},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"updateComponents", "deleteSurface"} {
		delta, err := a2Delta(frame, s, nil, ops)
		if err != nil {
			t.Fatal(err)
		}
		payload := surface[protocol.GenUIDeltaContent](t, delta)
		if payload.Sequence != s.Sequence || !strings.Contains(string(payload.Operations), want) {
			t.Fatal(payload)
		}
		ops = []genui.Op{{ID: "book", Kind: genui.OpDelete}}
	}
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
		read(conn, protocol.EventActivitySnapshot)
		return conn
	}
	first := dial()
	defer first.Close()
	other := dial()
	defer other.Close()
	batch := testPresentation(t, `{"kind":"upsert_canvas","id":"app","canvas":{"kind":"html","source":"<main/>","origin":"mcpapp","interactive":true,"mcpApp":{"serverName":"local","toolName":"view","resourceUri":"ui://app/view"}}}`)
	if _, e := ch.Send(t.Context(), bus.OutboundMessage{Channel: "pico", ChatID: "pico:demo", Content: "App", Presentation: batch}); e != nil {
		t.Fatal(e)
	}
	var ops []genui.Op
	if e := json.Unmarshal(
		surface[protocol.GenUIDeltaContent](t, read(first, protocol.EventActivitySnapshot)).Operations,
		&ops,
	); e != nil {
		t.Fatal(e)
	}
	read(other, protocol.EventActivitySnapshot)
	ev := genui.ClientEvent{ID: "app", Kind: genui.KindCanvas, InstanceID: ops[0].InstanceID, Revision: ops[0].Revision, Name: "tools/call", Payload: map[string]any{"jsonrpc": "2.0", "method": "tools/call", "id": "rpc-1", "params": map[string]any{"name": "read"}}}
	update := ev
	update.Name = "ui/update-model-context"
	update.Payload = map[string]any{"jsonrpc": "2.0", "method": update.Name, "id": "ctx-1", "params": map[string]any{"text": "private-data"}}
	if err := first.WriteJSON(testInput(protocol.FrameInteractionSubmit, "context-1", "demo", protocol.InteractionSubmitPayload{ClientMessageID: "context-1", Kind: "mcp_app", Event: rawJSON(update)})); err != nil {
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
		if in.Content != "hello" || in.Context.AppContext == nil || in.Context.AppContext.InstanceID != ev.InstanceID || !strings.Contains(in.Context.AppContext.Content, "private-data") || strings.Contains(string(wire), "private-data") {
			t.Fatal(in, string(wire))
		}
	case <-time.After(time.Second):
		t.Fatal("missing input")
	}
	if e := first.WriteJSON(testInput(protocol.FrameInteractionSubmit, "call", "demo", protocol.InteractionSubmitPayload{ClientMessageID: "call", Kind: "mcp_app", Event: rawJSON(ev)})); e != nil {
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
	if !strings.Contains(string(f.Payload), "private") || !strings.Contains(string(f.Payload), "rpc-1") {
		t.Fatal(string(f.Payload))
	}
	read(first, protocol.FrameInteractionDone)
	read(other, protocol.FrameInteractionDone)
}

func TestUnchangedPeerPollPreservesRevision(t *testing.T) {
	c := newTestPicoChannel(t)
	var current genui.Snapshot
	writes := 0
	c.SetSessionView(func(_ context.Context, _ bus.InboundMessage, out *transcript.Output) (transcript.Commit, error) {
		if out == nil {
			return transcript.Commit{Snapshot: current}, nil
		}
		next, rec, err := out.Apply(current)
		if err == nil {
			current = next
			writes++
		}
		return transcript.Commit{Snapshot: current, Delta: rec.Presentation}, err
	})
	batch := testPresentation(t, `{"kind":"upsert_card","id":"a2a:demo:book","card":{"root":{"type":"Button","props":{"text":"Book"},"action":{"type":"submit","event":"reserve"}}}}`)
	batch.SkipUnchanged = true
	msg := bus.OutboundMessage{ChatID: "pico:demo", Content: "Book", Presentation: batch}
	for range 2 {
		if _, err := c.sendGenUI(t.Context(), msg); err != nil {
			t.Fatal(err)
		}
	}
	if writes != 1 {
		t.Fatal(writes)
	}
	msg.Content = "Changed"
	if _, err := c.sendGenUI(t.Context(), msg); err != nil || writes != 2 {
		t.Fatal(err, writes)
	}
}

func TestAppContextLifetime(t *testing.T) {
	ch := newTestPicoChannel(t)
	pc, err := ch.createAndAddConnection(nil, "pico:room", 1, protocol.NativeClientCapabilities(), eventStream{})
	if err != nil {
		t.Fatal(err)
	}
	a := &bus.AppModelContext{TargetID: "app", InstanceID: "instance", Revision: 2, Content: "private"}
	pc.setAppContext(a)
	frame := protocol.MustStreamFrame(protocol.FrameInteractionDone, pc.sessionID, "", protocol.InteractionDonePayload{RequestID: "id"})
	commit := transcript.Commit{Snapshot: genui.Snapshot{Items: []genui.Item{{ID: a.TargetID, InstanceID: a.InstanceID, Revision: a.Revision}}}, Delta: &genui.Delta{}}
	_ = ch.broadcastCards(pc.sessionID, frame, commit, nil)
	if pc.peekAppContext("") != a {
		t.Fatal("unrelated edit lost context")
	}
	commit.Items[0].Revision++
	_ = ch.broadcastCards(pc.sessionID, frame, commit, nil)
	if pc.peekAppContext("") != nil {
		t.Fatal("replacement retained context")
	}
	pc.setAppContext(a)
	commit.Items = nil
	_ = ch.broadcastCards(pc.sessionID, frame, commit, nil)
	if pc.peekAppContext("") != nil {
		t.Fatal("deletion retained context")
	}
	pc.setAppContext(a)
	ch.RefreshSessionView(t.Context(), "pico:"+pc.sessionID)
	if pc.peekAppContext("") != nil {
		t.Fatal("reset retained context")
	}
	pc.setAppContext(a)
	pc.close()
	if pc.peekAppContext("") != nil {
		t.Fatal("disconnect retained context")
	}
}

func TestSupportsItemChecksCardAndCanvasLibs(t *testing.T) {
	cardClient := bus.ClientCapabilities{GenUI: &bus.GenUIClientCap{Card: true, Protocols: []string{"genui/3"}}}
	heroItem := genui.Item{Kind: genui.KindCard, Card: &genui.CardDoc{Root: genui.Node{Type: "Hero", Props: map[string]any{"title": "Hi"}}}}
	if !supportsItem(cardClient, heroItem) {
		t.Fatal("card client should receive Hero component")
	}
	advanced := genui.Item{Kind: genui.KindCard, Card: &genui.CardDoc{Root: genui.Node{Type: "Chart", Props: map[string]any{"kind": "scatter", "data": []any{2}}}}}
	if !supportsItem(cardClient, advanced) || !supportsItem(bus.NativeClientCapabilities(), advanced) {
		t.Fatal("card client should receive full chart catalog")
	}
	htmlOnly := bus.ClientCapabilities{GenUI: &bus.GenUIClientCap{Canvas: []string{"html"}}}
	htmlChart := bus.ClientCapabilities{GenUI: &bus.GenUIClientCap{Canvas: []string{"html"}, Libs: []string{"chart"}}}
	chartCanvas := genui.Item{Kind: genui.KindCanvas, Canvas: &genui.CanvasDoc{Kind: genui.CanvasHTML, Libs: []string{"chart"}}}
	if supportsItem(htmlOnly, heroItem) {
		t.Fatal("canvas-only client must not receive card")
	}
	if supportsItem(htmlOnly, chartCanvas) {
		t.Fatal("client without chart lib must not receive chart canvas")
	}
	if !supportsItem(htmlChart, chartCanvas) {
		t.Fatal("client with chart lib should receive chart canvas")
	}
}
