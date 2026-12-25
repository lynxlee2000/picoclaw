// PicoClaw - Ultra-lightweight personal AI agent

package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/constants"
	runtimeevents "github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/routing"
	"github.com/sipeed/picoclaw/pkg/session"
	"github.com/sipeed/picoclaw/pkg/utils"
)

func (al *AgentLoop) ProcessDirect(
	ctx context.Context,
	content, sessionKey string,
) (string, error) {
	return al.ProcessDirectWithChannel(ctx, content, sessionKey, "cli", "direct")
}

func (al *AgentLoop) ProcessDirectWithChannel(
	ctx context.Context,
	content, sessionKey, channel, chatID string,
) (string, error) {
	al.waitPlugins(ctx)
	if err := al.ensureHooksInitialized(ctx); err != nil {
		return "", err
	}
	if err := al.ensureMCPInitialized(ctx); err != nil {
		al.warnMCPInitFailure(err)
	}

	senderID := "direct"
	if strings.HasPrefix(sessionKey, cronSessionKeyPrefix) {
		senderID = "cron"
	}

	msg := bus.InboundMessage{
		Context: bus.InboundContext{
			Channel:  channel,
			ChatID:   chatID,
			ChatType: "direct",
			SenderID: senderID,
		},
		Content:    content,
		SessionKey: sessionKey,
	}

	return al.processMessage(ctx, msg)
}

