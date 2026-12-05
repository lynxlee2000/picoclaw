package pico

import (
	"sync"
	"time"
)

type messageReceipt struct {
	done     chan struct{}
	accepted bool // Read only after done closes.
	expires  time.Time
}

type messageIDs struct {
	mu       sync.Mutex
	sessions map[string]map[string]*messageReceipt
	sweep    time.Time
}

func (m *messageIDs) reserve(session, id string) (*messageReceipt, bool) {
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
	entry := &messageReceipt{done: make(chan struct{})}
	ids[id] = entry
	return entry, false
}

func (m *messageIDs) finish(session, id string, entry *messageReceipt) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry.accepted {
		entry.expires = time.Now().Add(5 * time.Minute)
	} else {
		delete(m.sessions[session], id)
	}
	close(entry.done)
}
