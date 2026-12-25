package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/session"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

var ErrSessionBusy = errors.New("session has an active turn")
var ErrTurnChanged = errors.New("the requested turn is no longer active")

func (al *AgentLoop) resolveSession(
	ctx context.Context,
	msg bus.InboundMessage,
) (*AgentInstance, session.Allocation, error) {
	msg = bus.NormalizeInboundMessage(msg)
	msg.SessionKey = ""
	target := al.viewFor(ctx).resolve(msg)
	if target == nil {
		return nil, session.Allocation{}, errors.New("no agent available for route")
	}
	return target.agent, target.allocation, nil
}

func (al *AgentLoop) SessionFor(msg bus.InboundMessage) (string, json.RawMessage, error) {
	_, allocation, err := al.resolveSession(context.Background(), msg)
	if err != nil {
		return "", nil, err
	}
	scope, err := json.Marshal(allocation.Scope)
	return allocation.SessionKey, scope, err
}

// RequestSeen lets the transport discard a replay before materializing
// attachments or validating a surface that the first request already changed.
func (al *AgentLoop) RequestSeen(ctx context.Context, msg bus.InboundMessage) (bool, error) {
	ctx, release, err := al.requests.enter(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	a, allocation, err := al.resolveSession(ctx, msg)
	if err != nil {
		return false, err
	}
	store, err := al.requestStore(ctx, a, msg)
	if err != nil || store == nil {
		return false, err
	}
	return store.RequestSeen(ctx, allocation.SessionKey, msg.Context.UserRecordID)
}

func (al *AgentLoop) requestStore(
	ctx context.Context,
	a *AgentInstance,
	msg bus.InboundMessage,
) (session.RequestStore, error) {
	if msg.Context.UserRecordID == "" || a == nil {
		return nil, nil
	}
	opts, err := al.turnOptions(ctx, processOptions{})
	if err != nil || opts.NoHistory {
		return nil, err
	}
	store, _ := a.Sessions.(session.RequestStore)
	return store, nil
}

// Only a worker that owns the session may start side effects. The socket's
// preflight can race a second connection or a channel restart.
func (al *AgentLoop) claimInput(
	ctx context.Context,
	key string,
	a *AgentInstance,
	msg bus.InboundMessage,
) (bool, error) {
	store, err := al.requestStore(ctx, a, msg)
	if err != nil || store == nil {
		return err == nil, err
	}
	return store.ClaimRequest(ctx, key, msg.Context.UserRecordID)
}

// PresentSession resolves the same session as inbound chat before committing
// one delivery. The channel never selects a filesystem name or another agent.
func (al *AgentLoop) PresentSession(
	ctx context.Context,
	msg bus.InboundMessage,
	out *transcript.Output,
) (transcript.Commit, error) {
	ctx, release, err := al.requests.enter(ctx)
	if err != nil {
		return transcript.Commit{}, err
	}
	defer release()
	opts, err := al.turnOptions(ctx, processOptions{})
	if err != nil {
		return transcript.Commit{}, err
	}
	if ts := turnStateFromContext(ctx); opts.NoHistory || ts != nil && ts.opts.NoHistory {
		if out == nil {
			return transcript.Commit{}, nil
		}
		return transcript.Commit{}, errors.New("session presentation requires history")
	}
	agent, allocation, err := al.resolveSession(ctx, msg)
	if err != nil {
		return transcript.Commit{}, err
	}
	store, ok := agent.Sessions.(session.PresentationStore)
	if !ok {
		return transcript.Commit{}, errors.New("session presentation unavailable")
	}
	scope, err := json.Marshal(allocation.Scope)
	if err != nil {
		return transcript.Commit{}, err
	}
	return store.Present(ctx, allocation.SessionKey, scope, out)
}

func (al *AgentLoop) refreshSessionView(ctx context.Context, channel, chatID string) {
	if view, ok := al.channel(channel).(channels.SessionViewCapable); ok && chatID != "" {
		view.RefreshSessionView(ctx, chatID)
	}
}

func (al *AgentLoop) withIdleSession(ctx context.Context, key string, force bool, fn func() error) error {
	mode := requireIdle
	if force {
		mode = abortAndRollback
	}
	_, err := al.controlSession(ctx, key, "", mode, fn)
	return err
}

// HardAbortAndWait waits for the turn to stop writing before returning.
func (al *AgentLoop) HardAbortAndWait(ctx context.Context, key string) error {
	_, err := al.controlSession(ctx, key, "", abortAndRollback, func() error { return nil })
	return err
}

// StopTurnAndWait cancels the current execution and waits until its progress
// is available to the next prompt. An optional turnID guards against stale stops.
func (al *AgentLoop) StopTurnAndWait(ctx context.Context, key, turnID string) error {
	_, err := al.controlSession(ctx, key, turnID, stopAndKeepProgress, func() error { return nil })
	return err
}

type sessionDeleter interface {
	GetSessionScope(key string) *session.SessionScope
	DeleteSession(key string) error
}

func (al *AgentLoop) clearSessionEphemeralState(agent *AgentInstance, key string) {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return
	}
	al.voiceModes.Delete(trimmed)
	al.pendingSkills.Delete(trimmed)
	if agent == nil {
		agent = al.agentForSession(trimmed)
	}
	if agent == nil {
		al.portableHooks.resetSession("", trimmed)
		return
	}
	al.portableHooks.resetSession(agent.ID, trimmed)
	sessionKey := sessionModelKey{agentID: agent.ID, sessionKey: trimmed}
	al.clearSessionModelOverride(sessionKey)
	al.clearSessionThinkingOverride(sessionKey)
	al.clearUsageAnchor(agent.ID, trimmed)
	forgetSeenReads(agent, trimmed)
	if agent.Tools != nil {
		if tool, ok := agent.Tools.Get("todo"); ok {
			if clearable, ok := tool.(interface {
				ClearSession(agentID, sessionKey string)
			}); ok {
				clearable.ClearSession(agent.ID, trimmed)
			}
		}
		if tool, ok := agent.Tools.Get("exec"); ok {
			if clearable, ok := tool.(interface {
				ClearSession(agentID, sessionKey string)
			}); ok {
				clearable.ClearSession(agent.ID, trimmed)
			}
		}
	}
	if agent.ContextBuilder != nil {
		agent.ContextBuilder.ForgetMemorySnapshot(trimmed)
	}
}

func (al *AgentLoop) DeleteSession(ctx context.Context, store sessionDeleter, key string, force bool) error {
	return al.withIdleSession(ctx, key, force, func() error {
		scope := store.GetSessionScope(key)
		owner := al.agentForSession(key)
		if al.contextManager != nil {
			if err := al.contextManager.Clear(ctx, key); err != nil {
				return err
			}
		}
		if err := store.DeleteSession(key); err != nil {
			return err
		}
		al.clearSessionEphemeralState(owner, key)
		al.clearSessionOverridesForSession(key)
		al.clearUsageAnchorsForSession(key)
		if owner != nil {
			al.portableHooks.resetOtherAgentSessions(owner.ID, key)
		}
		if scope != nil {
			al.refreshSessionView(ctx, scope.Channel, scope.ChatID())
		}
		return nil
	})
}
