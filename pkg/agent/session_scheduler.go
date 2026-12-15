package agent

import (
	"context"
	"sync"

	"github.com/sipeed/picoclaw/pkg/bus"
)

// A session has one owner from admission through publication. A model turn
// may start and finish inside that lifetime. Direct and child turns register
// under their own key without creating a worker or a placeholder turn.
//
// The scheduler lock protects only ownership and short queue operations.
// All cancellation, callbacks, preparation, publication and waits run outside.
type sessionScheduler struct {
	mu       sync.Mutex
	sessions map[string]*sessionSlot
	mode     SteeringMode
	closed   bool
}

type sessionSlot struct {
	active     *turnState
	worker     *sessionWorker
	waiting    []sessionRequest // whole requests, including interactions
	queue      []*steeringEntry // one place per input, including work in preparation
	ready      chan struct{}    // a tool is waiting for the head to become readable
	completion *turnCompletion  // allocated only when a caller needs this turn’s result
	blocked    bool             // an administrative operation owns admission
}

type sessionRequest struct {
	ctx    context.Context
	msg    bus.InboundMessage
	target *messageRoute
}

type sessionWorker struct {
	ctx         context.Context
	cancel      context.CancelFunc
	done        chan struct{}
	preparing   chan struct{}
	phase       workerPhase
	interaction bool
}

type workerPhase uint8

const (
	workerRunning workerPhase = iota
	workerPublishing
	workerStopped
)

func (s *sessionScheduler) slotLocked(key string) *sessionSlot {
	if s.sessions == nil {
		s.sessions = make(map[string]*sessionSlot)
	}
	slot := s.sessions[key]
	if slot == nil {
		slot = &sessionSlot{}
		s.sessions[key] = slot
	}
	return slot
}

func (s *sessionScheduler) pruneLocked(key string, slot *sessionSlot) {
	if slot.active == nil && slot.worker == nil && !slot.blocked && slot.completion == nil && slot.ready == nil &&
		len(slot.queue) == 0 && len(slot.waiting) == 0 {
		delete(s.sessions, key)
	}
}

func (slot *sessionSlot) claim(ctx context.Context) *sessionWorker {
	ctx, cancel := context.WithCancel(ctx)
	w := &sessionWorker{ctx: ctx, cancel: cancel, done: make(chan struct{})}
	slot.worker = w
	return w
}

func (slot *sessionSlot) claimRequest(req sessionRequest) *sessionWorker {
	w := slot.claim(req.ctx)
	w.interaction = req.msg.Context.Interaction != nil
	return w
}

// A synchronous Continue returns its own answer. Inbound requests wait for
// the next owner rather than becoming part of a response to another caller.
func (s *sessionScheduler) claimContinuation(ctx context.Context, key string) *sessionWorker {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	slot := s.slotLocked(key)
	if slot.blocked || slot.worker != nil || slot.active != nil {
		return nil
	}
	w := slot.claim(ctx)
	w.phase = workerPublishing
	return w
}

// All waiters observe the same result, written before done is closed. The
// slot can immediately serve a new turn without overwriting that result.
type turnCompletion struct {
	done chan struct{}
	err  error
}

func (slot *sessionSlot) completionForTurn() *turnCompletion {
	if slot.completion == nil {
		slot.completion = &turnCompletion{done: make(chan struct{})}
	}
	return slot.completion
}

type sessionWorkerKey struct{}

func (w *sessionWorker) turnContext() context.Context {
	return context.WithValue(w.ctx, sessionWorkerKey{}, w)
}

func (al *AgentLoop) registerActiveTurn(ctx context.Context, ts *turnState) bool {
	s := &al.scheduler
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || ctx.Err() != nil {
		return false
	}
	slot := s.slotLocked(ts.sessionKey)
	if slot.blocked || slot.active != nil && slot.active != ts {
		return false
	}
	if w := slot.worker; w != nil && (w.phase == workerStopped || ctx.Value(sessionWorkerKey{}) != w) {
		return false
	}
	slot.active = ts
	return true
}

func (al *AgentLoop) releaseTurn(key string, ts *turnState, err error) {
	s := &al.scheduler
	s.mu.Lock()
	defer s.mu.Unlock()
	slot := s.sessions[key]
	if slot == nil || slot.active != ts {
		return
	}
	slot.active = nil
	// A completed turn cannot absorb any newly arriving inputs, even
	// while its publisher or an interaction callback is still running.
	if w := slot.worker; w != nil && w.phase == workerRunning {
		w.phase = workerPublishing
	}
	if result := slot.completion; result != nil {
		result.err = err
		close(result.done)
		slot.completion = nil
	}
	slot.ready = nil
	s.pruneLocked(key, slot)
}

func (al *AgentLoop) getActiveTurnState(key string) *turnState {
	s := &al.scheduler
	s.mu.Lock()
	defer s.mu.Unlock()
	if slot := s.sessions[key]; slot != nil {
		return slot.active
	}
	return nil
}

// Snapshot pointers only. Reading a turn's details can take its own lock,
// and must never hold up session admission.
func (s *sessionScheduler) activeTurns() []*turnState {
	s.mu.Lock()
	defer s.mu.Unlock()
	turns := make([]*turnState, 0, len(s.sessions))
	for _, slot := range s.sessions {
		if slot.active != nil {
			turns = append(turns, slot.active)
		}
	}
	return turns
}

