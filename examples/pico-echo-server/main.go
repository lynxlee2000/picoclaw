// pico-echo-server is a minimal Pico Protocol WebSocket server for testing
// the pico_client channel. It accepts connections, prints received messages
// to stdout, and forwards stdin lines as text events to all connected clients.
//
// Usage:
//
//	go run ./examples/pico-echo-server -addr :9090 -token secret
//
// Then configure pico_client with url=ws://localhost:9090/ws&token=secret.
package main

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

var upgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

type server struct {
	token string
	mu    sync.Mutex
	conns map[*websocket.Conn]string // conn → sessionID
}

func (s *server) handleWS(w http.ResponseWriter, r *http.Request) {
	if s.token != "" {
		auth := r.Header.Get("Authorization")
		if auth != "Bearer "+s.token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("upgrade: %v", err)
		return
	}

	sessionID := r.URL.Query().Get("session_id")
	if sessionID == "" {
		sessionID = fmt.Sprintf("sess-%d", time.Now().UnixMilli())
	}

	var hello protocol.StreamFrame
	conn.SetReadLimit(protocol.MaxStreamFrameBytes)
	if conn.ReadJSON(&hello) != nil || hello.Type != protocol.FrameClientHello {
		conn.Close()
		return
	}
	h, err := protocol.DecodePayload[protocol.ClientHelloPayload](hello)
	if err != nil || h.ProtocolVersion != protocol.StreamProtocolVersion {
		conn.Close()
		return
	}
	caps := protocol.AgentCapabilities{
		Identity:  &protocol.AgentIdentityCap{Name: "pico-echo-server", Version: "example"},
		Transport: &protocol.AgentTransportCap{WebSocket: true},
	}
	if conn.WriteJSON(protocol.MustStreamFrame(protocol.FrameServerHello, sessionID, "", protocol.ServerHelloPayload{ProtocolVersion: protocol.StreamProtocolVersion, AgentCapabilities: caps, NegotiatedCapabilities: protocol.NegotiateCapabilities(h.Capabilities, caps)})) != nil {
		conn.Close()
		return
	}
	s.mu.Lock()
	s.conns[conn] = sessionID
	s.mu.Unlock()

	log.Printf("[+] client connected (session=%s)", sessionID)

	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		conn.Close()
		log.Printf("[-] client disconnected (session=%s)", sessionID)
	}()

	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure) {
				log.Printf("read error: %v", err)
			}
			return
		}

		var msg protocol.StreamFrame
		if err := json.Unmarshal(raw, &msg); err != nil {
			log.Printf("bad json: %v", err)
			continue
		}

		switch msg.Type {
		case protocol.FramePing:
			s.mu.Lock()
			_ = conn.WriteJSON(protocol.StreamFrame{Type: protocol.FramePong, ID: msg.ID})
			s.mu.Unlock()
		case protocol.FrameRun:
			input, err := msg.Run.Input()
			if err != nil {
				continue
			}
			fmt.Printf("[%s] %s\n", sessionID, input.Content)
			s.mu.Lock()
			_ = conn.WriteJSON(protocol.MustStreamFrame(protocol.FrameInputAck, sessionID, "", protocol.InputAckPayload{ClientMessageID: input.ClientMessageID}))
			s.mu.Unlock()
		default:
			log.Printf("[%s] unknown type: %s", sessionID, msg.Type)
		}
	}
}

func (s *server) broadcast(content string) {
	id := rand.Text()
	s.mu.Lock()
	defer s.mu.Unlock()
	for conn, sid := range s.conns {
		for _, f := range []protocol.StreamFrame{
			protocol.MustStreamFrame(protocol.EventRunStarted, sid, id, protocol.RunStartedPayload{ThreadID: sid, RunID: id, ProtocolVersion: protocol.AGUIProtocolVersion}),
			protocol.MustStreamFrame(protocol.EventTextMessageStart, sid, id, protocol.TextMessageStartPayload{MessageID: id, Role: "assistant"}),
			protocol.MustStreamFrame(protocol.EventTextMessageContent, sid, id, protocol.TextMessageContentPayload{MessageID: id, Delta: content}),
			protocol.MustStreamFrame(protocol.EventTextMessageEnd, sid, id, protocol.TextMessageEndPayload{MessageID: id}),
			protocol.MustStreamFrame(protocol.EventRunFinished, sid, id, protocol.RunFinishedPayload{ThreadID: sid, RunID: id, Outcome: protocol.OutcomeFor(protocol.TurnCompleted)}),
		} {
			if err := conn.WriteJSON(f); err != nil {
				log.Printf("write to %s failed: %v", sid, err)
				break
			}
		}
	}
}
func main() {
	addr := flag.String("addr", ":9090", "listen address")
	token := flag.String("token", "", "auth token (empty = no auth)")
	flag.Parse()

	s := &server{
		token: *token,
		conns: make(map[*websocket.Conn]string),
	}

	http.HandleFunc("/ws", s.handleWS)

	log.Printf("listening on %s", *addr)
	log.Printf("connect with: ws://localhost%s/ws", *addr)
	fmt.Println("Type messages to send to connected clients (Ctrl+C to quit):")

	go func() {
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			s.broadcast(line)
			log.Printf("[server] sent: %s", line)
		}
	}()

	log.Fatal(http.ListenAndServe(*addr, nil))
}
