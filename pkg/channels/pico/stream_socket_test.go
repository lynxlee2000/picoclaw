package pico

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	p "github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func readEvent(t *testing.T, conn *websocket.Conn, kind string) p.StreamFrame {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var f p.StreamFrame
	if err := conn.ReadJSON(&f); err != nil || f.Type != kind {
		t.Fatalf("want %s, got %s %s (%v)", kind, f.Type, f.Payload, err)
	}
	return f
}

func TestSessionStreamAndReplay(t *testing.T) {
	ctx := t.Context()
	ch := newTestPicoChannel(t)
	ch.config.Streaming.Enabled = true
	if err := ch.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer ch.Stop(context.Background())
	srv := httptest.NewServer(ch)
	defer srv.Close()
	dial := func(query string, caps p.ClientCapabilities) *websocket.Conn {
		t.Helper()
		conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/pico/ws?"+query, http.Header{"Authorization": {"Bearer test-token"}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		t.Cleanup(func() { conn.Close() })
		handshake(t, conn, caps)
		return conn
	}
	const room = "session_id=one"
	rich := dial(room, p.WebClientCapabilities().WithoutGenUI())
	plain := dial(room, bus.TextOnlyCapabilities())
	other := dial("session_id=two", p.WebClientCapabilities().WithoutGenUI())
	if err := rich.WriteJSON(testInput(p.FrameRun, "msg-later", "one", p.UserInput{Content: "queued"})); err != nil {
		t.Fatal(err)
	}
	readEvent(t, rich, p.FrameInputAck)
	ch.InputsCancelled("pico:one", []string{"msg-later"})
	readEvent(t, rich, p.FrameInputCancelled)
	readEvent(t, plain, p.FrameInputCancelled)
	finish := ch.BeginTurn(channels.TurnStart{ChatID: "pico:one", TurnID: "q", StartedAt: time.UnixMilli(1234)})
	readEvent(t, plain, p.EventRunStarted)
	if v := decode[p.RunStartedPayload](t, readEvent(t, rich, p.EventRunStarted)); v.Resumed || v.RunID != "q" {
		t.Fatal(v)
	}
	streamer, err := ch.BeginStream(ctx, "pico:one")
	if err != nil {
		t.Fatal(err)
	}
	s := streamer.(*picoStreamer)
	s.SetRecordID("answer")
	if err := s.UpdateReasoning(ctx, "private"); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, "海"); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, "海风"); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{p.EventReasoningStart, p.EventReasoningMessageStart, p.EventReasoningMessageContent, p.EventTextMessageStart} {
		readEvent(t, rich, k)
	}
	for _, want := range []string{"海", "风"} {
		f := readEvent(t, rich, p.EventTextMessageContent)
		if v := decode[p.TextMessageContentPayload](
			t,
			f,
		); v.Delta != want || v.MessageID != "answer" ||
			f.TurnID != "q" {
			t.Fatal(v)
		}
	}
	observer := dial("all_sessions=1", p.ClientCapabilities{EphemeralUI: []string{p.EphemeralSessionActivity}})
	a := readEvent(t, observer, p.FrameSessionActivity)
	if v := decode[p.SessionActivityPayload](t, a); a.SessionID != "one" || v.Event != p.EventRunStarted || v.StartedAt.UnixMilli() != 1234 {
		t.Fatal(a, v)
	}
	if err = observer.WriteJSON(testInput(p.FrameRun, "bad", "one", p.UserInput{Content: "forbidden"})); err != nil {
		t.Fatal(err)
	}
	if v := decode[p.InputRejectedPayload](t, readEvent(t, observer, p.FrameInputRejected)); v.Code != "read_only" || !v.RejectedBeforeAdmission() {
		t.Fatal(v)
	}
	rejoined := dial(room, p.NativeClientCapabilities())
	rejoinedPlain := dial(room, bus.TextOnlyCapabilities())
	readEvent(t, rejoined, p.EventActivitySnapshot)
	readEvent(t, rejoined, p.FrameInputCancelled)
	if v := decode[p.RunStartedPayload](t, readEvent(t, rejoined, p.EventRunStarted)); !v.Resumed || v.StartedAt.UnixMilli() != 1234 {
		t.Fatal(v)
	}
	readEvent(t, rejoinedPlain, p.FrameInputCancelled)
	if v := decode[p.RunStartedPayload](t, readEvent(t, rejoinedPlain, p.EventRunStarted)); !v.Resumed || v.StartedAt.UnixMilli() != 1234 {
		t.Fatal(v)
	}
	for _, k := range []string{p.EventReasoningStart, p.EventReasoningMessageStart} {
		readEvent(t, rejoined, k)
	}
	if v := decode[p.ReasoningMessageContentPayload](
		t,
		readEvent(t, rejoined, p.EventReasoningMessageContent),
	); v.Delta != "private" {
		t.Fatal(v)
	}
	readEvent(t, rejoined, p.EventTextMessageStart)
	if v := decode[p.TextMessageContentPayload](t, readEvent(t, rejoined, p.EventTextMessageContent)); v.Delta != "海风" {
		t.Fatal(v)
	}
	if err = s.FinalizeReasoning(ctx, "private"); err != nil {
		t.Fatal(err)
	}
	if err = s.Finalize(ctx, "海风!"); err != nil {
		t.Fatal(err)
	}
	readEvent(t, rejoined, p.EventReasoningMessageEnd)
	readEvent(t, rejoined, p.EventReasoningEnd)
	if v := decode[p.TextMessageContentPayload](t, readEvent(t, rejoined, p.EventTextMessageContent)); v.Delta != "!" {
		t.Fatal(v)
	}
	readEvent(t, rejoined, p.EventTextMessageEnd)
	for _, conn := range []*websocket.Conn{plain, rejoinedPlain} {
		readEvent(t, conn, p.EventTextMessageStart)
		if v := decode[p.TextMessageContentPayload](
			t,
			readEvent(t, conn, p.EventTextMessageContent),
		); v.Delta != "海风!" {
			t.Fatal(v)
		}
		readEvent(t, conn, p.EventTextMessageEnd)
	}
	finish(channels.TurnResult{Status: p.TurnStopped, ElapsedMS: 57, CancelledInputIDs: []string{"next"}})
	if v := decode[p.RunFinishedPayload](
		t,
		readEvent(t, rejoined, p.EventRunFinished),
	); v.Outcome.Type != p.OutcomeCancelled || v.ElapsedMS != 57 || v.RunID != "q" ||
		len(v.CancelledInputIDs) != 1 {
		t.Fatal(v)
	}
	if err := other.WriteJSON(p.StreamFrame{Type: p.FramePing}); err != nil {
		t.Fatal(err)
	}
	readEvent(t, other, p.FramePong)
}

