package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/channels/pico"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/session"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

func TestStopOrdersTransportReservations(t *testing.T) {
	al, _, mb, _, cleanup := newTestAgentLoop(t)
	defer cleanup()
	defer al.Close()
	defer mb.Close()
	unsubscribe := mb.TrackInbound(al.reserveInput)
	defer unsubscribe()
	ctx := t.Context()
	input := pico.SessionMessage("inbox", "msg-1")
	input.Content = "before stop"
	key, _, err := al.SessionFor(input)
	if err != nil {
		t.Fatal(err)
	}

	// An HTTP stop can beat a message already accepted by the transport.
	if err = mb.PublishInbound(ctx, input); err != nil {
		t.Fatal(err)
	}
	early := <-mb.InboundChan()
	if early.Reservation == nil {
		t.Fatal("missing reservation")
	}
	if err = al.StopTurnAndWait(ctx, key, ""); err != nil {
		t.Fatal(err)
	}
	al.acceptRequest(ctx, early)
	if al.scheduler.sessions[key] != nil {
		t.Fatal("late dispatch recreated a withdrawn request")
	}

	// An in-band /stop must leave the messages behind it in FIFO order.
	stop := pico.SessionMessage("inbox", "msg-stop")
	stop.Content = "/stop"
	stop.Receipt = &bus.InboundReceipt{}
	later := pico.SessionMessage("inbox", "msg-2")
	later.Content = "approve" // Ordinary chat when there is no pending approval.
	later.Receipt = &bus.InboundReceipt{}
	for _, msg := range []bus.InboundMessage{stop, later} {
		if err = mb.PublishInbound(ctx, msg); err != nil {
			t.Fatal(err)
		}
	}
	if stop.Receipt.Control != "stop" || later.Receipt.Control != "" {
		t.Fatal("admission confused a command with a chat input")
	}
	if _, handled := al.matchStopCommand(<-mb.InboundChan(), key); !handled {
		t.Fatal("unhandled stop")
	}
	next := <-mb.InboundChan()
	defer next.Reservation.Release()
	s := &al.scheduler
	s.mu.Lock()
	claimed := next.Reservation.(*inputReservation).takeLocked(s, key)
	s.mu.Unlock()
	if !claimed {
		t.Fatal("in-band stop withdrew a later input")
	}
}

func TestFailedPublicationReleasesReservation(t *testing.T) {
	al, _, mb, _, cleanup := newTestAgentLoop(t)
	defer cleanup()
	defer al.Close()
	unsubscribe := mb.TrackInbound(al.reserveInput)
	defer unsubscribe()
	mb.Close()
	msg := pico.SessionMessage("inbox", "msg-fail")
	msg.Content = "not sent"
	if err := mb.PublishInbound(t.Context(), msg); !errors.Is(err, bus.ErrBusClosed) {
		t.Fatal(err)
	}
	if len(al.scheduler.sessions) != 0 {
		t.Fatal("reservation survived failed publication")
	}
}

func TestAdminPauseCannotBeJoinedAsUserStop(t *testing.T) {
	al, _, _, _, cleanup := newTestAgentLoop(t)
	defer cleanup()
	defer al.Close()
	const key = "admin"
	w := al.scheduler.slotLocked(key).claim(t.Context())
	defer al.finishSession(key, w)
	admin, err := al.scheduler.pause(key, "", abortAndRollback)
	if err != nil {
		t.Fatal(err)
	}
	if !admin.exclusive {
		t.Fatal("administrative operation not exclusive")
	}
	defer al.scheduler.resume(key)
	for _, id := range []string{"", "previous-turn"} {
		if _, err := al.scheduler.pause(key, id, stopAndKeepProgress); !errors.Is(err, ErrSessionBusy) {
			t.Fatalf("user stop joined administrative operation: %v", err)
		}
	}
}

type cancellationRecorder struct {
	fakeChannel
	mu       sync.Mutex
	ids      []string
	begins   int
	terminal channels.TurnResult
}

