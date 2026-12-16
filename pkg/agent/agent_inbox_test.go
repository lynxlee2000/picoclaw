package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels/pico"
	runtimeevents "github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/media"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/routing"
	"github.com/sipeed/picoclaw/pkg/session"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

type deletingSession struct {
	scope    *session.SessionScope
	onDelete func()
}

func (s deletingSession) GetSessionScope(string) *session.SessionScope { return s.scope }
func (s deletingSession) DeleteSession(string) error                   { s.onDelete(); return nil }

type refreshedChannel struct {
	fakeChannel
	chatID string
}

func (c *refreshedChannel) RefreshSessionView(_ context.Context, id string) { c.chatID = id }

func TestDeleteSessionWhileWorkerPublishing(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	const key = "key"
	channel := &refreshedChannel{}
	al := &AgentLoop{channelManager: &staticChannelManager{channel: channel}}
	slot := al.scheduler.slotLocked(key)
	worker := slot.claim(ctx)
	worker.phase = workerPublishing
	slot.waiting = []sessionRequest{{ctx: ctx, msg: bus.InboundMessage{Content: "queued"}}}
	deleted := false
	store := deletingSession{
		scope: &session.SessionScope{Channel: "pico", Values: map[string]string{"chat": "group:room:123"}},
		onDelete: func() {
			select {
			case <-worker.done:
			default:
				t.Error("deleted while worker was publishing")
			}
			if al.submit(ctx, key, "main", bus.InboundMessage{}) == "" {
				t.Error("inbound request admitted during deletion")
			}
			if _, err := al.Continue(ctx, key, "pico", "room:123"); !errors.Is(err, ErrSessionBusy) {
				t.Errorf("Continue admitted during deletion: %v", err)
			}
			if al.registerActiveTurn(t.Context(), &turnState{sessionKey: key}) {
				t.Error("direct turn admitted during deletion")
			}
			deleted = true
		},
	}
	if err := al.DeleteSession(
		ctx,
		store,
		key,
		false,
	); !errors.Is(err, ErrSessionBusy) || deleted ||
		len(slot.waiting) != 1 {
		t.Fatalf("non-force delete disturbed a live queue: %v", err)
	}
	go func() {
		<-worker.ctx.Done()
		al.finishSession(key, worker)
	}()
	if err := al.DeleteSession(ctx, store, key, true); err != nil {
		t.Fatal(err)
	}
	if !deleted || len(slot.waiting) != 0 || channel.chatID != "room:123" {
		t.Fatalf("deleted=%t, queued=%d, refreshed=%q", deleted, len(slot.waiting), channel.chatID)
	}
	if !al.registerActiveTurn(t.Context(), &turnState{sessionKey: key}) {
		t.Fatal("session still blocked after deletion")
	}
}

func TestDeleteSessionCancelsWorkerWaitingForSlot(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ch := &interactionTestChannel{finished: make(chan string, 3)}
	al := &AgentLoop{channelManager: &staticChannelManager{channel: ch}, workerSem: make(chan struct{})}
	for _, id := range []string{"first", "second", "third"} {
		msg := bus.InboundMessage{
			Channel:   "pico",
			MessageID: id,
			Context:   bus.InboundContext{Interaction: &bus.Interaction{}},
		}
		if notice := al.submit(ctx, "key", "main", msg); notice != "" {
			t.Fatalf("submit: %q", notice)
		}
	}
	deleted := false
	if err := al.DeleteSession(ctx, deletingSession{onDelete: func() { deleted = true }}, "key", true); err != nil {
		t.Fatal(err)
	}
	if !deleted || len(ch.finished) != 3 || al.getActiveTurnState("key") != nil {
		t.Fatalf("deleted=%t, retired=%d", deleted, len(ch.finished))
	}
}

