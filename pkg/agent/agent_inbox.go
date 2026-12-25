package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/session"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

func (al *AgentLoop) interactionHandler(msg bus.InboundMessage) channels.InteractionHandler {
	if msg.Context.Interaction == nil {
		return nil
	}
	handler, _ := al.channel(msg.Channel).(channels.InteractionHandler)
	return handler
}

func (al *AgentLoop) retireRequest(msg bus.InboundMessage) {
	if isAppCall(msg) {
		al.replyApp(msg, nil)
	}
	if handler := al.interactionHandler(msg); handler != nil {
		handler.FinishInteraction(msg.ChatID, msg.MessageID)
	}
}

// Transport acceptance precedes scheduler admission. If admission fails,
// return the input to its original chat, even if a reload changed the route.
func (al *AgentLoop) rejectRequest(msg bus.InboundMessage) {
	al.retireRequest(msg)
	if msg.Context.Interaction == nil && msg.Context.UserRecordID != "" {
		if ch, ok := al.channel(msg.Channel).(channels.InputCancellationReporter); ok {
			ch.InputsCancelled(msg.ChatID, []string{msg.Context.UserRecordID})
		}
	}
}

func (al *AgentLoop) receiveTurns(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer al.scheduler.drain(false)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case <-al.stopCh:
			return
		case msg, ok := <-al.bus.InboundChan():
			if !ok {
				return
			}
			al.acceptRequest(ctx, msg)
		}
	}
}

func (al *AgentLoop) acceptRequest(ctx context.Context, msg bus.InboundMessage) {
	if msg.Reservation != nil {
		defer msg.Reservation.Release()
	}
	if msg.Context.Interaction == nil {
		if origin, reply, handled := al.matchExecApproval(msg); handled {
			if reply != "" {
				go al.sendExecApprovalReply(ctx, origin, reply)
			}
			return
		}
	}
	ctx, release, err := al.requests.enter(ctx)
	if err != nil {
		al.rejectRequest(msg)
		return
	}
	defer release()
	target := routeForInput(runtimeFrom(ctx), msg)
	key, agentID := msg.SessionKey, msg.AgentID
	if target != nil {
		key, agentID = target.allocation.SessionKey, target.agent.ID
	} else if msg.Reservation != nil || isAppCall(msg) {
		// The route vanished during reload. Do not bypass the reservation
		// and dispatch this identified input as an unrelated direct request.
		al.rejectRequest(msg)
		return
	} else if msg.Channel != "system" || !session.IsExplicitSessionKey(key) {
		al.requests.retain(ctx)
		go func() {
			defer al.requests.release(ctx)
			defer al.retireRequest(msg)
			al.processMessageSync(ctx, msg)
		}()
		return
	}
	// Control commands never compete for a queue position or a worker slot,
	// and outbound reply delivery stays off the single bus admission goroutine.
	if msg.Context.Interaction == nil && msg.Channel != "system" {
		if reply, handled := al.matchStopCommand(msg, key); handled {
			al.requests.retain(ctx)
			go func() {
				defer al.requests.release(ctx)
				al.deliverStopCommandReply(ctx, msg, key, reply)
			}()
			return
		}
	}
	if notice := al.enqueue(key, agentID, sessionRequest{ctx: ctx, msg: msg, target: target}); notice != "" {
		al.rejectRequest(msg)
		if isAppCall(msg) {
			return
		}
		al.requests.retain(ctx)
		go func() {
			defer al.requests.release(ctx)
			al.publishActiveTurnCommandReply(ctx, msg, key, notice)
		}()
	}
}

// The scheduler decides whether to deliver a reply or immediately run a
// queued continuation. Keep the run open until that decision and the actual
// send have completed. This slot is owned only by the root session goroutine.
type (
	turnDeliveryKey struct{}
	turnDelivery    struct {
		finish  func()
		replyID string
	}
)

func (d *turnDelivery) close() {
	finish := d.finish
	*d = turnDelivery{}
	if finish != nil {
		finish()
	}
}

// The delivery context is the one used to persist this particular answer.
type sessionReply struct {
	content string
	origin  *bus.InboundContext
}