func TestReroutedReservationReturnsToOriginalChat(t *testing.T) {
	ctx := t.Context()
	cfg := auxTestConfig(t, config.AuxiliaryModels{})
	mb := bus.NewMessageBus()
	defer mb.Close()
	al := NewAgentLoop(cfg, mb, &countingStatefulProvider{})
	defer al.Close()
	defer mb.TrackInbound(al.reserveInput)()
	receipts := &cancellationRecorder{}
	al.channelManager = &staticChannelManager{channel: receipts}
	m := pico.SessionMessage("room", "msg-routing")
	m.Content = "next question"
	if err := mb.PublishInbound(ctx, m); err != nil {
		t.Fatal(err)
	}
	input := <-mb.InboundChan()
	next := auxTestConfig(t, config.AuxiliaryModels{})
	next.Agents.Defaults.Workspace = cfg.Agents.Defaults.Workspace
	next.Agents.List = []config.AgentConfig{{ID: "new-route", Default: true}}
	if err := al.ReloadProviderAndConfig(ctx, &countingStatefulProvider{}, next); err != nil {
		t.Fatal(err)
	}
	al.acceptRequest(ctx, input)
	if !slices.Equal(receipts.ids, []string{m.Context.UserRecordID}) {
		t.Fatalf("expected one withdrawal for the original reservation, got %v", receipts.ids)
	}
}

