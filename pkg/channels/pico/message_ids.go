package pico

import (
	"slices"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
)

const (
	receiptRetryWindow = 5 * time.Minute
	// A queued interaction can span multiple model calls. Release a lost
	// completion well after the normal transport retry window.
	actionReceiptTimeout = time.Hour
)

type messageReceipt struct {
	surfaceID, revision string             // Only blocking form actions are restored after reconnect.
	finishAfterAck      bool               // protected by messageIDs.mu
	admission           bus.InboundReceipt // immutable after done closes, including duplicate ACKs
	timeout             *time.Timer
	done                chan struct{}
	accepted            bool // Read only after done closes.
	expires             time.Time
	actionPending       bool // Protected by messageIDs.mu, separate from transport acceptance.
	cancelled           bool // Acknowledged by the transport but withdrawn before consumption.
}

type messageIDs struct {
	mu       sync.Mutex
	sessions map[string]map[string]*messageReceipt
	sweep    time.Time
}

func (m *messageIDs) reserve(session, id string, action bool) (*messageReceipt, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions == nil {
		m.sessions = make(map[string]map[string]*messageReceipt)
	}
	now := time.Now()
	if now.After(m.sweep) {
		for session, ids := range m.sessions {
			for id, entry := range ids {
				if !entry.expires.IsZero() && !now.Before(entry.expires) {
					delete(ids, id)
				}
			}
			if len(ids) == 0 {
				delete(m.sessions, session)
			}
		}
		m.sweep = now.Add(time.Minute)
	}
	ids := m.sessions[session]
	if entry := ids[id]; entry != nil {
		if entry.expires.IsZero() || now.Before(entry.expires) {
			return entry, true
		}
		delete(ids, id)
	}
	if ids == nil {
		if len(m.sessions) >= 1024 {
			return nil, false
		}
		ids = make(map[string]*messageReceipt)
		m.sessions[session] = ids
	}
	if len(ids) >= 256 {
		var oldestID string
		var oldest time.Time
		for key, entry := range ids {
			if !entry.expires.IsZero() && (oldest.IsZero() || entry.expires.Before(oldest)) {
				oldestID, oldest = key, entry.expires
			}
		}
		if oldestID == "" {
			return nil, false
		}
		delete(ids, oldestID)
	}
	entry := &messageReceipt{done: make(chan struct{}), actionPending: action}
	ids[id] = entry
	return entry, false
}

func (c *PicoChannel) finishReceipt(session, id string, entry *messageReceipt) {
	m := &c.messageIDs
	m.mu.Lock()
	defer func() {
		close(entry.done)
		finish := entry.accepted && entry.finishAfterAck
		m.mu.Unlock()
		if finish {
			c.finishAction(session, id, entry)
		}
	}()
	if m.sessions[session][id] != entry {
		return
	}
	if !entry.accepted {
		delete(m.sessions[session], id)
	} else if entry.finishAfterAck {
		return
	} else if entry.actionPending {
		entry.timeout = time.AfterFunc(actionReceiptTimeout, func() {
			c.finishAction(session, id, entry)
		})
	} else {
		entry.expires = time.Now().Add(receiptRetryWindow)
	}
}

// Discard timers when a Gateway replaces this channel. In-flight publishers
// still close their own receipt channels, but cannot arm another timer.
func (m *messageIDs) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, session := range m.sessions {
		for _, entry := range session {
			if entry.timeout != nil {
				entry.timeout.Stop()
			}
		}
	}
	m.sessions = nil
	m.sweep = time.Time{}
}

// An acknowledged interaction can outlive the socket and the retry window.
// A late timer must not complete a newer delivery that reused the same ID.
func (m *messageIDs) completeAction(session, id string, expected *messageReceipt) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.sessions[session][id]
	if entry == nil || !entry.actionPending || (expected != nil && entry != expected) {
		return false
	}
	if expected == nil {
		select {
		case <-entry.done:
		default:
			entry.finishAfterAck = true
			return false
		}
	}
	entry.actionPending = false
	if entry.timeout != nil {
		entry.timeout.Stop()
		entry.timeout = nil
	}
	entry.expires = time.Now().Add(receiptRetryWindow)
	return true
}

func (m *messageIDs) bindSurface(entry *messageReceipt, id, revision string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry.surfaceID, entry.revision = id, revision
}
func (m *messageIDs) pendingActions(session string) []string { return m.pendingFor(session, "", "") }
func (m *messageIDs) pendingFor(session, surfaceID, revision string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []string
	for id, entry := range m.sessions[session] {
		if entry.actionPending && (surfaceID == "" || entry.surfaceID == surfaceID && entry.revision == revision) {
			ids = append(ids, id)
		}
	}
	return ids
}

// Reuse the bounded receipt cache for reconnects. A cancellation can
// overtake the ACK, so it must be recorded even while done is still open.
func (m *messageIDs) markCancelled(session string, ids []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, receipt := range m.sessions[session] {
		input, _ := recordIDs(id)
		if slices.Contains(ids, input) {
			receipt.cancelled = true
			if !receipt.expires.IsZero() {
				receipt.expires = time.Now().Add(receiptRetryWindow)
			}
		}
	}
}

func (m *messageIDs) cancelledInputs(session string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	var ids []string
	for id, receipt := range m.sessions[session] {
		if receipt.cancelled && (receipt.expires.IsZero() || now.Before(receipt.expires)) {
			input, _ := recordIDs(id)
			ids = append(ids, input)
		}
	}
	return ids
}