// runSession owns one request and all its continuations. While a slow input
// is still preparing, publish the completed answer and give up the model slot.
// A ready follow-up instead supersedes the intermediate answer.
func (al *AgentLoop) runSession(key string, w *sessionWorker, req sessionRequest, afterDirect <-chan struct{}) {
	defer al.requests.release(req.ctx)
	msg := req.msg
	defer al.finishSession(key, w)
	ctx := w.turnContext()
	channel, chatID := msg.Channel, msg.ChatID
	if channel == "system" {
		channel, chatID = systemOrigin(chatID)
	}
	initial := afterDirect == nil
	if initial {
		if handler := al.interactionHandler(msg); handler != nil {
			defer handler.FinishInteraction(msg.ChatID, msg.MessageID)
		}
	} else {
		select {
		case <-afterDirect:
		case <-ctx.Done():
			return
		}
	}
	if manager := al.getChannelManager(); manager != nil {
		defer manager.InvokeTypingStop(msg.Channel, msg.ChatID)
	}
	var delivery turnDelivery
	defer delivery.close()
	ctx = context.WithValue(ctx, turnDeliveryKey{}, &delivery)
	var reply sessionReply
	run := initial
	// Even a pre-cancelled RPC needs to enter executeSessionTurn to reply.
	for ctx.Err() == nil || initial && isAppCall(msg) {
		if run {
			var err error
			reply, err = al.executeSessionTurn(ctx, key, req, initial, channel, chatID)
			initial = false
			if ctx.Err() != nil {
				return
			}
			if err != nil && !errors.Is(err, errAfterCommit) && !isAppCall(msg) {
				al.maybePublishError(ctx, reply.origin, channel, chatID, key, err)
				reply = sessionReply{}
			}
		}
		ready, preparing := al.scheduler.nextInput(key, w)
		run = ready
		// A committed AG-UI answer belongs to this run even when the
		// next input is ready. Publishing it also consumes the stream's
		// duplicate-suppression marker before the continuation starts.
		if (!ready || delivery.finish != nil) && reply.content != "" && ctx.Err() == nil {
			if delivery.replyID != "" && reply.origin != nil {
				reply.origin.ReplyRecordID = delivery.replyID
			}
			al.publishSessionReply(ctx, key, reply)
			reply = sessionReply{}
		}
		delivery.close()
		if ready {
			continue
		}
		if preparing == nil {
			return
		}
		al.scheduler.finishPublication(w)
		select {
		case <-preparing:
		case <-ctx.Done():
			return
		}
	}
}