func TestOutboundActivityProjection(t *testing.T) {
	ch := newTestPicoChannel(t)
	ch.SetRunning(true)
	var events []p.StreamFrame
	ch.broadcastFn = func(_ string, f p.StreamFrame) error { events = append(events, f); return nil }
	send := func(kind string, raw map[string]string, want ...string) {
		t.Helper()
		events = nil
		raw[bus.MessageKindKey] = kind
		_, err := ch.Send(t.Context(), bus.OutboundMessage{ChatID: "one", HistoryID: "batch", Context: bus.InboundContext{Raw: raw, UserRecordID: "turn"}, Content: "body"})
		if err != nil || len(events) != len(want) {
			t.Fatalf("%s: %v %v", kind, err, events)
		}
		for i, k := range want {
			if events[i].Type != k || events[i].TurnID != "turn" {
				t.Fatal(events[i])
			}
		}
	}
	send(
		bus.KindToolCalls,
		map[string]string{"tool_calls": `[{"id":"one","function":{"name":"exec","arguments":"{}"}}]`},
		p.EventToolCallStart,
		p.EventToolCallArgs,
		p.EventToolCallEnd,
	)
	if args := decode[p.ToolCallArgsPayload](
		t,
		events[1],
	); args.Delta != "{}" ||
		args.ToolCallID != p.ToolCallID("batch", "one", 0) {
		t.Fatal(args)
	}
	send(bus.KindToolResult, map[string]string{
		bus.ToolResultStateKey: "run", bus.ToolBatchIDKey: "batch", "tool_call_id": "one",
	}, p.EventActivitySnapshot)
	if out := surface[p.ToolOutputActivityContent](t, events[0]); out.State != "run" || out.Content != "body" {
		t.Fatal(out)
	}
	send(bus.KindToolResult, map[string]string{
		bus.ToolResultStateKey: "done", bus.ToolBatchIDKey: "batch", "tool_call_id": "one",
	}, p.EventToolCallResult)
	send(bus.KindApproval, map[string]string{
		"approval_token": "tk", "approval_command": "ls", "approval_expires_at": "1234",
	}, p.EventActivitySnapshot)
	if a := surface[p.ApprovalActivityContent](t, events[0]); a.Token != "tk" || a.Command != "ls" || a.ExpiresAt.UnixMilli() != 1234 {
		t.Fatal(a)
	}
	send(bus.KindModelFailover, map[string]string{"model_failover": `{"fallback_model":"second"}`}, p.EventCustom)
	if v := decode[p.CustomEventPayload](t, events[0]); v.Name != p.CustomModelFailover {
		t.Fatal(v)
	}
	send(bus.KindThought, map[string]string{}, p.EventReasoningStart, p.EventReasoningMessageStart, p.EventReasoningMessageContent, p.EventReasoningMessageEnd, p.EventReasoningEnd)
	send("", map[string]string{bus.OutboundKindKey: bus.OutboundKindFinal}, p.EventTextMessageStart, p.EventTextMessageContent, p.EventTextMessageEnd)
	if v := decode[p.TextMessageEndPayload](t, events[2]); v.MessageID != "batch" {
		t.Fatal(v)
	}
}