// ProcessHeartbeat runs an independent request without session history.
func (al *AgentLoop) ProcessHeartbeat(
	ctx context.Context,
	content, channel, chatID string,
) (string, error) {
	al.waitPlugins(ctx)
	if err := al.ensureHooksInitialized(ctx); err != nil {
		return "", err
	}
	if err := al.ensureMCPInitialized(ctx); err != nil {
		al.warnMCPInitFailure(err)
	}

	ctx, release, err := al.requests.enter(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	agent := runtimeFrom(ctx).agent("")
	if agent == nil {
		return "", fmt.Errorf("no default agent for heartbeat")
	}
	dispatch := DispatchRequest{
		SessionKey:  "heartbeat",
		UserMessage: content,
	}
	if channel != "" || chatID != "" {
		dispatch.InboundContext = &bus.InboundContext{
			Channel:  channel,
			ChatID:   chatID,
			ChatType: "direct",
			SenderID: "heartbeat",
		}
	}
	return al.runAgentLoop(ctx, agent, processOptions{
		Dispatch:             dispatch,
		DefaultResponse:      "",
		EnableSummary:        false,
		SendResponse:         false,
		SuppressToolFeedback: true,
		NoHistory:            true, // Don't load session history for heartbeat
		TokenBudgetExempt:    true, // Heartbeats have no user sender to charge
	})
}

func (al *AgentLoop) prepareInboundMessageForAgent(
	ctx context.Context,
	msg bus.InboundMessage,
) bus.InboundMessage {
	hasAudioAnnotation := audioAnnotationRe.MatchString(msg.Content)
	if al.hasAudioInput(msg) {
		if msg.Context.Raw == nil {
			msg.Context.Raw = make(map[string]string, 1)
		}
		msg.Context.Raw[metadataKeyInputAudio] = "true"
	}

	msg, hadAudio := al.transcribeAudioInMessage(ctx, msg)

	// For audio messages the channel deferred the placeholder until after
	// transcription (it skips it when the content matches audioAnnotationRe, see
	// channels.BaseChannel.HandleMessageWithContext). Send it now whenever that
	// same annotation was present, also when transcription could not run or
	// failed, so an audio message always produces visible feedback instead of
	// appearing silently lost.
	if manager := al.getChannelManager(); (hadAudio || hasAudioAnnotation) && manager != nil {
		manager.SendPlaceholder(ctx, msg.Channel, msg.ChatID)
	}

	return msg
}

// messageRoute is resolved once, before scheduling or media preparation.
// A delayed worker never resolves a second session from newer config.
type messageRoute struct {
	agent      *AgentInstance
	route      routing.ResolvedRoute
	allocation session.Allocation
}

func (v *runtimeView) resolve(msg bus.InboundMessage) *messageRoute {
	if msg.Channel == "system" {
		return nil
	}
	inbound := normalizedInboundContext(msg)
	route := v.registry.ResolveRoute(inbound)
	agent := v.agent(route.AgentID)
	if agent == nil {
		return nil
	}
	allocation := allocateSession(v.registry.cfg, route, msg)
	return &messageRoute{agent, route, allocation}
}

func (al *AgentLoop) processMessage(ctx context.Context, msg bus.InboundMessage) (string, error) {
	ctx, release, err := al.requests.enter(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	msg = bus.NormalizeInboundMessage(msg)
	target := runtimeFrom(ctx).resolve(msg)
	if target != nil {
		if claimed, err := al.claimInput(ctx, target.allocation.SessionKey, target.agent, msg); err != nil || !claimed {
			return "", err
		}
	}
	return al.processPreparedMessage(ctx, al.prepareInboundMessageForAgent(ctx, msg), target)
}

func (al *AgentLoop) processPreparedMessage(
	ctx context.Context,
	msg bus.InboundMessage,
	target *messageRoute,
) (string, error) {
	// Add message preview to log (show full content for error messages)
	var logContent string
	if msg.Context.Interaction != nil {
		logContent = "[surface interaction]"
	} else if strings.Contains(msg.Content, "Error:") || strings.Contains(msg.Content, "error") {
		logContent = msg.Content // Full content for errors
	} else {
		logContent = utils.Truncate(msg.Content, 80)
	}
	logger.InfoCF(
		"agent",
		fmt.Sprintf("Processing message from %s:%s: %s", msg.Channel, msg.SenderID, logContent),
		map[string]any{
			"channel":     msg.Channel,
			"chat_id":     msg.ChatID,
			"sender_id":   msg.SenderID,
			"session_key": msg.SessionKey,
		},
	)

	// Route system messages to processSystemMessage
	if msg.Channel == "system" {
		return al.processSystemMessage(ctx, msg)
	}

	if target == nil {
		return "", fmt.Errorf("no agent available for route")
	}
	agent, route, allocation := target.agent, target.route, target.allocation
	sessionKey := allocation.SessionKey

	// Reset message-tool state for this round so we don't skip publishing due to a previous round.
	if tool, ok := agent.Tools.Get("message"); ok {
		if resetter, ok := tool.(interface{ ResetSentInRound(sessionKey string) }); ok {
			resetter.ResetSentInRound(sessionKey)
		}
	}

	logger.InfoCF("agent", "Routed message",
		map[string]any{
			"agent_id":           agent.ID,
			"scope_key":          sessionKey,
			"session_key":        sessionKey,
			"matched_by":         route.MatchedBy,
			"route_agent":        route.AgentID,
			"route_channel":      route.Channel,
			"route_main_session": allocation.MainSessionKey,
		})

	opts := processOptions{
		Dispatch: DispatchRequest{
			SessionKey:     sessionKey,
			SessionAliases: buildSessionAliases(sessionKey, append(allocation.SessionAliases, msg.SessionKey)...),
			InboundContext: cloneInboundContext(&msg.Context),
			RouteResult:    cloneResolvedRoute(&route),
			SessionScope:   session.CloneScope(&allocation.Scope),
			UserMessage:    msg.Content,
			Media:          slices.Clone(msg.Media),
			Attachments:    slices.Clone(msg.Attachments),
		},
		SenderDisplayName:   msg.Sender.DisplayName,
		DefaultResponse:     defaultResponse,
		EnableSummary:       true,
		SendResponse:        false,
		AllowInterimPublish: true,
		JoinSubTurns:        msg.Channel == "cli",
	}
	var err error
	opts, err = al.turnOptions(ctx, opts)
	if err != nil {
		return "", err
	}

	if isAppCall(msg) {
		al.handleAppCall(ctx, agent, msg, opts)
		return "", nil
	}
	// context-dependent commands check their own Runtime fields and report
	// "unavailable" when the required capability is nil.
	if response, handled := al.handleCommand(ctx, msg, agent, &opts); handled {
		return response, nil
	}

	if pending := al.takePendingSkills(opts.Dispatch.SessionKey); len(pending) > 0 {
		opts.ForcedSkills = append(opts.ForcedSkills, pending...)
		logger.InfoCF("agent", "Applying pending skill override",
			map[string]any{
				"session_key": opts.Dispatch.SessionKey,
				"skills":      strings.Join(pending, ","),
			})
	}

	if notice, exceeded := al.tokenBudgetBlockedNotice(
		opts.Dispatch.SessionKey,
		opts.Dispatch.Channel(),
		opts.Dispatch.SenderID(),
	); notice != "" {
		meta := HookMeta{
			AgentID:    agent.ID,
			SessionKey: opts.Dispatch.SessionKey,
			Source:     "token_budget",
			turnContext: newTurnContext(
				opts.Dispatch.InboundContext,
				opts.Dispatch.RouteResult,
				opts.Dispatch.SessionScope,
			),
		}
		for _, payload := range exceeded {
			al.emitEvent(runtimeevents.KindAgentTokenBudgetExceeded, meta, payload)
		}
		return notice, nil
	}

	// The surface may have changed while this input waited in the session queue.
	if in := opts.Dispatch.InboundContext; in != nil && in.AppContext != nil {
		a := in.AppContext
		current := false
		if handler, ok := al.channel(msg.Channel).(channels.InteractionHandler); ok {
			current, err = handler.InteractionCurrent(ctx, msg.ChatID, bus.Interaction{TargetID: a.TargetID, SurfaceID: a.SurfaceID, Revision: a.Revision})
		}
		if err != nil || !current {
			in.AppContext = nil
		}
	}
	if opts.Dispatch.Interaction() == nil {
		// Agent Plugins 1.1.0 §7.3.4: SessionStart must fire before the first
		// UserPromptSubmit on a new root session.
		isNewSession := true
		if opts.NoHistory {
			isNewSession = len(opts.SeedHistory) == 0
		} else if agent != nil && agent.Sessions != nil {
			hist, _ := agent.Sessions.GetHistory(ctx, opts.Dispatch.SessionKey)
			sum, _ := agent.Sessions.GetSummary(ctx, opts.Dispatch.SessionKey)
			isNewSession = len(hist) == 0 && sum == ""
		}
		sessionStartedHere := false
		if isNewSession {
			var ssCtx []string
			ssCtx, sessionStartedHere = al.runPortableSessionStartForAgent(ctx, agent, opts.Dispatch.SessionKey)
			if len(ssCtx) > 0 {
				opts.PortableHookContext = append(opts.PortableHookContext, ssCtx...)
			}
		}
		hookCtx, denied, denyReason := al.runPortableUserPromptSubmit(ctx, agent, opts.Dispatch.SessionKey, opts.Dispatch.UserMessage)
		if denied {
			if agent != nil {
				if opts.NoHistory {
					al.portableHooks.deleteSession(agent.ID, opts.Dispatch.SessionKey)
				} else if sessionStartedHere {
					al.portableHooks.rollbackSessionStarted(agent.ID, opts.Dispatch.SessionKey)
				}
			}
			return "Request denied by plugin hook: " + denyReason, nil
		}
		if len(hookCtx) > 0 {
			opts.PortableHookContext = append(opts.PortableHookContext, hookCtx...)
		}
	}
	return al.runPreparedTurn(ctx, agent, opts)
}

func allocateSession(cfg *config.Config, route routing.ResolvedRoute, msg bus.InboundMessage) session.Allocation {
	inbound := normalizedInboundContext(msg)
	allocation := session.AllocateRouteSession(session.AllocationInput{
		AgentID: route.AgentID, Context: inbound, SessionPolicy: route.SessionPolicy,
	})
	if cfg != nil {
		allocation.Scope.SetTransport(cfg.Channels.TypeOf(inbound.Channel))
	}
	key := effectiveSessionKey(cfg, inbound, msg.SessionKey)
	allocation.SessionKey = resolveScopeKey(allocation.SessionKey, key)
	return allocation
}

// systemOrigin splits the "channel:chat_id" a system producer puts in ChatID.
func systemOrigin(chatID string) (channel, id string) {
	if idx := strings.Index(chatID, ":"); idx > 0 {
		return chatID[:idx], chatID[idx+1:]
	}
	return "cli", chatID
}

// systemMessageText is how a system notice reads in the conversation.
func systemMessageText(msg bus.InboundMessage) string {
	return fmt.Sprintf("[System: %s] %s", msg.SenderID, msg.Content)
}

func (al *AgentLoop) processSystemMessage(
	ctx context.Context,
	msg bus.InboundMessage,
) (string, error) {
	if msg.Channel != "system" {
		return "", fmt.Errorf(
			"processSystemMessage called with non-system message channel: %s",
			msg.Channel,
		)
	}

	logger.InfoCF("agent", "Processing system message",
		map[string]any{
			"sender_id": msg.SenderID,
			"chat_id":   msg.ChatID,
		})

	originChannel, originChatID := systemOrigin(msg.ChatID)

	// Extract subagent result from message content
	// Format: "Task 'label' completed.\n\nResult:\n<actual content>"
	content := msg.Content
	if idx := strings.Index(content, "Result:\n"); idx >= 0 {
		content = content[idx+8:] // Extract just the result part
	}

	// Skip internal channels - only log, don't send to user
	if constants.IsInternalChannel(originChannel) {
		logger.InfoCF("agent", "Subagent completed (internal channel)",
			map[string]any{
				"sender_id":   msg.SenderID,
				"content_len": len(content),
				"channel":     originChannel,
			})
		return "", nil
	}

	ctx, release, err := al.requests.enter(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	view := runtimeFrom(ctx)
	agent := view.agent("")
	if agent == nil {
		return "", fmt.Errorf("no default agent for system message")
	}

	// Continue the conversation that produced the system event when the
	// producer supplied an explicit session key. Only fall back to the agent
	// main session when the event has no originating conversation (heartbeat,
	// legacy producers, external system events).
	if agentID := strings.TrimSpace(msg.AgentID); agentID != "" {
		if originAgent, ok := view.agents[routing.NormalizeAgentID(agentID)]; ok {
			agent = originAgent
		}
	}
	sessionKey := strings.TrimSpace(msg.SessionKey)
	if !session.IsExplicitSessionKey(sessionKey) {
		sessionKey = session.BuildMainSessionKey(agent.ID)
	} else if originAgentID := session.ResolveAgentID(agent.Sessions, sessionKey); originAgentID != "" {
		if originAgent, ok := view.agents[routing.NormalizeAgentID(originAgentID)]; ok {
			agent = originAgent
		}
	}
	dispatch := DispatchRequest{
		SessionKey:  sessionKey,
		UserMessage: systemMessageText(msg),
	}
	if originChannel != "" || originChatID != "" {
		dispatch.InboundContext = &bus.InboundContext{
			Channel:  originChannel,
			ChatID:   originChatID,
			ChatType: "direct",
			SenderID: msg.SenderID,
		}
	}

	return al.runAgentLoop(ctx, agent, processOptions{
		Dispatch:        dispatch,
		DefaultResponse: "Background task completed.",
		EnableSummary:   false,
		SendResponse:    true,
	})
}

func (al *AgentLoop) processMessageSync(ctx context.Context, msg bus.InboundMessage) {
	if manager := al.getChannelManager(); manager != nil {
		defer manager.InvokeTypingStop(msg.Channel, msg.ChatID)
	}

	var delivery turnDelivery
	defer delivery.close()
	ctx = context.WithValue(ctx, turnDeliveryKey{}, &delivery)
	response, err := al.processMessage(ctx, msg)
	if delivery.replyID != "" {
		msg.Context.ReplyRecordID = delivery.replyID
	}
	al.publishResponseOrError(ctx, &msg.Context, msg.Channel, msg.ChatID, msg.SessionKey, response, err)
}