func (al *AgentLoop) executeSessionTurn(
	ctx context.Context,
	key string,
	req sessionRequest,
	initial bool,
	channel, chatID string,
) (sessionReply, error) {
	// Own the reply before waiting for a worker or checking a revision.
	// Every return (including panic recovery) completes exactly one RPC.
	rpc := initial && isAppCall(req.msg)
	if rpc {
		response := &appReply{}
		ctx = context.WithValue(ctx, appReplyKey{}, response)
		defer func() { al.replyApp(req.msg, response.result) }()
	}
	// Recovery belongs to this turn. Already admitted follow-ups still
	// pass through the same publication and hand-off path after a panic.
	defer func() {
		if r := recover(); r != nil {
			logger.RecoverPanicNoExit(r)
			logger.ErrorCF(
				"agent",
				"Session turn panicked",
				map[string]any{"session_key": key, "panic": fmt.Sprint(r)},
			)
			if rpc {
				return
			}
			al.publishTurnFailureNotice(ctx, &req.msg.Context, channel, chatID, key, panicNoticeMessage)
		}
	}()
	select {
	case al.workerSem <- struct{}{}:
		defer func() { <-al.workerSem }()
	case <-ctx.Done():
		return sessionReply{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return sessionReply{}, err
	}
	if !initial {
		return al.continueSession(ctx, key, channel, chatID)
	}
	msg := req.msg
	if req.target != nil {
		if claimed, err := al.claimInput(ctx, key, req.target.agent, msg); err != nil || !claimed {
			return sessionReply{origin: &msg.Context}, err
		}
	}
	if handler := al.interactionHandler(msg); handler != nil {
		current, err := handler.InteractionCurrent(ctx, msg.ChatID, *msg.Context.Interaction)
		if err != nil {
			return sessionReply{origin: &msg.Context}, err
		}
		if !current {
			if rpc {
				return sessionReply{}, nil
			}
			al.publishActiveTurnCommandReply(
				ctx,
				msg,
				key,
				"This interaction has expired. Please use the latest version.",
			)
			return sessionReply{}, nil
		}
	}
	msg = al.prepareInboundMessageForAgent(ctx, msg)
	content, err := al.processPreparedMessage(ctx, msg, req.target)
	if msg.Channel == "system" { // System turns publish to the original conversation themselves.
		return sessionReply{}, err
	}
	return sessionReply{content: content, origin: &msg.Context}, err
}

func (al *AgentLoop) publishSessionReply(ctx context.Context, key string, reply sessionReply) {
	in := reply.origin
	if !al.PublishResponseForInbound(ctx, in, in.Channel, in.ChatID, key, reply.content) || al.voiceMode(key) == "off" {
		return
	}
	al.sendVoiceResponseIfEnabled(ctx, al.sessionAgent(ctx, key), processOptions{
		Dispatch: DispatchRequest{SessionKey: key, InboundContext: in},
	}, reply.content)
}

// The single preparer edits the admitted queue entry in place. Commands and
// rejected inputs release their positions. No second admission can fail here.
func (al *AgentLoop) prepareSteering(key string, w *sessionWorker) {
	for {
		entry := al.scheduler.nextPreparation(key, w)
		if entry == nil {
			return
		}
		work := entry.pending
		msg, ok := al.prepareSteeringMessage(w.ctx, key, work)
		if depth := al.scheduler.finishPreparation(key, w, entry, msg, ok); depth > 0 {
			al.reportSteering(key, work.agentID, msg.Entry, depth)
		}
	}
}

func (al *AgentLoop) prepareSteeringMessage(
	ctx context.Context,
	key string,
	work *steeringWork,
) (out turnInput, ok bool) {
	msg, agentID := work.msg, work.agentID
	defer func() {
		if r := recover(); r != nil {
			logger.RecoverPanicNoExit(r)
			al.publishTurnFailureNotice(ctx, &msg.Context, msg.Channel, msg.ChatID, key, panicNoticeMessage)
		}
	}()
	if msg.Channel == "system" {
		return turnInput{Entry: transcript.Entry{
			Message: steeringPromptMessage(providers.Message{Role: "user", Content: systemMessageText(msg)}),
		}}, true
	}
	if msg.Context.UserRecordID != "" {
		claimed, err := al.claimInput(ctx, key, al.viewFor(ctx).agent(agentID), msg)
		if err != nil {
			al.maybePublishError(ctx, &msg.Context, msg.Channel, msg.ChatID, key, err)
		}
		if !claimed || err != nil {
			return out, false
		}
	}
	msg = al.prepareInboundMessageForAgent(ctx, msg)
	if ctx.Err() != nil || al.tryHandleActiveTurnCommand(ctx, msg, key, agentID) {
		return out, false
	}
	content, reply := al.expandCustomCommandContent(msg.Content, agentID)
	if reply != "" {
		al.publishActiveTurnCommandReply(ctx, msg, key, reply)
		return out, false
	}
	if notice, exceeded := al.tokenBudgetBlockedNotice(key, msg.Channel, msg.SenderID); notice != "" {
		al.emitTokenBudgetExceeded(HookMeta{
			AgentID: agentID, SessionKey: key, Source: "token_budget",
			turnContext: newTurnContext(&msg.Context, nil, nil),
		}, exceeded)
		al.publishActiveTurnCommandReply(ctx, msg, key, notice)
		return out, false
	}
	var hookCtx []string
	if msg.Context.Interaction == nil {
		var denied bool
		var denyReason string
		hookCtx, denied, denyReason = al.runPortableUserPromptSubmit(ctx, al.viewFor(ctx).agent(agentID), key, content)
		if denied {
			al.publishActiveTurnCommandReply(ctx, msg, key, "Request denied by plugin hook: "+denyReason)
			return out, false
		}
	}
	return turnInput{
		origin:      cloneInboundContext(&msg.Context),
		hookContext: hookCtx,
		Entry: transcript.Entry{ID: msg.Context.UserRecordID, Message: steeringPromptMessage(providers.Message{
			Role: "user", Content: content, Media: slices.Clone(msg.Media), Attachments: slices.Clone(msg.Attachments),
		})},
	}, true
}
