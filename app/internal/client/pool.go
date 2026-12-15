package client

import (
	"slices"
	"strings"
	"sync"
)

type Entry struct {
	ID     string
	Client *GatewayClient
	Events *EventStream
}

func (e *Entry) Close() {
	if e != nil && e.Events != nil {
		e.Events.Close()
	}
}

type MultiGatewayPool struct {
	mu      sync.Mutex
	entries map[string]*Entry
	closed  bool
}

// Upsert transfers ownership of entry to the pool. Upserting the same pointer
// is a no-op. Replacing a gateway closes its previous stream.
func (p *MultiGatewayPool) Upsert(id string, entry *Entry) {
	if id == "" || entry == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		entry.Close()
		return
	}
	if p.entries == nil {
		p.entries = make(map[string]*Entry)
	}
	if prev := p.entries[id]; prev != entry {
		prev.Close()
		p.entries[id] = entry
	}
}

func (p *MultiGatewayPool) Remove(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.entries[id].Close()
	delete(p.entries, id)
}

func (p *MultiGatewayPool) Get(id string) *Entry {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.entries[id]
}

func (p *MultiGatewayPool) List() []*Entry {
	p.mu.Lock()
	defer p.mu.Unlock()
	ids := make([]string, 0, len(p.entries))
	for id := range p.entries {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, strings.Compare)
	entries := make([]*Entry, 0, len(ids))
	for _, id := range ids {
		entries = append(entries, p.entries[id])
	}
	return entries
}

func (p *MultiGatewayPool) ReconnectAll() {
	for _, entry := range p.List() {
		if entry.Events != nil {
			entry.Events.Reconnect()
		}
	}
}

// EnsureConnected wakes only disconnected event streams so healthy live
// connections are never disrupted on window focus/activation.
func (p *MultiGatewayPool) EnsureConnected() {
	for _, entry := range p.List() {
		if entry.Events != nil && !entry.Events.Connected() {
			entry.Events.Reconnect()
		}
	}
}

func (p *MultiGatewayPool) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, entry := range p.entries {
		entry.Close()
	}
	clear(p.entries)
	p.closed = true
}
