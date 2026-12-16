package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/commands"
)

func (al *AgentLoop) matchStopCommand(msg bus.InboundMessage, sessionKey string) (string, bool) {
	cmdName, ok := commands.CommandName(msg.Content)
	if !ok || cmdName != "stop" {
		return "", false
	}
	if !al.commandsEnabledForChannel(msg.Channel) {
		return commandsDisabledReply, true
	}

	// This command passed through the same FIFO as chat messages. Any
	// undelivered reservations still in that FIFO follow the command.
	result, err := al.controlSession(context.Background(), sessionKey, "", stopInInbox, nil)
	if err == ErrTurnChanged {
		err = nil
	}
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

	result, err := al.controlSession(context.Background(), sessionKey, "", stopAndKeepProgress, nil)
	if err == ErrTurnChanged {
		return commands.StopResult{}, nil
	}
	return result, err
}

type sessionControlMode uint8

const (
	requireIdle sessionControlMode = iota
	abortAndRollback
	stopAndKeepProgress
	stopInInbox
)

// A user stop preserves work and detaches the inputs pending at that instant.
// Administrative operations hold admission closed through the history change.
func (al *AgentLoop) controlSession(
	ctx context.Context,
	key, turnID string,
	mode sessionControlMode,
	fn func() error,
) (commands.StopResult, error) {
	var result commands.StopResult
	if err := ctx.Err(); err != nil {
		return result, err
	}
	control, err := al.scheduler.pause(key, turnID, mode)
	if err != nil {
		return result, err
	}
	if control.exclusive {
		defer al.scheduler.resume(key)
	}
	result.Stopped = mode != requireIdle && control.busy
	if mode != requireIdle && !control.joinOnly {
		if ts := control.active; ts != nil {
			result.TaskName = ts.snapshot().UserMessage
			if control.cancel != nil {
				control.cancel()
			}
			ts.Finish(true)
		}
		if control.worker != nil {
			control.worker.cancel()
		}
		al.reportWithdrawals(control.cancelled)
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

// Never call a channel while holding the scheduler or turn lock.
func (al *AgentLoop) reportWithdrawals(inputs withdrawnInputs) {
	for dest, ids := range inputs {
		if ch, ok := al.channel(dest.channel).(channels.InputCancellationReporter); ok {
			ch.InputsCancelled(dest.chat, ids)
		}
	}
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
