package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/channels/pico"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// TestPicoWebSocketProxy_E2E verifies the real browser -> web/backend WS proxy ->
// Gateway PicoChannel round-trip using the exact v2.0 StreamFrame handshake,
// RunAgentInput, incremental streaming, and all_sessions observer activity.
func TestPicoWebSocketProxy_E2E(t *testing.T) {
	const picoToken = "e2e-secret-token"
	msgBus := bus.NewMessageBus()
	defer msgBus.Close()

	picoCfg := &config.PicoSettings{
		AllowOrigins: []string{"*"},
		Streaming:    config.StreamingConfig{Enabled: true},
	}
	picoCfg.SetToken(picoToken)
	ch, err := pico.NewPicoChannel(&config.Channel{Type: config.ChannelPico, Enabled: true}, picoCfg, msgBus)
	if err != nil {
		t.Fatalf("NewPicoChannel: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := ch.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = ch.Stop(context.Background()) }()

	gatewaySrv := httptest.NewServer(ch)
	defer gatewaySrv.Close()
	target, err := url.Parse(gatewaySrv.URL)
	if err != nil {
		t.Fatalf("parse gateway url: %v", err)
	}

	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var origProtocol string
		if prot := r.Header.Values(protocolKey); len(prot) > 0 {
			origProtocol = prot[0]
		}
		createWsProxy(target, origProtocol, picoGatewayProtocol(picoToken)).ServeHTTP(w, r)
	}))
	defer proxySrv.Close()

	wsBase := "ws" + strings.TrimPrefix(proxySrv.URL, "http")

	// 1. Connect all_sessions observer through the proxy (exact browser behavior: no token subprotocol).
	obsConn, obsResp, err := websocket.DefaultDialer.Dial(wsBase+"/pico/ws?all_sessions=1", nil)
	if err != nil {
		t.Fatalf("dial observer through proxy: %v", err)
	}
	defer obsConn.Close()
	if got := obsResp.Header.Get(protocolKey); got != "" {
		t.Fatalf("proxy leaked upstream subprotocol %q to browser", got)
	}
	if err := obsConn.WriteJSON(protocol.MustStreamFrame(protocol.FrameClientHello, "", "", protocol.ClientHelloPayload{
		ProtocolVersion: protocol.StreamProtocolVersion,
		Capabilities:    protocol.ClientCapabilities{EphemeralUI: []string{protocol.EphemeralSessionActivity}},
	})); err != nil {
		t.Fatalf("observer hello write: %v", err)
	}
	var obsHello protocol.StreamFrame
	if err := obsConn.ReadJSON(&obsHello); err != nil || obsHello.Type != protocol.FrameServerHello {
		t.Fatalf("observer server.hello = %+v, err=%v", obsHello, err)
	}

	// 2. Connect session socket through the proxy with WebClientCapabilities (genui disabled).
	sessConn, sessResp, err := websocket.DefaultDialer.Dial(wsBase+"/pico/ws?session_id=e2e-web", nil)
	if err != nil {
		t.Fatalf("dial session through proxy: %v", err)
	}
	defer sessConn.Close()
	if got := sessResp.Header.Get(protocolKey); got != "" {
		t.Fatalf("proxy leaked upstream subprotocol %q to browser", got)
	}
	webCaps := protocol.WebClientCapabilities()
	webCaps.GenUI = nil
	if err := sessConn.WriteJSON(protocol.MustStreamFrame(protocol.FrameClientHello, "", "", protocol.ClientHelloPayload{
		ProtocolVersion: protocol.StreamProtocolVersion,
		Capabilities:    webCaps,
	})); err != nil {
		t.Fatalf("session hello write: %v", err)
	}
	var sessHello protocol.StreamFrame
	if err := sessConn.ReadJSON(&sessHello); err != nil || sessHello.Type != protocol.FrameServerHello {
		t.Fatalf("session server.hello = %+v, err=%v", sessHello, err)
	}
	welcome, err := protocol.DecodePayload[protocol.ServerHelloPayload](sessHello)
	if err != nil || welcome.ProtocolVersion != protocol.StreamProtocolVersion || welcome.NegotiatedCapabilities.HasGenUI() {
		t.Fatalf("unexpected server.hello payload: %+v, err=%v", welcome, err)
	}

	// 3. Send RunAgentInput (exact shape produced by web/frontend controller.ts).
	streamOn := true
	sendFrame, err := protocol.NewRunInput("e2e-web", "msg-e2e-1", protocol.UserInput{
		ClientMessageID: "msg-e2e-1",
		Content:         "hello gateway",
		Stream:          &streamOn,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := sessConn.WriteJSON(sendFrame); err != nil {
		t.Fatalf("RunAgentInput write: %v", err)
	}

	select {
	case in := <-msgBus.InboundChan():
		if in.Content != "hello gateway" || in.Context.UserRecordID != "msg-e2e-1" || in.Context.Capabilities.HasGenUI() || !in.Context.Capabilities.Streaming {
			t.Fatalf("unexpected inbound message: %+v", in)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for inbound message on bus")
	}

	_ = sessConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var ack protocol.StreamFrame
	if err := sessConn.ReadJSON(&ack); err != nil || ack.Type != protocol.FrameInputAck {
		t.Fatalf("expected input.ack, got %+v, err=%v", ack, err)
	}

	// 4. Drive a real turn + incremental stream back through the proxy.
	finish := ch.BeginTurn(channels.TurnStart{ChatID: "pico:e2e-web", TurnID: "msg-e2e-1", StartedAt: time.Now()})
	streamer, err := ch.BeginStream(ctx, "pico:e2e-web")
	if err != nil {
		t.Fatalf("BeginStream: %v", err)
	}
	if err := streamer.Update(ctx, "Hello"); err != nil {
		t.Fatalf("Update 1: %v", err)
	}
	if err := streamer.Finalize(ctx, "Hello world"); err != nil {
		t.Fatalf("Finalize: %v", err)
	}
	finish(channels.TurnResult{Status: protocol.TurnCompleted, ElapsedMS: 42})

	wantTypes := []string{
		protocol.EventRunStarted,
		protocol.EventTextMessageStart,
		protocol.EventTextMessageContent,
		protocol.EventTextMessageContent,
		protocol.EventTextMessageEnd,
		protocol.EventRunFinished,
	}
	var assembled strings.Builder
	for i, want := range wantTypes {
		var f protocol.StreamFrame
		if err := sessConn.ReadJSON(&f); err != nil {
			t.Fatalf("frame[%d] read err: %v", i, err)
		}
		if f.Type != want {
			t.Fatalf("frame[%d] type = %q, want %q", i, f.Type, want)
		}
		if f.Type == protocol.EventTextMessageContent {
			p, _ := protocol.DecodePayload[protocol.TextMessageContentPayload](f)
			assembled.WriteString(p.Delta)
		}
	}
	if assembled.String() != "Hello world" {
		t.Fatalf("assembled streamed text = %q, want %q", assembled.String(), "Hello world")
	}

	// 5. Verify all_sessions observer received RUN_STARTED activity through proxy.
	_ = obsConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var act protocol.StreamFrame
	if err := obsConn.ReadJSON(&act); err != nil || act.Type != protocol.FrameSessionActivity {
		t.Fatalf("expected session.activity on observer, got %+v, err=%v", act, err)
	}
}
