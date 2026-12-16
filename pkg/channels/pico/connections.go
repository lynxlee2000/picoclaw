package pico

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/wsutil"
)

// picoConn represents a single WebSocket connection.
type picoConn struct {
	id             string
	conn           *wsutil.Conn
	sessionID      string
	writer         *wsutil.AsyncConn
	closed         atomic.Bool
	viewSubscribed bool
	textCards      map[string]uint64 // Last published instance revisions, shared by text peers.
	view           *a2ui.Snapshot    // Standalone channels retain the view only while a client is connected.
}

func (pc *picoConn) writeJSON(v any) error {
	if pc.closed.Load() || pc.writer == nil {
		return fmt.Errorf("connection closed")
	}
	return pc.writer.SendJSON(v)
}

// close closes the connection.
func (pc *picoConn) close() {
	if pc.closed.CompareAndSwap(false, true) {
		if pc.writer != nil {
			pc.writer.Close()
		}
	}
}

// createAndAddConnection checks MaxConnections and registers a connection atomically.
func (c *PicoChannel) createAndAddConnection(
	conn *websocket.Conn,
	sessionID string,
	maxConns int,
	first ...[]byte,
) (*picoConn, error) {
	c.connsMu.Lock()
	defer c.connsMu.Unlock()
	if len(c.connections) >= maxConns {
		return nil, channels.ErrTemporary
	}

	var connID string
	for {
		connID = uuid.New().String()
		if _, exists := c.connections[connID]; !exists {
			break
		}
	}

	pc := &picoConn{
		id:        connID,
		sessionID: sessionID,
	}
	if conn != nil {
		limits := c.controlLimits.Limits()
		if !c.IsRunning() || len(c.sessionConnections[sessionID]) >= limits.PicoConnectionsPerSession {
			return nil, channels.ErrTemporary
		}
		ping := time.Duration(c.config.PingInterval) * time.Second
		if ping <= 0 || c.controlLimits.WSPingInterval > 0 {
			ping = time.Duration(limits.WSPingInterval) * time.Second
		}
		pc.conn = wsutil.New(conn)
		pc.conn.SetReadLimit(protocol.MaxPicoFrameBytes)
		// Allow large inline media writes unless the control plane sets a deadline.
		var writeTimeout time.Duration
		if c.controlLimits.Enabled {
			writeTimeout = time.Duration(limits.WSWriteTimeout) * time.Second
		}
		pc.conn.SetWriteTimeout(writeTimeout)
		pc.writer = wsutil.NewAsync(pc.conn, limits.PicoWriteQueueSize, ping, c.readTimeout(), first...)
	}

	c.connections[pc.id] = pc
	bySession, ok := c.sessionConnections[pc.sessionID]
	if !ok {
		bySession = make(map[string]*picoConn)
		c.sessionConnections[pc.sessionID] = bySession
	}
	bySession[pc.id] = pc

	return pc, nil
}

// removeConnection deletes a connection from indexes and returns it when found.
func (c *PicoChannel) removeConnection(connID string) *picoConn {
	c.connsMu.Lock()
	defer c.connsMu.Unlock()

	pc, ok := c.connections[connID]
	if !ok {
		return nil
	}

	delete(c.connections, connID)
	if bySession, ok := c.sessionConnections[pc.sessionID]; ok {
		delete(bySession, connID)
		if len(bySession) == 0 {
			delete(c.sessionConnections, pc.sessionID)
		}
	}

	return pc
}

// takeAllConnections snapshots and clears all connection indexes.
func (c *PicoChannel) takeAllConnections() []*picoConn {
	c.connsMu.Lock()
	defer c.connsMu.Unlock()

	all := make([]*picoConn, 0, len(c.connections))
	for _, pc := range c.connections {
		all = append(all, pc)
	}
	clear(c.connections)
	clear(c.sessionConnections)

	return all
}