func TestRegisterActiveTurnRejectsConcurrentOverlap(t *testing.T) {
	al := &AgentLoop{}
	first := &turnState{sessionKey: "x", turnID: "turn-1"}
	second := &turnState{sessionKey: "x", turnID: "turn-2"}

	if !al.registerActiveTurn(t.Context(), first) {
		t.Fatal("first turn should register")
	}
	if al.registerActiveTurn(t.Context(), second) {
		t.Fatal("second concurrent turn must not overwrite active turn")
	}
	if got := al.getActiveTurnState("x"); got != first {
		t.Fatalf("active turn = %v, want %v", got, first)
	}
	al.releaseTurn(first.sessionKey, first, nil)
	if got := al.getActiveTurnState("x"); got != nil {
		t.Fatalf("expected active turn cleared, got %v", got)
	}

	// Ownership also spans the gaps when no model turn is registered.
	w := al.scheduler.slotLocked("x").claim(t.Context())
	defer al.finishSession("x", w)
	if al.registerActiveTurn(t.Context(), second) {
		t.Fatal("a direct call stole the worker's session")
	}
	if !al.registerActiveTurn(w.turnContext(), second) {
		t.Fatal("owner failed to register")
	}
	al.releaseTurn("x", second, nil)
	if al.registerActiveTurn(t.Context(), first) {
		t.Fatal("direct call stole the session during publication")
	}
}

// A turn may have unregistered already while its response is still publishing.
// Commands must be handled before the FIFO, including when that FIFO is full.
func TestStopDuringPublicationRetiresQueuedRequests(t *testing.T) {
	al, _, b, _, cleanup := newTestAgentLoop(t)
	defer cleanup()
	msg := testInboundMessage(
		bus.InboundMessage{Channel: "pico", ChatID: "pico:review", SenderID: "u", Content: "/stop"},
	)
	key, _, _ := al.resolveSteeringTarget(msg)
	slot := al.scheduler.slotLocked(key)
	w := slot.claim(t.Context())
	w.phase = workerPublishing
	slot.waiting = make([]sessionRequest, MaxQueueSize)
	defer al.finishSession(key, w)
	al.acceptRequest(t.Context(), msg)
	if len(slot.waiting) != 0 {
		t.Fatalf("/stop left %d queued requests", len(slot.waiting))
	}
	assertActiveTurnReply(t, b, "Task stopped. Current task was canceled.")
}

func TestSteeringCapacityIncludesReadyEntries(t *testing.T) {
	al, _, b, _, cleanup := newTestAgentLoop(t)
	defer cleanup()
	msg := testInboundMessage(
		bus.InboundMessage{Channel: "pico", ChatID: "pico:review", SenderID: "u", Content: "extra"},
	)
	key, _, _ := al.resolveSteeringTarget(msg)
	for range MaxQueueSize {
		if err := al.enqueueSteeringMessage(
			key,
			"main",
			providers.Message{Role: "user", Content: "queued"},
		); err != nil {
			t.Fatal(err)
		}
	}
	w := al.scheduler.slotLocked(key).claim(t.Context())
	defer al.finishSession(key, w)
	al.acceptRequest(t.Context(), msg)
	assertActiveTurnReply(t, b, "Session queue is full. Please try again.")
}

// Synthetic turns exercise status and child delivery without starting a model.
func (al *AgentLoop) setTestTurn(key string, ts *turnState) {
	s := &al.scheduler
	s.mu.Lock()
	defer s.mu.Unlock()
	slot := s.slotLocked(key)
	slot.active = ts
	s.pruneLocked(key, slot)
}