func TestFeedbackUsesActivityForEveryUpdate(t *testing.T) {
	ch := newTestPicoChannel(t)
	ch.SetRunning(true)
	defer ch.Progress.StopAll()
	received := make(chan p.StreamFrame, 8)
	ch.broadcastFn = func(_ string, f p.StreamFrame) error { received <- f; return nil }
	msg := bus.OutboundMessage{ChatID: "one", Context: bus.InboundContext{Raw: map[string]string{bus.MessageKindKey: bus.KindToolFeedback}}}
	var id string
	for i, event := range []string{p.EventActivitySnapshot, p.EventActivityDelta} {
		msg.Content = []string{"reading", "writing"}[i]
		ids, err := ch.Send(t.Context(), msg)
		if err != nil {
			t.Fatal(err)
		}
		f := receiveFrame(t, received)
		a, err := p.ActivityUpdate(f)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			id = ids[0]
		}
		if f.Type != event || a.ActivityType != p.ActivityToolFeedback || a.MessageID != id || surface[p.ToolFeedbackActivityContent](t, f).Text != msg.Content {
			t.Fatal(f.Type, string(f.Payload))
		}
	}
	msg.Context.Raw = map[string]string{bus.OutboundKindKey: bus.OutboundKindFinal}
	msg.Content = "complete"
	if _, err := ch.Send(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{p.EventTextMessageStart, p.EventTextMessageContent, p.EventTextMessageEnd} {
		f := receiveFrame(t, received)
		if f.Type != event || decode[p.TextMessageContentPayload](t, f).MessageID == id {
			t.Fatal(f)
		}
	}
	if _, ok := ch.CurrentToolFeedbackMessage("one"); ok {
		t.Fatal("feedback survived finalization")
	}
}

func TestThrottleFlushAndStreamRetraction(t *testing.T) {
	ch := newTestPicoChannel(t)
	ch.SetRunning(true)
	var sent []p.StreamFrame
	ch.broadcastFn = func(_ string, f p.StreamFrame) error { sent = append(sent, f); return nil }
	s := picoStreamer{channel: ch, recordID: "m", chatID: "one", throttleInterval: time.Hour}
	if err := s.Update(t.Context(), "abc"); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(t.Context(), "abcd"); err != nil || len(sent) != 2 {
		t.Fatal(err, sent)
	}
	if err := s.Finalize(t.Context(), "revised"); err != nil || len(sent) != 4 {
		t.Fatal(err, sent)
	}
	edit := decode[p.CustomEventPayload](t, sent[2])
	if edit.Name != p.CustomMessageReplace ||
		decode[p.MessageReplaceEventValue](t, p.StreamFrame{Payload: edit.Value}).Content != "revised" {
		t.Fatal(edit)
	}
	s.Cancel(t.Context())
	if f := decode[p.CustomEventPayload](t, sent[4]); f.Name != p.CustomMessageRetract {
		t.Fatal(f)
	}
}

