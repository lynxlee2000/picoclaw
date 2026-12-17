package chat

import (
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/agent"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/channels/pico"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/gateway"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type scriptedA2UIProvider struct {
	mu            sync.Mutex
	calls         int
	sawRenderUI   bool
	uiPolicyTurns int
	actionPrompt  string
	abortReady    chan struct{}
}

func (p *scriptedA2UIProvider) GetDefaultModel() string { return "scripted-a2ui-model" }

func (p *scriptedA2UIProvider) Chat(
	ctx context.Context,
	messages []providers.Message,
	tools []providers.ToolDefinition,
	_ string,
	_ map[string]any,
) (*providers.LLMResponse, error) {
	last := messages[len(messages)-1]
	if last.Role == "tool" && last.ToolCallID == "pending-edit" {
		close(p.abortReady)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++

	for _, td := range tools {
		if td.Function.Name == "render_ui" {
			p.sawRenderUI = true
			break
		}
	}

	if last.Role == "user" && messages[0].Role == "system" && strings.Contains(messages[0].Content, "## Native chat cards") {
		p.uiPolicyTurns++
	}
	if last.Role == "user" && strings.Contains(last.Content, "临时修改") {
		args := map[string]any{
			"surface_id":    "release-approval",
			"layout":        []any{map[string]any{"component": "Text", "text": "等待确认的修改"}},
			"fallback_text": "临时修改",
		}
		raw, _ := json.Marshal(args)
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
			ID: "pending-edit", Type: "function", Name: "render_ui", Arguments: args,
			Function: &providers.FunctionCall{Name: "render_ui", Arguments: string(raw)},
		}}}, nil
	}

	// Turn 1, Step 1: User asked for release approval UI -> call render_ui tool.
	if last.Role == "user" && !strings.Contains(last.Content, "[A2UI Action]") {
		args := map[string]any{
			"fallback_text": "请填写目标环境并确认发布。",
			"messages": []any{
				map[string]any{
					"version": a2ui.Version,
					"createSurface": map[string]any{
						"surfaceId": "release-approval",
						"catalogId": a2ui.BasicCatalogID,
						"components": []any{
							map[string]any{"id": "root", "component": "Card", "child": "body"},
							map[string]any{
								"id": "body", "component": "Column",
								"children": []string{"hdr", "subtitle", "div", "env_input", "strategy_picker", "notify_cb", "footer"},
							},
							map[string]any{"id": "hdr", "component": "Row", "align": "center", "children": []string{"hdr_icon", "hdr_title", "hdr_status"}},
							map[string]any{"id": "hdr_icon", "component": "Icon", "name": "notifications"},
							map[string]any{"id": "hdr_title", "component": "Text", "text": "## 发布审批单", "weight": 1},
							map[string]any{"id": "hdr_status", "component": "Badge", "@catalogId": a2ui.PicoClawCatalogID, "text": "待确认", "tone": "warning"},
							map[string]any{"id": "subtitle", "component": "Text", "text": "请核对目标环境与发布策略，确认后将触发流水线。", "variant": "caption"},
							map[string]any{"id": "div", "component": "Divider"},
							map[string]any{
								"id": "env_input", "component": "TextField",
								"label": "目标环境", "placeholder": "例如 production-cn",
								"value": map[string]any{"@path": "/env"},
								"@checks": []any{
									map[string]any{
										"condition": map[string]any{"@call": "required", "args": map[string]any{"value": map[string]any{"@path": "/env"}}},
										"message":   "请填写目标环境",
									},
								},
							},
							map[string]any{
								"id": "strategy_picker", "component": "ChoicePicker",
								"label":   "发布策略",
								"variant": "mutuallyExclusive", "displayStyle": "chips",
								"value": map[string]any{"@path": "/strategy"},
								"options": []any{
									map[string]any{"label": "灰度发布", "value": "canary"},
									map[string]any{"label": "全量发布", "value": "full"},
									map[string]any{"label": "蓝绿发布", "value": "bluegreen"},
								},
							},
							map[string]any{
								"id": "notify_cb", "component": "CheckBox",
								"label": "发布后通知值班群",
								"value": map[string]any{"@path": "/notify"},
							},
							map[string]any{"id": "footer", "component": "Row", "justify": "end", "children": []string{"docs_btn", "approve_btn"}},
							map[string]any{
								"id": "docs_btn", "component": "Button", "child": "docs_lbl",
								"action": map[string]any{
									"functionCall": map[string]any{
										"@call": "openUrl",
										"args":  map[string]any{"url": "https://a2ui.org"},
									},
								},
							},
							map[string]any{"id": "docs_lbl", "component": "Text", "text": "发布规范"},
							map[string]any{
								"id": "approve_btn", "component": "Button", "child": "approve_lbl", "variant": "primary",
								"action": map[string]any{
									"event": map[string]any{
										"name":        "approve_release",
										"userMessage": map[string]any{"@call": "formatString", "args": map[string]any{"value": "确认发布至 ${/env}"}},
										"context": map[string]any{
											"env":      map[string]any{"@path": "/env"},
											"strategy": map[string]any{"@path": "/strategy"},
											"notify":   map[string]any{"@path": "/notify"},
										},
									},
								},
							},
							map[string]any{"id": "approve_lbl", "component": "Text", "text": "确认发布"},
						},
						"dataModel": map[string]any{
							"env":      "",
							"strategy": []string{"full"},
							"notify":   false,
						},
					},
				},
			},
		}
		rawArgs, _ := json.Marshal(args)
		return &providers.LLMResponse{
			ToolCalls: []providers.ToolCall{
				{
					ID:        "call_render_1",
					Type:      "function",
					Name:      "render_ui",
					Arguments: args,
					Function:  &providers.FunctionCall{Name: "render_ui", Arguments: string(rawArgs)},
				},
			},
		}, nil
	}

	// Turn 1, Step 2: Tool returned -> send concise assistant message.
	if last.Role == "tool" && p.actionPrompt == "" {
		return &providers.LLMResponse{
			Content: "已为你生成交互式发布审批单，请在上方卡片中填写环境并点击确认。",
		}, nil
	}

	// Turn 2, Step 1: Received [A2UI Action] -> update existing surface in place!
	if last.Role == "user" && strings.Contains(last.Content, "[A2UI Action]") {
		p.actionPrompt = last.Content
		args := map[string]any{
			"fallback_text": "发布审批已通过，正在执行灰度发布。",
			"messages": []any{
				map[string]any{
					"version": a2ui.Version,
					"updateComponents": map[string]any{
						"surfaceId": "release-approval",
						"components": []any{
							map[string]any{"id": "root", "component": "Card", "child": "done_col"},
							map[string]any{"id": "done_col", "component": "Column", "children": []string{"done_hdr", "done_summary"}},
							map[string]any{"id": "done_hdr", "component": "Row", "align": "center", "children": []string{"done_icon", "done_title"}},
							map[string]any{"id": "done_icon", "component": "Icon", "name": "check"},
							map[string]any{"id": "done_title", "component": "Text", "text": "## 发布审批已通过"},
							map[string]any{
								"id": "done_summary", "component": "Text",
								"text": map[string]any{
									"@call": "formatString",
									"args":  map[string]any{"value": "环境：**${/env}** · 策略：**${/strategyLabel}** · 通知值班群：**${/notifyLabel}**"},
								},
							},
						},
					},
				},
				map[string]any{
					"version": a2ui.Version,
					"updateDataModel": map[string]any{
						"surfaceId": "release-approval",
						"path":      "/",
						"value": map[string]any{
							"env":           "production-cn",
							"strategyLabel": "灰度发布 (canary)",
							"notifyLabel":   "是",
						},
					},
				},
			},
		}
		rawArgs, _ := json.Marshal(args)
		return &providers.LLMResponse{
			ToolCalls: []providers.ToolCall{
				{
					ID:        "call_render_2",
					Type:      "function",
					Name:      "render_ui",
					Arguments: args,
					Function:  &providers.FunctionCall{Name: "render_ui", Arguments: string(rawArgs)},
				},
			},
		}, nil
	}

	// Turn 2, Step 2: Final confirmation reply.
	return &providers.LLMResponse{
		Content: "审批已生效，已启动 **production-cn** 灰度发布任务。",
	}, nil
}

