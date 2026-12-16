package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestTimelineAppliesLiveChangesOnEitherSideOfHistory(t *testing.T) {
	for _, order := range []string{"history first", "socket first"} {
		t.Run(order, func(t *testing.T) {
			chat := &conversation{ctx: t.Context(), history: historyWindow{mode: historyInitial}}
			chat.edits = make(map[string]rowEdit)
			store := &AppStore{chat: chat}
			created := time.Unix(123, 0).UTC()
			history, _ := historyMessages(protocol.SessionDetail{Messages: []protocol.Message{
				{ID: "question", Index: 0, Role: "user", Content: "question"},
				{ID: "deleted", Index: 1, Role: "assistant", Content: "old"},
				{ID: "reply", Index: 2, Role: "assistant", Content: "old", CreatedAt: &created, Attachments: []protocol.Attachment{{Type: "image", URL: "/pico/media/1"}}},
				{ID: "status", Index: 3, Role: "assistant", Content: "kept"},
				{ID: "empty", Index: 4, Role: "assistant", Content: "cleared"},
			}}, "pico")
			install := func() { chat.mergeHistory(history, nil, historyInitial); chat.history.mode = historyIdle }
			if order == "history first" {
				install()
			}
			send := func(kind, id string, payload map[string]any) {
				t.Helper()
				store.ApplyPicoFrame(protocol.PicoFrame{Type: kind, ID: id, Payload: payload})
			}
			send(protocol.TypeMessageDelete, "deleted", nil)
			send(protocol.TypeMessageUpdate, "reply", map[string]any{"content": "revised", "final": true})
			send(protocol.TypeMessageUpdate, "status", map[string]any{"final": true})
			send(protocol.TypeMessageUpdate, "empty", map[string]any{"content": "", "final": true})
			send(protocol.TypeMessageCreate, "new", map[string]any{"content": "following"})
			if order == "socket first" {
				install()
			}
			rows := store.Snapshot().Messages
			var got []string
			for i, r := range rows {
				if chat.index(r.ID) != i {
					t.Fatalf("index mismatch for %q", r.ID)
				}
				got = append(got, r.Text)
			}
			if !reflect.DeepEqual(got, []string{"question", "revised", "kept", "", "following"}) {
				t.Fatalf("got %q", got)
			}
			if !rows[1].CreatedAt.Equal(created) || len(rows[1].Media) != 1 || !rows[1].Done {
				t.Fatalf("lost metadata: %+v", rows[1])
			}
			send(protocol.TypeMessageDelete, "reply", nil)
			send(protocol.TypeMessageUpdate, "new", map[string]any{"content": "last"})
			rows = store.Snapshot().Messages
			if len(rows) != 4 || rows[3].Text != "last" || chat.index("reply") != -1 || len(chat.positions) != 4 {
				t.Fatalf("after deletion: %+v, %+v", rows, chat.positions)
			}
		})
	}
}

func TestTimelineLocalKeysSurviveDeletion(t *testing.T) {
	chat := &conversation{}
	chat.addMessage(ChatMessage{Text: "one"})
	chat.addMessage(ChatMessage{Text: "two"})
	chat.removeMessage(chat.messages[0].ID)
	chat.addMessage(ChatMessage{Text: "three"})
	if len(chat.messages) != 2 || chat.index(chat.messages[0].ID) != 0 || chat.messages[0].ID == chat.messages[1].ID {
		t.Fatalf("timeline = %+v", chat.messageTimeline)
	}
}

func TestRecordedToolBatchSharesLiveIdentity(t *testing.T) {
	chat := &conversation{ctx: t.Context()}
	history, _ := historyMessages(protocol.SessionDetail{Messages: []protocol.Message{
		{ID: "a", Role: "assistant", ToolCalls: []protocol.SessionToolCall{{ID: "call", Name: "read_file", Arguments: `{"path":"one"}`}}},
		{ID: "b", Role: "tool", ToolCallID: "call", Content: "first", ToolState: "done"},
	}}, "pico")
	chat.mergeHistory(history, nil, historyInitial)
	chat.applyToolFrame("tool_calls", "next:tools", protocol.ChatPayload{
		ToolCalls: []protocol.ChatToolCall{{ID: "call"}},
	}, time.Now())
	store := &AppStore{chat: chat}
	store.ApplyPicoFrame(protocol.PicoFrame{Type: protocol.TypeMessageCreate, ID: "unscoped", Payload: map[string]any{
		"kind": "tool_result", "tool_call_id": "call", "content": "ambiguous", "state": "done",
	}})
	if len(chat.messages) != 2 || chat.messages[0].ToolCard.Output != "first" || chat.messages[1].ToolCard.Output != "" {
		t.Fatal("result without a batch ID was assigned to an unrelated call")
	}
	store.ApplyPicoFrame(protocol.PicoFrame{Type: protocol.TypeMessageCreate, ID: "result", Payload: map[string]any{
		"kind": "tool_result", "tool_batch_id": "a:tools", "tool_call_id": "call", "content": "revised", "state": "done",
	}})
	if len(chat.messages) != 2 || chat.messages[1].ToolCard.Output != "" || chat.messages[0].ToolCard.Output != "revised" || chat.messages[0].ToolCard.FilePath != "one" {
		t.Fatalf("replayed same call as a new row: %+v", chat.messages)
	}
}

