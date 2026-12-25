package agent

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/sipeed/picoclaw/pkg/bus"
	runtimeevents "github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/routing"
	"github.com/sipeed/picoclaw/pkg/session"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

// SteeringMode controls how queued steering messages are dequeued.
type SteeringMode string

const (
	// SteeringOneAtATime dequeues only the first queued message per poll.
	SteeringOneAtATime SteeringMode = "one-at-a-time"
	// SteeringAll drains the entire queue in a single poll.
	SteeringAll SteeringMode = "all"
	// MaxQueueSize bounds admitted inputs, including preparation and whole requests.
	MaxQueueSize = 10
)

// parseSteeringMode normalizes a config string into a SteeringMode.
func parseSteeringMode(s string) SteeringMode {
	switch s {
	case "all":
		return SteeringAll
	default:
		return SteeringOneAtATime
	}
}

// A prepared input keeps transport identity until it is either injected into
// a turn or starts a continuation. Only Entry crosses the storage boundary.
type turnInput struct {
	transcript.Entry
	origin      *bus.InboundContext
	hookContext []string
}

type steeringBatch []turnInput

// The last user input owns a combined reply and its token budget. System
// notices can join a batch without replacing its destination.
func (batch steeringBatch) origin() *bus.InboundContext {
	for i := len(batch) - 1; i >= 0; i-- {
		if origin := batch[i].origin; origin != nil {
			return origin
		}
	}
	return nil
}

type steeringEntry struct {
	pending *steeringWork
	input   turnInput
}

// Pending entries reserve their position before transcription starts. Only a
// prepared prefix can be read, so later text can never pass a slow recording.
type steeringWork struct {
	msg     bus.InboundMessage
	agentID string
}

var closedSignal = func() chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}()

func (slot *sessionSlot) full() bool {
	return len(slot.incoming)+len(slot.queue)+len(slot.waiting)+slot.held >= MaxQueueSize
}

func (slot *sessionSlot) readable() bool {
	return slot != nil && len(slot.queue) > 0 && slot.queue[0].pending == nil
}

func (slot *sessionSlot) signalReady() {
	if slot.ready != nil && slot.readable() {
		close(slot.ready)
		slot.ready = nil
	}
}

// The preparer is the sole writer of an entry's contents. Other operations
// can remove its reservation (for example, when a stop arrives during ASR).
func (s *sessionScheduler) nextPreparation(key string, w *sessionWorker) *steeringEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w.phase != workerStopped && w.ctx.Err() == nil {
		for _, entry := range s.sessions[key].queue {
			if entry.pending != nil {
				return entry
			}
		}
	}
	close(w.preparing)
	w.preparing = nil
	return nil
}

func (s *sessionScheduler) finishPreparation(
	key string,
	w *sessionWorker,
	entry *steeringEntry,
	input turnInput,
	accepted bool,
) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	slot := s.sessions[key]
	i := slices.Index(slot.queue, entry)
	if i < 0 {
		return 0
	}
	if !accepted || w.ctx.Err() != nil || w.phase == workerStopped {
		slot.queue = slices.Delete(slot.queue, i, i+1)
		slot.signalReady()
		return 0
	}
	entry.pending = nil
	entry.input = input
	slot.signalReady()
	return len(slot.queue)
}

func (s *sessionScheduler) readyScope(key string) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	slot := s.slotLocked(key)
	if slot.readable() {
		return closedSignal
	}
	if slot.ready == nil {
		slot.ready = make(chan struct{})
	}
	return slot.ready
}

func (s *sessionScheduler) pushEntry(key string, msg transcript.Entry, senderID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, ErrSessionBusy
	}
	slot := s.slotLocked(key)
	if slot.blocksInput() || slot.worker != nil && slot.worker.phase == workerStopped {
		return 0, ErrSessionBusy
	}
	if slot.full() {
		return 0, fmt.Errorf("steering queue is full")
	}
	input := turnInput{Entry: msg}
	if senderID != "" {
		input.origin = &bus.InboundContext{SenderID: senderID}
	}
	slot.queue = append(slot.queue, &steeringEntry{input: input})
	slot.signalReady()
	return len(slot.queue), nil
}