func saveE2ESnapshot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("PICOBOT_SNAPSHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func newFullStackChat(t *testing.T, provider providers.LLMProvider) (*harness, testLocalWithToken, *agent.AgentLoop) {
	t.Helper()
	return fullStackChatWithConfig(t, provider, nil)
}

func fullStackChatWithConfig(t *testing.T, provider providers.LLMProvider, configure func(*config.Config)) (*harness, testLocalWithToken, *agent.AgentLoop) {
	t.Helper()
	return fullStackChatWithHTTP(t, provider, configure, nil)
}

func fullStackChatWithHTTP(t *testing.T, provider providers.LLMProvider, configure func(*config.Config), wrap func(http.Handler) http.Handler) (*harness, testLocalWithToken, *agent.AgentLoop) {
	t.Helper()
	homeDir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = filepath.Join(homeDir, "workspace")
	cfg.Agents.Defaults.ContextManager = "legacy"
	cfg.Agents.Defaults.ModelName = provider.GetDefaultModel()
	if configure != nil {
		configure(cfg)
	}
	cfgPath := filepath.Join(homeDir, "config.json")
	if err := config.SaveConfig(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	msgBus := bus.NewMessageBus()
	al := agent.NewAgentLoop(cfg, msgBus, provider)
	t.Cleanup(al.Close)

	const localToken = "e2e-local-token"
	cp, err := controlapi.Register(t.Context(), gateway.ControlPlaneOptions{
		Home:                   homeDir,
		ConfigPath:             cfgPath,
		PIDToken:               localToken,
		Agent:                  al,
		BindHosts:              []string{"127.0.0.1"},
		StartedAt:              time.Now(),
		SuppressBootstrapToken: true,
		TriggerReload:          func() error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cp.Close)

	picoSettings := &config.PicoSettings{}
	// Enable the same streaming transport as the Gateway. Providers without
	// streaming support still use complete responses.
	if err := cfg.Channels["pico"].Settings.Decode(picoSettings); err != nil {
		t.Fatal(err)
	}
	picoSettings.SetToken("e2e-pico-token")
	picoCh, err := pico.NewPicoChannel(&config.Channel{Enabled: true, Type: config.ChannelPico}, picoSettings, msgBus)
	if err != nil {
		t.Fatal(err)
	}
	picoCh.SetPicoAccess(cp.PicoAccess)

	cm, err := channels.NewManager(cfg, msgBus, nil, channels.WithPicoAccess(cp.PicoAccess), channels.WithSessionView(al.PresentSession))
	if err != nil {
		t.Fatal(err)
	}
	cm.RegisterChannel("pico", picoCh)
	// Match the configured Gateway channel. RegisterChannel alone skips
	// the typing lifecycle connected by the production channel factory.
	picoCh.SetOwner(picoCh)
	picoCh.SetPlaceholderRecorder(cm)
	if err := cm.StartAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cm.StopAll(context.Background()) })

	al.SetChannelManager(cm)
	runCtx, cancelRun := context.WithCancel(t.Context())
	t.Cleanup(cancelRun)
	go func() { _ = al.Run(runCtx) }()

	mux := http.NewServeMux()
	var control http.Handler = cp.Handler
	if wrap != nil {
		control = wrap(control)
	}
	mux.Handle("/v1/", control)
	mux.Handle("/pico/", picoCh)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	// Connect real MyGo AppStore + shell + chat.Pane directly to the real Gateway!
	updates := make(chan func(), 256)
	localHost := testLocalWithToken{url: srv.URL, token: localToken}
	appStore := store.NewAppStore(t.Context(), nil, localHost)
	t.Cleanup(appStore.Close)
	appStore.Dispatch = func(fn func()) {
		select {
		case updates <- fn:
		case <-t.Context().Done():
		}
	}
	pane := New(appStore, shell.Mobile)
	appStore.Notify = pane.Update
	t.Cleanup(pane.Close)
	shellState := shell.New()
	shellState.RightOpen = false

	tt := ui.NewTester(func(c *ui.Context) {
		shell.View(c, shellState, shell.WithChat(shellState, pane))
	}, 1040, 720)
	tt.SetLocale("zh-Hans")

	pane.Start()
	f := &harness{Tester: tt, pane: pane, updates: updates}
	f.wait(t, func() bool {
		return appStore.Snapshot().ChatConnected && tt.HasText("有什么可以帮你？")
	})
	return f, localHost, al
}