func TestSnapshotSharesOnlyUnchangedRows(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	s.chat = &conversation{ctx: s.ctx, cancel: func() {}}
	s.chat.addMessage(ChatMessage{ID: "first", Kind: "user", Text: "first"})
	s.chat.addMessage(ChatMessage{ID: "reply", Kind: "assistant", Text: "a"})
	before := s.Snapshot()
	s.ApplyPicoFrame(protocol.PicoFrame{Type: protocol.TypeMessageUpdate, ID: "reply", Payload: map[string]any{"content": "ab", "final": true}})
	after := s.Snapshot()
	if before.Messages[0] != after.Messages[0] || before.Messages[1] == after.Messages[1] || before.Messages[1].Text != "a" || after.Messages[1].Text != "ab" {
		t.Fatalf("stream did not isolate a single edit: before %v after %v", before.Messages, after.Messages)
	}
	s.ApplyPicoFrame(protocol.PicoFrame{Type: protocol.TypeMessageDelete, ID: "first"})
	if len(s.Snapshot().Messages) != 1 || before.Messages[0].Text != "first" || after.Messages[1].Text != "ab" {
		t.Fatal("deletion changed a previous snapshot")
	}
}

func TestClearConfirmationCancelsPageAndKeepsSubsequentSend(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.chat = &conversation{ctx: s.ctx, cancel: func() {}, history: historyWindow{before: 50, request: &historyRequest{cancel: cancel}}}
	for _, row := range []ChatMessage{
		{ID: "old", Text: "history", delivery: deliveryStored},
		{ID: "clear", Text: "/clear", delivery: deliveryAccepted},
		{ID: "new", Text: "question", delivery: deliveryPending},
	} {
		s.chat.addMessage(row)
	}
	s.ApplyPicoFrame(protocol.PicoFrame{Type: protocol.TypeSessionCleared, Payload: map[string]any{"request_id": "clear"}})
	snap := s.Snapshot()
	if ctx.Err() == nil || snap.HistoryBusy || snap.HistoryBefore != 0 || len(snap.Messages) != 2 || snap.Messages[0].ID != "clear" || snap.Messages[1].ID != "new" {
		t.Fatalf("invalid clear result: %+v", snap.Messages)
	}
}

func BenchmarkUpdateLongConversation(b *testing.B) {
	s := NewAppStore(b.Context(), nil, nil)
	defer s.Close()
	s.chat = &conversation{ctx: s.ctx, cancel: func() {}}
	for range 5000 {
		s.chat.addMessage(ChatMessage{Kind: "assistant", Text: "message", Done: true})
	}
	s.chat.addMessage(ChatMessage{ID: "answer", Kind: "assistant"})
	event := protocol.PicoEvent{Type: protocol.TypeMessageUpdate, ID: "answer"}
	event.Payload.Content = new("next chunk")
	b.ReportAllocs()
	for b.Loop() {
		s.receivePicoFrame(s.chat, nil, event)
		if snap := s.Snapshot(); len(snap.Messages) != 5001 || snap.Messages[5000].Text != "next chunk" {
			b.Fatal("missed update")
		}
	}
}

