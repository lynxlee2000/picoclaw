package store

import (
	"testing"
	"time"

	"github.com/sipeed/picoclaw/app/internal/teststream"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestHistoryToolCallsJoinWithinTheirTurn(t *testing.T) {
	detail := protocol.SessionDetail{Messages: []protocol.Message{
		{Role: "tool", ToolCallID: "outside-page", Content: "orphaned result"},
		{Role: "assistant", ID: "first", ReasoningContent: "planning", ToolCalls: []protocol.SessionToolCall{
			{ID: "a", Name: "read_file", Arguments: `{"path":"a.md"}`},
			{ID: "b", Name: "read_file", Arguments: `{"path":"b.md"}`},
		}},
		{Role: "tool", ToolCallID: "b", Content: "B", ToolState: "failed"},
		{Role: "tool", ToolCallID: "c", Content: "native card"},
		{Role: "tool", ToolCallID: "a", Content: "A"},
		{Role: "user", Content: "next"},
		{Role: "assistant", ID: "second", ToolCalls: []protocol.SessionToolCall{{ID: "a", Name: "exec"}}},
		{Role: "user", Content: "third"},
		{Role: "tool", ToolCallID: "a", Content: "stale"},
	}}
	rows, _ := historyMessages(detail, "pico")
	if len(rows) != 6 || rows[0].Kind != "thought" || rows[1].ToolCard.FilePath != "a.md" || rows[1].ToolCard.Output != "A" || rows[2].ToolCard.Output != "B" || rows[4].ID == rows[1].ID || rows[4].ToolCard.State != "recorded" || rows[4].ToolCard.Output != "" {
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
		teststream.TextContent("", "answer", "reply", true),
		teststream.TextEnd("", protocol.TextMessageEndPayload{
			MessageID: "answer",
			Final:     true,
			Sources:   &[]protocol.Source{{URL: "https://example.org", Title: "Example"}},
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
		MessageID: "answer",
		Sources:   &[]protocol.Source{},
	}))
	if len(s.Snapshot().Messages[1].Sources) > 0 {
		t.Fatal("source retraction lost")
	}
}
