package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/app/internal/teststream"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestTimelineAppliesLiveChangesOnEitherSideOfHistory(t *testing.T) {
	for _, order := range []string{"history first", "socket first"} {
		t.Run(order, func(t *testing.T) {
			chat := &conversation{ctx: t.Context(), history: historyWindow{mode: historyInitial}}
			chat.edits = make(map[string]rowEdit)
			store := &AppStore{chat: chat}
			created := time.Unix(123, 0).UTC()
			history, _ := historyMessages(
				protocol.SessionDetail{
					Messages: []protocol.Message{
						{
							ID:              "question",
							Role:            "user",
							Content:         "question",
							MessageMetadata: protocol.MessageMetadata{Index: 0},
						},
						{
							ID:              "deleted",
							Role:            "assistant",
							Content:         "old",
							MessageMetadata: protocol.MessageMetadata{Index: 1},
						},
						{
							ID:      "reply",
							Role:    "assistant",
							Content: "old",
							MessageMetadata: protocol.MessageMetadata{
								Index:       2,
								CreatedAt:   &created,
								Attachments: []protocol.Attachment{{Type: "image", URL: "/pico/media/1"}},
							},
						},
						{
							ID:              "status",
							Role:            "assistant",
							Content:         "kept",
							MessageMetadata: protocol.MessageMetadata{Index: 3},
						},
						{
							ID:              "empty",
							Role:            "assistant",
							Content:         "cleared",
							MessageMetadata: protocol.MessageMetadata{Index: 4},
						},
					},
				},
				"pico",
			)
			install := func() { chat.mergeHistory(history, nil, historyInitial); chat.history.mode = historyIdle }
			if order == "history first" {
				install()
			}
			teststream.Apply(store,
				teststream.Retract("deleted"),
				teststream.ReplaceText("", "reply", "revised"),
				teststream.TextEnd("", protocol.TextMessageEndPayload{MessageID: "reply"}),
				teststream.TextEnd("", protocol.TextMessageEndPayload{MessageID: "status"}),
				teststream.ReplaceText("", "empty", ""),
				teststream.TextEnd("", protocol.TextMessageEndPayload{MessageID: "empty"}),
			)
			teststream.Apply(store, teststream.AssistantText("", "new", "following", false)...)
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
			teststream.Apply(store,
				teststream.Retract("reply"),
				teststream.ReplaceText("", "new", "last"),
			)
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
	history, _ := historyMessages(
		protocol.SessionDetail{
			Messages: []protocol.Message{
				{
					ID:   "a",
					Role: "assistant",
					ToolCalls: []protocol.SessionToolCall{
						{
							ID:           protocol.ToolCallID("a", "call", 0),
							ToolFunction: protocol.ToolFunction{Name: "read_file", Arguments: `{"path":"one"}`},
						},
					},
				},
				{
					ID:              "b",
					Role:            "tool",
					ToolCallID:      protocol.ToolCallID("a", "call", 0),
					Content:         "first",
					MessageMetadata: protocol.MessageMetadata{State: "done"},
				},
			},
		},
		"pico",
	)
	chat.mergeHistory(history, nil, historyInitial)
	chat.applyToolCard(
		toolUpdate{
			kind:   "tool_calls",
			rowID:  protocol.ToolCallID("next", "call", 0),
			callID: "call",
			wireID: "next:tools",
			state:  "run",
		},
		time.Now(),
	)
	store := &AppStore{chat: chat}
	teststream.Apply(store, teststream.ToolResult("", "unscoped", "", "call", "ambiguous", "done", ""))
	if len(chat.messages) != 2 || chat.messages[0].ToolCard.Output != "first" || chat.messages[1].ToolCard.Output != "" {
		t.Fatal("result without a batch ID was assigned to an unrelated call")
	}
	teststream.Apply(store, teststream.ToolResult("", "result", "a", "call", "revised", "done", ""))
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
	teststream.Apply(s,
		teststream.ReplaceText("", "reply", "ab"),
		teststream.TextEnd("", protocol.TextMessageEndPayload{MessageID: "reply"}),
	)
	after := s.Snapshot()
	if before.Messages[0] != after.Messages[0] || before.Messages[1] == after.Messages[1] || before.Messages[1].Text != "a" || after.Messages[1].Text != "ab" {
		t.Fatalf("stream did not isolate a single edit: before %v after %v", before.Messages, after.Messages)
	}
	teststream.Apply(s, teststream.Retract("first"))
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
	teststream.Apply(s, teststream.SessionCleared("clear"))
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
	event := protocol.MustStreamFrame(
		protocol.EventTextMessageContent,
		"",
		"",
		protocol.TextMessageContentPayload{MessageID: "answer", Delta: "next chunk"},
	)
	b.ReportAllocs()
	for b.Loop() {
		s.receiveStreamFrame(s.chat, nil, event)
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
	send := func(offset int64, frames ...protocol.StreamFrame) Snapshot {
		teststream.Apply(s, teststream.AtMS(start+offset, frames...)...)
		return s.Snapshot()
	}
	started := teststream.RunStarted("request", time.UnixMilli(start))
	before := time.Now()
	first := send(0, started)
	if first.WorkingSince.Before(before) || first.WorkingSince.After(time.Now()) {
		t.Fatalf("live timer uses a remote wall clock: %v", first.WorkingSince)
	}
	send(2000, teststream.Thought("", "thought", "checking", false)...)
	if duplicate := send(0, started); !duplicate.WorkingSince.Equal(first.WorkingSince) {
		t.Fatal("duplicate start reset elapsed time")
	}
	s.chat.pauseTurn()
	before = time.Now()
	replay := send(7000, started)
	local := replay.WorkingSince.Add(7 * time.Second)
	if replay.WaitingForReply || local.Before(before) || local.After(time.Now()) || len(replay.Turns) != 1 {
		t.Fatalf("lost live progress on reconnect: %+v", replay)
	}
	done := send(12500, teststream.RunFinished("request", protocol.TurnCompleted, 0))
	id := done.CurrentTurnID
	end := done.Turns[id]
	if done.Typing || !done.WorkingSince.IsZero() || id == "" || end.Status != protocol.TurnCompleted || end.StartedAt.UnixMilli() != start ||
		end.CompletedAt.Sub(end.StartedAt) != 12500*time.Millisecond || replay.Turns[id].Status != protocol.TurnRunning {
		t.Fatalf("wrong completion boundary: %+v", end)
	}

	// The timing belongs to the turn and survives late replies and refreshes.
	send(12501, teststream.AssistantText(id, "answer", "done", true)...)
	rows := s.Snapshot().Messages
	if rows[0].TurnID != id || rows[1].TurnID != id || s.Snapshot().Turns[id] != end {
		t.Fatalf("reply lost its turn: %+v", rows)
	}
	page := protocol.SessionDetail{
		Messages: []protocol.Message{
			{
				ID:              "answer",
				Role:            "assistant",
				Content:         "done",
				MessageMetadata: protocol.MessageMetadata{TurnID: id, ElapsedMS: 12345},
			},
		},
	}
	history, turns := historyMessages(page, "pico")
	s.chat.mergeHistory(history, turns, historyRefresh)
	updated := s.Snapshot().Turns[id]
	if updated.ElapsedMS != 12345 || updated.StartedAt.UnixMilli() != start || done.Turns[id].ElapsedMS != 0 {
		t.Fatalf("lost live timestamps or stored duration on refresh: %+v", updated)
	}
}

func TestHistoryDurationSharedAcrossSegments(t *testing.T) {
	page := protocol.SessionDetail{
		Messages: []protocol.Message{
			{
				ID:              "reply:thought",
				Role:            "reasoning",
				Content:         "checking",
				MessageMetadata: protocol.MessageMetadata{TurnID: "input"},
			},
			{
				ID:              "reply",
				Role:            "assistant",
				Content:         "one",
				MessageMetadata: protocol.MessageMetadata{TurnID: "input"},
			},
			{
				ID:              "reply:part:1",
				Role:            "assistant",
				Content:         "two",
				MessageMetadata: protocol.MessageMetadata{TurnID: "input", ElapsedMS: 12800},
			},
		},
	}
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

func TestHistoryUsesCardTurnIDsWithoutInferringOwnership(t *testing.T) {
	page := protocol.SessionDetail{
		Messages: []protocol.Message{
			{Role: "assistant", MessageMetadata: protocol.MessageMetadata{SurfaceID: "before"}},
			{Role: "user", Content: "first", MessageMetadata: protocol.MessageMetadata{TurnID: "one"}},
			{Role: "assistant", MessageMetadata: protocol.MessageMetadata{SurfaceID: "canvas"}},
			{Role: "assistant", MessageMetadata: protocol.MessageMetadata{SurfaceID: "card"}},
			{
				Role:            "assistant",
				MessageMetadata: protocol.MessageMetadata{TurnID: "one", TurnStatus: protocol.TurnCompleted},
			},
			{Role: "assistant", MessageMetadata: protocol.MessageMetadata{SurfaceID: "between"}},
			{Role: "user", Content: "second", MessageMetadata: protocol.MessageMetadata{TurnID: "two"}},
			{Role: "assistant", MessageMetadata: protocol.MessageMetadata{SurfaceID: "after"}},
		},
	}
	rows, _ := historyMessages(page, "pico")
	var got []string
	for _, row := range rows {
		got = append(got, row.TurnID)
	}
	if !reflect.DeepEqual(got, []string{"", "one", "", "", "", "two", ""}) {
		t.Fatalf("incorrect card owners: %q", got)
	}
}

func TestTurnUsageSurvivesRefreshAndLateDelivery(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	s.chat = &conversation{ctx: s.ctx, cancel: func() {}}
	report := &protocol.UsageMeta{UsageTotals: protocol.UsageTotals{InputTokens: 70, OutputTokens: 35}}
	teststream.Apply(s,
		teststream.RunStarted("q", time.Time{}),
		protocol.MustStreamFrame(protocol.EventRunFinished, "", "q", protocol.RunFinishedPayload{
			RunID:       "q",
			Outcome:     protocol.OutcomeFor(protocol.TurnCompleted),
			RunMetadata: protocol.RunMetadata{ElapsedMS: 3000, Usage: report},
		}),
	)
	before := s.Snapshot()
	teststream.Apply(s,
		teststream.TextContent("q", "a", "reply"),
		teststream.TextEnd(
			"q",
			protocol.TextMessageEndPayload{
				MessageID:       "a",
				TextEndMetadata: protocol.TextEndMetadata{ModelName: "demo", Usage: report},
			},
		),
	)
	// An older server may omit usage on refresh even after a live report.
	history, turns := historyMessages(
		protocol.SessionDetail{
			Messages: []protocol.Message{
				{
					ID:              "a",
					Role:            "assistant",
					Content:         "reply",
					MessageMetadata: protocol.MessageMetadata{TurnID: "q", TurnStatus: protocol.TurnCompleted},
				},
			},
		},
		"pico",
	)
	s.chat.mergeHistory(history, turns, historyRefresh)
	if got := s.Snapshot().Turns["q"].Usage; got.InputTokens != 70 || got.OutputTokens != 35 || got.Model != "demo" ||
		before.Turns["q"].Usage.Model != "" {
		t.Fatalf("live usage changed on refresh: %+v, before: %+v", got, before.Turns["q"].Usage)
	}
	teststream.Apply(
		s,
		teststream.RunStarted("next", time.Time{}),
		protocol.MustStreamFrame(
			protocol.EventRunError,
			"",
			"next",
			protocol.RunErrorPayload{
				RunMetadata: protocol.RunMetadata{
					Usage: &protocol.UsageMeta{UsageTotals: protocol.UsageTotals{TotalTokens: 9}},
				},
			},
		),
	)
	if turns := s.Snapshot().Turns; turns["next"].Usage.TotalTokens != 9 || turns["q"].Usage.InputTokens != 70 {
		t.Fatalf("usage crossed turns: %+v", turns)
	}
}

func TestTurnIdentityIgnoresStaleFrames(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	s.chat = &conversation{ctx: s.ctx, cancel: func() {}}
	send := func(ms int64, frames ...protocol.StreamFrame) {
		teststream.Apply(s, teststream.AtMS(ms, frames...)...)
	}
	send(1000, teststream.RunStarted("a", time.UnixMilli(1000)))
	send(1100, teststream.ToolCall("a", "batch-a", 0, "same", "read_file", "", "")...)
	send(2000, teststream.RunStarted("b", time.UnixMilli(2000)))
	send(2100, teststream.ToolCall("b", "batch-b", 0, "same", "read_file", "", "")...)
	send(2200, teststream.RunFinished("a", protocol.TurnStopped, 0))
	send(2300, teststream.RunStarted("a", time.UnixMilli(1000)))
	send(2400, teststream.ToolResult("a", "late", "batch-a", "same", "first", "", ""))
	send(2500,
		teststream.TextStart("a", protocol.TextMessageStartPayload{MessageID: "reply-a", Role: "assistant"}),
		teststream.TextContent("a", "reply-a", "late A"),
		teststream.TextEnd("a", protocol.TextMessageEndPayload{
			MessageID: "reply-a", TextEndMetadata: protocol.TextEndMetadata{Usage: &protocol.UsageMeta{ElapsedMS: 900}},
		}),
	)
	snap := s.Snapshot()
	if !snap.Typing || snap.CurrentTurnID != "b" || len(snap.Turns) != 2 || snap.Turns["a"].Status != protocol.TurnStopped || len(snap.Messages) != 3 ||
		snap.Messages[0].ToolCard.Output != "first" || snap.Messages[1].ToolCard.State != "run" ||
		snap.Turns["a"].ElapsedMS != 900 || snap.Turns["b"].ElapsedMS != 0 {
		t.Fatalf("late frame crossed a turn: %+v", snap)
	}
	send(3000, teststream.RunFinished("b", protocol.TurnStopped, 0))
	done := s.Snapshot()
	if done.Typing || done.Messages[1].ToolCard.State != "stopped" || done.Messages[0].Stopped || !done.Messages[2].Stopped || done.Turns["b"].Status != protocol.TurnStopped {
		t.Fatalf("stopped the wrong work: %+v", done)
	}
}

func TestInvalidTurnEventsDoNotAffectActiveTurn(t *testing.T) {
	chat := &conversation{}
	start := time.UnixMilli(1000)
	chat.beginTurn(protocol.RunStartedPayload{}, start)
	if chat.running() || len(chat.turns) != 0 {
		t.Fatal("created a turn without an ID")
	}
	chat.beginTurn(protocol.RunStartedPayload{RunID: "active"}, start)
	chat.addMessage(ChatMessage{ID: "pending", Kind: "user", Queued: true, delivery: deliveryPending})
	chat.beginTurn(protocol.RunStartedPayload{}, start.Add(time.Second))
	for _, p := range []protocol.RunFinishedPayload{
		{Outcome: protocol.OutcomeFor(protocol.TurnStopped), RunMetadata: protocol.RunMetadata{CancelledInputIDs: []string{"pending"}}},
		{RunID: "active", Outcome: protocol.RunOutcome{Type: "unknown"}},
	} {
		chat.endTurn(p, start.Add(time.Second))
		if !chat.running() || chat.turnID != "active" || len(chat.turns) != 1 || chat.messages[0].Cancelled() {
			t.Fatalf("invalid frame changed current turn: %+v", p)
		}
	}
	chat.addMessage(ChatMessage{ID: "tool", Kind: "tool", TurnID: "active", Stopped: true})
	chat.endTurn(
		protocol.RunFinishedPayload{RunID: "active", Outcome: protocol.OutcomeFor(protocol.TurnCompleted)},
		start.Add(2*time.Second),
	)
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
				teststream.Apply(s, teststream.AtMS(at.UnixMilli()+4000, teststream.RunStarted(id, at))...)
			}
			if replayFirst {
				replay()
			}
			page := protocol.SessionDetail{
				Messages: []protocol.Message{
					{
						ID:              "q",
						Role:            "user",
						Content:         "question",
						MessageMetadata: protocol.MessageMetadata{TurnID: id, CreatedAt: &at},
					},
					{
						ID:              "step:thought",
						Role:            "reasoning",
						Content:         "thinking",
						MessageMetadata: protocol.MessageMetadata{TurnID: id, CreatedAt: &later},
					},
					{
						ID:              "step",
						Role:            "assistant",
						Content:         "intermediate",
						MessageMetadata: protocol.MessageMetadata{TurnID: id, CreatedAt: &later},
					},
				},
			}
			rows, turns := historyMessages(page, "pico")
			s.chat.mergeHistory(rows, turns, historyInitial)
			if !replayFirst {
				replay()
			}
			snap := s.Snapshot()
			if !snap.Typing || snap.WaitingForReply || snap.Turns["q"].Status != protocol.TurnRunning || len(snap.Messages) != 3 {
				t.Fatalf("history lost the live turn: %+v", snap)
			}
			teststream.Apply(s, teststream.AtMS(at.UnixMilli()+5000, teststream.RunFinished(id, protocol.TurnStopped, 0))...)
			if end := s.Snapshot(); end.Turns["q"].Status != protocol.TurnStopped || !end.Messages[2].Stopped || snap.Messages[2].Stopped {
				t.Fatalf("stop did not settle the restored turn: %+v", end)
			}
		})
	}
}

func TestPartialTurnUsage(t *testing.T) {
	var turn Turn
	totals := protocol.UsageTotals{InputTokens: 10, OutputTokens: 3, TotalTokens: 13, CacheReadTokens: 2}
	turn.setUsage(UsageMeta{UsageTotals: totals, ContextTokens: 9})
	turn.setUsage(UsageMeta{Model: "model"})
	turn.setUsage(UsageMeta{ElapsedMS: 123})
	if turn.Usage.UsageTotals != totals || turn.Usage.ContextTokens != 9 || turn.Usage.Model != "model" || turn.ElapsedMS != 123 {
		t.Fatal(turn.Usage)
	}
}
