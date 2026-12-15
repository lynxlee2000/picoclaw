// PicoClaw - Ultra-lightweight personal AI agent

package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/commands"
	"github.com/sipeed/picoclaw/pkg/logger"
)

const activeTurnCommandTimeout = 30 * time.Second

func (al *AgentLoop) isReadOnlyCommand(msg bus.InboundMessage) bool {
	if al.cmdRegistry == nil || msg.Channel == "system" || msg.Context.Interaction != nil {
		return false
	}
	name, ok := commands.CommandName(msg.Content)
	if !ok {
		return false
	}
	def, found := al.cmdRegistry.Lookup(name)
	return found && def.ReadOnly
}

// tryHandleActiveTurnCommand executes registered read-only commands without
// interrupting the turn that currently owns the session. Mutating commands are
// rejected instead of being queued as steering messages.
func (al *AgentLoop) tryHandleActiveTurnCommand(
	ctx context.Context,
	msg bus.InboundMessage,
	sessionKey, agentID string,
) bool {
	cmdName, ok := commands.CommandName(msg.Content)
	if !ok || cmdName == "stop" {
		return false
	}
	if !al.commandsEnabledForChannel(msg.Channel) {
		al.publishActiveTurnCommandReply(ctx, msg, sessionKey, commandsDisabledReply)
		return true
	}
	if al.cmdRegistry == nil {
		return false
	}

	def, found := al.cmdRegistry.Lookup(cmdName)
	if !found {
		// Unknown slash-prefixed text keeps the idle passthrough behavior, so
		// during an active turn it remains a normal steering message.
		return false
	}
	if !def.ReadOnly {
		al.publishActiveTurnCommandReply(
			ctx,
			msg,
			sessionKey,
			fmt.Sprintf(
				"Command /%s is unavailable while a task is running. Use /stop to cancel the current task first.",
				def.Name,
			),
		)
		return true
	}

	al.requests.run(ctx, func(job context.Context) {
		al.runActiveTurnCommand(job, msg, sessionKey, agentID)
	})
	return true
}

func (al *AgentLoop) runActiveTurnCommand(
	ctx context.Context,
	msg bus.InboundMessage,
	sessionKey, agentID string,
) {
	agent := al.viewFor(ctx).agent(agentID)
	if agent == nil {
		al.publishActiveTurnCommandReply(
			ctx,
			msg,
			sessionKey,
			"Command unavailable: no agent is registered for this session.",
		)
		return
	}

	opts := processOptions{
		Dispatch: DispatchRequest{
			SessionKey:     sessionKey,
			InboundContext: cloneInboundContext(&msg.Context),
			UserMessage:    msg.Content,
			Media:          slices.Clone(msg.Media),
			Attachments:    slices.Clone(msg.Attachments),
		},
		SenderDisplayName:   msg.Sender.DisplayName,
		EnableSummary:       false,
		SendResponse:        false,
		AllowInterimPublish: false,
	}

	cmdCtx, cancel := context.WithTimeout(ctx, activeTurnCommandTimeout)
	defer cancel()

	response, handled := al.handleCommand(cmdCtx, msg, agent, &opts)
	if !handled {
		return
	}
	al.publishActiveTurnCommandReply(cmdCtx, msg, sessionKey, response)
}

// publishActiveTurnCommandReply publishes directly to the bus instead of using
// publishResponseIfNeeded, because a running turn may already have sent a
// message through the message tool and must not suppress command output.
func (al *AgentLoop) publishActiveTurnCommandReply(
	ctx context.Context,
	msg bus.InboundMessage,
	sessionKey, response string,
) {
	if strings.TrimSpace(response) == "" {
		return
	}

	out := bus.OutboundMessage{
		Context:    bus.NewOutboundContext(msg.Channel, msg.ChatID, ""),
		SessionKey: sessionKey,
		Content:    response,
	}
	markFinalOutbound(&out)
	if err := al.bus.PublishOutbound(ctx, out); err != nil {
		logger.WarnCF("agent", "Failed to publish active-turn command reply",
			map[string]any{
				"channel":     msg.Channel,
				"chat_id":     msg.ChatID,
				"session_key": sessionKey,
				"error":       err.Error(),
			})
	}
}