func TestTurnTimingResumesOnGatewayClock(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	s.chat = &conversation{ctx: s.ctx, cancel: func() {}}
	// The server and device clocks deliberately disagree.
	const start int64 = 1800000000000
	send := func(kind string, offset int64, payload map[string]any) Snapshot {
		s.ApplyPicoFrame(protocol.PicoFrame{Type: kind, ID: "thought", Timestamp: start + offset, Payload: payload})
		return s.Snapshot()
	}
	typing := map[string]any{"turn_id": "request", "started_at": start}
	before := time.Now()
	first := send("typing.start", 0, typing)
	if first.WorkingSince.Before(before) || first.WorkingSince.After(time.Now()) {
		t.Fatalf("live timer uses a remote wall clock: %v", first.WorkingSince)
	}
	send("message.create", 2000, map[string]any{"kind": "thought", "content": "checking"})
	if duplicate := send("typing.start", 0, typing); !duplicate.WorkingSince.Equal(first.WorkingSince) {
		t.Fatal("duplicate start reset elapsed time")
	}
	s.chat.pauseTurn()
	before = time.Now()
	replay := send("typing.start", 7000, typing)
	local := replay.WorkingSince.Add(7 * time.Second)
	if replay.WaitingForReply || local.Before(before) || local.After(time.Now()) || len(replay.Turns) != 1 {
		t.Fatalf("lost live progress on reconnect: %+v", replay)
	}
	done := send("typing.stop", 12500, map[string]any{"turn_id": "request", "turn_status": "completed"})
	id := done.CurrentTurnID
	end := done.Turns[id]
	if done.Typing || !done.WorkingSince.IsZero() || id == "" || end.Status != protocol.TurnCompleted || end.StartedAt.UnixMilli() != start ||
		end.CompletedAt.Sub(end.StartedAt) != 12500*time.Millisecond || replay.Turns[id].Status != protocol.TurnRunning {
		t.Fatalf("wrong completion boundary: %+v", end)
	}

	// The timing belongs to the turn and survives late replies and refreshes.
	s.ApplyPicoFrame(protocol.PicoFrame{Type: "message.create", ID: "answer", Timestamp: start + 12501,
		Payload: map[string]any{"turn_id": id, "content": "done", "final": true}})
	rows := s.Snapshot().Messages
	if rows[0].TurnID != id || rows[1].TurnID != id || s.Snapshot().Turns[id] != end {
		t.Fatalf("reply lost its turn: %+v", rows)
	}
	page := protocol.SessionDetail{Messages: []protocol.Message{{ID: "answer", TurnID: id, Role: "assistant", Content: "done", ElapsedMS: 12345}}}
	history, turns := historyMessages(page, "pico")
	s.chat.mergeHistory(history, turns, historyRefresh)
	updated := s.Snapshot().Turns[id]
	if updated.ElapsedMS != 12345 || updated.StartedAt.UnixMilli() != start || done.Turns[id].ElapsedMS != 0 {
		t.Fatalf("lost live timestamps or stored duration on refresh: %+v", updated)
	}
}

func TestHistoryDurationSharedAcrossSegments(t *testing.T) {
	page := protocol.SessionDetail{Messages: []protocol.Message{{
		ID: "reply", TurnID: "input", Role: "assistant", ReasoningContent: "checking", Content: "one<|[SPLIT]|>two",
		Split: true, ElapsedMS: 12800,
	}}}
	rows, turns := historyMessages(page, "pico")
	if len(rows) != 3 || len(turns) != 1 || turns["input"].ElapsedMS != 12800 {
		t.Fatalf("expected a single turn: %+v %+v", rows, turns)
	}
	for _, m := range rows {
		if m.TurnID != "input" || m.UsageMeta != nil {
			t.Fatalf("incorrect segment: %+v", m)
		}
	}
}

func TestTurnIdentityIgnoresStaleFrames(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	s.chat = &conversation{ctx: s.ctx, cancel: func() {}}
	send := func(typ, id string, ms int64, p map[string]any) {
		s.ApplyPicoFrame(protocol.PicoFrame{Type: typ, ID: id, Timestamp: ms, Payload: p})
	}
	send("typing.start", "", 1000, map[string]any{"turn_id": "a", "started_at": 1000})
	send("message.create", "batch-a", 1100, map[string]any{"kind": "tool_calls", "turn_id": "a", "tool_calls": []any{readFileCall("same")}})
	send("typing.start", "", 2000, map[string]any{"turn_id": "b", "started_at": 2000})
	send("message.create", "batch-b", 2100, map[string]any{"kind": "tool_calls", "turn_id": "b", "tool_calls": []any{readFileCall("same")}})
	send("typing.stop", "", 2200, map[string]any{"turn_id": "a", "turn_status": "stopped"})
	send("typing.start", "", 2300, map[string]any{"turn_id": "a", "started_at": 1000})
	send("message.create", "late", 2400, map[string]any{"kind": "tool_result", "tool_batch_id": "batch-a", "turn_id": "a", "tool_call_id": "same", "content": "first"})
	send("message.create", "reply-a", 2500, map[string]any{"turn_id": "a", "final": true, "content": "late A", "usage": map[string]any{"elapsed_ms": 900}})
	snap := s.Snapshot()
	if !snap.Typing || snap.CurrentTurnID != "b" || len(snap.Turns) != 2 || snap.Turns["a"].Status != protocol.TurnStopped || len(snap.Messages) != 3 ||
		snap.Messages[0].ToolCard.Output != "first" || snap.Messages[1].ToolCard.State != "run" ||
		snap.Turns["a"].ElapsedMS != 900 || snap.Turns["b"].ElapsedMS != 0 {
		t.Fatalf("late frame crossed a turn: %+v", snap)
	}
	send("typing.stop", "", 3000, map[string]any{"turn_id": "b", "turn_status": "stopped"})
	done := s.Snapshot()
	if done.Typing || done.Messages[1].ToolCard.State != "stopped" || done.Messages[0].Stopped || !done.Messages[2].Stopped || done.Turns["b"].Status != protocol.TurnStopped {
		t.Fatalf("stopped the wrong work: %+v", done)
	}
}

