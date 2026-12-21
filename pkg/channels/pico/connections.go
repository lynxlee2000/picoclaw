package pico

import (
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/wsutil"
)

// picoConn represents a single WebSocket connection.
type picoConn struct {
	outputMu     sync.Mutex
	output       eventStream
	appCtxMu     sync.Mutex
	appContexts  map[string]*bus.AppModelContext // keyed by InstanceID so multiple open apps never overwrite each other
	appCtxLatest string
	id           string
	conn         *wsutil.Conn
	sessionID    string
	writer       *wsutil.AsyncConn
	closed       atomic.Bool
	caps         protocol.ClientCapabilities
	textCards    map[string]uint64   // Last published instance revisions, shared by text peers.
	visibleGenUI map[string]struct{} // InstanceIDs currently visible on this GenUI connection (guarded by view lock).
	view         *genui.Snapshot     // Standalone channels retain the view only while a client is connected.
}

func (pc *picoConn) setAppContext(a *bus.AppModelContext) {
	if pc == nil || a == nil {
		return
	}
	pc.appCtxMu.Lock()
	defer pc.appCtxMu.Unlock()
	if pc.closed.Load() {
		return
	}
	if pc.appContexts == nil {
		pc.appContexts = make(map[string]*bus.AppModelContext)
	}
	pc.appContexts[a.InstanceID] = a
	pc.appCtxLatest = a.InstanceID
}

func (pc *picoConn) clearAppContexts() {
	if pc == nil {
		return
	}
	pc.appCtxMu.Lock()
	pc.appContexts = nil
	pc.appCtxLatest = ""
	pc.appCtxMu.Unlock()
}

func (pc *picoConn) pruneAppContexts(valid func(*bus.AppModelContext) bool) {
	if pc == nil {
		return
	}
	pc.appCtxMu.Lock()
	defer pc.appCtxMu.Unlock()
	for id, a := range pc.appContexts {
		if a == nil || !valid(a) {
			delete(pc.appContexts, id)
			if pc.appCtxLatest == id {
				pc.appCtxLatest = ""
			}
		}
	}
	if pc.appCtxLatest == "" {
		for id := range pc.appContexts {
			pc.appCtxLatest = id
			break
		}
	}
}

func (pc *picoConn) peekAppContext(instanceID string) *bus.AppModelContext {
	if pc == nil {
		return nil
	}
	pc.appCtxMu.Lock()
	defer pc.appCtxMu.Unlock()
	if instanceID != "" {
		return pc.appContexts[instanceID]
	}
	if pc.appCtxLatest != "" {
		return pc.appContexts[pc.appCtxLatest]
	}
	for _, a := range pc.appContexts {
		return a
	}
	return nil
}

