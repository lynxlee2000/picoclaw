package agent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/identity"
	"github.com/sipeed/picoclaw/pkg/session"
)

var ErrSessionBusy = errors.New("session has an active turn")

func (al *AgentLoop) PicoSession(id string) (string, json.RawMessage, error) {
	msg := bus.NormalizeInboundMessage(bus.InboundMessage{
		Context: bus.InboundContext{Channel: "pico", ChatID: "pico:" + id, ChatType: "direct", SenderID: "pico-user"},
		Sender:  bus.SenderInfo{Platform: "pico", PlatformID: "pico-user", CanonicalID: identity.BuildCanonicalID("pico", "pico-user")},
	})
	route, _, err := al.resolveMessageRoute(msg)
	if err != nil {
		return "", nil, err
	}
	allocation := al.allocateRouteSession(route, msg)
	scope, err := json.Marshal(allocation.Scope)
	return allocation.SessionKey, scope, err
}

// HardAbortAndWait waits for the turn to stop writing before returning.
func (al *AgentLoop) HardAbortAndWait(ctx context.Context, key string) error {
	ts := al.getActiveTurnState(key)
	if ts == nil {
		return nil
	}
	if err := al.HardAbort(key); err != nil {
		return err
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for al.getActiveTurnState(key) == ts {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	return nil
}

func (al *AgentLoop) DeleteSession(ctx context.Context, store *session.JSONLBackend, key string, force bool) error {
	if force {
		if err := al.HardAbortAndWait(ctx, key); err != nil {
			return err
		}
	}
	claim := &turnState{turnID: makePendingTurnID(key, al.turnSeq.Add(1)), phase: TurnPhaseSetup}
	if _, exists := al.activeTurnStates.LoadOrStore(key, claim); exists {
		return ErrSessionBusy
	}
	defer al.activeTurnStates.CompareAndDelete(key, claim)
	if al.contextManager != nil {
		if err := al.contextManager.Clear(ctx, key); err != nil {
			return err
		}
	}
	return store.DeleteSession(key)
}