func TestSteeringReservationPreservesOrderAndCapacity(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(fmt.Sprintf("stop=%t", stop), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			al, _, _, _, cleanup := newTestAgentLoop(t)
			defer cleanup()
			defer al.Close()
			const key = "voice"
			w := al.scheduler.slotLocked(key).claim(ctx)
			defer func() {
				w.cancel()
				al.finishSession(key, w)
				if al.scheduler.sessions[key] != nil {
					t.Fatal("finished session retained scheduler state")
				}
			}()
			store := media.NewFileMediaStore()
			path := filepath.Join(t.TempDir(), "input.ogg")
			if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
				t.Fatal(err)
			}
			ref, err := store.Store(path, media.MediaMeta{Filename: "input.ogg", ContentType: "audio/ogg"}, "test")
			if err != nil {
				t.Fatal(err)
			}
			transcriber := &blockingTranscriber{
				text:    "first",
				started: make(chan struct{}),
				release: make(chan struct{}),
			}
			al.SetMediaStore(store)
			al.SetTranscriber(transcriber)
			voice := testInboundMessage(
				bus.InboundMessage{
					Channel:  "pico",
					ChatID:   "pico:voice",
					SenderID: "u",
					Content:  "[voice]",
					Media:    []string{ref},
				},
			)
			if notice := al.submit(ctx, key, "main", voice); notice != "" {
				t.Fatal(notice)
			}
			select {
			case <-transcriber.started:
			case <-ctx.Done():
				t.Fatal("transcription did not start")
			}
			ready := al.scheduler.readyScope(key)
			for i := 1; i < MaxQueueSize; i++ {
				if err := al.enqueueSteeringMessage(
					key,
					"main",
					providers.Message{Role: "user", Content: strconv.Itoa(i)},
				); err != nil {
					t.Fatal(err)
				}
			}
			if notice := al.submit(ctx, key, "main", voice); notice == "" {
				t.Fatal("preparation did not count towards capacity")
			}
			if isClosed(ready) || len(al.scheduler.dequeueScope(key)) != 0 {
				t.Fatal("a later message passed the recording")
			}
			if stop {
				result, err := al.stopActiveTurnForSession(key)
				if err != nil || !result.Stopped {
					t.Fatalf("stop: %v %v", result, err)
				}
				select {
				case <-w.ctx.Done():
				case <-ctx.Done():
					t.Fatal("transcription was not canceled")
				}
				if al.scheduler.lenScope(key) != 0 {
					t.Fatal("stop retained reserved inputs")
				}
				return
			}
			close(transcriber.release)
			select {
			case <-ready:
			case <-ctx.Done():
				t.Fatal("no signal for prepared input")
			}
			for i := range MaxQueueSize {
				want := strconv.Itoa(i)
				if i == 0 {
					want = "[voice: first]"
				}
				got := al.scheduler.dequeueScope(key)
				if len(got) != 1 || got[0].Content != want {
					t.Fatalf("entry %d = %+v, want %q", i, got, want)
				}
			}
		})
	}
}

// Reject only rollback writes, after the new turn has appended its input.
type failedRollbackStore struct {
	session.SessionStore
	failure error
}

func (s failedRollbackStore) SetHistory(context.Context, string, []providers.Message) error {
	return s.failure
}

func TestStopWaitReportsRollbackFailure(t *testing.T) {
	for _, direct := range []bool{true, false} {
		t.Run(fmt.Sprintf("direct=%t", direct), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			provider := &blockingDirectProvider{firstStarted: make(chan struct{})}
			al, agent, closeLoop := newTurnCoordTestLoop(t, provider)
			defer closeLoop()
			failure := errors.New("failed to restore")
			agent.Sessions = failedRollbackStore{agent.Sessions, failure}
			msg := testInboundMessage(
				bus.InboundMessage{Channel: "pico", ChatID: "pico:rollback", SenderID: "u", Content: "cancel me"},
			)
			key, _, _ := al.resolveSteeringTarget(msg)
			finished := make(chan error, 1)
			if direct {
				go func() { _, err := al.runAgentLoop(ctx, agent, makeTestProcessOpts(key)); finished <- err }()
			} else {
				al.acceptRequest(ctx, msg)
			}
			select {
			case <-provider.firstStarted:
			case <-ctx.Done():
				t.Fatal("provider did not start")
			}
			if err := al.HardAbortAndWait(ctx, key); !errors.Is(err, failure) {
				t.Errorf("wait returned %v, want rollback failure", err)
			}
			if direct {
				if err := <-finished; !errors.Is(err, failure) {
					t.Errorf("caller received %v", err)
				}
			}
			if err := al.HardAbortAndWait(ctx, key); err != nil {
				t.Errorf("old failure leaked into idle session: %v", err)
			}
		})
	}
}

// Submit a scheduler fixture with an explicit key and no router.
func (al *AgentLoop) submit(ctx context.Context, key, agentID string, msg bus.InboundMessage) string {
	return al.enqueue(key, agentID, sessionRequest{ctx: ctx, msg: msg})
}

