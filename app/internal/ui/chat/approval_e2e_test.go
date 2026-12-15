package chat

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type approvalProvider struct{}

func (approvalProvider) GetDefaultModel() string { return "test-approval" }
func (approvalProvider) Chat(_ context.Context, messages []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	if messages[len(messages)-1].Role == "tool" {
		return &providers.LLMResponse{Content: "检查已完成。"}, nil
	}
	return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
		ID: "check-report", Type: "function", Name: "exec",
		Arguments: map[string]any{"action": "run", "command": "./report.sh"},
		Function:  &providers.FunctionCall{Name: "exec", Arguments: `{"action":"run","command":"./report.sh"}`},
	}}}, nil
}

func TestApprovedCommandContinuesInToolRow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the exec risk classifier is Unix-only")
	}
	f, _, al := fullStackChatWithConfig(t, approvalProvider{}, func(cfg *config.Config) {
		cfg.Tools.Exec.AllowRemote = true
	})
	dir := al.GetConfig().WorkspacePath()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "report.sh"), []byte("#!/bin/sh\nprintf 'report ready\\n'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	f.Type("运行检查脚本。")
	f.click(t, "发送")
	f.wait(t, func() bool { return f.HasText("允许一次") && f.HasText("exec") })
	if !f.HasText("exec · 待审批") || f.HasText("exec · 执行中") {
		t.Fatalf("tool status before approval: %q", f.Texts())
	}
	f.click(t, "允许一次")
	f.wait(t, func() bool {
		s := f.pane.snapshot
		if s.Typing || len(s.Approvals) > 0 || len(s.Messages) == 0 {
			return false
		}
		last := s.Messages[len(s.Messages)-1]
		if !last.Done || last.Text != "检查已完成。" {
			return false
		}
		for _, m := range s.Messages {
			if card := m.ToolCard; card != nil && card.CallID == "check-report" && card.State == "done" && strings.Contains(card.Output, "report ready") {
				return true
			}
		}
		return false
	})
	f.Advance(time.Second)
	calls := 0
	for _, batch := range f.pane.timelineRows(f.pane.snapshot.Messages) {
		for _, m := range batch {
			if m.Kind == "approval" || m.Kind == "approval_notice" {
				t.Fatalf("approval receipt in conversation: %q", m.Text)
			}
			if m.Kind == "tool" {
				calls++
			}
		}
	}
	if calls != 1 || f.HasText("允许一次") || f.HasText("查看审批请求") {
		t.Fatalf("expected only the original tool row: %q", f.Texts())
	}
	f.click(t, "exec")
	f.Advance(time.Second)
	if !f.HasText("report ready") {
		t.Fatalf("missing output: %q", f.Texts())
	}
	f.snapshot(t, "approved-exec")
}

func TestApprovedRequestDoesNotSplitToolGroup(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.ready(t)
	f.receive("tool_calls", "tools", map[string]any{"tool_calls": []any{
		map[string]any{"id": "a", "name": "read_file"},
		map[string]any{"id": "b", "name": "web_search"},
		map[string]any{"id": "c", "name": "exec"},
	}})
	f.receive("message.create", "approval", map[string]any{
		"kind": "approval", "approval": map[string]any{"token": "request", "command": "./report.sh"},
	})
	f.receive("approval.resolved", "decision", map[string]any{"token": "request", "status": "approved"})
	for _, id := range []string{"a", "b", "c"} {
		f.receive("tool_result", "result-"+id, map[string]any{"tool_call_id": id, "content": "done"})
	}
	f.receive("message.create", "answer", map[string]any{"content": "完成。", "final": true})
	if !f.HasText("3 次工具调用") || f.HasText("查看审批请求") {
		t.Fatalf("unexpected rows: %q", f.Texts())
	}
}

func TestPendingApprovalMatchesToolByID(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.ready(t)
	f.receive("tool_calls", "calls", map[string]any{"tool_calls": []any{
		map[string]any{"id": "one", "name": "exec", "arguments": map[string]any{"command": "./report.sh"}},
		map[string]any{"id": "two", "name": "exec", "arguments": map[string]any{"command": "./report.sh"}},
	}})
	f.receive("message.create", "approval", map[string]any{
		"kind": "approval", "approval": map[string]any{"token": "request", "tool_call_id": "two", "command": "./report.sh"},
	})
	if !f.HasText("exec · 待审批") || !f.HasText("exec · 执行中") || f.pane.awaitingApproval("one") || !f.pane.awaitingApproval("two") {
		t.Fatalf("pending state changed the other call: %q", f.Texts())
	}
	f.receive("approval.resolved", "decision", map[string]any{"token": "request", "status": "approved"})
	if f.HasText("exec · 待审批") || !f.HasText("exec · 执行中") || f.HasText("允许一次") {
		t.Fatalf("decision did not release the call: %q", f.Texts())
	}
}
