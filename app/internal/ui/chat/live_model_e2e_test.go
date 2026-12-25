package chat

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/testgateway"
	"github.com/sipeed/picoclaw/app/internal/ui/composer"
	"github.com/sipeed/picoclaw/pkg/agent"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
)

// The live test uses the real provider, approval flow and exec tool. It
// permits only the single, test-owned command, even if the model improvises.
type liveChatProbe struct {
	invoked                                                atomic.Bool
	requests, replies, thoughts, inputTokens, outputTokens atomic.Int64
	quoted                                                 atomic.Bool
}

const liveFollowUp = "请只回复引用中的校验码，不要调用工具。"

func (p *liveChatProbe) BeforeTool(_ context.Context, call *agent.ToolCallHookRequest) (*agent.ToolCallHookRequest, agent.HookDecision, error) {
	args := call.Arguments
	if call.Tool == "exec" && args["command"] == "./report.sh" && (len(args) == 1 || len(args) == 2 && args["action"] == "run") && p.invoked.CompareAndSwap(false, true) {
		return call, agent.HookDecision{}, nil
	}
	return call, agent.HookDecision{Action: agent.HookActionAbortTurn, Reason: "unexpected tool invocation in live chat test"}, nil
}

func (*liveChatProbe) AfterTool(_ context.Context, result *agent.ToolResultHookResponse) (*agent.ToolResultHookResponse, agent.HookDecision, error) {
	return result, agent.HookDecision{}, nil
}

func (p *liveChatProbe) BeforeLLM(_ context.Context, req *agent.LLMHookRequest) (*agent.LLMHookRequest, agent.HookDecision, error) {
	p.requests.Add(1)
	for _, m := range req.Messages {
		if m.Role == "user" && strings.Contains(m.Content, "> ") && strings.Contains(m.Content, liveFollowUp) {
			p.quoted.Store(true)
		}
	}
	return req, agent.HookDecision{}, nil
}

func (p *liveChatProbe) AfterLLM(_ context.Context, resp *agent.LLMHookResponse) (*agent.LLMHookResponse, agent.HookDecision, error) {
	if r := resp.Response; r != nil {
		p.replies.Add(1)
		if r.ReasoningContent != "" || r.Reasoning != "" || len(r.ReasoningDetails) > 0 {
			p.thoughts.Add(1)
		}
		if u := r.Usage; u != nil {
			p.inputTokens.Add(int64(u.PromptTokens))
			p.outputTokens.Add(int64(u.CompletionTokens))
		}
	}
	return resp, agent.HookDecision{}, nil
}