func (al *AgentLoop) resolveMessageRoute(msg bus.InboundMessage) (routing.ResolvedRoute, *AgentInstance, error) {
	target := al.viewFor(context.Background()).resolve(msg)
	if target == nil {
		return routing.ResolvedRoute{}, nil, errors.New("no route")
	}
	return target.route, target.agent, nil
}

func (al *AgentLoop) allocateRouteSession(route routing.ResolvedRoute, msg bus.InboundMessage) session.Allocation {
	return allocateSession(al.GetConfig(), route, msg)
}

func (al *AgentLoop) resolveSteeringTarget(msg bus.InboundMessage) (string, string, bool) {
	if msg.Channel == "system" {
		return msg.SessionKey, msg.AgentID, session.IsExplicitSessionKey(msg.SessionKey)
	}
	target := al.viewFor(context.Background()).resolve(msg)
	if target == nil {
		return "", "", false
	}
	return target.allocation.SessionKey, target.agent.ID, true
}

type rejectedJournal struct {
	session.SessionStore
	appends int
}

func (s *rejectedJournal) AppendEntry(context.Context, string, transcript.Entry) error {
	s.appends++
	return errors.New("simulated storage write failed")
}

func (s *rejectedJournal) SetHistory(context.Context, string, []providers.Message) error {
	return errors.New("refuse replace")
}

func TestTurnAndClearPropagateSessionWriteFailure(t *testing.T) {
	al, a, closeLoop := newTurnCoordTestLoop(t, &countingStatefulProvider{})
	defer closeLoop()
	old := a.Sessions
	if err := old.AddMessage(t.Context(), "room", "user", "existing"); err != nil {
		t.Fatal(err)
	}
	bad := &rejectedJournal{SessionStore: old}
	a.Sessions = bad
	resp, err := al.runAgentLoop(t.Context(), a, makeTestProcessOpts("room"))
	if err == nil || bad.appends != 1 || resp != "" {
		t.Errorf("append writes failed=%d, success response=%q", bad.appends, resp)
	}
	err = al.contextManager.Clear(t.Context(), "room")
	h, _ := old.GetHistory(t.Context(), "room")
	if err == nil || len(h) != 1 {
		t.Errorf("Clear returned success despite failed SetHistory; %d row(s) remain", len(h))
	}
}

type clearNotificationChannel struct {
	fakeChannel
	cleared []string
}

func (c *clearNotificationChannel) NotifySessionCleared(chatID, request string) {
	c.cleared = append(c.cleared, chatID+"/"+request)
}

func TestClearCommandPublishesOnlyAfterSuccess(t *testing.T) {
	al, agent, cleanup := newTurnCoordTestLoop(t, &countingStatefulProvider{})
	defer cleanup()
	channel := new(clearNotificationChannel)
	al.channelManager = &staticChannelManager{channel: channel}
	msg := testInboundMessage(
		bus.InboundMessage{
			Channel:   "pico",
			ChatID:    "pico:room",
			SenderID:  "user",
			MessageID: "msg-clear",
			Content:   "/new",
		},
	)
	ctx := t.Context()
	store := agent.Sessions
	key, _, _ := al.resolveSteeringTarget(msg)
	if err := store.AddMessage(ctx, key, "user", "kept"); err != nil {
		t.Fatal(err)
	}
	agent.Sessions = &rejectedJournal{SessionStore: store}
	if _, err := al.processMessage(ctx, msg); err != nil {
		t.Fatal(err)
	}
	if len(channel.cleared) != 0 {
		t.Fatal("failed clear was broadcast")
	}
	agent.Sessions = store
	if _, err := al.processMessage(ctx, msg); err != nil {
		t.Fatal(err)
	}
	if len(channel.cleared) != 1 || channel.cleared[0] != "pico:room/msg-clear" {
		t.Fatalf("clear events: %v", channel.cleared)
	}
	history, err := store.GetHistory(ctx, key)
	if err != nil || len(history) != 0 {
		t.Fatalf("journal was not cleared: %v %v", history, err)
	}
}

