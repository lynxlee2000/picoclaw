package pico

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestNewPicoClientChannel_MissingURL(t *testing.T) {
	bc := &config.Channel{Type: config.ChannelPicoClient, Enabled: true}
	_, err := NewPicoClientChannel(bc, &config.PicoClientSettings{}, bus.NewMessageBus())
	if err == nil {
		t.Fatal("expected error for missing URL")
	}
	if !strings.Contains(err.Error(), "url is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestNewPicoClientChannel_OK(t *testing.T) {
	bc := &config.Channel{Type: config.ChannelPicoClient, Enabled: true}
	ch, err := NewPicoClientChannel(bc, &config.PicoClientSettings{
		URL: "ws://localhost:9999/ws",
	}, bus.NewMessageBus())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ch.Name() != "pico_client" {
		t.Fatalf("name = %q, want pico_client", ch.Name())
	}
}

func TestSend_NotRunning(t *testing.T) {
	bc := &config.Channel{Type: config.ChannelPicoClient, Enabled: true}
	ch, err := NewPicoClientChannel(bc, &config.PicoClientSettings{
		URL: "ws://localhost:9999/ws",
	}, bus.NewMessageBus())
	if err != nil {
		t.Fatal(err)
	}
	_, err = ch.Send(context.Background(), bus.OutboundMessage{Content: "hi"})
	if !errors.Is(err, channels.ErrNotRunning) {
		t.Fatalf("expected ErrNotRunning, got %v", err)
	}
}

// testServer starts a WS server that echoes RunAgentInput back as text events.
func testServer(t *testing.T, token string) *httptest.Server {
	t.Helper()
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token != "" {
			auth := r.Header.Get("Authorization")
			if auth != "Bearer "+token {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}

		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Logf("upgrade error: %v", err)
			return
		}
		defer conn.Close()

		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}

			var f protocol.StreamFrame
			if json.Unmarshal(raw, &f) != nil {
				return
			}
			switch f.Type {
			case protocol.FrameClientHello:
				h, _ := protocol.DecodePayload[protocol.ClientHelloPayload](f)
				if h.Capabilities.Streaming || h.Capabilities.Reasoning {
					t.Error("expected text only")
				}
				_ = conn.WriteJSON(
					protocol.MustStreamFrame(
						protocol.FrameServerHello,
						"",
						"",
						protocol.ServerHelloPayload{ProtocolVersion: protocol.StreamProtocolVersion},
					),
				)
			case protocol.FrameRun:
				input, _ := f.Run.Input()
				for _, part := range messageFrames("", input.ClientMessageID, "", input.Content, false, true, true, true, protocol.TextMessageEndPayload{}) {
					part.SessionID = f.SessionID
					_ = conn.WriteJSON(part)
				}
			default:
				t.Errorf("unexpected client event %s", f.Type)
			}
		}
	}))
}

func wsURL(httpURL string) string {
	return "ws" + strings.TrimPrefix(httpURL, "http")
}