func (pc *picoConn) consumeAppContext(a *bus.AppModelContext) {
	if pc == nil || a == nil {
		return
	}
	pc.appCtxMu.Lock()
	defer pc.appCtxMu.Unlock()
	if cur, ok := pc.appContexts[a.InstanceID]; ok && cur == a {
		delete(pc.appContexts, a.InstanceID)
		if pc.appCtxLatest == a.InstanceID {
			pc.appCtxLatest = ""
			for id := range pc.appContexts {
				pc.appCtxLatest = id
				break
			}
		}
	}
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
		pc.clearAppContexts()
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
	caps protocol.ClientCapabilities, output eventStream, first ...[]byte,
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
		id: connID, caps: caps, output: output,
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
		pc.conn.SetReadLimit(protocol.MaxStreamFrameBytes)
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

// broadcast routes through broadcastFn when set (tests), else broadcastToSession.
func (c *PicoChannel) broadcast(chatID string, msg protocol.StreamFrame) error {
	if c.broadcastFn != nil {
		return c.broadcastFn(chatID, msg)
	}
	return c.broadcastToSession(chatID, msg)
}

func (c *PicoChannel) NotifySessionCleared(chatID, requestID string) {
	_ = c.broadcast(chatID, protocol.MustStreamFrame(protocol.FrameSessionCleared, "", "", protocol.SessionClearedPayload{RequestID: requestID}))
}

func (c *PicoChannel) NotifySessionTitle(chatID string) {
	c.activity(SessionID(chatID), protocol.SessionActivityPayload{Event: protocol.ActivityEventSessionTitle})
}

// eventStream is per subscriber. Bootstrap state, commands, and independent
// deliveries are session updates, not stray events before RUN_STARTED or after
// RUN_FINISHED. No synthetic turn is invented for them.
type eventStream struct {
	turn       string
	activities map[string]string
}

func (s *eventStream) route(f protocol.StreamFrame) protocol.StreamFrame {
	switch f.Type {
	case protocol.EventRunStarted:
		s.turn = f.TurnID
		clear(s.activities)
	case protocol.EventRunFinished, protocol.EventRunError:
		s.turn = ""
		clear(s.activities)
	default:
		if !f.IsEvent() {
			return f
		}
		f.SessionOnly = s.turn == "" || f.TurnID != "" && f.TurnID != s.turn
		if !f.SessionOnly && f.TurnID == "" {
			f.TurnID = s.turn
		}
	}
	// A rejoining subscriber may not have received the initial approval
	// or progress document. A JSON Patch must have a target on this peer.
	if f.Type == protocol.EventActivitySnapshot || f.Type == protocol.EventActivityDelta {
		activity, _ := protocol.DecodePayload[struct {
			MessageID    string `json:"messageId"`
			ActivityType string `json:"activityType"`
		}](f)
		if activity.ActivityType != protocol.ActivityToolFeedback &&
			activity.ActivityType != protocol.ActivityApproval {
			return f
		}
		if f.Type == protocol.EventActivityDelta &&
			(f.SessionOnly || s.activities[activity.MessageID] != activity.ActivityType) {
			if update, err := protocol.ActivityUpdate(f); err == nil {
				update.Replace = true
				f.Type = protocol.EventActivitySnapshot
				f.Payload, _ = json.Marshal(update)
			}
		}
		if !f.SessionOnly {
			if s.activities == nil {
				s.activities = make(map[string]string)
			}
			s.activities[activity.MessageID] = activity.ActivityType
		}
	}
	return f
}

func (pc *picoConn) project(f protocol.StreamFrame) error {
	pc.outputMu.Lock()
	defer pc.outputMu.Unlock()
	for _, out := range channels.ProjectFrame(f, pc.caps) {
		if err := pc.writeJSON(pc.output.route(out)); err != nil {
			return err
		}
	}
	return nil
}

func (c *PicoChannel) activity(id string, p protocol.SessionActivityPayload) {
	if id == "" || id == allSessionsSessionID {
		return
	}
	f := protocol.MustStreamFrame(protocol.FrameSessionActivity, id, "", p)
	for _, pc := range c.sessionConnectionsSnapshot(allSessionsSessionID) {
		_ = pc.project(f)
	}
}

func (c *PicoChannel) notifyActivity(f protocol.StreamFrame) {
	p := protocol.SessionActivityPayload{Event: f.Type}
	switch f.Type {
	case protocol.EventRunStarted:
		v, _ := protocol.DecodePayload[protocol.RunStartedPayload](f)
		p.StartedAt = v.StartedAt
	case protocol.EventRunFinished:
		v, _ := protocol.DecodePayload[protocol.RunFinishedPayload](f)
		p.Status = v.Outcome.Status()
	case protocol.EventCustom:
		v, _ := protocol.DecodePayload[protocol.CustomEventPayload](f)
		if v.Name != protocol.CustomMedia && v.Name != protocol.CustomSessionCompaction {
			return
		}
		p.Event = v.Name
	case protocol.EventRunError, protocol.FrameSessionCleared:
	default:
		return
	}
	c.activity(f.SessionID, p)
}

func (c *PicoChannel) broadcastToSession(chatID string, f protocol.StreamFrame) error {
	f.SessionID = SessionID(chatID)
	sent := false
	for _, pc := range c.sessionConnectionsSnapshot(f.SessionID) {
		if !pc.closed.Load() && pc.project(f) == nil {
			sent = true
		}
	}
	c.notifyActivity(f)
	if !sent {
		return fmt.Errorf("no active connections for session %s: %w", f.SessionID, channels.ErrSendFailed)
	}
	return nil
}
