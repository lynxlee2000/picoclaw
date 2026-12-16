package controlapi

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/sipeed/picoclaw/pkg/agent"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/events"
)

func TestControlEventsProjectBeforeReplay(t *testing.T) {
	const private = "private form value"
	b := &eventBroker{ring: make([][]byte, 3)}
	for _, event := range []events.Event{
		{Kind: events.KindAgentTurnStart, Payload: agent.TurnStartPayload{UserMessage: private}},
		{Kind: events.KindAgentTurnEnd, Payload: agent.TurnEndPayload{UserMessage: private, FinalContent: private, Workspace: private, Status: agent.TurnEndStatusCompleted}},
		{Kind: events.KindAgentSteeringInjected, Payload: agent.SteeringInjectedPayload{TurnID: "input:origin", InitialCount: 1, MessageIDs: []string{"one", "two"}, Count: 2}},
	} {
		if err := b.accept(t.Context(), event); err != nil {
			t.Fatal(err)
		}
	}
	for _, encoded := range b.ring {
		if bytes.Contains(encoded, []byte(private)) {
			t.Fatalf("private data in replay: %s", encoded)
		}
	}
	var frame protocol.EventFrame
	if err := json.Unmarshal(
		b.ring[2],
		&frame,
	); err != nil || frame.Event == nil ||
		frame.Event.Kind != protocol.SteeringInjectedEvent {
		t.Fatalf("steering frame: %s, %v", b.ring[2], err)
	}
	var p protocol.SteeringInjected
	if err := json.Unmarshal(
		frame.Event.Payload,
		&p,
	); err != nil || p.Count != 2 || p.TurnID != "input:origin" || p.InitialCount != 1 ||
		!slices.Equal(p.MessageIDs, []string{"one", "two"}) {
		t.Fatalf("unexpected steering payload %s", frame.Event.Payload)
	}
}
