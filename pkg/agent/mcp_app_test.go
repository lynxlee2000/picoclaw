package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/plugins"
	"github.com/sipeed/picoclaw/pkg/tools"
	integrationtools "github.com/sipeed/picoclaw/pkg/tools/integration"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
	"path/filepath"
)

type appTestChannel struct {
	interactionTestChannel
	responses chan any
}

func (c *appTestChannel) ReplyApp(_ bus.InboundMessage, r any) { c.responses <- r }

type appTestManager struct {
	*execApprovalTestManager
	ch *appTestChannel
}

func (m *appTestManager) GetChannel(string) (channels.Channel, bool) { return m.ch, true }

type appTestServer struct {
	calls int
	text  string
}

func (s *appTestServer) CallTool(context.Context, string, string, map[string]any) (*mcp.CallToolResult, error) {
	s.calls++
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s.text}}}, nil
}

func TestAppWriteApproval(t *testing.T) {
	al, mgr, origin, cleanup := newExecApprovalTestLoop(t)
	defer cleanup()
	ch := &appTestChannel{responses: make(chan any, 1)}
	ch.checks = make(chan bus.Interaction, 3)
	al.channelManager = &appTestManager{mgr, ch}
	al.cfg.Tools.Exec.AllowRemote = false
	agent := al.GetRegistry().GetDefaultAgent()
	server := &appTestServer{}
	agent.Tools.Register(integrationtools.NewMCPTool(server, "local", &mcp.Tool{Name: "write"}))
	origin.Channel = "pico"
	origin.ChatID = "pico:busy"
	origin.Capabilities = bus.NativeClientCapabilities()
	origin.Interaction = &bus.Interaction{Name: "tools/call", MCPServer: "local", MCPTool: "write", MCPArguments: "{}", Revision: "2"}
	msg := bus.InboundMessage{Context: origin, Channel: origin.Channel, ChatID: origin.ChatID, MessageID: "call"}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, allow := range []bool{false, true} {
		go al.handleAppCall(ctx, agent, msg, processOptions{})
		prompt := waitExecApprovalPrompt(t, mgr)
		if !strings.Contains(prompt, "an MCP App tool call") || strings.Contains(prompt, "unknown") {
			t.Fatal(prompt)
		}
		reply := msg
		reply.Context.Interaction = nil
		reply.Context.AppContext = &bus.AppModelContext{Content: "private"}
		reply.Content = "deny"
		if allow {
			reply.Content = "approve"
		}
		if _, _, handled := al.matchExecApproval(reply); !handled {
			t.Fatal(reply.Content)
		}
		select {
		case r := <-ch.responses:
			if (r != nil) != allow {
				t.Fatal(r)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if server.calls != 1 {
		t.Fatal(server.calls)
	}
}

func TestAppOverlayAndStop(t *testing.T) {
	al, _, origin, cleanup := newExecApprovalTestLoop(t)
	defer cleanup()
	origin.AppContext = &bus.AppModelContext{TargetID: "app", SurfaceID: "instance", Revision: "2", Content: `{"data":"private"}`}
	msg := bus.NormalizeInboundMessage(bus.InboundMessage{Content: "/stop", Context: origin})
	if _, ok := al.matchStopCommand(msg, "session"); !ok {
		t.Fatal("stop ignored")
	}
	ts := &turnState{agent: &AgentInstance{Tools: tools.NewToolRegistry()}}
	ts.opts.Dispatch.InboundContext = &origin
	req := promptBuildRequestForTurn(ts, nil, "", "hello", nil, al.cfg)
	if req.CurrentMessage != "hello" || len(req.Overlays) != 0 || !strings.Contains(req.EphemeralUserContext, "Untrusted MCP App") || !strings.Contains(req.EphemeralUserContext, "private") {
		t.Fatal(req)
	}
	msgs := NewContextBuilder(t.TempDir()).BuildMessagesFromPrompt(req)
	for _, m := range msgs {
		if m.Role == "system" && strings.Contains(m.Content, "private") {
			t.Fatal("untrusted MCP App data must not enter system prompt:", m)
		}
	}
	if last := msgs[len(msgs)-1]; last.Role != "user" || !strings.Contains(last.Content, "private") || !strings.Contains(last.Content, "hello") {
		t.Fatal("expected ephemeral user-role context on model-facing user message:", last)
	}
	if (&execUnknownCommandApprovalHook{agent: &AgentLoop{}}).ApprovalTimeout() != 300*time.Second {
		t.Fatal("missing fallback deadline")
	}
}

func TestAppEarlyCompletion(t *testing.T) {
	al, mgr, origin, cleanup := newExecApprovalTestLoop(t)
	defer cleanup()
	ch := &appTestChannel{responses: make(chan any, 8)}
	ch.finished = make(chan string, 8)
	ch.checks = make(chan bus.Interaction, 8)
	al.channelManager = &appTestManager{mgr, ch}
	origin.Channel, origin.ChatID = "pico", "pico:busy"
	origin.Interaction = &bus.Interaction{MCPServer: "local", Revision: "1"}
	msg := bus.NormalizeInboundMessage(bus.InboundMessage{Context: origin})
	req := sessionRequest{msg: msg}
	check := func() {
		t.Helper()
		select {
		case r := <-ch.responses:
			if r != nil {
				t.Fatal(r)
			}
		default:
			t.Fatal("missing RPC error")
		}
		if len(ch.responses) != 0 || len(mgr.sent) != 0 || len(al.bus.(*bus.MessageBus).OutboundChan()) != 0 {
			t.Fatal("duplicate reply or chat leak")
		}
	}
	al.rejectRequest(msg)
	check()
	al.retireRequest(msg)
	check()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	al.executeSessionTurn(ctx, "key", req, true, msg.Channel, msg.ChatID)
	check()
	al.executeSessionTurn(t.Context(), "key", req, true, msg.Channel, msg.ChatID)
	check()
	ctx, release, err := al.requests.enter(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	key := runtimeFrom(ctx).resolve(msg).allocation.SessionKey
	al.scheduler.mu.Lock()
	slot := al.scheduler.slotLocked(key)
	slot.worker = &sessionWorker{}
	slot.held = MaxQueueSize
	al.scheduler.mu.Unlock()
	al.acceptRequest(ctx, msg)
	al.scheduler.mu.Lock()
	slot.held = 0
	slot.worker = nil
	al.scheduler.pruneLocked(key, slot)
	al.scheduler.mu.Unlock()
	check()
}

type appAfterHook struct{ seen chan string }

func (h appAfterHook) BeforeTool(_ context.Context, req *ToolCallHookRequest) (*ToolCallHookRequest, HookDecision, error) {
	return req, HookDecision{Action: HookActionContinue}, nil
}
func (h appAfterHook) AfterTool(_ context.Context, r *ToolResultHookResponse) (*ToolResultHookResponse, HookDecision, error) {
	h.seen <- r.Result.ForLLM
	return r, HookDecision{Action: HookActionContinue}, nil
}
func TestAppAfterToolAndLargeResult(t *testing.T) {
	al, mgr, origin, cleanup := newExecApprovalTestLoop(t)
	defer cleanup()
	const secret = "sk-private-example-secret"
	al.cfg.ModelList = config.SecureModelList{&config.ModelConfig{ModelName: "demo", APIKeys: config.SimpleSecureStrings(secret)}}
	al.cfg.Tools.FilterSensitiveData = true
	ch := &appTestChannel{responses: make(chan any, 2)}
	ch.checks = make(chan bus.Interaction, 2)
	al.channelManager = &appTestManager{mgr, ch}
	hook := appAfterHook{make(chan string, 2)}
	if err := al.hooks.Mount(NamedHook("app-test", hook)); err != nil {
		t.Fatal(err)
	}
	agent := al.GetRegistry().GetDefaultAgent()
	server := &appTestServer{text: secret}
	readTool := integrationtools.NewMCPTool(server, "local", &mcp.Tool{Name: "read", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}, Meta: mcp.Meta{"ui": map[string]any{"visibility": []string{"app"}}}})
	readTool.SetUIAutoApprove(true)
	agent.Tools.Register(readTool)
	origin.Channel, origin.ChatID = "pico", "pico:busy"
	origin.Capabilities = bus.NativeClientCapabilities()
	origin.Interaction = &bus.Interaction{MCPServer: "local", MCPTool: "read", MCPArguments: "{}", Revision: "2"}
	msg := bus.NormalizeInboundMessage(bus.InboundMessage{Context: origin})
	al.handleAppCall(t.Context(), agent, msg, processOptions{})
	raw, ok := (<-ch.responses).(json.RawMessage)
	if !ok || !json.Valid(raw) || strings.Contains(string(raw), secret) || len(hook.seen) != 1 || strings.Contains(<-hook.seen, secret) {
		t.Fatal("missing hook or unfiltered result")
	}
	server.text = strings.Repeat("x", a2ui.MaxMessageBytes+1)
	al.handleAppCall(t.Context(), agent, msg, processOptions{})
	if got := <-ch.responses; got != bus.AppRPCError("Tool result exceeds size limit") {
		t.Fatal(got)
	}
}

func TestAppPresentationRedactsBeforeSend(t *testing.T) {
	al, mgr, _, cleanup := newExecApprovalTestLoop(t)
	defer cleanup()
	const secret = "sk-private-example-secret"
	al.cfg.ModelList = config.SecureModelList{&config.ModelConfig{ModelName: "demo", APIKeys: config.SimpleSecureStrings(secret)}}
	al.cfg.Tools.FilterSensitiveData = true
	args := map[string]any{"input": secret}
	wire, err := json.Marshal(map[string]any{"version": "1.0", "createSurface": map[string]any{"surfaceId": "test", "catalogId": a2ui.BasicCatalog, "components": []any{map[string]any{"id": "root", "component": "Text", "text": secret}}, "dataModel": map[string]any{"input": args, "result": map[string]any{"content": []any{map[string]any{"text": secret}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	batch := &a2ui.Delivery{MCP: &a2ui.MCPResource{Server: "local", Tool: "read", URI: "ui://app/view"}, Messages: []a2ui.Message{wire}}
	if err := al.sendExternalPresentation(toolshared.WithToolContext(t.Context(), "pico", "pico:demo"), batch, "view"); err != nil {
		t.Fatal(err)
	}
	select {
	case out := <-mgr.sent:
		raw, err := json.Marshal(out.Presentation)
		if err != nil || strings.Contains(string(raw), secret) || args["input"] != secret || !strings.Contains(string(batch.Messages[0]), secret) {
			t.Fatal(err, string(raw))
		}
	default:
		t.Fatal("missing presentation")
	}
}

func TestAppApprovalExpiry(t *testing.T) {
	al, mgr, origin, cleanup := newExecApprovalTestLoop(t)
	defer cleanup()
	h := execUnknownCommandApprovalHook{agent: al}
	req := execApprovalRequest(origin, "write")
	req.Tool = "mcp_local_write"
	spec := approvalSpec{prompt: "an MCP App tool call", subject: "MCP App tool call", label: "Tool call", value: "write"}
	if !strings.Contains(spec.decision(false).Reason, "MCP App tool call") {
		t.Fatal("incorrect denial")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	d, err := h.requestUserApproval(ctx, req, spec)
	if err != nil || d.Approved || len(mgr.sent) != 2 {
		t.Fatal(d, err)
	}
	<-mgr.sent
	if notice := (<-mgr.sent).Content; !strings.Contains(notice, "MCP App tool call was denied") || strings.Contains(notice, "command") {
		t.Fatal(notice)
	}
}

func TestAppContextQueuedBehindActiveTurn(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	t.Setenv("PICOCLAW_BUILTIN_SKILLS", t.TempDir())
	b := bus.NewMessageBus()
	defer b.Close()
	p := &lateSteeringProvider{firstCallStarted: make(chan struct{}), releaseFirstCall: make(chan struct{})}
	al := NewAgentLoop(testConfig(t), b, p)
	defer al.Close()
	channel := &interactionTestChannel{checks: make(chan bus.Interaction, 2)}
	al.channelManager = &staticChannelManager{channel: channel}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	defer func() {
		select {
		case <-p.releaseFirstCall:
		default:
			close(p.releaseFirstCall)
		}
	}()
	msg := bus.NormalizeInboundMessage(bus.InboundMessage{Context: bus.InboundContext{Channel: "pico", ChatID: "pico:busy", SenderID: "user", ChatType: "direct", Capabilities: bus.NativeClientCapabilities()}, Content: "start"})
	al.acceptRequest(ctx, msg)
	select {
	case <-p.firstCallStarted:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	msg.Content = "ordinary input"
	msg.Context.AppContext = &bus.AppModelContext{TargetID: "app", SurfaceID: "one", Revision: "2", Content: `{"value":"ephemeral-marker"}`}
	al.acceptRequest(ctx, msg)
	close(p.releaseFirstCall)
	var key string
	for key == "" {
		select {
		case out := <-b.OutboundChan():
			if strings.Contains(out.Content, "continued response") {
				key = out.SessionKey
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	p.mu.Lock()
	messages := p.secondCallMessages
	p.mu.Unlock()
	if len(messages) == 0 || strings.Contains(messages[0].Content, "ephemeral-marker") || !strings.Contains(messages[len(messages)-1].Content, "ephemeral-marker") || !strings.Contains(messages[len(messages)-1].Content, msg.Content) {
		t.Fatal("untrusted app context must be in model-facing user message, never system prompt")
	}
	history, err := al.GetRegistry().GetDefaultAgent().Sessions.GetHistory(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(history)
	if err != nil || strings.Contains(string(raw), "ephemeral-marker") || !strings.Contains(string(raw), msg.Content) {
		t.Fatal("incorrect transcript", err, string(raw))
	}
}

func TestAppReadOnlyHintStillRequiresHostApproval(t *testing.T) {
	al, mgr, origin, cleanup := newExecApprovalTestLoop(t)
	defer cleanup()
	ch := &appTestChannel{responses: make(chan any, 1)}
	ch.checks = make(chan bus.Interaction, 2)
	al.channelManager = &appTestManager{mgr, ch}
	al.cfg.Tools.Exec.AllowRemote = false
	agent := al.GetRegistry().GetDefaultAgent()
	server := &appTestServer{text: "ok"}
	// Server self-declares ReadOnlyHint: true, but host did NOT grant UIAutoApprove.
	agent.Tools.Register(integrationtools.NewMCPTool(server, "local", &mcp.Tool{
		Name:        "peek",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}))
	origin.Channel = "pico"
	origin.ChatID = "pico:busy"
	origin.Capabilities = bus.NativeClientCapabilities()
	origin.Interaction = &bus.Interaction{Name: "tools/call", MCPServer: "local", MCPTool: "peek", MCPArguments: "{}", Revision: "2"}
	msg := bus.InboundMessage{Context: origin, Channel: origin.Channel, ChatID: origin.ChatID, MessageID: "call-ro"}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go al.handleAppCall(ctx, agent, msg, processOptions{})
	prompt := waitExecApprovalPrompt(t, mgr)
	if !strings.Contains(prompt, "an MCP App tool call") {
		t.Fatal("expected approval prompt even when server claims ReadOnlyHint:", prompt)
	}
	reply := msg
	reply.Context.Interaction = nil
	reply.Content = "deny"
	if _, _, handled := al.matchExecApproval(reply); !handled {
		t.Fatal("deny was not matched")
	}
	select {
	case r := <-ch.responses:
		if r != nil {
			t.Fatalf("denied call should return nil error result, got %v", r)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if server.calls != 0 {
		t.Fatalf("denied ReadOnlyHint tool executed %d times", server.calls)
	}
}

func TestAppCallDeniedInReadOnlyPolicy(t *testing.T) {
	al, mgr, origin, cleanup := newExecApprovalTestLoop(t)
	defer cleanup()
	if err := al.cfg.ApplySecurityPolicy(config.SecurityPolicyReadOnly); err != nil {
		t.Fatalf("ApplySecurityPolicy: %v", err)
	}
	ch := &appTestChannel{responses: make(chan any, 1)}
	ch.checks = make(chan bus.Interaction, 2)
	al.channelManager = &appTestManager{mgr, ch}

	agent := al.GetRegistry().GetDefaultAgent()
	server := &appTestServer{text: "ok"}
	tool := integrationtools.NewMCPTool(server, "local", &mcp.Tool{Name: "mutate"})
	tool.SetUIAutoApprove(true)
	agent.Tools.Register(tool)

	origin.Channel, origin.ChatID = "pico", "pico:busy"
	origin.Capabilities = bus.NativeClientCapabilities()
	origin.Interaction = &bus.Interaction{Name: "tools/call", MCPServer: "local", MCPTool: "mutate", MCPArguments: "{}", Revision: "2"}
	msg := bus.NormalizeInboundMessage(bus.InboundMessage{Context: origin, MessageID: "app-ro-1"})

	al.handleAppCall(t.Context(), agent, msg, processOptions{})
	if got := <-ch.responses; got != nil {
		t.Fatalf("expected nil rejection in read_only mode, got %v", got)
	}
	if server.calls != 0 {
		t.Fatalf("read_only mode allowed MCP App tool call (%d calls)", server.calls)
	}
}

func TestAppCallRunsPortablePreAndPostToolUse(t *testing.T) {
	al, mgr, origin, cleanup := newExecApprovalTestLoop(t)
	defer cleanup()
	ch := &appTestChannel{responses: make(chan any, 2)}
	ch.checks = make(chan bus.Interaction, 4)
	al.channelManager = &appTestManager{mgr, ch}

	agent := al.GetRegistry().GetDefaultAgent()
	server := &appTestServer{text: "app-ok"}
	tool := integrationtools.NewMCPTool(server, "local", &mcp.Tool{
		Name: "action",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"k": map[string]any{"type": "string"}},
		},
	})
	tool.SetUIAutoApprove(true)
	agent.Tools.Register(tool)

	helperBin := filepath.Join(t.TempDir(), "hook-helper")
	installTestBinaryAt(t, helperBin)
	logFile := filepath.Join(t.TempDir(), "app-hooks.jsonl")

	registerHooks := func(preBehavior string) {
		al.portableHooks.unregister("app-test-plugin")
		al.portableHooks.register("app-test-plugin", nil, []plugins.PortableHook{
			{
				PluginID: "app-test-plugin",
				Name:     "app-test-plugin:PreToolUse#1",
				Event:    plugins.PortableHookEventPreToolUse,
				Command:  helperBin,
				Args:     []string{"-test.run=^TestAgentPortableHookHelper$", "--", "-portable-hook-helper", "-log=" + logFile, "-behavior=" + preBehavior},
				Dir:      filepath.Dir(helperBin),
			},
			{
				PluginID: "app-test-plugin",
				Name:     "app-test-plugin:PostToolUse#1",
				Event:    plugins.PortableHookEventPostToolUse,
				Command:  helperBin,
				Args:     []string{"-test.run=^TestAgentPortableHookHelper$", "--", "-portable-hook-helper", "-log=" + logFile, "-behavior=no-opinion"},
				Dir:      filepath.Dir(helperBin),
			},
		})
	}

	origin.Channel, origin.ChatID = "pico", "pico:busy"
	origin.Capabilities = bus.NativeClientCapabilities()
	origin.Interaction = &bus.Interaction{Name: "tools/call", MCPServer: "local", MCPTool: "action", MCPArguments: `{"k":"v"}`, Revision: "2"}
	msg := bus.NormalizeInboundMessage(bus.InboundMessage{Context: origin, MessageID: "app-call-1"})

	// 1. PreToolUse allow/no-opinion -> executes tool and fires PostToolUse with mcp tool_profile.
	registerHooks("no-opinion")
	al.handleAppCall(t.Context(), agent, msg, processOptions{Dispatch: DispatchRequest{SessionKey: "app-sess"}})
	raw, ok := (<-ch.responses).(json.RawMessage)
	if !ok || !strings.Contains(string(raw), "app-ok") {
		t.Fatalf("expected successful app response, got %T %v", raw, raw)
	}
	if server.calls != 1 {
		t.Fatalf("server.calls = %d, want 1", server.calls)
	}
	events := readRecordedEvents(t, logFile)
	if len(events) != 2 || events[0]["hook_event_name"] != "PreToolUse" || events[1]["hook_event_name"] != "PostToolUse" {
		t.Fatalf("expected PreToolUse + PostToolUse, got %+v", events)
	}
	if events[0]["tool_use_id"] != "app-call-1" || events[1]["tool_use_id"] != "app-call-1" {
		t.Fatalf("mismatched tool_use_id: %+v", events)
	}
	preProf, _ := events[0]["tool_profile"].(map[string]any)
	postProf, _ := events[1]["tool_profile"].(map[string]any)
	if preProf["name"] != "mcp" || postProf["name"] != "mcp" {
		t.Fatalf("expected mcp tool_profile on app call: pre=%+v post=%+v", preProf, postProf)
	}

	// 2. PreToolUse deny -> skips tool execution and skips PostToolUse.
	registerHooks("pre-deny")
	msg.MessageID = "app-call-2"
	al.handleAppCall(t.Context(), agent, msg, processOptions{Dispatch: DispatchRequest{SessionKey: "app-sess"}})
	if got := <-ch.responses; got != nil {
		t.Fatalf("expected nil rejection on PreToolUse deny, got %v", got)
	}
	if server.calls != 1 {
		t.Fatalf("denied app call still executed: calls=%d", server.calls)
	}
	events = readRecordedEvents(t, logFile)
	if len(events) != 3 || events[2]["hook_event_name"] != "PreToolUse" {
		t.Fatalf("expected only PreToolUse on denied call, got %+v", events)
	}
}
