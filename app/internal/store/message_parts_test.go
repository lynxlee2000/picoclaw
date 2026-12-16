package store

import (
	"testing"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func readFileCall(id string) map[string]any {
	return map[string]any{"id": id, "function": map[string]any{"name": "read_file"}}
}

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
		s.ApplyPicoFrame(protocol.PicoFrame{Type: "typing.start", Payload: map[string]any{"turn_id": output}})
		s.ApplyPicoFrame(protocol.PicoFrame{Type: "message.create", ID: output, Payload: map[string]any{"kind": "tool_calls", "tool_calls": []any{readFileCall("call_0")}}})
		s.ApplyPicoFrame(protocol.PicoFrame{Type: "message.create", ID: output + "-result", Payload: map[string]any{"kind": "tool_result", "tool_batch_id": output, "tool_call_id": "call_0", "content": output}})
		s.ApplyPicoFrame(protocol.PicoFrame{Type: "typing.stop", Payload: map[string]any{"turn_id": output, "turn_status": "completed"}})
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
	send := func(kind, id string, payload map[string]any) {
		s.ApplyPicoFrame(protocol.PicoFrame{Type: kind, ID: id, Payload: payload})
	}
	send("typing.start", "", map[string]any{"turn_id": "q"})
	send("message.create", "batch", map[string]any{"kind": "tool_calls", "tool_calls": []any{
		readFileCall("missing"),
		readFileCall("failed"),
	}})
	send("message.create", "output", map[string]any{"kind": "tool_result", "tool_batch_id": "batch", "tool_call_id": "failed", "state": "failed", "content": "error"})
	send("message.delete", "batch", nil)
	send("message.delete", "output", nil)
	send("message.create", "late", map[string]any{"kind": "tool_result", "tool_batch_id": "batch", "tool_call_id": "failed", "state": "run", "content": "partial"})
	send("typing.stop", "", map[string]any{"turn_id": "q", "turn_status": "completed"})
	rows := s.Snapshot().Messages
	if len(rows) != 2 || rows[0].ToolCard.State != "recorded" || rows[1].ToolCard.State != "failed" || rows[1].Text != "error" {
		t.Fatalf("tool cleanup lost the real result: %+v", rows)
	}
}

func TestStreamSourcesAndToolProgress(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	s.chat = &conversation{gateway: &gatewayState{ctx: s.ctx}, ctx: s.ctx, cancel: func() {}}
	apply := func(kind, id string, p map[string]any) {
		s.ApplyPicoFrame(protocol.PicoFrame{Type: kind, ID: id, Payload: p})
	}
	apply("message.create", "progress", map[string]any{"kind": "tool_feedback", "content": "working"})
	apply("message.create", "call", map[string]any{"kind": "tool_calls", "tool_calls": []any{readFileCall("id")}})
	apply("message.create", "output", map[string]any{"kind": "tool_result", "tool_batch_id": "call", "tool_call_id": "id", "content": "part", "final": false})
	apply("message.delete", "progress", nil)
	rows := s.Snapshot().Messages
	if len(rows) != 1 || rows[0].ToolCard.State != "run" || rows[0].ToolCard.Output != "part" {
		t.Fatalf("progress: %+v", rows)
	}
	apply("message.create", "done", map[string]any{"kind": "tool_result", "tool_batch_id": "call", "tool_call_id": "id", "content": "access denied", "state": "denied"})
	apply("message.create", "answer", map[string]any{"content": "reply", "sources": []any{map[string]any{"url": "https://example.org", "title": "Example"}}})
	apply("message.update", "answer", map[string]any{"final": true})
	rows = s.Snapshot().Messages
	if len(rows) != 2 || rows[0].ToolCard.State != "denied" || !rows[0].Done || len(rows[1].Sources) != 1 || rows[1].Sources[0].Title != "Example" {
		t.Fatalf("final state: %+v", rows)
	}
	rows[1].Sources[0].Title = "modified snapshot"
	if s.Snapshot().Messages[1].Sources[0].Title != "Example" {
		t.Fatal("source references shared across snapshots")
	}
	apply("message.update", "answer", map[string]any{"sources": []any{}})
	if len(s.Snapshot().Messages[1].Sources) > 0 {
		t.Fatal("source retraction lost")
	}
}