// The iteration cap may return inputs that were already admitted. They keep
// their earlier position, unless this run was stopped in the meantime.
func (s *sessionScheduler) requeue(key string, msgs steeringBatch) {
	if len(msgs) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	slot := s.slotLocked(key)
	if s.closed || slot.blocksInput() || slot.worker != nil && slot.worker.phase == workerStopped {
		return
	}
	entries := make([]*steeringEntry, 0, len(msgs)+len(slot.queue))
	for _, msg := range msgs {
		entries = append(entries, &steeringEntry{input: msg})
	}
	slot.queue = append(entries, slot.queue...)
	slot.held = 0
	slot.signalReady()
}

// Until injection succeeds, the cap can return this entire batch to the
// queue. Keep its places reserved so that earlier tickets are still valid.
func (s *sessionScheduler) steeringInjected(ts *turnState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slot := s.sessions[ts.sessionKey]; slot != nil && slot.active == ts {
		slot.held = 0
	}
}

func (s *sessionScheduler) dequeueScope(key string) steeringBatch {
	s.mu.Lock()
	entries := s.dequeueLocked(key)
	if slot := s.sessions[key]; slot != nil && slot.worker != nil && slot.active == nil {
		for _, e := range entries {
			slot.worker.starting = append(slot.worker.starting, e.input.origin)
		}
	}
	s.mu.Unlock()
	if len(entries) == 0 {
		return nil
	}
	batch := make(steeringBatch, len(entries))
	for i, entry := range entries {
		batch[i] = entry.input
	}
	return batch
}

func (s *sessionScheduler) dequeueLocked(key string) []*steeringEntry {
	slot := s.sessions[key]
	if !slot.readable() {
		return nil
	}
	n := 1
	if s.mode == SteeringAll {
		for n < len(slot.queue) && slot.queue[n].pending == nil {
			n++
		}
	}
	entries := slot.queue[:n:n]
	slot.queue = slot.queue[n:]
	if slot.active != nil {
		slot.held += n
	}
	if len(slot.queue) == 0 {
		slot.queue = nil
		s.pruneLocked(key, slot)
	}
	return entries
}

func (al *AgentLoop) enqueueSteeringMessage(scope, agentID string, msg providers.Message) error {
	return al.enqueueSteeringMessageFrom(scope, agentID, msg, "")
}

// enqueueSteeringMessageFrom enqueues a message together with the sender that
// will be charged if it runs as a continuation turn.
func (al *AgentLoop) enqueueSteeringMessageFrom(scope, agentID string, msg providers.Message, senderID string) error {
	if strings.TrimSpace(scope) == "" {
		return fmt.Errorf("session key is required for steering")
	}
	entry := transcript.Entry{Message: steeringPromptMessage(msg)}
	depth, err := al.scheduler.pushEntry(scope, entry, senderID)
	if err != nil {
		return err
	}
	al.reportSteering(scope, agentID, entry, depth)
	return nil
}

func (al *AgentLoop) reportSteering(scope, agentID string, msg transcript.Entry, queueDepth int) {
	logger.DebugCF("agent", "Steering message enqueued", map[string]any{
		"role":        msg.Role,
		"content_len": len(msg.Content),
		"media_count": len(msg.Media),
		"queue_len":   queueDepth,
		"scope":       scope,
	})

	meta := HookMeta{
		Source:    "Steer",
		TracePath: "turn.interrupt.received",
	}
	if ts := al.getActiveTurnState(scope); ts != nil {
		meta = ts.eventMeta("Steer", "turn.interrupt.received")
	} else {
		if strings.TrimSpace(agentID) != "" {
			meta.AgentID = agentID
		}
		meta.SessionKey = scope
		if meta.AgentID == "" {
			if registry := al.GetRegistry(); registry != nil {
				if agent := registry.GetDefaultAgent(); agent != nil {
					meta.AgentID = agent.ID
				}
			}
		}
	}

	al.emitEvent(
		runtimeevents.KindAgentInterruptReceived,
		meta,
		InterruptReceivedPayload{
			Kind:       InterruptKindSteering,
			Role:       msg.Role,
			ContentLen: len(msg.Content),
			QueueDepth: queueDepth,
		},
	)
}

func (al *AgentLoop) agentForSession(key string) *AgentInstance {
	return al.sessionAgent(context.Background(), key)
}