func TestClientChannel_ConnectAndSend(t *testing.T) {
	srv := testServer(t, "test-token")
	defer srv.Close()

	mb := bus.NewMessageBus()
	bc := &config.Channel{Type: config.ChannelPicoClient, Enabled: true}
	ch, err := NewPicoClientChannel(bc, &config.PicoClientSettings{
		URL:          wsURL(srv.URL),
		Token:        *config.NewSecureString("test-token"),
		SessionID:    "sess-1",
		PingInterval: 60,
		ReadTimeout:  10,
	}, mb)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err = ch.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer ch.Stop(ctx)

	// Send a message
	_, err = ch.Send(ctx, bus.OutboundMessage{
		ChatID:  "pico_client:sess-1",
		Content: "hello",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
}

func TestClientChannel_AuthFailure(t *testing.T) {
	srv := testServer(t, "correct-token")
	defer srv.Close()

	bc := &config.Channel{Type: config.ChannelPicoClient, Enabled: true}
	ch, err := NewPicoClientChannel(bc, &config.PicoClientSettings{
		URL:   wsURL(srv.URL),
		Token: *config.NewSecureString("wrong-token"),
	}, bus.NewMessageBus())
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err = ch.Start(ctx)
	if err == nil {
		ch.Stop(ctx)
		t.Fatal("expected auth failure")
	}
}

func TestClientChannel_ReceivesServerMessage(t *testing.T) {
	srv := testServer(t, "")
	defer srv.Close()

	mb := bus.NewMessageBus()

	bc := &config.Channel{Type: config.ChannelPicoClient, Enabled: true}
	ch, err := NewPicoClientChannel(bc, &config.PicoClientSettings{
		URL:         wsURL(srv.URL),
		SessionID:   "sess-echo",
		ReadTimeout: 10,
	}, mb)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err = ch.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer ch.Stop(ctx)

	// A presentation event would return as a plain user prompt if the bridge
	// serialized its fallback into RunAgentInput.
	_, err = ch.Send(ctx, bus.OutboundMessage{
		ChatID:  "pico_client:sess-echo",
		Content: "card fallback",
		Context: bus.InboundContext{Raw: map[string]string{bus.MessageKindKey: MessageKindA2UI}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Send a message; the echo server replies with text events
	_, err = ch.Send(ctx, bus.OutboundMessage{
		ChatID:  "pico_client:sess-echo",
		Content: "ping",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	// The echoed text events is processed by handleServerMessage which
	// calls HandleMessage → PublishInbound. Consume it from the bus.
	select {
	case msg := <-mb.InboundChan():
		if msg.Content != "ping" {
			t.Fatalf("received = %q, want %q", msg.Content, "ping")
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for echoed message")
	}
}

func TestSend_ClosedConnection(t *testing.T) {
	srv := testServer(t, "")
	defer srv.Close()

	bc := &config.Channel{Type: config.ChannelPicoClient, Enabled: true}
	ch, err := NewPicoClientChannel(bc, &config.PicoClientSettings{
		URL:         wsURL(srv.URL),
		SessionID:   "sess-close",
		ReadTimeout: 10,
	}, bus.NewMessageBus())
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err = ch.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Force close the underlying connection
	ch.mu.Lock()
	ch.conn.close()
	ch.mu.Unlock()

	_, err = ch.Send(ctx, bus.OutboundMessage{
		ChatID:  "pico_client:sess-close",
		Content: "should fail",
	})
	if !errors.Is(err, channels.ErrSendFailed) {
		t.Fatalf("expected ErrSendFailed, got %v", err)
	}

	ch.Stop(ctx)
}

func newTestPicoClientChannel(t *testing.T) (*PicoClientChannel, *bus.MessageBus) {
	t.Helper()

	mb := bus.NewMessageBus()
	bc := &config.Channel{Type: config.ChannelPicoClient, Enabled: true}
	ch, err := NewPicoClientChannel(bc, &config.PicoClientSettings{
		URL: "ws://localhost:8080/ws",
	}, mb)
	if err != nil {
		t.Fatalf("NewPicoClientChannel() error = %v", err)
	}
	ch.ctx = context.Background()

	return ch, mb
}

func TestBridgeAssemblesOnlyPublicText(t *testing.T) {
	ch, mb := newTestPicoClientChannel(t)
	pc := &picoConn{sessionID: "one"}
	messages := newBridgeReply()
	for _, f := range messageFrames("", "hidden", "", "private", true, true, true, true, protocol.TextMessageEndPayload{}) {
		ch.handleInbound(pc, messages, f)
	}
	for _, f := range messageFrames("", "reply", "", "a", false, true, false, false, protocol.TextMessageEndPayload{}) {
		ch.handleInbound(pc, messages, f)
	}
	for _, f := range messageFrames("", "reply", "", "ab", false, false, true, false, protocol.TextMessageEndPayload{}) {
		ch.handleInbound(pc, messages, f)
	}
	if len(mb.InboundChan()) != 0 {
		t.Fatal("partial or private content escaped")
	}
	for _, f := range messageFrames("", "reply", "", "c", false, false, false, true, protocol.TextMessageEndPayload{}) {
		ch.handleInbound(pc, messages, f)
	}
	select {
	case m := <-mb.InboundChan():
		if m.Content != "abc" {
			t.Fatal(m.Content)
		}
	case <-time.After(time.Second):
		t.Fatal("missing answer")
	}
}

func TestBridgeDoesNotStartATurnForProgressText(t *testing.T) {
	ch, mb := newTestPicoClientChannel(t)
	defer mb.Close()
	pc := &picoConn{sessionID: "room"}
	reply := newBridgeReply()
	send := func(event string, body any) {
		ch.handleInbound(pc, reply, protocol.MustStreamFrame(event, "room", "q", body))
	}
	text := func(id, body string) {
		for _, f := range messageFrames("q", id, "", body, false, true, false, true, protocol.TextMessageEndPayload{}) {
			ch.handleInbound(pc, reply, f)
		}
	}
	step := protocol.StepPayload{StepName: "model"}
	send(protocol.EventRunStarted, protocol.RunStartedPayload{ThreadID: "room", RunID: "q"})
	send(protocol.EventStepStarted, step)
	text("p", "checking")
	send(protocol.EventStepFinished, step)
	send(protocol.EventStepStarted, step)
	text("a", "one")
	text("b", "two")
	send(protocol.EventStepFinished, step)
	if len(mb.InboundChan()) != 0 {
		t.Fatal("forwarded a model step as user input")
	}
	send(protocol.EventRunFinished, protocol.RunFinishedPayload{
		ThreadID: "room", RunID: "q", Outcome: protocol.OutcomeFor(protocol.TurnCompleted),
	})
	select {
	case in := <-mb.InboundChan():
		if in.Content != "one\n\ntwo" || len(mb.InboundChan()) != 0 {
			t.Fatalf("unexpected response %q", in.Content)
		}
	case <-time.After(time.Second):
		t.Fatal("no answer")
	}
}

func TestBridgeForwardsApprovalBeforeRunEnds(t *testing.T) {
	ch, mb := newTestPicoClientChannel(t)
	defer mb.Close()
	pc := &picoConn{sessionID: "room"}
	r := newBridgeReply()
	ch.handleInbound(
		pc,
		r,
		protocol.MustStreamFrame(
			protocol.EventRunStarted,
			"room",
			"q",
			protocol.RunStartedPayload{ThreadID: "room", RunID: "q"},
		),
	)
	prompt, err := protocol.NewActivityFrame(
		protocol.EventActivitySnapshot,
		"room",
		"q",
		"ask",
		protocol.ActivityApproval,
		protocol.ApprovalActivityContent{Token: "t", Status: "pending", Text: "Approve this action?"},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range channels.ProjectFrame(prompt, bus.TextOnlyCapabilities()) {
		ch.handleInbound(pc, r, frame)
	}
	select {
	case msg := <-mb.InboundChan():
		if msg.Content != "Approve this action?" {
			t.Fatal(msg.Content)
		}
	case <-time.After(time.Second):
		t.Fatal("approval prompt blocked behind the run waiting for it")
	}
	ch.handleInbound(
		pc,
		r,
		protocol.MustStreamFrame(
			protocol.EventRunFinished,
			"room",
			"q",
			protocol.RunFinishedPayload{
				ThreadID: "room",
				RunID:    "q",
				Outcome:  protocol.OutcomeFor(protocol.TurnCompleted),
			},
		),
	)
	if len(mb.InboundChan()) != 0 {
		t.Fatal("approval forwarded twice")
	}
}

func TestBridgePreservesIndependentDeliveriesAcrossModelSteps(t *testing.T) {
	ch, mb := newTestPicoClientChannel(t)
	defer mb.Close()
	pc := &picoConn{sessionID: "room"}
	r := newBridgeReply()
	send := func(frame protocol.StreamFrame) {
		for _, f := range channels.ProjectFrame(frame, bus.TextOnlyCapabilities()) {
			ch.handleInbound(pc, r, f)
		}
	}
	step := protocol.StepPayload{StepName: "model"}
	send(
		protocol.MustStreamFrame(
			protocol.EventRunStarted,
			"room",
			"q",
			protocol.RunStartedPayload{ThreadID: "room", RunID: "q"},
		),
	)
	send(protocol.MustStreamFrame(protocol.EventStepStarted, "room", "q", step))
	for _, f := range messageFrames("q", "intro", "", "preparing", false, true, false, true, protocol.TextMessageEndPayload{}) {
		send(f)
	}
	send(protocol.MustStreamFrame(protocol.EventStepFinished, "room", "q", step))
	send(
		custom(
			"q",
			protocol.CustomMedia,
			protocol.MediaEventValue{
				MessageID:   "file",
				Attachments: []protocol.Attachment{{Type: "file", Filename: "report", URL: "/pico/media/report"}},
			},
		),
	)
	for _, caption := range []string{"old", "updated"} {
		card, err := protocol.NewActivityFrame(
			protocol.EventActivitySnapshot,
			"room",
			"q",
			"card",
			protocol.ActivityA2UISurface,
			protocol.A2UISurfaceContent{Fallback: caption},
		)
		if err != nil {
			t.Fatal(err)
		}
		send(card)
	}
	send(protocol.MustStreamFrame(protocol.EventStepStarted, "room", "q", step))
	for _, f := range messageFrames("q", "answer", "", "done", false, true, false, true, protocol.TextMessageEndPayload{}) {
		send(f)
	}
	send(protocol.MustStreamFrame(protocol.EventStepFinished, "room", "q", step))
	send(
		protocol.MustStreamFrame(
			protocol.EventRunFinished,
			"room",
			"q",
			protocol.RunFinishedPayload{
				ThreadID: "room",
				RunID:    "q",
				Outcome:  protocol.OutcomeFor(protocol.TurnCompleted),
			},
		),
	)
	select {
	case msg := <-mb.InboundChan():
		if msg.Content != "[report] /pico/media/report\n\nupdated\n\ndone" || len(mb.InboundChan()) != 0 {
			t.Fatalf("delivered %q", msg.Content)
		}
	case <-time.After(time.Second):
		t.Fatal("no delivery")
	}
}