func TestQueuedInteractionOrdersLaterText(t *testing.T) {
	al, _, messages, _, cleanup := newTestAgentLoop(t)
	defer cleanup()
	defer messages.Close()
	defer al.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const key = "card-order"
	w := al.scheduler.slotLocked(key).claim(ctx)
	defer func() {
		cancel()
		al.finishSession(key, w)
	}()
	click := bus.InboundMessage{Context: bus.InboundContext{Interaction: &bus.Interaction{}}, Content: "selected"}
	text := bus.InboundMessage{Content: "use my selection"}
	for _, m := range []bus.InboundMessage{click, text} {
		if notice := al.submit(ctx, key, "main", m); notice != "" {
			t.Fatal(notice)
		}
	}
	al.scheduler.mu.Lock()
	defer al.scheduler.mu.Unlock()
	slot := al.scheduler.sessions[key]
	if len(slot.queue) != 0 || len(slot.waiting) != 2 || slot.waiting[0].msg.Content != click.Content ||
		slot.waiting[1].msg.Content != text.Content {
		t.Fatalf("out of order: queued=%d waiting=%v", len(slot.queue), slot.waiting)
	}
}

func TestRepeatedPicoInputAfterReopenDoesNotRunModel(t *testing.T) {
	cfg := testConfig(t)
	cfg.Session.Dimensions = []string{"chat"}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	input := pico.SessionMessage("room", "msg-repeated")
	input.Content = "one logical request"
	for attempt := range 2 {
		func() {
			b := bus.NewMessageBus()
			defer b.Close()
			model := &recordingProvider{}
			al := NewAgentLoop(cfg, b, model)
			defer al.Close()
			seen, err := al.RequestSeen(ctx, input)
			if err != nil || seen != (attempt == 1) {
				t.Fatalf("preflight attempt=%d seen=%t err=%v", attempt, seen, err)
			}
			// Deliver even after a positive preflight to exercise the worker's
			// independent check for races between connection generations.
			al.acceptRequest(ctx, input)
			if !al.requests.wait(ctx, 0) {
				t.Fatal(ctx.Err())
			}
			if (len(model.lastMessages) > 0) != (attempt == 0) {
				t.Fatalf("model admission on attempt %d", attempt)
			}
			key, _, err := al.SessionFor(input)
			if err != nil {
				t.Fatal(err)
			}
			rows, err := al.GetRegistry().GetDefaultAgent().Sessions.GetHistory(ctx, key)
			if err != nil || len(rows) != 2 {
				t.Fatalf("journal has %d rows, err=%v", len(rows), err)
			}
		}()
	}
}

func TestSteeringEventCarriesInjectedRequestIDs(t *testing.T) {
	al, _, messages, _, cleanup := newTestAgentLoop(t)
	defer cleanup()
	defer messages.Close()
	defer al.Close()
	received, stop := subscribeRuntimeEventsForTest(t, al, 4, runtimeevents.KindAgentSteeringInjected)
	defer stop()
	ids := []string{"msg-first", "", "msg-third"}
	batch := make(steeringBatch, 0, len(ids))
	for _, id := range ids {
		input := turnInput{Entry: transcript.Entry{Message: providers.Message{Role: "user", Content: "injected"}}}
		if id != "" {
			input.origin = &bus.InboundContext{MessageID: id}
		}
		batch = append(batch, input)
	}
	_, err := al.runAgentLoop(t.Context(), al.GetRegistry().GetDefaultAgent(), processOptions{
		Dispatch: DispatchRequest{
			SessionKey:     "injected",
			InboundContext: &bus.InboundContext{MessageID: "original", UserRecordID: "input:original"},
		},
		InitialSteeringMessages: batch,
		SkipInitialSteeringPoll: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	event := receiveRuntimeEvent(t, received)
	p, ok := event.Payload.(SteeringInjectedPayload)
	if !ok || p.TurnID != "input:original" || p.InitialCount != 2 || p.Count != 3 || len(p.MessageIDs) != 2 || p.MessageIDs[0] != "msg-first" ||
		p.MessageIDs[1] != "msg-third" {
		t.Fatalf("steering event: %+v", event)
	}
}