// sessionConnectionsSnapshot returns all active connections for a session.
func (c *PicoChannel) sessionConnectionsSnapshot(sessionID string) []*picoConn {
	c.connsMu.RLock()
	defer c.connsMu.RUnlock()

	bySession, ok := c.sessionConnections[sessionID]
	if !ok || len(bySession) == 0 {
		return nil
	}

	conns := make([]*picoConn, 0, len(bySession))
	for _, pc := range bySession {
		conns = append(conns, pc)
	}
	return conns
}

// currentConnCount returns a lock-protected snapshot of active connection count.
func (c *PicoChannel) currentConnCount() int {
	c.connsMu.RLock()
	defer c.connsMu.RUnlock()
	return len(c.connections)
}

// broadcast routes through broadcastFn when set (tests), else broadcastToSession.
func (c *PicoChannel) broadcast(chatID string, msg PicoMessage) error {
	if c.broadcastFn != nil {
		return c.broadcastFn(chatID, msg)
	}
	return c.broadcastToSession(chatID, msg)
}

func (c *PicoChannel) NotifySessionCleared(chatID, requestID string) {
	_ = c.broadcast(chatID, newMessage(protocol.TypeSessionCleared, map[string]any{"request_id": requestID}))
}

// NotifySessionTitle asks Web observers to reload the list without exposing chat text.
func (c *PicoChannel) NotifySessionTitle(chatID string) {
	c.broadcastSessionActivity(SessionID(chatID), newMessage(protocol.TypeSessionTitle, nil))
}

// broadcastSessionActivity sends a lightweight activity event to all-sessions
// observer connections. Session-specific messages are still delivered only to
// clients connected to that session.
func (c *PicoChannel) broadcastSessionActivity(sessionID string, msg PicoMessage) {
	if sessionID == "" || sessionID == allSessionsSessionID {
		return
	}

	// A presentation can arrive after the final reply. It never changes
	// the turn lifecycle, even when sent as a message.create frame.
	if msg.Type == TypeContextUsage || msg.Type == protocol.TypeMessageCancelled || isPresentationPayload(msg.Payload) {
		return
	}

	payload := map[string]any{
		PayloadKeyEvent: msg.Type,
	}
	if final, _ := msg.Payload[PayloadKeyFinal].(bool); final {
		payload[PayloadKeyFinal] = true
	}
	if startedAt, ok := msg.Payload[PayloadKeyStartedAt]; ok {
		payload[PayloadKeyStartedAt] = startedAt
	}
	activity := newMessage(TypeSessionActivity, payload)
	activity.SessionID = sessionID

	encoded, err := json.Marshal(activity)
	if err != nil {
		return
	}
	for _, pc := range c.sessionConnectionsSnapshot(allSessionsSessionID) {
		if pc.writer == nil {
			continue
		}
		if err := pc.writer.Send(encoded); err != nil {
			logger.DebugCF("pico", "Write session activity failed", map[string]any{
				"conn_id": pc.id,
				"error":   err.Error(),
			})
		}
	}
}

// broadcastToSession sends a message to all connections with a matching session.
func (c *PicoChannel) broadcastToSession(chatID string, msg PicoMessage) error {
	// chatID format: "pico:<sessionID>"
	sessionID := strings.TrimPrefix(chatID, "pico:")
	msg.SessionID = sessionID

	encoded, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	var sent bool
	for _, pc := range c.sessionConnectionsSnapshot(sessionID) {
		if pc.writer == nil || pc.closed.Load() {
			continue
		}
		if err := pc.writer.Send(encoded); err != nil {
			logger.DebugCF("pico", "Write to connection failed", map[string]any{
				"conn_id": pc.id,
				"error":   err.Error(),
			})
		} else {
			sent = true
		}
	}

	// Activity is observer-only: it never carries message content and is sent
	// even when no client is attached to this specific session.
	c.broadcastSessionActivity(sessionID, msg)

	if !sent {
		return fmt.Errorf("no active connections for session %s: %w", sessionID, channels.ErrSendFailed)
	}
	return nil
}
