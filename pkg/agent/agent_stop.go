package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/commands"
)

func (al *AgentLoop) tryHandleStopCommand(
	ctx context.Context,
	msg bus.InboundMessage,
	sessionKey string,
) bool {
	reply, handled := al.matchStopCommand(msg, sessionKey)
	if !handled {
		return false
	}
	al.deliverStopCommandReply(ctx, msg, sessionKey, reply)
	return true
}

func (al *AgentLoop) matchStopCommand(msg bus.InboundMessage, sessionKey string) (string, bool) {
	cmdName, ok := commands.CommandName(msg.Content)
	if !ok || cmdName != "stop" {
		return "", false
	}
	if !al.commandsEnabledForChannel(msg.Channel) {
		return commandsDisabledReply, true
	}

	result, err := al.stopActiveTurnForSession(sessionKey)
	reply := commands.FormatStopReply(result)
	if err != nil {
		reply = "Failed to stop task: " + err.Error()
	}
	al.resetMessageToolRound(sessionKey)
	return reply, true
}

func (al *AgentLoop) deliverStopCommandReply(
	ctx context.Context,
	msg bus.InboundMessage,
	sessionKey, reply string,
) {
	if !al.commandsEnabledForChannel(msg.Channel) {
		al.publishActiveTurnCommandReply(ctx, msg, sessionKey, reply)
		return
	}
	if manager := al.getChannelManager(); manager != nil {
		manager.InvokeTypingStop(msg.Channel, msg.ChatID)
	}
	al.PublishResponseForInbound(ctx, &msg.Context, msg.Channel, msg.ChatID, sessionKey, reply)
}

func (al *AgentLoop) stopActiveTurnForSession(sessionKey string) (commands.StopResult, error) {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return commands.StopResult{}, fmt.Errorf("session key is required")
	}

	return al.controlSession(context.Background(), sessionKey, true, nil)
}

// A command requests cancellation and returns immediately. Administrative
// operations additionally wait for the owner and run while admission is closed.
// Both detach exactly the inputs present when cancellation was requested.
func (al *AgentLoop) controlSession(
	ctx context.Context,
	key string,
	force bool,
	fn func() error,
) (commands.StopResult, error) {
	var result commands.StopResult
	if err := ctx.Err(); err != nil {
		return result, err
	}
	control, err := al.scheduler.pause(key, force)
	if err != nil {
		return result, err
	}
	defer al.scheduler.resume(key)
	if force {
		result.Stopped = control.busy
		if ts := control.active; ts != nil {
			result.TaskName = ts.snapshot().UserMessage
			ts.abort()
		}
		if control.worker != nil {
			control.worker.cancel()
		}
		for _, req := range control.waiting {
			al.retireRequest(req.msg)
			al.requests.release(req.ctx)
		}
		if al.killMovedExecSessions(key) > 0 {
			result.Stopped = true
		}
		al.clearPendingSkills(key)
	}
	if fn == nil {
		return result, nil
	}
	if err = control.wait(ctx); err != nil {
		return result, err
	}
	return result, fn()
}

// killMovedExecSessions stops foreground exec commands that were moved to a
// background session by steering. They are not tied to the turn context, so
// /stop must terminate them explicitly. Explicit background jobs are untouched.
func (al *AgentLoop) killMovedExecSessions(sessionKey string) int {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return 0
	}
	agent := al.agentForSession(sessionKey)
	if ts := al.getActiveTurnState(sessionKey); ts != nil && ts.agent != nil {
		agent = ts.agent
	}
	if agent == nil {
		return 0
	}
	tool, ok := agent.Tools.Get("exec")
	if !ok {
		return 0
	}
	killer, ok := tool.(interface {
		KillMovedSessionsForSession(sessionKey string) int
	})
	if !ok {
		return 0
	}
	return killer.KillMovedSessionsForSession(sessionKey)
}

func (al *AgentLoop) resetMessageToolRound(sessionKey string) {
	if strings.TrimSpace(sessionKey) == "" {
		return
	}
	agent := al.agentForSession(sessionKey)
	if agent == nil {
		if registry := al.GetRegistry(); registry != nil {
			agent = registry.GetDefaultAgent()
		}
	}
	if agent == nil || agent.Tools == nil {
		return
	}
	if tool, ok := agent.Tools.Get("message"); ok {
		if resetter, ok := tool.(interface{ ResetSentInRound(sessionKey string) }); ok {
			resetter.ResetSentInRound(sessionKey)
		}
	}
}

// HardAbort signals a running turn and its descendants. The turn restores
// its own session once its last write has finished. Call HardAbortAndWait
// when the caller also needs to observe completed rollback.
func (al *AgentLoop) HardAbort(key string) error {
	ts := al.getActiveTurnState(key)
	if ts == nil {
		return fmt.Errorf("no active turn state found for session %s", key)
	}
	ts.abort()
	return nil
}

func (ts *turnState) abort() {
	ts.requestHardAbort()
	ts.Finish(true)
}
