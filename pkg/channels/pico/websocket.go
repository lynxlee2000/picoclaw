package pico

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/logger"
)

// handleWebSocket upgrades the HTTP connection and manages the WebSocket lifecycle.
func (c *PicoChannel) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	if !c.IsRunning() {
		http.Error(w, "channel not running", http.StatusServiceUnavailable)
		return
	}

	subprotocol, attach, ok := c.authorize(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	// Check connection limit
	maxConns := c.config.MaxConnections
	if maxConns <= 0 || c.controlLimits.MaxPicoConnections > 0 {
		maxConns = c.controlLimits.Limits().MaxPicoConnections
	}
	// Count upgraded peers waiting for hello, without exposing them to broadcasts.
	c.connsMu.Lock()
	if len(c.connections)+c.handshakes >= maxConns {
		c.connsMu.Unlock()
		http.Error(w, "too many connections", http.StatusServiceUnavailable)
		return
	}

	c.handshakes++
	c.connsMu.Unlock()
	defer func() { c.connsMu.Lock(); c.handshakes--; c.connsMu.Unlock() }()

	// Determine session ID from query param or generate one. The all_sessions
	// observer connection is indexed under a reserved ID and only receives
	// lightweight session.activity events.
	sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
	allSessions := r.URL.Query().Get("all_sessions")
	if allSessions == "1" || strings.EqualFold(allSessions, "true") {
		sessionID = allSessionsSessionID
	} else if sessionID == allSessionsSessionID || len(sessionID) > 256 {
		http.Error(w, "invalid session_id", http.StatusBadRequest)
		return
	} else if sessionID == "" {
		sessionID = uuid.New().String()
	}

	// Echo the matched subprotocol back so the browser accepts the upgrade.
	var responseHeader http.Header
	if subprotocol != "" {
		responseHeader = http.Header{"Sec-WebSocket-Protocol": {subprotocol}}
	}

	conn, err := c.upgrader.Upgrade(w, r, responseHeader)
	if err != nil {
		logger.ErrorCF("pico", "WebSocket upgrade failed", map[string]any{
			"error": err.Error(),
		})
		return
	}

	untrack := func() {}
	if attach != nil {
		var valid bool
		untrack, valid = attach(func() { _ = conn.Close() })
		if !valid {
			_ = conn.Close()
			return
		}
	}
	conn.SetReadLimit(64 << 10)
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var first protocol.StreamFrame
	if conn.ReadJSON(&first) != nil || first.Type != protocol.FrameClientHello {
		untrack()
		_ = conn.Close()
		return
	}
	hello, decodeErr := protocol.DecodePayload[protocol.ClientHelloPayload](first)
	if decodeErr != nil || hello.ProtocolVersion != protocol.StreamProtocolVersion {
		untrack()
		_ = conn.Close()
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(c.readTimeout()))
	pc, err := c.connectChat(conn, sessionID, maxConns, hello.Capabilities)
	if err != nil {
		untrack()
		_ = conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseTryAgainLater, "too many connections"),
			time.Now().Add(2*time.Second),
		)
		_ = conn.Close()
		return
	}

	logger.InfoCF("pico", "WebSocket client connected", map[string]any{
		"conn_id":    pc.id,
		"session_id": sessionID,
	})

	go func() {
		defer untrack()
		c.readLoop(pc)
	}()
}

func (c *PicoChannel) authorize(r *http.Request) (string, func(func()) (func(), bool), bool) {
	if c.access != nil {
		return c.access(r, c.config.Token.String(), c.config.AllowTokenQuery)
	}
	return c.matchedSubprotocol(r), nil, c.authenticate(r)
}

// authenticate checks the request for a valid token:
//  1. Authorization: Bearer <token> header
//  2. Sec-WebSocket-Protocol "token.<value>" (for browsers that can't set headers)
//  3. Query parameter "token" (only when AllowTokenQuery is on)
func (c *PicoChannel) authenticate(r *http.Request) bool {
	token := c.config.Token.String()
	if token == "" {
		return false
	}

	// Check Authorization header
	auth := r.Header.Get("Authorization")
	if after, ok := strings.CutPrefix(auth, "Bearer "); ok {
		if subtle.ConstantTimeCompare([]byte(after), []byte(token)) == 1 {
			return true
		}
	}

	// Check Sec-WebSocket-Protocol subprotocol ("token.<value>")
	if c.matchedSubprotocol(r) != "" {
		return true
	}

	// Check query parameter only when explicitly allowed
	if c.config.AllowTokenQuery {
		if subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("token")), []byte(token)) == 1 {
			return true
		}
	}

	return false
}

// matchedSubprotocol returns the "token.<value>" subprotocol that matches
// the configured token, or "" if none do.
func (c *PicoChannel) matchedSubprotocol(r *http.Request) string {
	token := c.config.Token.String()
	for _, proto := range websocket.Subprotocols(r) {
		if after, ok := strings.CutPrefix(
			proto,
			"token.",
		); ok && token != "" &&
			subtle.ConstantTimeCompare([]byte(after), []byte(token)) == 1 {
			return proto
		}
	}
	return ""
}

func (c *PicoChannel) readTimeout() time.Duration {
	if c.config.ReadTimeout > 0 && c.controlLimits.WSPingInterval <= 0 && c.controlLimits.WSPongTimeout <= 0 {
		return time.Duration(c.config.ReadTimeout) * time.Second
	}
	limits := c.controlLimits.Limits()
	ping := limits.WSPingInterval
	if c.config.PingInterval > 0 && c.controlLimits.WSPingInterval <= 0 {
		ping = c.config.PingInterval
	}
	return time.Duration(ping+limits.WSPongTimeout) * time.Second
}

// readLoop reads messages from a WebSocket connection.
func (c *PicoChannel) readLoop(pc *picoConn) {
	defer func() {
		pc.close()
		if removed := c.removeConnection(pc.id); removed != nil {
			logger.InfoCF("pico", "WebSocket client disconnected", map[string]any{
				"conn_id":    removed.id,
				"session_id": removed.sessionID,
			})
		}
	}()

	readTimeout := c.readTimeout()

	for {
		select {
		case <-c.ctx.Done():
			return
		default:
		}

		_, rawMsg, err := pc.conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure) {
				logger.DebugCF("pico", "WebSocket read error", map[string]any{
					"conn_id": pc.id,
					"error":   err.Error(),
				})
			}
			return
		}

		_ = pc.conn.SetReadDeadline(time.Now().Add(readTimeout))

		var msg protocol.StreamFrame
		if err := json.Unmarshal(rawMsg, &msg); err != nil {
			errMsg := rejected("", "invalid_message", "failed to parse message")
			pc.writeJSON(errMsg)
			continue
		}

		c.handleMessage(pc, msg)
	}
}

// handleMessage processes an inbound Pico Protocol message.
func (c *PicoChannel) handleMessage(pc *picoConn, msg protocol.StreamFrame) {
	switch msg.Type {
	case protocol.FramePing:
		pong := protocol.MustStreamFrame(protocol.FramePong, pc.sessionID, "", nil)
		pong.ID = msg.ID
		pc.writeJSON(pong)

	case protocol.FrameInputSend, protocol.FrameInteractionSubmit:
		c.handleMessageSend(pc, msg)

	default:
		errMsg := rejected("", "unknown_type", fmt.Sprintf("unknown message type: %s", msg.Type))
		pc.writeJSON(errMsg)
	}
}
