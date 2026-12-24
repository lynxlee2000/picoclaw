package store

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/teststream"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestTurnHTTPStopBeforeSocketReceipt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/sessions/key/stop" || r.URL.Query().Get("turn_id") != "a" {
			t.Errorf("invalid request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c, err := client.New(srv.URL, "fake")
	if err != nil {
		t.Fatal(err)
	}
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	s.chat = &conversation{
		ctx: s.ctx, cancel: func() {}, gateway: &gatewayState{client: c, ctx: s.ctx},
		session: protocol.SessionSummary{Key: "key", ChatID: "main"},
	}
	start := time.Now().UnixMilli()
	started := teststream.RunStarted("a", time.UnixMilli(start))
	teststream.Apply(s, teststream.AtMS(start, started)...)
	if !s.chat.running() {
		t.Fatal("no start")
	}
	if r := <-s.StopTurn("a"); r.Err != nil {
		t.Fatal(r.Err)
	}
	if s.chat.running() || s.chat.turns["a"].Status != protocol.TurnStopped {
		t.Fatal("no HTTP stop")
	}
	teststream.Apply(s, teststream.AtMS(start+2222, teststream.RunFinished("a", protocol.TurnStopped, 2211))...)
	if got := s.chat.turns["a"]; got.ElapsedMS != 2211 || got.CompletedAt.UnixMilli() != start+2222 {
		t.Errorf("authoritative timing after HTTP 204 ignored: %+v", got)
	}
	teststream.Apply(s, teststream.AtMS(start+2322, started)...)
	if s.chat.running() {
		t.Error("replaying a stale start after stop can restart the indicator")
	}
}

func TestStopReceiptAfterDisconnectSettlesOnlyItsOwnTurn(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		s.chat.pauseTurn()
		s.chat.beginTurn(protocol.RunStartedPayload{RunID: "next"}, time.Now())
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c, err := client.New(srv.URL, "test")
	if err != nil {
		t.Fatal(err)
	}
	s.chat = &conversation{
		ctx: s.ctx, cancel: func() {}, gateway: &gatewayState{client: c, ctx: s.ctx},
		session: protocol.SessionSummary{Key: "key", ChatID: "room"},
	}
	s.chat.beginTurn(protocol.RunStartedPayload{RunID: "first"}, time.Now())
	if r := <-s.StopTurn("first"); r.Err != nil {
		t.Fatal(r.Err)
	}
	snap := s.Snapshot()
	if !snap.Typing || snap.CurrentTurnID != "next" || snap.Turns["first"].Status != protocol.TurnStopped || snap.WorkingSince.IsZero() {
		t.Fatalf("HTTP receipt affected another clock: %+v", snap.Turns)
	}
}

func TestTurnRejectsReplayAtSameMillisecond(t *testing.T) {
	chat := &conversation{}
	at := time.Now().Truncate(time.Millisecond)
	a, b := protocol.RunStartedPayload{RunID: "a"}, protocol.RunStartedPayload{RunID: "b"}
	a.StartedAt.Time = at
	b.StartedAt.Time = at
	chat.beginTurn(a, at)
	chat.beginTurn(b, at)
	if !chat.running() || chat.turnID != "b" {
		t.Fatal("invalid setup")
	}
	chat.beginTurn(a, at)
	if chat.turnID != "b" {
		t.Errorf("replayed start replaced b before the receipt, id=%s", chat.turnID)
	}
	chat.endTurn(protocol.RunFinishedPayload{RunID: "a", Outcome: protocol.OutcomeFor(protocol.TurnCompleted)}, at)
	chat.beginTurn(a, at)
	if chat.turnID != "b" || !chat.running() || !chat.settled("a") {
		t.Errorf("replayed start replaced b after the receipt, id=%s", chat.turnID)
	}
}

func TestDelayedStopClickCannotTargetTheNextTurn(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	s.chat = &conversation{ctx: s.ctx, cancel: func() {}, gateway: &gatewayState{ctx: s.ctx}}
	now := time.Now()
	s.chat.beginTurn(protocol.RunStartedPayload{RunID: "first"}, now)
	shown := s.Snapshot().CurrentTurnID
	s.chat.endTurn(protocol.RunFinishedPayload{RunID: shown, Outcome: protocol.OutcomeFor(protocol.TurnCompleted)}, now)
	s.chat.beginTurn(protocol.RunStartedPayload{RunID: "next"}, now)
	if r := <-s.StopTurn(shown); r.Err != nil {
		t.Fatal(r.Err)
	}
	if !s.chat.running() || s.chat.turnID != "next" || s.chat.stop != nil {
		t.Fatal("stale stop affected the next request")
	}
}

func TestTurnFeedbackSettlesRegardlessOfReceiptOrder(t *testing.T) {
	for status, want := range map[protocol.TurnStatus]string{
		protocol.TurnCompleted: "done", protocol.TurnStopped: "stopped", protocol.TurnFailed: "failed",
	} {
		for _, order := range []string{"live", "refresh", "late"} {
			t.Run(string(status)+"/"+order, func(t *testing.T) {
				chat := &conversation{}
				now := time.Now()
				chat.beginTurn(protocol.RunStartedPayload{RunID: "a"}, now)
				end := func() { chat.completeRun("a", status, protocol.RunMetadata{}, now) }
				if order == "late" {
					end()
				}
				chat.applyToolCard(toolUpdate{kind: "tool_feedback", rowID: "feedback", turnID: "a", state: "run"}, now)
				if order != "late" && chat.messages[0].delivery != deliveryTemporary {
					t.Fatal("progress was not retained during execution")
				}
				switch order {
				case "live":
					end()
				case "refresh":
					chat.pauseTurn()
					chat.mergeHistory([]ChatMessage{{ID: "a", Kind: "user", TurnID: "a", Done: true}}, map[string]Turn{"a": {Status: status}}, historyRefresh)
				}
				i := chat.index("feedback")
				if i < 0 || chat.messages[i].delivery != deliveryLive || chat.messages[i].ToolCard.State != want ||
					!chat.messages[i].Done || chat.activity[0].State != want {
					t.Fatalf("progress after %s: %+v", order, chat.activity)
				}
			})
		}
	}
}

func TestCancelledInputsIgnoreLateAcknowledgementsAndStaleReceipts(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	ch := &conversation{ctx: s.ctx, cancel: func() {}}
	s.chat = ch
	ch.addMessage(ChatMessage{Kind: "user", ID: "unsent", TurnID: "unsent", Queued: true, delivery: deliveryPending})
	ch.addMessage(ChatMessage{Kind: "user", ID: "consumed", TurnID: "a", Steered: true, delivery: deliveryAccepted})
	ch.addMessage(ChatMessage{Kind: "user", ID: "accepted", TurnID: "accepted", Done: true, delivery: deliveryAccepted})
	ch.addMessage(ChatMessage{Kind: "user", ID: "new", TurnID: "new", Queued: true, delivery: deliveryPending})
	ch.beginTurn(protocol.RunStartedPayload{RunID: "b"}, time.Now())
	teststream.Apply(s, teststream.InputCancelled("unsent"))
	ch.endTurn(
		protocol.RunFinishedPayload{
			RunID:       "a",
			Outcome:     protocol.OutcomeFor(protocol.TurnStopped),
			RunMetadata: protocol.RunMetadata{CancelledInputIDs: []string{"consumed", "accepted"}},
		},
		time.Now(),
	)
	teststream.Apply(s, teststream.InputAck("unsent", ""))
	if !ch.running() || ch.turnID != "b" || !ch.messages[0].Cancelled() || !ch.messages[2].Cancelled() || ch.messages[1].Cancelled() || ch.messages[3].Cancelled() {
		t.Fatalf("late stop changed another request: %+v", ch.messages)
	}
}

func TestSessionReplyBeforeOptimisticInput(t *testing.T) {
	for _, ackFirst := range []bool{false, true} {
		name := "before ack"
		if ackFirst {
			name = "after ack"
		}
		t.Run(name, func(t *testing.T) {
			chat := &conversation{ctx: t.Context()}
			s := &AppStore{chat: chat}
			chat.addMessage(ChatMessage{ID: "approve", TurnID: "approve", Kind: "user", delivery: deliveryPending, Queued: true})
			if ackFirst {
				teststream.Apply(s, teststream.InputAck("approve", ""))
			}
			teststream.Apply(s, teststream.AssistantText("", "review", "pending", true)...)
			if !ackFirst {
				teststream.Apply(s, teststream.InputAck("approve", ""))
			}
			teststream.Apply(s, teststream.RunStarted("approve", time.Now()))
			teststream.Apply(s, teststream.AssistantText("approve", "result", "approved", true)...)
			teststream.Apply(s, teststream.RunFinished("approve", protocol.TurnCompleted, 10))
			teststream.Apply(s, teststream.AssistantText("", "later", "new notice", true)...)
			for i, id := range []string{"review", "approve", "result", "later"} {
				if chat.index(id) != i || chat.messages[i].ID != id {
					t.Fatalf("%s: want position %d, got %v", id, i, chat.positions)
				}
			}
			if chat.messages[0].Text != "pending" || chat.messages[0].TurnID != "" || chat.messages[1].Queued {
				t.Fatal("session reply or input receipt attached to wrong row")
			}
		})
	}
}

func TestSessionRepliesPreserveQueuedInputOrder(t *testing.T) {
	chat := &conversation{ctx: t.Context()}
	s := &AppStore{chat: chat}
	for _, id := range []string{"first", "second"} {
		chat.addMessage(ChatMessage{ID: id, TurnID: id, Kind: "user", delivery: deliveryPending})
	}
	for _, id := range []string{"notice1", "notice2"} {
		teststream.Apply(s, teststream.AssistantText("", id, id, true)...)
	}
	teststream.Apply(s, teststream.RunStarted("first", time.Now()))
	teststream.Apply(s, teststream.AssistantText("first", "answer", "answer", true)...)
	for i, id := range []string{"notice1", "notice2", "first", "second", "answer"} {
		if chat.index(id) != i || chat.messages[i].ID != id {
			t.Fatalf("%s: want position %d, got %v", id, i, chat.positions)
		}
	}
}