func TestFullStackA2UIEndToEnd(t *testing.T) {
	provider := &scriptedA2UIProvider{abortReady: make(chan struct{})}
	f, localHost, al := newFullStackChat(t, provider)
	tt, appStore, drain := f.Tester, f.pane.store, f.Frame
	waitUntil := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			drain()
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s; texts=%q", desc, tt.Texts())
	}

	// Turn 1: User sends prompt in MyGo composer -> real WS -> AgentLoop -> render_ui -> inline A2UI card!
	tt.Type("帮我生成发布审批卡片")
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("Click 发送: %v", err)
	}
	waitUntil("A2UI approval card rendered", func() bool {
		return tt.HasText("发布审批单") && tt.HasText("确认发布") && tt.HasText("已为你生成交互式发布审批单")
	})
	tt.Advance(time.Second)
	drain()
	provider.mu.Lock()
	sawRender := provider.sawRenderUI
	provider.mu.Unlock()
	if !sawRender {
		t.Fatal("render_ui tool was not exposed to the LLM")
	}
	saveE2ESnapshot(t, tt, "e2e-1-card-initial")

	// 1. Verify client-side validation blocks empty submit and displays inline error.
	if err := tt.Click("确认发布"); err != nil {
		t.Fatalf("Click 确认发布 (validation): %v", err)
	}
	drain()
	if !tt.HasText("请填写目标环境") {
		t.Fatalf("expected inline validation error, texts=%q", tt.Texts())
	}
	saveE2ESnapshot(t, tt, "e2e-2-validation-error")

	// 2. Verify openUrl local function works without hitting server.
	if err := tt.Click("发布规范"); err != nil {
		t.Fatalf("Click 发布规范: %v", err)
	}
	drain()
	if urls := tt.OpenedURLs(); len(urls) != 1 || urls[0] != "https://a2ui.org" {
		t.Fatalf("OpenedURLs = %v, want [https://a2ui.org]", urls)
	}

	// 3. Fill interactive A2UI form and submit -> interaction.submit -> AgentLoop -> in-place update!
	if err := tt.Click("目标环境"); err != nil {
		t.Fatalf("Click 目标环境: %v", err)
	}
	tt.Type("production-cn")
	drain()
	drain()
	if err := tt.Click("灰度发布"); err != nil {
		t.Fatalf("Click 灰度发布: %v", err)
	}
	drain()
	if err := tt.Click("发布后通知值班群"); err != nil {
		t.Fatalf("Click 发布后通知值班群: %v", err)
	}
	drain()
	saveE2ESnapshot(t, tt, "e2e-3-form-filled")

	if err := tt.Click("确认发布"); err != nil {
		t.Fatalf("Click 确认发布 (submit): %v", err)
	}
	waitUntil("in-place card update and confirmation reply", func() bool {
		return tt.HasText("发布审批已通过") && tt.HasText("审批已生效")
	})
	tt.Advance(time.Second)
	drain()

	// Verify old form controls and noisy raw render_ui labels are absent, and Agent received exact structured context!
	if tt.HasText("确认发布") || tt.HasText("目标环境") || tt.HasText("render_ui") {
		t.Fatalf("expected clean in-place surface without raw render_ui row: %q", tt.Texts())
	}
	provider.mu.Lock()
	gotActionPrompt := provider.actionPrompt
	policyTurns := provider.uiPolicyTurns
	provider.mu.Unlock()
	if policyTurns != 2 {
		t.Fatalf("expected card guidance on the user request and the action, got %d turns", policyTurns)
	}
	for _, want := range []string{`[A2UI Action]`, `surface="release-approval"`, `action="approve_release"`, `version="1.0"`, `确认发布至 production-cn`, `"env":"production-cn"`, `"canary"`, `"notify":true`} {
		if !strings.Contains(gotActionPrompt, want) {
			t.Fatalf("LLM action prompt missing %q; got:\n%s", want, gotActionPrompt)
		}
	}
	saveE2ESnapshot(t, tt, "e2e-4-updated-inplace")

	// 4. Verify Dark Mode, Minimum Desktop Size (760x530), and Mobile Narrow Layout (390x780).
	tt.SetDark(true)
	drain()
	saveE2ESnapshot(t, tt, "e2e-5-dark-mode")

	tt.SetDark(false)
	tt.SetSize(760, 530)
	drain()
	if !tt.HasText("发布审批已通过") {
		t.Fatalf("card missing at minimum desktop size 760x530: %q", tt.Texts())
	}

	tt.SetSize(390, 780)
	drain()
	if !tt.HasText("发布审批已通过") {
		t.Fatalf("card missing at mobile narrow size 390x780: %q", tt.Texts())
	}
	saveE2ESnapshot(t, tt, "e2e-6-mobile")

	provider.mu.Lock()
	calls := provider.calls
	provider.mu.Unlock()
	var instance string
	for _, m := range appStore.Snapshot().Messages {
		if m.A2UISurface != nil {
			instance = m.A2UISurface.InstanceID
		}
	}
	if instance == "" {
		t.Fatal("missing committed card identity")
	}
	gatewayID, _ := appStore.ActiveSession()
	if err := appStore.NewChat(gatewayID); err != nil {
		t.Fatal(err)
	}
	waitUntil("clean second conversation", func() bool {
		return appStore.Snapshot().ChatConnected && !tt.HasText("发布审批已通过")
	})
	if err := appStore.OpenMainChat(gatewayID); err != nil {
		t.Fatal(err)
	}
	waitUntil("saved card after revisiting main chat", func() bool {
		state := appStore.Snapshot()
		return !state.ChatLoading && state.ChatConnected && tt.HasText("发布审批已通过")
	})
	rows := appStore.Snapshot().Messages
	count := 0
	for i, row := range rows {
		if row.Kind == "user" && strings.HasPrefix(row.Text, "[A2UI Action]") {
			t.Fatalf("raw card submission appeared in restored chat at index %d", i)
		}
		if row.A2UISurface != nil {
			count++
			if i == 0 || row.A2UISurface.InstanceID != instance || i == len(rows)-1 {
				t.Fatalf("lost card identity or timeline position: row=%d, instance=%s", i, row.A2UISurface.InstanceID)
			}
		}
	}
	if count != 1 {
		t.Fatalf("got %d cards after switching chats", count)
	}

	// A second paired device must be able to restore the same projection.
	other := store.NewAppStore(t.Context(), nil, localHost)
	t.Cleanup(other.Close)
	remote := <-other.ConnectLocal()
	if remote.Err != nil {
		t.Fatal(remote.Err)
	}
	if err := other.OpenMainChat(remote.Value.ID); err != nil {
		t.Fatal(err)
	}
	waitUntil("second device restores latest card", func() bool {
		for _, row := range other.Snapshot().Messages {
			if row.A2UISurface != nil && row.A2UISurface.InstanceID == instance {
				return true
			}
		}
		return false
	})
	provider.mu.Lock()
	extraCalls := provider.calls - calls
	provider.mu.Unlock()
	if extraCalls != 0 {
		t.Fatalf("restoring cards invoked the model %d more times", extraCalls)
	}

	// Publish one more revision, interrupt its follow-up model call, and
	// verify rollback without reconnecting or reloading the HTTP history.
	bothSee := func(text string) bool {
		for _, device := range []*store.AppStore{appStore, other} {
			found := false
			for _, m := range device.Snapshot().Messages {
				if m.A2UISurface != nil && m.A2UISurface.InstanceID == instance && m.Text == text {
					found = true
				}
			}
			if !found {
				return false
			}
		}
		return true
	}
	if _, err := appStore.SendMessage("临时修改"); err != nil {
		t.Fatal(err)
	}
	waitUntil("both devices see the pending edit", func() bool {
		select {
		case <-provider.abortReady:
			return bothSee("临时修改") && tt.HasText("等待确认的修改")
		default:
			return false
		}
	})
	if result := <-appStore.StopTurn(appStore.Snapshot().CurrentTurnID); result.Err != nil {
		t.Fatal(result.Err)
	}
	waitUntil("both devices restore the committed card after stop", func() bool {
		return bothSee("发布审批已通过，正在执行灰度发布。") && tt.HasText("发布审批已通过") && !tt.HasText("等待确认的修改")
	})

	// Deleting the session must release both subscribers and its persisted
	// projection. Opening a fresh chat with that ID cannot resurrect a button.
	key := appStore.Snapshot().ActiveSession.Key
	if key == "" {
		t.Fatal("reopened chat has no session key")
	}
	if result := <-appStore.DeleteSession(appStore.Snapshot().ActiveGatewayID, key); result.Err != nil {
		t.Fatal(result.Err)
	}
	waitUntil("both devices retire the deleted conversation", func() bool {
		for _, device := range []*store.AppStore{appStore, other} {
			state := device.Snapshot()
			for _, row := range state.Messages {
				if row.A2UISurface != nil {
					return false
				}
			}
		}
		return true
	})
	view, viewErr := al.PresentSession(t.Context(), pico.SessionMessage("main", ""), nil)
	if viewErr != nil || len(view.Cards) != 0 || view.Sequence != 0 {
		t.Fatalf("deleted projection returned: %v", viewErr)
	}
}

