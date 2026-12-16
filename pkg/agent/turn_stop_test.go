package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

func TestUserStopClosesOnlyUnansweredCalls(t *testing.T) {
	h := newParHarness(t, 1, []providers.ToolCall{
		parCall("done", "echo_text", map[string]any{"text": "already saved"}),
		parCall("busy", "cancel_tool", map[string]any{}),
		parCall("pending", "echo_text", map[string]any{"text": "must not run"}),
	})
	started := make(chan struct{})
	h.al.RegisterTool(&echoTextTool{})
	h.al.RegisterTool(&interruptibleTool{name: "cancel_tool", started: started})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const key = "par-session"
	agent := h.al.registry.GetDefaultAgent()
	opts := makeTestProcessOpts(key)
	opts.Dispatch.UserMessage = "inspect the files"
	finished := make(chan error, 1)
	go func() {
		_, err := h.al.runAgentLoop(ctx, agent, opts)
		finished <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("second call did not start")
	}
	if err := h.al.StopTurnAndWait(ctx, key, ""); err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	history, err := agent.Sessions.GetHistory(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	clean := sanitizeHistoryForProvider(history)
	if len(clean) != 6 || len(clean[1].ToolCalls) != 3 || clean[2].ToolCallID != "done" || clean[2].Content != "already saved" ||
		clean[3].ToolCallID != "busy" || clean[4].ToolCallID != "pending" || clean[4].Content == "must not run" ||
		!strings.Contains(clean[5].Content, "user stopped") {
		t.Fatalf("incomplete or duplicated tool batch: %+v", clean)
	}
	if h.provider.calls != 1 {
		t.Fatalf("stop triggered %d model calls", h.provider.calls)
	}
}

func TestUserStopKeepsNewRequestsOutsideCancelledWorker(t *testing.T) {
	al, _, _, _, cleanup := newTestAgentLoop(t)
	defer cleanup()
	const key = "stop-handoff"
	worker := al.scheduler.slotLocked(key).claim(t.Context())
	old := &turnState{sessionKey: key, opts: makeTestProcessOpts(key)}
	al.setTestTurn(key, old)
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() { done <- al.StopTurnAndWait(ctx, key, "") }()
	select {
	case <-worker.ctx.Done():
	case <-ctx.Done():
		t.Fatal("worker not cancelled")
	}
	// Hold the old owner in cleanup until the next request is admitted.
	msg := testInboundMessage(bus.InboundMessage{Channel: "pico", ChatID: "pico:follow", SenderID: "u", Content: "new direction"})
	if notice := al.submit(ctx, key, "main", msg); notice != "" {
		t.Errorf("follow-up rejected: %s", notice)
	}
	// An unscoped /stop from a second client must join the old cancellation,
	// not detach the new request that is waiting behind it.
	if _, err := al.stopActiveTurnForSession(key); err != nil {
		t.Errorf("repeated stop: %v", err)
	}
	al.scheduler.mu.Lock()
	slot := al.scheduler.sessions[key]
	queued := len(slot.waiting) == 1 && slot.waiting[0].msg.Content == "new direction" && len(slot.queue) == 0
	// This fixture only checks admission; it does not run a second worker.
	waiting := slot.waiting
	slot.waiting = nil
	al.scheduler.mu.Unlock()
	for _, r := range waiting {
		al.requests.release(r.ctx)
	}
	al.releaseTurn(key, old, nil)
	al.finishSession(key, worker)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !queued {
		t.Fatal("follow-up lost or injected into cancelled worker")
	}
}

func TestUserStopBeforeRegistrationWithdrawsOnlyOwnedInputs(t *testing.T) {
	var s sessionScheduler
	const key = "shared-session"
	request := func(chat, id string) sessionRequest {
		return sessionRequest{ctx: t.Context(), msg: bus.InboundMessage{Context: bus.InboundContext{
			Channel: "pico", ChatID: chat, UserRecordID: id,
		}}}
	}
	slot := s.slotLocked(key)
	w := slot.claimRequest(request("one", "first"))
	defer w.cancel()
	slot.queue = []*steeringEntry{{pending: &steeringWork{msg: request("one", "preparing").msg}}}
	slot.waiting = []sessionRequest{request("two", "waiting")}
	control, err := s.pause(key, "", stopAndKeepProgress)
	if err != nil {
		t.Fatal(err)
	}
	one, two := inputDestination{"pico", "one"}, inputDestination{"pico", "two"}
	if strings.Join(control.cancelled[one], ",") != "first,preparing" ||
		strings.Join(control.cancelled[two], ",") != "waiting" || len(slot.queue)+len(slot.waiting) != 0 {
		t.Fatalf("wrong cancellation recipients: %+v", control.cancelled)
	}
}

func TestStopBeforeSetupPreservesOnlyHistoryEnabledInput(t *testing.T) {
	al, agent, cleanup := newTurnCoordTestLoop(t, &simpleConvProvider{})
	defer cleanup()
	for _, plain := range []bool{true, false} {
		opts := makeTestProcessOpts("private")
		if plain {
			opts.Dispatch.SessionKey = "visible"
		}
		opts.NoHistory = !plain
		ts := newTurnState(agent, opts, turnEventScope{})
		if err := al.keepStoppedTurn(t.Context(), ts, nil); err != nil {
			t.Fatal(err)
		}
		history, err := agent.Sessions.GetHistory(t.Context(), ts.sessionKey)
		if err != nil {
			t.Fatal(err)
		}
		if plain && (len(history) != 2 || history[0].Content != opts.Dispatch.UserMessage || history[1].Role != "assistant") {
			t.Fatalf("lost initial message: %+v", history)
		}
		if !plain && len(history) != 0 {
			t.Fatal("history-free stop persisted input")
		}
	}
}

func TestStoppedTurnDoesNotDuplicateCommittedAnswer(t *testing.T) {
	al, agent, cleanup := newTurnCoordTestLoop(t, &simpleConvProvider{})
	defer cleanup()
	ts := newTurnState(agent, makeTestProcessOpts("final"), turnEventScope{})
	for _, entry := range []transcript.Entry{ts.inputEntry(), {ID: "reply", Message: providers.Message{Role: "assistant", Content: "already final"}}} {
		if err := ts.appendEntry(t.Context(), al, entry); err != nil {
			t.Fatal(err)
		}
	}
	if err := al.keepStoppedTurn(t.Context(), ts, nil); err != nil {
		t.Fatal(err)
	}
	history, err := agent.Sessions.GetHistory(t.Context(), "final")
	if err != nil || len(history) != 2 || history[1].Content != "already final" {
		t.Fatalf("history=%+v err=%v", history, err)
	}
}
