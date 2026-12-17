package chat

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/app/internal/teststream"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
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
	f.openWork(t)
	calls := 0
	for _, row := range f.pane.ui.rows {
		if m := row.message; m != nil {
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

func TestApprovedRequestDoesNotSplitTurn(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.ready(t)
	f.receive(append(append(
		teststream.ToolCall("", "tools", 0, "a", "read_file", "", ""),
		teststream.ToolCall("", "tools", 1, "b", "web_search", "", "")...),
		teststream.ToolCall("", "tools", 2, "c", "exec", "", "")...)...)
	f.receive(teststream.Approval("", "approval", protocol.ApprovalActivityContent{
		Token:   "request",
		Command: "./report.sh",
	}))
	f.receive(teststream.ApprovalDelta("", "decision", protocol.ApprovalActivityContent{
		Token:  "request",
		Status: "approved",
	}))
	for _, id := range []string{"a", "b", "c"} {
		f.receive(teststream.ToolResult("", "result-"+id, "tools", id, "done", "", ""))
	}
	f.receive(teststream.AssistantText("", "answer", "完成。", true)...)
	if f.HasText("read_file") || f.HasText("查看审批请求") {
		t.Fatalf("unexpected rows: %q", f.Texts())
	}
	f.openWork(t)
	if !f.HasText("read_file") || !f.HasText("web_search") || !f.HasText("exec") {
		t.Fatalf("turn lost tool calls: %q", f.Texts())
	}
}

func TestStopWhileAwaitingApprovalIsNotADenial(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the exec risk classifier is Unix-only")
	}
	f, _, al := fullStackChatWithConfig(t, approvalProvider{}, func(cfg *config.Config) { cfg.Tools.Exec.AllowRemote = true })
	dir := al.GetConfig().WorkspacePath()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "report.sh"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	s := f.pane.store
	if _, err := s.SendMessage("等待审批"); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool { return f.HasText("允许一次") && f.HasText("exec · 待审批") })
	if r := <-s.StopTurn(s.Snapshot().CurrentTurnID); r.Err != nil {
		t.Fatal(r.Err)
	}
	for _, stage := range []string{"live", "history"} {
		if stage == "history" {
			reopenTurn(t, f)
		}
		f.wait(t, func() bool { return !f.pane.snapshot.Typing && f.HasText("exec · 未执行") })
		for _, m := range s.Snapshot().Messages {
			if strings.Contains(m.Text, "the command was denied") || m.ToolCard != nil && m.ToolCard.State == "denied" {
				t.Fatalf("%s: cancellation was reported as a denial", stage)
			}
		}
	}
}

func TestPendingApprovalMatchesToolByID(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.ready(t)
	f.receive(append(
		teststream.ToolCall("", "calls", 0, "one", "exec", `{"command":"./report.sh"}`, ""),
		teststream.ToolCall("", "calls", 1, "two", "exec", `{"command":"./report.sh"}`, "")...)...)
	f.receive(teststream.Approval("", "approval", protocol.ApprovalActivityContent{
		Token:      "request",
		ToolCallID: "two",
		Command:    "./report.sh",
	}))
	if !f.HasText("exec · 待审批") || !f.HasText("exec · 执行中") || f.pane.awaitingApproval("one") || !f.pane.awaitingApproval("two") {
		t.Fatalf("pending state changed the other call: %q", f.Texts())
	}
	f.receive(teststream.ApprovalDelta("", "decision", protocol.ApprovalActivityContent{
		Token:  "request",
		Status: "approved",
	}))
	if f.HasText("exec · 待审批") || !f.HasText("exec · 执行中") || f.HasText("允许一次") {
		t.Fatalf("decision did not release the call: %q", f.Texts())
	}
}