type testLocalWithToken struct {
	url   string
	token string
}

func (testLocalWithToken) LocalAvailable() bool { return true }
func (l testLocalWithToken) ConnectLocal(context.Context, string) (*client.GatewayClient, error) {
	return client.New(l.url, l.token)
}

// Stop while the model is waiting after a card mutation. A previous card must
// return to its original position, and the next prompt must explain why the
// tool receipt no longer describes the screen.
type interruptedCardProvider struct {
	scriptedA2UIProvider
	ready chan string
	next  chan []providers.Message
}

func (p *interruptedCardProvider) Chat(ctx context.Context, ms []providers.Message, tools []providers.ToolDefinition,
	model string, opts map[string]any,
) (*providers.LLMResponse, error) {
	last := ms[len(ms)-1]
	switch {
	case last.Role == "user" && strings.Contains(last.Content, redirect):
		p.next <- ms
		return &providers.LLMResponse{Content: "继续"}, nil
	case last.Role == "user" && strings.Contains(last.Content, "暂时删除"):
		args := map[string]any{
			"fallback_text": "临时删除审批单",
			"messages":      []any{map[string]any{"version": a2ui.Version, "deleteSurface": map[string]any{"surfaceId": "release-approval"}}},
		}
		raw, _ := json.Marshal(args)
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
			ID: "delete-card", Name: "render_ui", Type: "function", Arguments: args,
			Function: &providers.FunctionCall{Name: "render_ui", Arguments: string(raw)},
		}}}, nil
	case last.Role == "tool" && last.ToolCallID == "delete-card":
		p.ready <- last.Content
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return p.scriptedA2UIProvider.Chat(ctx, ms, tools, model, opts)
}