func TestHandshakeRequiredAndScoped(t *testing.T) {
	ch := newTestPicoChannel(t)
	if err := ch.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer ch.Stop(context.Background())
	srv := httptest.NewServer(ch)
	defer srv.Close()
	dial := func() *websocket.Conn {
		t.Helper()
		conn, resp, err := websocket.DefaultDialer.Dial(
			"ws"+strings.TrimPrefix(srv.URL, "http")+"/pico/ws?session_id=room",
			http.Header{"Authorization": {"Bearer test-token"}},
		)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		t.Cleanup(func() { conn.Close() })
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		return conn
	}
	for _, invalid := range []p.StreamFrame{
		{Type: p.FramePing},
		p.MustStreamFrame(p.FrameClientHello, "", "", p.ClientHelloPayload{ProtocolVersion: "unsupported"}),
		testInput(p.FrameRun, "before", "one", p.UserInput{Content: "before hello"}),
	} {
		conn := dial()
		if err := conn.WriteJSON(invalid); err != nil {
			t.Fatal(err)
		}
		_, _, readErr := conn.ReadMessage()
		ch.connsMu.RLock()
		count := len(ch.connections)
		ch.connsMu.RUnlock()
		if readErr == nil || count != 0 {
			t.Fatal("peer received data or joined a session before negotiating")
		}
	}

	conn := dial()
	handshake(t, conn, bus.TextOnlyCapabilities())
	// A second hello cannot enable access to private traces on a live connection.
	if err := conn.WriteJSON(p.MustStreamFrame(p.FrameClientHello, "", "", p.ClientHelloPayload{
		ProtocolVersion: p.StreamProtocolVersion, Capabilities: p.NativeClientCapabilities(),
	})); err != nil {
		t.Fatal(err)
	}
	readEvent(t, conn, p.FrameInputRejected)
	_, err := ch.Send(t.Context(), bus.OutboundMessage{
		ChatID: "room", Content: "private", Context: bus.InboundContext{Raw: map[string]string{bus.MessageKindKey: bus.KindThought}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = conn.WriteJSON(p.StreamFrame{Type: p.FramePing, ID: "probe"}); err != nil {
		t.Fatal(err)
	}
	if pong := readEvent(t, conn, p.FramePong); pong.ID != "probe" {
		t.Fatal(pong)
	}
}

func TestTypedAttachmentValidation(t *testing.T) {
	image := p.Attachment{Type: "image", Filename: "one.png", URL: "data:image/png;base64,AQ=="}
	audio := p.Attachment{Type: "audio", Filename: "voice.wav", URL: "data:audio/wav;base64,UklGRg=="}
	file := p.Attachment{Type: "file", Filename: "one.txt", URL: "data:text/plain;base64,SGVsbG8="}
	media, voice, files, err := parseAttachments([]p.Attachment{image, audio, file})
	if err != nil || len(media) != 2 || media[0] != image.URL || len(voice) != 1 || voice[0].Filename != audio.Filename || len(files) != 2 || files[1] != file {
		t.Fatal(err, media, voice, files)
	}
	for _, input := range [][]p.Attachment{
		{{Type: "image", URL: file.URL}},
		{{Type: "audio", URL: image.URL}},
		{{Type: "file", URL: audio.URL}},
		{{Type: "file", URL: "data:application/pdf;base64,AQ=="}},
		{{Type: "image", URL: "https://example.org/file.png"}},
		make([]p.Attachment, maxInlineAttachments+1),
	} {
		if _, _, _, err = parseAttachments(input); err == nil {
			t.Fatal("invalid upload accepted")
		}
	}
}

func TestCancelSplitStreamKeepsOtherSegmentsUntilTheyClose(t *testing.T) {
	ch := newTestPicoChannel(t)
	ch.SetRunning(true)
	var frames []p.StreamFrame
	ch.broadcastFn = func(_ string, f p.StreamFrame) error { frames = append(frames, f); return nil }
	finish := ch.BeginTurn(channels.TurnStart{ChatID: "room", TurnID: "q", StartedAt: time.Now()})
	turn := ch.activeTurns["room"]
	first := picoStreamer{channel: ch, chatID: "room", turn: turn, recordID: "first"}
	second := picoStreamer{channel: ch, chatID: "room", turn: turn, recordID: "second"}
	if err := first.UpdateReasoning(t.Context(), "thinking"); err != nil {
		t.Fatal(err)
	}
	if err := first.Finalize(t.Context(), "part 1"); err != nil {
		t.Fatal(err)
	}
	if err := second.Update(t.Context(), "part 2"); err != nil {
		t.Fatal(err)
	}
	second.Cancel(t.Context())
	replay := ch.replay("room", true)
	var text, reasoning string
	for _, f := range replay {
		switch f.Type {
		case p.EventTextMessageContent:
			text += decode[p.TextMessageContentPayload](t, f).Delta
		case p.EventReasoningMessageContent:
			reasoning += decode[p.ReasoningMessageContentPayload](t, f).Delta
		}
	}
	if text != "part 1" || reasoning != "thinking" {
		t.Fatalf("incomplete replay: %q %q", text, reasoning)
	}
	first.Cancel(t.Context())
	finish(channels.TurnResult{Status: p.TurnCompleted})
	var ends, spans int
	for _, f := range frames {
		if f.Type == p.EventReasoningEnd {
			spans++
		}
		if f.Type == p.EventReasoningMessageEnd {
			ends++
		}
	}
	if len(turn.parts) != 0 || spans != 1 || ends != 1 || frames[len(frames)-1].Type != p.EventRunFinished {
		t.Fatalf("unclosed span or stale segments: %+v %+v", turn.parts, frames)
	}
}
