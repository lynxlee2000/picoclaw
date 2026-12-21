package store

import (
	"testing"
	"time"

	"github.com/sipeed/picoclaw/app/internal/teststream"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestHistoryToolCallsJoinWithinTheirTurn(t *testing.T) {
	detail := protocol.SessionDetail{
		Messages: []protocol.Message{
			{Role: "tool", ToolCallID: "outside-page", Content: "orphaned result"},
			{Role: "reasoning", ID: "first:thought", Content: "planning"},
			{
				Role: "assistant",
				ID:   "first",
				ToolCalls: []protocol.SessionToolCall{
					{ID: "a", ToolFunction: protocol.ToolFunction{Name: "read_file", Arguments: `{"path":"a.md"}`}},
					{ID: "b", ToolFunction: protocol.ToolFunction{Name: "read_file", Arguments: `{"path":"b.md"}`}},
				},
			},
			{Role: "tool", ToolCallID: "b", Content: "B", MessageMetadata: protocol.MessageMetadata{State: "failed"}},
			{Role: "tool", ToolCallID: "c", Content: "native card"},
			{Role: "tool", ToolCallID: "a", Content: "A"},
			{Role: "user", Content: "next"},
			{
				Role: "assistant",
				ID:   "second",
				ToolCalls: []protocol.SessionToolCall{
					{ID: "second-call", ToolFunction: protocol.ToolFunction{Name: "exec"}},
				},
			},
			{Role: "user", Content: "third"},
			{Role: "tool", ToolCallID: "a", Content: "stale"},
		},
	}
	rows, _ := historyMessages(detail, "pico")
	if len(rows) != 6 || rows[0].Kind != "thought" || rows[1].ToolCard.FilePath != "a.md" ||
		rows[1].ToolCard.Output != "A" ||
		rows[2].ToolCard.Output != "B" ||
		rows[4].ID == rows[1].ID ||
		rows[4].ToolCard.State != "recorded" ||
		rows[4].ToolCard.Output != "" {
		t.Fatalf("history: %+v", rows)
	}
	if rows[1].ToolCard.State != "recorded" || rows[2].ToolCard.State != "failed" {
		t.Fatal("lost tool outcome")
	}
	if other, _ := historyMessages(detail, "other"); len(other) != 2 {
		t.Fatalf("non-Pico history: %+v", other)
	}
}

func TestLiveToolIDsAreScopedToTurn(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	s.chat = &conversation{gateway: &gatewayState{}, ctx: s.ctx, cancel: func() {}}
	for _, output := range []string{"first", "second"} {
		teststream.Apply(s, teststream.RunStarted(output, time.Time{}))
		teststream.Apply(s, teststream.ToolCall("", output, 0, "call_0", "read_file", "", "")...)
		teststream.Apply(s,
			teststream.ToolResult("", output+"-result", output, "call_0", output, "", ""),
			teststream.RunFinished(output, protocol.TurnCompleted, 0),
		)
	}
	rows := s.Snapshot().Messages
	if len(rows) != 2 || rows[0].Text != "first" || rows[1].Text != "second" || rows[0].ID == rows[1].ID {
		t.Fatalf("rows: %+v", rows)
	}
}

func TestToolCleanupDoesNotManufactureSuccess(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	s.chat = &conversation{ctx: s.ctx, cancel: func() {}}
	teststream.Apply(s, teststream.RunStarted("q", time.Time{}))
	teststream.Apply(s, teststream.ToolCall("", "batch", 0, "missing", "read_file", "", "")...)
	teststream.Apply(s, teststream.ToolCall("", "batch", 1, "failed", "read_file", "", "")...)
	teststream.Apply(s,
		teststream.ToolResult("", "output", "batch", "failed", "error", "failed", ""),
		teststream.Retract("batch"),
		teststream.Retract("output"),
		teststream.ToolOutput("", "late", "batch", "failed", "partial"),
		teststream.RunFinished("q", protocol.TurnCompleted, 0),
	)
	rows := s.Snapshot().Messages
	if len(rows) != 2 || rows[0].ToolCard.State != "recorded" || rows[1].ToolCard.State != "failed" || rows[1].Text != "error" {
		t.Fatalf("tool cleanup lost the real result: %+v", rows)
	}
}

func TestStreamSourcesAndToolProgress(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	s.chat = &conversation{gateway: &gatewayState{ctx: s.ctx}, ctx: s.ctx, cancel: func() {}}
	teststream.Apply(s, teststream.ToolFeedback("", "progress", "working", "run"))
	teststream.Apply(s, teststream.ToolCall("", "call", 0, "id", "read_file", "", "")...)
	teststream.Apply(s,
		teststream.ToolOutput("", "output", "call", "id", "part"),
		teststream.Retract("progress"),
	)
	rows := s.Snapshot().Messages
	if len(rows) != 1 || rows[0].ToolCard.State != "run" || rows[0].ToolCard.Output != "part" {
		t.Fatalf("progress: %+v", rows)
	}
	teststream.Apply(s,
		teststream.ToolResult("", "done", "call", "id", "access denied", "denied", ""),
		teststream.TextStart("", protocol.TextMessageStartPayload{MessageID: "answer", Role: "assistant"}),
		teststream.TextContent("", "answer", "reply"),
		teststream.TextEnd("", protocol.TextMessageEndPayload{
			MessageID: "answer",
			TextEndMetadata: protocol.TextEndMetadata{
				Sources: &[]protocol.Source{{URL: "https://example.org", Title: "Example"}},
			},
		}),
	)
	rows = s.Snapshot().Messages
	if len(rows) != 2 || rows[0].ToolCard.State != "denied" || !rows[0].Done || len(rows[1].Sources) != 1 || rows[1].Sources[0].Title != "Example" {
		t.Fatalf("final state: %+v", rows)
	}
	rows[1].Sources[0].Title = "modified snapshot"
	if s.Snapshot().Messages[1].Sources[0].Title != "Example" {
		t.Fatal("source references shared across snapshots")
	}
	teststream.Apply(s, teststream.TextEnd("", protocol.TextMessageEndPayload{
		MessageID: "answer", TextEndMetadata: protocol.TextEndMetadata{Sources: &[]protocol.Source{}},
	}))
	if len(s.Snapshot().Messages[1].Sources) > 0 {
		t.Fatal("source retraction lost")
	}
}

func TestLateToolStartPreservesRecordedInput(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	s.chat = &conversation{ctx: s.ctx, cancel: func() {}}
	const args = `{"path":"original.md"}`
	batch := teststream.ToolCall("q", "a", 0, "c", "read_file", args, "")
	teststream.Apply(s, batch...)
	teststream.Apply(s, teststream.ToolResult("q", "r", "a", "c", "done", "done", ""), batch[0])
	check := func() {
		t.Helper()
		m := s.Snapshot().Messages[0]
		if !m.Done || m.ToolCard.State != "done" || m.ToolCard.Args != args || m.ToolCard.Output != "done" {
			t.Fatalf("late start changed the result: %+v", m.ToolCard)
		}
	}
	check()
	teststream.Apply(s, batch[1:]...)
	check()
}

// A reconnect fetches history and reads the WebSocket concurrently. Let
// the completed journal record arrive at every possible frame boundary.
func TestHistoryDuringMessageReplay(t *testing.T) {
	const args = `{"path":"guide.txt"}`
	meta := protocol.MessageMetadata{TurnID: "q"}
	detail := protocol.SessionDetail{Messages: []protocol.Message{
		{ID: "r", Role: "reasoning", Content: "checking", MessageMetadata: meta},
		{ID: "a", Role: "assistant", Content: "opening", MessageMetadata: meta, ToolCalls: []protocol.SessionToolCall{
			{ID: protocol.ToolCallID("a", "c", 0), ToolFunction: protocol.ToolFunction{Name: "read_file", Arguments: args}},
		}},
	}}
	frames := teststream.Thought("q", "r", "checking", true)
	frames = append(frames, teststream.TextStart("q", protocol.TextMessageStartPayload{MessageID: "a", Role: "assistant"}),
		teststream.TextContent("q", "a", "open"), teststream.TextContent("q", "a", "ing"),
		teststream.TextEnd("q", protocol.TextMessageEndPayload{MessageID: "a"}))
	frames = append(frames, teststream.ToolCall("q", "a", 0, "c", "read_file", args, "")...)
	for i := 0; i <= len(frames); i++ {
		chat := &conversation{ctx: t.Context()}
		s := &AppStore{chat: chat}
		teststream.Apply(s, teststream.RunStarted("q", time.Time{}))
		teststream.Apply(s, frames[:i]...)
		rows, turns := historyMessages(detail, "pico")
		chat.mergeHistory(rows, turns, historyRefresh)
		teststream.Apply(s, frames[i:]...)
		teststream.Apply(s, teststream.ToolResult("q", "t", "a", "c", "ok", "done", ""))
		got := s.Snapshot().Messages
		if len(got) != 3 || got[2].ToolCard == nil {
			t.Fatalf("history after frame %d: unexpected rows %+v", i, got)
		}
		if got[0].Text != "checking" || got[1].Text != "opening" ||
			got[2].ToolCard.Args != args || got[2].ToolCard.FilePath != "guide.txt" || got[2].ToolCard.Output != "ok" {
			t.Errorf("history after frame %d: %q %q %+v", i, got[0].Text, got[1].Text, got[2].ToolCard)
		}
	}
}

func TestHistoryResultOvertakesToolArgumentStream(t *testing.T) {
	chat := &conversation{ctx: t.Context()}
	chat.edits = make(map[string]rowEdit)
	s := &AppStore{chat: chat}
	teststream.Apply(s, teststream.RunStarted("q", time.Time{}))
	frames := teststream.ToolCall("q", "a", 0, "c", "read_file", `{"path":`, "")
	teststream.Apply(s, frames[:2]...)
	const args = `{"path":"guide.txt"}`
	id := protocol.ToolCallID("a", "c", 0)
	detail := protocol.SessionDetail{Messages: []protocol.Message{
		{ID: "a", Role: "assistant", MessageMetadata: protocol.MessageMetadata{TurnID: "q"}, ToolCalls: []protocol.SessionToolCall{
			{ID: id, ToolFunction: protocol.ToolFunction{Name: "read_file", Arguments: args}},
		}},
		{ID: "r", Role: "tool", ToolCallID: id, Content: "ok", MessageMetadata: protocol.MessageMetadata{TurnID: "q", State: "done"}},
	}}
	rows, turns := historyMessages(detail, "pico")
	chat.mergeHistory(rows, turns, historyRefresh)
	teststream.Apply(s, frames[1:]...)
	teststream.Apply(s, teststream.ToolOutput("q", "late", "a", "c", "partial"))
	got := s.Snapshot().Messages[0].ToolCard
	if got.Args != args || got.Output != "ok" || got.State != "done" {
		t.Fatalf("stale delta replaced a saved result: %+v", got)
	}
}