func TestFullStackStopRestoresDeletedCard(t *testing.T) {
	p := &interruptedCardProvider{ready: make(chan string, 1), next: make(chan []providers.Message, 1)}
	f, _, _ := newFullStackChat(t, p)
	s := f.pane.store
	card := func() (string, int) {
		for i, m := range f.pane.snapshot.Messages {
			if m.A2UISurface != nil {
				return m.A2UISurface.InstanceID, i
			}
		}
		return "", -1
	}
	id, err := s.SendMessage("创建审批卡片")
	if err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool {
		instance, _ := card()
		return instance != "" && f.pane.snapshot.Turns[id].Status == protocol.TurnCompleted
	})
	initial, position := card()
	if _, err = s.SendMessage("暂时删除审批卡片"); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-p.ready:
		if !strings.Contains(result, "Applied ") {
			t.Fatalf("deletion failed: %q", result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no deletion result")
	}
	f.wait(t, func() bool { instance, _ := card(); return instance == "" })
	if r := <-s.StopTurn(s.Snapshot().CurrentTurnID); r.Err != nil {
		t.Fatal(r.Err)
	}
	f.wait(t, func() bool {
		instance, i := card()
		return instance == initial && i == position && !f.pane.snapshot.HistoryBusy
	})
	if _, err = s.SendMessage(redirect); err != nil {
		t.Fatal(err)
	}
	select {
	case ms := <-p.next:
		if len(ms) < 2 || !strings.Contains(ms[len(ms)-2].Content, "were reverted") {
			t.Fatal("missing rollback information in next prompt")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no follow-up after card rollback")
	}
	f.wait(t, func() bool { return !f.pane.snapshot.Typing })
	reopenTurn(t, f)
	if instance, i := card(); instance != initial || i != position || f.HasText("were reverted") {
		t.Fatalf("wrong restored card %q at %d: %q", instance, i, f.Texts())
	}
}