func TestInvalidTurnEventsDoNotAffectActiveTurn(t *testing.T) {
	chat := &conversation{}
	start := time.UnixMilli(1000)
	chat.beginTurn(protocol.ChatPayload{}, start)
	if chat.running() || len(chat.turns) != 0 {
		t.Fatal("created a turn without an ID")
	}
	chat.beginTurn(protocol.ChatPayload{TurnID: "active"}, start)
	chat.addMessage(ChatMessage{ID: "pending", Kind: "user", Queued: true, delivery: deliveryPending})
	chat.beginTurn(protocol.ChatPayload{}, start.Add(time.Second))
	for _, p := range []protocol.ChatPayload{
		{TurnStatus: protocol.TurnStopped, CancelledInputIDs: []string{"pending"}},
		{TurnID: "active"},
		{TurnID: "active", TurnStatus: "unknown"},
	} {
		chat.endTurn(p, start.Add(time.Second))
		if !chat.running() || chat.turnID != "active" || len(chat.turns) != 1 || chat.messages[0].Cancelled() {
			t.Fatalf("invalid frame changed current turn: %+v", p)
		}
	}
	chat.addMessage(ChatMessage{ID: "tool", Kind: "tool", TurnID: "active", Stopped: true})
	chat.endTurn(protocol.ChatPayload{TurnID: "active", TurnStatus: protocol.TurnCompleted}, start.Add(2*time.Second))
	if chat.turns["active"].Status != protocol.TurnCompleted {
		t.Fatal("a single interrupted tool overrode the turn outcome")
	}
}

func TestReplayBeforeHistoryBindsActiveRows(t *testing.T) {
	const id = "q"
	for _, replayFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "replay first", false: "history first"}[replayFirst], func(t *testing.T) {
			s := NewAppStore(t.Context(), nil, nil)
			defer s.Close()
			s.chat = &conversation{ctx: s.ctx, cancel: func() {}}
			at := time.UnixMilli(100000)
			later := at.Add(2 * time.Second)
			replay := func() {
				s.ApplyPicoFrame(protocol.PicoFrame{Type: "typing.start", Timestamp: at.UnixMilli() + 4000, Payload: map[string]any{"started_at": at.UnixMilli(), "turn_id": id}})
			}
			if replayFirst {
				replay()
			}
			page := protocol.SessionDetail{Messages: []protocol.Message{
				{ID: "q", TurnID: id, Role: "user", Content: "question", CreatedAt: &at},
				{ID: "step", TurnID: id, Role: "assistant", Content: "intermediate", ReasoningContent: "thinking", CreatedAt: &later},
			}}
			rows, turns := historyMessages(page, "pico")
			s.chat.mergeHistory(rows, turns, historyInitial)
			if !replayFirst {
				replay()
			}
			snap := s.Snapshot()
			if !snap.Typing || snap.WaitingForReply || snap.Turns["q"].Status != protocol.TurnRunning || len(snap.Messages) != 3 {
				t.Fatalf("history lost the live turn: %+v", snap)
			}
			s.ApplyPicoFrame(protocol.PicoFrame{Type: "typing.stop", Timestamp: at.UnixMilli() + 5000, Payload: map[string]any{"turn_status": "stopped", "turn_id": id}})
			if end := s.Snapshot(); end.Turns["q"].Status != protocol.TurnStopped || !end.Messages[2].Stopped || snap.Messages[2].Stopped {
				t.Fatalf("stop did not settle the restored turn: %+v", end)
			}
		})
	}
}