func TestRequeuePreservesInTransitCapacity(t *testing.T) {
	al, _, mb, _, cleanup := newTestAgentLoop(t)
	defer cleanup()
	defer al.Close()
	defer mb.Close()
	defer mb.TrackInbound(al.reserveInput)()
	m := pico.SessionMessage("room", "msg-reserved")
	m.Content = "queued"
	key, _, err := al.SessionFor(m)
	if err != nil {
		t.Fatal(err)
	}
	s := &al.scheduler
	ts := &turnState{sessionKey: key}
	al.setTestTurn(key, ts)
	defer al.setTestTurn(key, nil)
	if err = mb.PublishInbound(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	ticket := (<-mb.InboundChan()).Reservation.(*inputReservation)
	defer ticket.Release()
	push := func() error {
		_, err := s.pushEntry(key, transcript.Entry{Message: providers.Message{Role: "user", Content: "steer"}}, "")
		return err
	}
	for range MaxQueueSize - 1 {
		if err := push(); err != nil {
			t.Fatal(err)
		}
	}
	batch := s.dequeueScope(key)
	if len(batch) == 0 || push() == nil {
		t.Fatal("uncommitted steering freed capacity before injection")
	}
	s.requeue(key, batch)
	s.mu.Lock()
	ok := ticket.takeLocked(s, key) && !s.sessions[key].full()
	s.mu.Unlock()
	if !ok {
		t.Fatal("returning steering displaced a valid ticket")
	}
	s.dequeueScope(key)
	s.steeringInjected(ts)
	if err := push(); err != nil {
		t.Fatal("injection did not release capacity")
	}
}

func (r *cancellationRecorder) InputsCancelled(_ string, ids []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = append(r.ids, ids...)
}

func (r *cancellationRecorder) BeginTurn(_ string, _ string, _ time.Time) func(channels.TurnResult) {
	r.begins++
	return func(v channels.TurnResult) { r.terminal = v }
}

type failingSessionDeletion struct{}

func (failingSessionDeletion) GetSessionScope(string) *session.SessionScope { return nil }
func (failingSessionDeletion) DeleteSession(string) error {
	return errors.New("simulated delete failure")
}

func TestWithdrawnReservationsAreReportedOnAdministrativeAbort(t *testing.T) {
	for _, mode := range []string{"stop", "hard", "failed-delete"} {
		t.Run(mode, func(t *testing.T) {
			al, _, mb, _, cleanup := newTestAgentLoop(t)
			defer cleanup()
			defer al.Close()
			defer mb.Close()
			r := &cancellationRecorder{}
			al.channelManager = &staticChannelManager{channel: r}
			defer mb.TrackInbound(al.reserveInput)()
			m := pico.SessionMessage("test", "msg-ticket")
			m.Content = "waiting"
			key, _, err := al.SessionFor(m)
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			if err := mb.PublishInbound(ctx, m); err != nil {
				t.Fatal(err)
			}
			accepted := <-mb.InboundChan()
			if accepted.Reservation == nil {
				t.Fatal("missing reservation")
			}
			switch mode {
			case "stop":
				err = al.StopTurnAndWait(ctx, key, "")
			case "hard":
				err = al.HardAbortAndWait(ctx, key)
			case "failed-delete":
				err = al.DeleteSession(ctx, failingSessionDeletion{}, key, true)
				if err == nil || !strings.Contains(err.Error(), "simulated delete failure") {
					t.Fatalf("did not reach delete: %v", err)
				}
				err = nil
			}
			if err != nil {
				t.Fatal(err)
			}
			al.acceptRequest(ctx, accepted)
			al.scheduler.mu.Lock()
			retained := al.scheduler.sessions[key] != nil
			al.scheduler.mu.Unlock()
			if retained || !slices.Equal(r.ids, []string{m.Context.UserRecordID}) {
				t.Errorf("accepted input lost in %s, remaining slot=%t cancelled IDs=%v", mode, retained, r.ids)
			}
		})
	}
}

func TestReserveRejectsStoppingSessionWithoutWorker(t *testing.T) {
	al, _, mb, _, cleanup := newTestAgentLoop(t)
	defer cleanup()
	defer al.Close()
	defer mb.Close()
	defer mb.TrackInbound(al.reserveInput)()
	m := pico.SessionMessage("pending", "msg-pending")
	m.Content = "next"
	key, _, err := al.SessionFor(m)
	if err != nil {
		t.Fatal(err)
	}
	c, err := al.scheduler.pause(key, "", stopAndKeepProgress)
	if err != nil || !c.exclusive {
		t.Fatal("missing pause")
	}
	defer al.scheduler.resume(key)
	if err := mb.PublishInbound(t.Context(), m); !errors.Is(err, ErrSessionBusy) {
		t.Fatalf("transport admitted work into a blocked slot: %v", err)
	}
}

func TestPendingApprovalBypassesInputCapacity(t *testing.T) {
	al, _, mb, _, cleanup := newTestAgentLoop(t)
	defer cleanup()
	defer al.Close()
	defer mb.Close()
	defer mb.TrackInbound(al.reserveInput)()
	ctx := t.Context()
	for i := range MaxQueueSize {
		m := pico.SessionMessage("approvals", fmt.Sprintf("msg-%d", i))
		m.Content = "q"
		if err := mb.PublishInbound(ctx, m); err != nil {
			t.Fatal(err)
		}
		in := <-mb.InboundChan()
		defer in.Reservation.Release()
	}
	response := pico.SessionMessage("approvals", "msg-deny")
	response.Content = "ordinary input"
	if err := mb.PublishInbound(ctx, response); !errors.Is(err, ErrSessionBusy) {
		t.Fatalf("queue is not full: %v", err)
	}
	token := strings.Repeat("d", execApprovalTokenBytes*2)
	for _, text := range []string{"deny", "deny " + token} {
		pending := &pendingExecApproval{origin: response.Context, decision: make(chan bool, 1), ctx: ctx, expires: time.Now().Add(time.Minute)}
		al.pendingExecApprovals.Store(token, pending)
		response.Content = text
		response.Receipt = &bus.InboundReceipt{}
		if err := mb.PublishInbound(ctx, response); err != nil {
			t.Fatalf("approval blocked by full queue: %v", err)
		}
		in := <-mb.InboundChan()
		if response.Receipt.Control != "approval_reply" || in.Receipt != nil {
			t.Fatal("the admission result must reach the publisher only")
		}
		if _, ok := in.Reservation.(*approvalReply); !ok {
			t.Fatal("expected a bound control reply")
		}
		if _, _, ok := al.matchExecApproval(in); !ok || len(pending.decision) != 1 || <-pending.decision {
			t.Fatal("approval response not delivered")
		}
	}
}

type blockedHistoryRead struct {
	session.SessionStore
	entered, allow chan struct{}
}

func (s *blockedHistoryRead) GetHistory(context.Context, string) ([]providers.Message, error) {
	select {
	case <-s.entered:
	default:
		close(s.entered)
	}
	<-s.allow
	return nil, errors.New("simulated read failure")
}

func TestStopReportsWithdrawalsEvenIfInitialHistoryReadFails(t *testing.T) {
	al, a, cleanup := newTurnCoordTestLoop(t, &simpleConvProvider{})
	defer cleanup()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	const key = "pre-start"
	r := &cancellationRecorder{}
	al.channelManager = &staticChannelManager{channel: r}
	st := &blockedHistoryRead{SessionStore: a.Sessions, entered: make(chan struct{}), allow: make(chan struct{})}
	a.Sessions = st
	origin := pico.SessionMessage("room", "msg-source")
	opts := makeTestProcessOpts(key)
	opts.Dispatch.InboundContext = &origin.Context
	done := make(chan error, 1)
	go func() { _, err := al.runAgentLoop(ctx, a, opts); done <- err }()
	select {
	case <-st.entered:
	case err := <-done:
		t.Fatal(err)
	case <-ctx.Done():
		close(st.allow)
		t.Fatal("no initial read")
	}
	ts := al.getActiveTurnState(key)
	if ts == nil {
		close(st.allow)
		t.Fatal("no active turn")
	}
	m := pico.SessionMessage("room", "msg-pending")
	al.scheduler.requeue(key, steeringBatch{{origin: &m.Context, Entry: transcript.Entry{ID: m.Context.UserRecordID, Message: providers.Message{Role: "user", Content: "queued"}}}})
	ended := ts.Finished()
	stopping := make(chan error, 1)
	go func() { stopping <- al.StopTurnAndWait(ctx, key, "msg-source") }()
	select {
	case <-ended:
	case <-ctx.Done():
		close(st.allow)
		t.Fatal("timeout")
	}
	close(st.allow)
	e := <-done
	se := <-stopping
	if e == nil || se == nil {
		t.Fatalf("expected simulated read failure: %v, %v", e, se)
	}
	if !slices.Contains(r.ids, m.Context.UserRecordID) || !slices.Contains(r.ids, origin.Context.UserRecordID) {
		t.Errorf("missing cancellation on setup failure: starts=%d, ids=%v, stop=%v", r.begins, r.ids, se)
	}
}

func TestShortReplyCannotDecideALaterApproval(t *testing.T) {
	al, _, mb, _, cleanup := newTestAgentLoop(t)
	defer cleanup()
	defer al.Close()
	defer mb.Close()
	defer mb.TrackInbound(al.reserveInput)()
	m := pico.SessionMessage("control", "msg-short")
	m.Content = "deny"
	pending := func(id string) *pendingExecApproval {
		p := &pendingExecApproval{origin: m.Context, decision: make(chan bool, 1), expires: time.Now().Add(time.Minute), ctx: t.Context()}
		al.pendingExecApprovals.Store(id, p)
		return p
	}
	first := strings.Repeat("1", execApprovalTokenBytes*2)
	pending(first)
	if err := mb.PublishInbound(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	in := <-mb.InboundChan()
	if in.Reservation != nil {
		defer in.Reservation.Release()
	}
	al.pendingExecApprovals.Delete(first)
	next := pending(strings.Repeat("2", execApprovalTokenBytes*2))
	if _, _, ok := al.matchExecApproval(in); !ok || len(next.decision) != 0 {
		t.Fatal("a short reply was retargeted to the next approval")
	}
}