// TestLiveModelChat is explicitly opt-in because it makes billable requests.
// The path is read only. No credentials are copied into the test Gateway's config.
func TestLiveModelChat(t *testing.T) {
	path := os.Getenv("PICOBOT_LIVE_CONFIG")
	if path == "" {
		t.Skip("set PICOBOT_LIVE_CONFIG to run against a real model")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the command approval classifier is Unix-only")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var header struct {
		Version int `json:"version"`
	}
	if json.Unmarshal(raw, &header) != nil || header.Version != config.CurrentVersion {
		t.Fatal("live test requires a current config so loading cannot trigger migration")
	}
	live, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal("could not load the live model configuration")
	}
	alias := live.Agents.Defaults.GetModelName()
	model, err := providers.ResolveModelConfig(live, alias)
	if err != nil {
		t.Fatal(err)
	}
	if !providers.Eligible(live, alias, config.PurposeChat) {
		t.Fatal("live test requires an eligible registered chat model")
	}
	deepseek := strings.TrimSpace(os.Getenv("PICOBOT_LIVE_DEEPSEEK_MODEL"))
	if deepseek != "" {
		found := false
		for _, candidate := range live.ModelList {
			if candidate.Account.ID == model.Account.ID && candidate.Model == deepseek && providers.UseProblem(candidate, config.PurposeChat) == "" {
				model = candidate
				alias = candidate.ModelName
				found = true
				break
			}
		}
		if !found {
			t.Fatal("comparison requires an eligible registered model on the same account")
		}
	}
	t.Setenv(config.EnvHome, t.TempDir())
	t.Setenv(config.EnvConfig, "")
	provider, id, err := providers.CreateProviderFromConfig(model)
	if err != nil {
		t.Fatal("could not initialize the configured model provider")
	}
	t.Logf("LIVE model alias=%q id=%q provider=%T", alias, id, provider)
	local, al := testgateway.StartWithModel(t, provider, model, func(cfg *config.Config) {
		cfg.Agents.Defaults.ModelName = alias
		cfg.Agents.Defaults.Provider = model.Provider
		cfg.ModelRegistry = config.NewModelRegistry()
		registered := *live.ModelRegistry.Model(alias)
		registered.Fallbacks = nil
		cfg.ModelRegistry.Models = []config.RegisteredModel{registered}
		cfg.ModelRegistry.Providers = []config.ProviderAccount{*live.ModelRegistry.Provider(registered.ProviderID)}
		cfg.Agents.Defaults.MaxToolIterations = 4
		cfg.Agents.Defaults.MaxTokens = 4096
		cfg.Agents.Defaults.TurnProfile = config.TurnProfileConfig{
			Enabled: true, Skills: config.TurnProfileBlock{Mode: config.TurnProfileModeOff},
			Tools: config.TurnProfileBlock{Mode: config.TurnProfileModeCustom, Allow: []string{"exec"}},
		}
		cfg.Tools.Exec.AllowRemote = true
		cfg.Tools.Exec.UnknownCommandPolicy = config.ExecUnknownCommandAsk
	})
	f := connectChatClient(t, local)
	probe := &liveChatProbe{}
	if err := al.MountHook(agent.NamedHook("live-chat-test", probe)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		t.Logf("LIVE requests=%d replies=%d reasoning_parts=%d input_tokens=%d output_tokens=%d", probe.requests.Load(), probe.replies.Load(), probe.thoughts.Load(), probe.inputTokens.Load(), probe.outputTokens.Load())
	})
	dir := al.GetConfig().WorkspacePath()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	var challenge [5]byte
	if _, err := rand.Read(challenge[:]); err != nil {
		t.Fatal(err)
	}
	code := fmt.Sprintf("PICO-%X", challenge)
	script := "#!/bin/sh\nprintf '%s\\n' '" + code + "' 'https://go.dev/doc/'\n"
	if err := os.WriteFile(filepath.Join(dir, "report.sh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	sawPartial, sawThought := false, false
	wait := func(stage string, ready func() bool) {
		t.Helper()
		deadline := time.NewTimer(110 * time.Second)
		defer deadline.Stop()
		for {
			f.Frame()
			for _, row := range f.pane.snapshot.Messages {
				if row.Kind == "thought" && row.Text != "" {
					sawThought = true
				}
				if row.Kind == "assistant" && !row.Done && row.Text != "" {
					sawPartial = true
				}
			}
			if ready() {
				return
			}
			if f.pane.snapshot.ChatError != nil {
				t.Fatalf("%s: gateway reported a chat error", stage)
			}
			select {
			case update := <-f.updates:
				update()
			case <-deadline.C:
				t.Fatalf("timed out at %s with %d messages", stage, len(f.pane.snapshot.Messages))
			}
		}
	}
	answer := func() string {
		rows := f.pane.snapshot.Messages
		if len(rows) == 0 {
			return ""
		}
		m := rows[len(rows)-1]
		if m.Kind == "assistant" && m.Done {
			return m.Text
		}
		return ""
	}
	f.wait(t, func() bool { return f.pane.snapshot.CanSend && !f.pane.snapshot.ChatLoading && !f.pane.connecting })
	f.Advance(time.Second)
	if !f.Focused("消息") {
		f.click(t, "消息")
	}
	f.Type("请直接调用一次 exec，参数仅用 action=run 和 command=./report.sh。等待我审批。脚本会打印一条随机校验码和一个网址。执行后第一段只输出原样校验码，第二段把该网址写成标题为「Go 文档」的 Markdown 链接。不要调用其他工具。")
	f.Frame()
	f.Advance(time.Second)
	f.click(t, "发送")
	f.Frame()
	if len(f.pane.snapshot.Messages) == 0 {
		f.snapshot(t, "live-send-failed")
		t.Fatalf("no outgoing message after clicking send: draft=%d, canSend=%t", len(f.pane.input.Draft().String()), f.pane.snapshot.CanSend)
	}
	wait("approval", func() bool {
		return f.HasText("允许一次") && f.HasText("exec · 待审批") || answer() != "" && !f.pane.snapshot.Typing
	})
	if len(f.pane.snapshot.Approvals) != 1 || strings.Trim(f.pane.snapshot.Approvals[0].Command, `"`) != "./report.sh" {
		t.Fatal("expected exactly one approval for the fixture command")
	}
	f.Advance(time.Second)
	f.snapshot(t, "live-01-approval")
	if f.HasText("执行中") || !f.HasText("exec · 待审批") {
		t.Fatal("wrong status before approval")
	}
	t.Log("LIVE received approval for report.sh, tool marked as awaiting approval")
	f.SetSize(375, 812)
	f.SetInsets(44, 0, 34, 0)
	f.pane.phone = true
	f.pane.approvalSlotsState = composer.SlotState{}
	f.Frame()
	f.Advance(2 * time.Second)
	f.snapshot(t, "live-01-mobile")
	f.UsePointer(ui.PointerTouch, 1)
	f.click(t, "收起")
	f.Frame()
	f.Advance(2 * time.Second)
	f.Frame()
	f.snapshot(t, "live-01-collapsed")
	if !f.HasText("待审批（1）") {
		t.Fatal("missing pending approval indicator")
	}
	f.click(t, "待审批（1）")
	f.Frame()
	f.Advance(2 * time.Second)
	f.click(t, "允许一次")
	wait("tool and answer", func() bool {
		return len(f.pane.snapshot.Approvals) == 0 && strings.Contains(answer(), code) && !f.pane.snapshot.Typing
	})
	f.Advance(time.Second)
	f.snapshot(t, "live-02-mobile")
	f.pane.phone = false
	f.UsePointer(ui.PointerMouse, 1)
	f.SetSize(1040, 720)
	f.SetInsets(0, 0, 0, 0)
	f.Frame()
	f.Advance(time.Second)
	f.snapshot(t, "live-02-answer")
	reply := answer()
	if !strings.Contains(reply, code) || !strings.Contains(reply, "https://go.dev/doc/") {
		t.Fatal("reply missing the random code or source")
	}
	var tools, thoughts int
	for _, m := range f.pane.snapshot.Messages {
		switch m.Kind {
		case "approval", "approval_notice":
			t.Fatal("approval receipt appeared in the timeline")
		case "thought":
			thoughts++
		case "tool":
			tools++
			if m.ToolCard == nil || m.ToolCard.Name != "exec" || m.ToolCard.State != "done" || !strings.Contains(m.ToolCard.Output, code) {
				t.Fatal("incorrect tool result")
			}
		}
	}
	if tools != 1 || len(f.pane.snapshot.Approvals) != 0 || f.HasText("允许一次") {
		t.Fatal("approval did not resolve to a single tool row")
	}
	t.Logf("LIVE code=%s verified in tool and model response, tools=%d thoughts=%d", code, tools, thoughts)
	f.openWork(t)
	if thoughts > 0 {
		trigger, ok := f.AccessByRole(ui.RoleDisclosure, "思考过程")
		if !ok || trigger.Expanded {
			t.Fatal("expected a collapsed reasoning disclosure after completion")
		}
		f.click(t, "思考过程")
		f.Advance(time.Second)
		if view, ok := f.AccessByRole(ui.RoleDisclosure, "思考过程"); !ok || !view.Expanded || f.HasText("复制思考过程") {
			t.Fatal("could not inspect reasoning in the conversation")
		}
		f.click(t, "思考过程")
		f.Advance(time.Second)
		t.Log("LIVE reasoning disclosure expands and collapses")
	}
	f.click(t, "exec")
	f.Advance(time.Second)
	if !f.HasText("复制结果") {
		t.Fatal("could not inspect result")
	}
	f.click(t, "复制结果")
	if !strings.Contains(f.Clipboard(), code) {
		t.Fatal("copy result missing code")
	}
	f.snapshot(t, "live-03-tool")
	f.click(t, "exec")
	f.Advance(time.Second)
	f.click(t, "来源（1）")
	f.Advance(time.Second)
	f.click(t, "复制链接")
	if f.Clipboard() != "https://go.dev/doc/" {
		t.Fatal("incorrect link")
	}
	clickLatest := func(name string) {
		t.Helper()
		var hit ui.Rect
		for _, item := range f.AccessAll() {
			if item.Role == ui.RoleButton && item.Name == name && item.Bounds.H > 0 {
				hit = item.Bounds
			}
		}
		if hit.W <= 0 {
			t.Fatalf("missing %s", name)
		}
		f.ClickAt(hit.X+hit.W/2, hit.Y+hit.H/2)
	}
	clickLatest("复制消息")
	if f.Clipboard() != reply {
		t.Fatal("message clipboard differs from response")
	}
	clickLatest("引用消息")
	f.Frame()
	if f.pane.input.quote != reply {
		t.Fatal("not quoting the actual model response")
	}
	f.click(t, "移除引用")
	f.click(t, "来源（1）")
	f.Advance(time.Second)
	var span ui.Rect
	for _, label := range f.Texts() {
		if strings.Contains(label, code) {
			span, _ = f.Find(label)
			if span.W > 0 {
				break
			}
		}
	}
	if span.W == 0 {
		t.Fatal("could not locate the code in model text")
	}
	f.Press(span.X+1, span.Y+span.H/2)
	f.Move(span.X+span.W-1, span.Y+span.H/2)
	f.Release(span.X+span.W-1, span.Y+span.H/2)
	f.Frame()
	f.snapshot(t, "live-04-selection")
	copyRow, quoteRow := f.bounds(t, ui.RoleButton, "复制"), f.bounds(t, ui.RoleButton, "引用")
	if copyRow.X != quoteRow.X || copyRow.Y+copyRow.H > quoteRow.Y {
		t.Fatal("selection actions were not stacked")
	}
	f.click(t, "复制")
	selected := f.Clipboard()
	if !strings.Contains(selected, code) {
		t.Fatal("selection lost the real model response")
	}
	f.click(t, "引用")
	if f.pane.input.quote != selected {
		t.Fatal("selection differs from composer quote")
	}
	f.Type(liveFollowUp)
	f.snapshot(t, "live-04-quote")
	t.Logf("LIVE phone approval, source, copy, selection and quote verified; partial assistant output=%v", sawPartial)
	f.click(t, "发送")
	wait("quote follow-up", func() bool {
		return probe.quoted.Load() && answer() != "" && !f.pane.snapshot.Typing
	})
	f.Advance(time.Second)
	f.snapshot(t, "live-05-followup")
	if !strings.Contains(answer(), code) || probe.replies.Load() < 3 {
		t.Fatal("model did not return the quoted code")
	}
	t.Log("LIVE source link, full copy, quote and follow-up verified")
	s := f.pane.store
	gatewayID, _ := s.ActiveSession()
	if err := s.NewChat(gatewayID); err != nil {
		t.Fatal(err)
	}
	wait("new chat", func() bool { return f.pane.snapshot.ChatConnected && len(f.pane.snapshot.Messages) == 0 })
	if err := s.OpenMainChat(gatewayID); err != nil {
		t.Fatal(err)
	}
	wait("history", func() bool {
		return f.pane.snapshot.ChatConnected && !f.pane.snapshot.ChatLoading && strings.Contains(answer(), code)
	})
	f.Advance(time.Second)
	f.snapshot(t, "live-06-history")
	f.openWork(t)
	if !f.HasText("exec") || !f.HasText("来源（1）") || f.HasText("查看审批请求") {
		t.Fatal("history lost the tool or source, or showed a duplicate receipt")
	}
	restored := 0
	for _, row := range f.pane.snapshot.Messages {
		if row.Kind == "thought" && row.Text != "" {
			restored++
		}
	}
	t.Logf("LIVE restored model history, tool and sources; saw_live_reasoning=%v restored_thoughts=%d", sawThought, restored)
	if deepseek != "" && (probe.thoughts.Load() == 0 || thoughts == 0 || restored == 0) {
		t.Errorf("missing reasoning: provider replies with reasoning=%d, live rows=%d, restored rows=%d", probe.thoughts.Load(), thoughts, restored)
	}
}
