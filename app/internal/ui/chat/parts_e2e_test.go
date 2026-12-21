package chat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/providers"
)

// Only the model is scripted. The tools, Pico socket, transcript, control
// API and native widgets all participate in this test.
type messageProvider struct{ quoted chan string }

func (*messageProvider) GetDefaultModel() string { return "test-messages" }

func (p *messageProvider) Chat(_ context.Context, messages []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	last := messages[len(messages)-1]
	if last.Role == "tool" {
		return &providers.LLMResponse{
			Content: "本次使用 [Go 标准库](https://pkg.go.dev/std) 中的工具。",
			Usage:   &providers.UsageInfo{PromptTokens: 20, CompletionTokens: 10},
		}, nil
	}
	if strings.Contains(last.Content, "继续说明") {
		select {
		case p.quoted <- last.Content:
		default:
		}
		return &providers.LLMResponse{Content: "已收到引用。"}, nil
	}
	return &providers.LLMResponse{
		Content:          "我会读取项目指南。",
		ReasoningContent: "先查看项目说明。",
		ToolCalls:        []providers.ToolCall{{ID: "read-guide", Name: "read_file", Type: "function", Arguments: map[string]any{"path": "guide.txt"}, Function: &providers.FunctionCall{Name: "read_file", Arguments: `{"path":"guide.txt"}`}}},
	}, nil
}

func TestFullStackFailedToolAfterReopen(t *testing.T) {
	f, _, _ := newFullStackChat(t, &messageProvider{})
	// The workspace deliberately has no guide.txt.
	f.Type("帮我阅读项目说明。")
	f.click(t, "发送")
	check := func() map[string]string {
		t.Helper()
		f.wait(t, func() bool {
			s := f.pane.snapshot
			return s.ChatConnected && !s.ChatLoading && !s.Typing && f.HasText("来源（1）")
		})
		ids := make(map[string]string)
		if f.HasText("我会读取项目指南。") || f.HasText("read_file") || f.HasText("思考过程") {
			t.Fatalf("failed call should fold with the other steps: %q", f.Texts())
		}
		label := f.openWork(t)
		if !f.HasText("read_file · 执行失败") {
			t.Fatalf("missing failed call after expanding work: %q", f.Texts())
		}
		f.click(t, "read_file")
		f.Advance(time.Second)
		if !f.HasText("复制结果") {
			t.Fatalf("missing error details: %q", f.Texts())
		}
		f.click(t, label)
		f.Advance(time.Second)
		for _, row := range f.pane.snapshot.Messages {
			if row.ToolCard != nil && row.ToolCard.State != "failed" {
				t.Fatalf("tool state = %q", row.ToolCard.State)
			}
			ids[row.Kind] = row.ID
		}
		if ids["user"] == "" || ids["assistant"] == "" || ids["tool"] == "" || ids["thought"] == "" {
			t.Fatalf("rows: %v", ids)
		}
		return ids
	}
	live := check()
	s := f.pane.store
	id, _ := s.ActiveSession()
	if err := s.NewChat(id); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool { return !f.HasText("read_file") })
	if err := s.OpenMainChat(id); err != nil {
		t.Fatal(err)
	}
	saved := check()
	for _, kind := range []string{"user", "thought", "assistant", "tool"} {
		if live[kind] != saved[kind] {
			t.Errorf("%s ID changed: %q -> %q", kind, live[kind], saved[kind])
		}
	}
}

func TestFullStackMessageParts(t *testing.T) {
	provider := &messageProvider{quoted: make(chan string, 1)}
	f, _, al := newFullStackChat(t, provider)
	dir := al.GetConfig().WorkspacePath()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "guide.txt"), []byte("本地测试资料"), 0600); err != nil {
		t.Fatal(err)
	}
	f.Type("帮我阅读项目说明。")
	f.click(t, "发送")
	var liveLabel string
	check := func(stage string) {
		t.Helper()
		f.wait(t, func() bool {
			s := f.pane.snapshot
			return s.ChatConnected && !s.ChatLoading && !s.Typing && f.HasText("来源（1）")
		})
		f.Advance(time.Second)
		f.snapshot(t, "full-"+stage)
		if f.HasText("我会读取项目指南。") || f.HasText("read_file") || f.HasText("思考过程") {
			t.Fatalf("expected collapsed work (%s): %q", stage, f.Texts())
		}
		label := f.openWork(t)
		if stage == "live" {
			liveLabel = label
		} else if label != liveLabel {
			t.Fatalf("turn duration changed on reopen: %q -> %q", liveLabel, label)
		}
		if !f.HasText("我会读取项目指南。") || !f.HasText("思考过程") || !f.HasText("read_file") || !f.HasText("guide.txt") {
			t.Fatalf("%s: %q", stage, f.Texts())
		}
		f.click(t, "read_file")
		f.Advance(time.Second)
		f.snapshot(t, "full-"+stage+"-open")
		if !f.HasText("本地测试资料") {
			t.Fatalf("missing output (%s): %q", stage, f.Texts())
		}
		f.click(t, "read_file")
		f.Advance(time.Second)
	}
	check("live")
	s := f.pane.store
	id, _ := s.ActiveSession()
	if err := s.NewChat(id); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool { return f.pane.snapshot.ChatConnected && !f.HasText("read_file") })
	if err := s.OpenMainChat(id); err != nil {
		t.Fatal(err)
	}
	check("history")
	f.click(t, "来源（1）")
	f.Advance(time.Second)
	f.click(t, "Go 标准库")
	if urls := f.OpenedURLs(); len(urls) != 1 || urls[0] != "https://pkg.go.dev/std" {
		t.Fatalf("link target: %v", urls)
	}
	f.click(t, "引用消息")
	f.Type("继续说明")
	f.click(t, "发送")
	f.wait(t, func() bool {
		rows := f.pane.snapshot.Messages
		return len(rows) > 0 && rows[len(rows)-1].Done && rows[len(rows)-1].Text == "已收到引用。"
	})
	select {
	case quoted := <-provider.quoted:
		if strings.Contains(quoted, "> 我会读取项目指南。") ||
			!strings.Contains(quoted, "> 本次使用 [Go 标准库](https://pkg.go.dev/std) 中的工具。\n\n继续说明") {
			t.Fatalf("model received %q", quoted)
		}
	default:
		t.Fatal("model did not receive reply")
	}
}