func (al *AgentLoop) sessionAgent(ctx context.Context, key string) *AgentInstance {
	if ctx != nil {
		if ts := turnStateFromContext(ctx); ts != nil && ts.sessionKey == key && ts.agent != nil {
			return ts.agent
		}
	}
	v := al.viewFor(ctx)
	if v == nil {
		return nil
	}
	if len(v.agents) == 1 {
		return v.agents[v.defaultID]
	}
	for _, id := range slices.Sorted(maps.Keys(v.agents)) {
		instance := v.agents[id]
		owner := session.ResolveAgentID(instance.Sessions, key)
		if owner != "" {
			if resolved := v.agents[routing.NormalizeAgentID(owner)]; resolved != nil {
				return resolved
			}
		}
	}
	return v.agents[v.defaultID]
}

// Continue resumes an idle agent by dequeuing any pending steering messages
// and running them through the agent loop. This is used when the agent's last
// message was from the assistant (i.e., it has stopped processing) and the
// user has since enqueued steering messages.
//
// If no steering messages are pending, it returns an empty string.
func (al *AgentLoop) Continue(ctx context.Context, sessionKey, channel, chatID string) (string, error) {
	w := al.scheduler.claimContinuation(ctx, sessionKey)
	if w == nil {
		return "", ErrSessionBusy
	}
	defer al.finishSession(sessionKey, w)
	ctx, release, err := al.requests.enter(w.turnContext())
	if err != nil {
		return "", err
	}
	defer release()
	if err = al.ensureHooksInitialized(ctx); err != nil {
		return "", err
	}
	if err = al.ensureMCPInitialized(ctx); err != nil {
		al.warnMCPInitFailure(err)
	}

	reply, err := al.continueSession(ctx, sessionKey, channel, chatID)
	return reply.content, err
}

func (al *AgentLoop) continueSession(ctx context.Context, sessionKey, channel, chatID string) (sessionReply, error) {
	batch := al.scheduler.dequeueScope(sessionKey)
	if len(batch) == 0 {
		return sessionReply{}, nil
	}
	agent := al.sessionAgent(ctx, sessionKey)
	if agent == nil {
		return sessionReply{}, fmt.Errorf("no agent available for session %q", sessionKey)
	}
	var scope *session.SessionScope
	if store, ok := agent.Sessions.(session.MetadataAwareSessionStore); ok {
		scope = store.GetSessionScope(sessionKey)
	}
	origin := batch.origin()
	inbound := bus.InboundContext{Channel: channel, ChatID: chatID, ChatType: inferChatTypeFromSessionScope(scope)}
	if origin != nil {
		inbound = origin.Clone()
		if inbound.Channel == "" {
			inbound.Channel = channel
		}
		if inbound.ChatID == "" {
			inbound.ChatID = chatID
		}
		if inbound.ChatType == "" {
			inbound.ChatType = inferChatTypeFromSessionScope(scope)
		}
	}
	dispatch := DispatchRequest{
		SessionKey:     sessionKey,
		SessionScope:   session.CloneScope(scope),
		InboundContext: &inbound,
	}

	// The sender's budget may have changed while this input was waiting.
	if notice, exceeded := al.tokenBudgetBlockedNotice(sessionKey, inbound.Channel, inbound.SenderID); notice != "" {
		al.emitTokenBudgetExceeded(HookMeta{
			AgentID: agent.ID, SessionKey: sessionKey, Source: "token_budget",
			turnContext: newTurnContext(&inbound, nil, scope),
		}, exceeded)
		return sessionReply{content: notice, origin: &inbound}, nil
	}

	if tool, ok := agent.Tools.Get("message"); ok {
		if resetter, ok := tool.(interface{ ResetSentInRound(sessionKey string) }); ok {
			resetter.ResetSentInRound(sessionKey)
		}
	}
	content, err := al.runAgentLoop(ctx, agent, processOptions{
		Dispatch: dispatch, DefaultResponse: defaultResponse, EnableSummary: true,
		AllowInterimPublish:     origin != nil && origin.Channel != "",
		InitialSteeringMessages: batch, SkipInitialSteeringPoll: true,
	})
	return sessionReply{content: content, origin: &inbound}, err
}