// drain waits through the last interaction callback before stores are closed.
func (s *sessionScheduler) drain(closing bool) {
	s.mu.Lock()
	if closing {
		s.closed = true
	}
	var workers []*sessionWorker
	var turns []*turnState
	for _, slot := range s.sessions {
		if w := slot.worker; w != nil {
			workers = append(workers, w)
		}
		if closing && slot.active != nil {
			turns = append(turns, slot.active)
		}
	}
	s.mu.Unlock()
	// Direct and child turns need not have a worker. Their caller owns the
	// context, so request cancellation on the turn itself.
	for _, ts := range turns {
		ts.abort()
	}
	for _, w := range workers {
		w.cancel()
	}
	for _, w := range workers {
		<-w.done
	}
}

func (al *AgentLoop) enqueue(key, agentID string, req sessionRequest) string {
	ctx, msg := req.ctx, req.msg
	readOnly := al.isReadOnlyCommand(msg)
	s := &al.scheduler
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || ctx.Err() != nil {
		return "Session is busy. Please retry your request."
	}
	slot := s.slotLocked(key)
	if slot.blocked {
		return "Session is busy. Please retry your request."
	}
	if slot.worker == nil && slot.active == nil {
		al.requests.retain(ctx)
		go al.runSession(key, slot.claimRequest(req), req, nil)
		return ""
	}
	if slot.full() {
		return "Session queue is full. Please try again."
	}
	if slot.worker == nil {
		// A direct turn may consume the input itself. Its successor owns
		// any remaining input once registration has been released.
		al.requests.retain(ctx)
		go al.runSession(key, slot.claim(ctx), req, slot.completionForTurn().done)
	}
	w := slot.worker
	// A click starts its own turn. Once a whole request is waiting, later
	// inputs cannot steer an earlier turn past it. Read-only commands still
	// use the preparer so they can report progress without waiting for a model.
	if msg.Context.Interaction != nil || w.phase != workerRunning ||
		!readOnly && (w.interaction || len(slot.waiting) != 0) {
		al.requests.retain(ctx)
		slot.waiting = append(slot.waiting, req)
		return ""
	}
	slot.queue = append(slot.queue, &steeringEntry{pending: &steeringWork{msg: msg, agentID: agentID}})
	if w.preparing == nil {
		w.preparing = make(chan struct{})
		go al.prepareSteering(key, w)
	}
	return ""
}

// Decide whether to continue before publishing. Once admission switches to
// whole requests, only already-reserved input can supersede this answer.
func (s *sessionScheduler) nextInput(key string, w *sessionWorker) (bool, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w.phase == workerStopped {
		return false, nil
	}
	if s.sessions[key].readable() {
		w.phase = workerRunning
		return true, nil
	}
	w.phase = workerPublishing
	return false, w.preparing
}

// Hand off ownership atomically. Requests received after /stop belong to the
// next worker and must not inherit cancellation from the previous one.
func (al *AgentLoop) finishSession(key string, w *sessionWorker) {
	defer w.cancel()
	s := &al.scheduler
	s.mu.Lock()
	slot := s.sessions[key]
	w.phase = workerStopped
	if preparing := w.preparing; preparing != nil {
		s.mu.Unlock()
		w.cancel()
		<-preparing
		s.mu.Lock()
	}
	if w.ctx.Err() != nil {
		slot.queue = nil
	}
	slot.worker = nil
	slot.ready = nil
	var retired []sessionRequest
	if len(slot.waiting) > 0 {
		next := slot.waiting[0]
		if s.closed || slot.blocked || next.ctx.Err() != nil {
			retired, slot.waiting = slot.waiting, nil
		} else {
			slot.waiting[0] = sessionRequest{}
			slot.waiting = slot.waiting[1:]
			go al.runSession(key, slot.claimRequest(next), next, nil)
		}
	}
	s.pruneLocked(key, slot)
	s.mu.Unlock()
	for _, req := range retired {
		al.retireRequest(req.msg)
		al.requests.release(req.ctx)
	}
	close(w.done)
}

// sessionControl is the work detached at a stop or delete boundary. It never
// references messages submitted after that boundary.
type sessionControl struct {
	active     *turnState
	worker     *sessionWorker
	waiting    []sessionRequest
	completion *turnCompletion
	busy       bool
}

func (s *sessionScheduler) pause(key string, force bool) (sessionControl, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return sessionControl{}, ErrSessionBusy
	}
	slot := s.slotLocked(key)
	busy := slot.active != nil || slot.worker != nil || len(slot.queue)+len(slot.waiting) > 0
	if slot.blocked || !force && busy {
		return sessionControl{}, ErrSessionBusy
	}
	slot.blocked = true
	c := sessionControl{active: slot.active, worker: slot.worker, waiting: slot.waiting, busy: busy}
	slot.waiting, slot.queue = nil, nil
	if slot.worker != nil {
		slot.worker.phase = workerStopped
	}
	if slot.active != nil {
		c.completion = slot.completionForTurn()
	}
	return c, nil
}

func (s *sessionScheduler) resume(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	slot := s.sessions[key]
	slot.blocked = false
	s.pruneLocked(key, slot)
}

func (c sessionControl) wait(ctx context.Context) error {
	if c.worker != nil {
		select {
		case <-c.worker.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if c.completion != nil {
		select {
		case <-c.completion.done:
			if c.completion.err != nil {
				return c.completion.err
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
}

// Reload waits only for turns already executing at the handoff. Queued
// messages keep their own view and cannot hold up configuration changes.
func (s *sessionScheduler) runningCompletions() []<-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	var done []<-chan struct{}
	for _, slot := range s.sessions {
		if slot.active != nil {
			done = append(done, slot.completionForTurn().done)
		}
	}
	return done
}

func waitForTurns(ctx context.Context, turns []<-chan struct{}) {
	if len(turns) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, providerReloadGracePeriod)
	defer cancel()
	for _, done := range turns {
		select {
		case <-ctx.Done():
			return
		case <-done:
		}
	}
}
