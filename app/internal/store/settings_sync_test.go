package store

import (
	"testing"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestSettingsResyncClearsPreviousAudio(t *testing.T) {
	// Keep a refresh marked in progress so this test covers the event state
	// transition without opening network connections.
	node := &gatewayState{ctx: t.Context(), refreshing: true}
	node.ID = "local"
	s := &AppStore{ctx: t.Context(), nodes: []*gatewayState{node}, activeID: node.ID}
	hello := protocol.EventFrame{Type: "hello", GatewayID: "test", Epoch: "stream", CurrentSeq: 1}
	s.applyEventFrame(node, hello)
	before := s.SettingsState()
	if before.Epoch != 0 {
		t.Fatal("initial hello forced another settings read")
	}
	push := func() {
		s.ApplyControlEvent(node.ID, protocol.ControlEvent{Kind: protocol.AudioModelEvent, Payload: []byte(`{"model":"test","status":"downloading","progress":0.4}`)})
		if s.SettingsState().Audio == nil {
			t.Fatal("lost audio event")
		}
	}
	push()
	hello.CurrentSeq++
	s.applyEventFrame(node, hello)
	reconnect := s.SettingsState()
	if reconnect.Audio != nil || reconnect.Epoch <= before.Epoch {
		t.Fatal("reconnect kept pre-disconnect data")
	}
	resync := hello
	resync.Type = "resync_required"
	s.applyEventFrame(node, resync)
	if s.SettingsState().Epoch != reconnect.Epoch {
		t.Fatal("duplicate resync caused two refreshes")
	}
	push()
	resync.CurrentSeq++
	s.applyEventFrame(node, resync)
	after := s.SettingsState()
	if after.Audio != nil || after.Epoch <= reconnect.Epoch {
		t.Fatal("standalone resync did not invalidate old data")
	}
}
