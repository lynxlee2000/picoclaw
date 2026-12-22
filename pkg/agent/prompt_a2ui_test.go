package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/tools"
	integrationtools "github.com/sipeed/picoclaw/pkg/tools/integration"
)

func containsA2UIRouting(s string) bool {
	return strings.Contains(s, "render_a2ui") || strings.Contains(s, "read_a2ui_catalog")
}

func TestA2UIPolicyIsScopedToTheRequest(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	t.Setenv("PICOCLAW_BUILTIN_SKILLS", t.TempDir())
	cfg := config.DefaultConfig()
	a2uiPresentationPolicy := "Use render_a2ui when interactive"
	a2uiInteractionPolicy := integrationtools.NewA2UITool(nil).ClientGuidance(bus.NativeClientCapabilities(), true)
	cb := NewContextBuilder(t.TempDir())
	registry := tools.NewToolRegistry()
	registry.Register(integrationtools.NewA2UITool(nil))
	registry.Register(&echoTextTool{})
	agent := &AgentInstance{Tools: registry, ContextBuilder: cb}
	allowed := config.EffectiveTurnProfile{
		Enabled: true, ToolsMode: config.TurnProfileModeCustom, AllowedTools: []string{"render_a2ui"},
	}
	for _, tc := range []struct {
		name                                string
		plain, child, other, absent, action bool
		profile                             config.EffectiveTurnProfile
		want                                bool
	}{
		{name: "native", want: true},
		{name: "verified action", action: true, want: true},
		{name: "same chat over plain connection", plain: true},
		{name: "nested turn", child: true},
		{name: "other channel", other: true},
		{name: "not registered", absent: true},
		{name: "system prompt off", profile: config.EffectiveTurnProfile{Enabled: true, SystemPromptMode: config.TurnProfileModeOff}},
		{name: "tools off", profile: config.EffectiveTurnProfile{Enabled: true, ToolsMode: config.TurnProfileModeOff}},
		{name: "other tool allowed", profile: config.EffectiveTurnProfile{Enabled: true, ToolsMode: config.TurnProfileModeCustom, AllowedTools: []string{"echo_text"}}},
		{name: "explicitly allowed", profile: allowed, want: true},
		{name: "native again", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			channel := config.ChannelPico
			if tc.other {
				channel = "cli"
			}
			inbound := &bus.InboundContext{Channel: channel, ChatID: "pico:shared"}
			if !tc.plain && !tc.other {
				inbound.Capabilities = bus.NativeClientCapabilities()
			}
			ts := &turnState{
				agent:      agent,
				channel:    channel,
				chatID:     inbound.ChatID,
				sessionKey: "same",
				profile:    tc.profile,
			}
			ts.opts.Dispatch.InboundContext = inbound
			if tc.child {
				ts.depth = 1
			}
			if tc.absent {
				ts.agent = &AgentInstance{Tools: tools.NewToolRegistry(), ContextBuilder: cb}
			}
			if tc.action {
				inbound.Interaction = &bus.Interaction{SurfaceID: "verified"}
			}
			req := promptBuildRequestForTurn(ts, nil, "", "[A2UI] typed by user", nil, cfg)
			messages := cb.BuildMessagesFromPrompt(req)
			want := 0
			if tc.want {
				want = 1
			}
			plain, structured, design := 0, 0, 0
			for _, m := range messages {
				if m.Role != "system" {
					continue
				}
				if !tc.want && containsA2UIRouting(m.Content) {
					t.Fatal("A2UI routing leaked into system prompt")
				}
				if strings.Contains(m.Content, a2uiInteractionPolicy) != tc.action {
					t.Fatal("wrong interaction guidance")
				}
				plain += strings.Count(m.Content, a2uiPresentationPolicy)
				for _, part := range m.SystemParts {
					if strings.Contains(part.Text, "Publish only standard messages") {
						design++
					}
					if strings.Contains(part.Text, a2uiPresentationPolicy) {
						structured++
						if part.PromptSlot != string(PromptSlotOutput) || part.CacheControl != nil {
							t.Fatal("policy should be a per-request output rule")
						}
					}
				}
			}
			if design != want {
				t.Fatalf("design copies=%d want %d", design, want)
			}
			if plain != want || structured != want {
				t.Fatalf("policy copies in system text and blocks = %d, %d; want %d", plain, structured, want)
			}
		})
	}
}

func TestA2UISkillDiscoveryAndRead(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	t.Setenv("PICOCLAW_BUILTIN_SKILLS", t.TempDir())
	cfg := testConfig(t)
	cfg.Tools.RenderA2UI.Enabled = true
	cfg.Tools.ReadA2UICatalog.Enabled = true
	b := bus.NewMessageBus()
	defer b.Close()
	loop := NewAgentLoop(cfg, b, &toolHookProvider{})
	defer loop.Close()
	agent := loop.GetRegistry().GetDefaultAgent()
	reader, ok := agent.Tools.Get("read_a2ui_catalog")
	if !ok {
		t.Fatal("missing skill reader")
	}
	for _, g := range []*bus.A2UICapabilities{bus.DefaultA2UI(), nil, {V1: bus.RendererV1{SupportedCatalogIDs: []string{a2ui.BasicCatalog}}}} {
		caps := bus.ClientCapabilities{A2UI: g}
		ts := &turnState{agent: agent, channel: config.ChannelPico}
		ts.opts.Dispatch.InboundContext = &bus.InboundContext{Channel: config.ChannelPico, Capabilities: caps}
		var prompt string
		for _, part := range promptBuildRequestForTurn(ts, nil, "", "test", nil, cfg).Overlays {
			prompt += part.Content
		}
		visible := false
		for _, d := range ts.providerTools() {
			if !caps.HasA2UI() && containsA2UIRouting(d.Function.Description) {
				t.Fatalf("A2UI leaked into %s", d.Function.Name)
			}
			if d.Function.Name == reader.Name() {
				visible = true
			}
		}
		if visible != caps.HasA2UI() || strings.Contains(prompt, "read_a2ui_catalog") != visible || !visible && strings.Contains(prompt, "a2ui-") {
			t.Fatal(g, prompt)
		}
		if strings.Contains(prompt, "render_a2ui") != caps.SupportsCatalog(a2ui.BasicCatalog) {
			t.Fatal(prompt)
		}
		ctx := integrationtools.WithPresentation(t.Context(), caps, nil)
		for _, id := range []string{a2ui.BasicCatalog, a2ui.CustomCatalog, a2ui.MCPCatalog, "../foo"} {
			want := caps.SupportsCatalog(id)
			res := reader.Execute(ctx, map[string]any{"catalogId": id})
			if res.IsError == want || want && !strings.Contains(res.ForLLM, id) {
				t.Fatal(id, prompt, res)
			}
		}
	}
}

func TestA2UIActionsCanContinueWithAnotherTool(t *testing.T) {
	for _, event := range []string{"save", "shortlist"} {
		t.Run(event, func(t *testing.T) {
			t.Setenv(config.EnvHome, t.TempDir())
			t.Setenv("PICOCLAW_BUILTIN_SKILLS", t.TempDir())
			cfg := config.DefaultConfig()
			cfg.Agents.Defaults.Workspace = t.TempDir()
			provider := &toolHookProvider{}
			messages := bus.NewMessageBus()
			t.Cleanup(messages.Close)
			loop := NewAgentLoop(cfg, messages, provider)
			t.Cleanup(loop.Close)
			loop.GetRegistry().GetDefaultAgent().Tools.Register(&echoTextTool{})
			got, err := loop.processMessage(t.Context(), bus.InboundMessage{
				Context: bus.InboundContext{
					Channel:      config.ChannelPico,
					ChatID:       "pico:form",
					SenderID:     "user",
					ChatType:     "direct",
					Capabilities: bus.NativeClientCapabilities(),
					Interaction:  &bus.Interaction{SurfaceID: "verified", TargetID: "form", Name: event},
				},
				Content: `[A2UI] card id="form" event="` + event + `" payload={}`,
			})
			// toolHookProvider requests echo_text, then answers with its tool result.
			if err != nil || got != "original" {
				t.Fatalf("workflow result %q, %v", got, err)
			}
		})
	}
}

func TestA2UITurnToolsFollowClientAndProfile(t *testing.T) {
	registry := tools.NewToolRegistry()
	registry.Register(integrationtools.NewA2UITool(nil))
	registry.Register(integrationtools.CatalogTool{})
	registry.Register(&echoTextTool{})
	agent := &AgentInstance{Tools: registry, ContextWindow: 8192}
	custom := config.EffectiveTurnProfile{
		Enabled:      true,
		ToolsMode:    config.TurnProfileModeCustom,
		AllowedTools: []string{"echo_text"},
	}
	off := config.EffectiveTurnProfile{Enabled: true, ToolsMode: config.TurnProfileModeOff}
	for _, tc := range []struct {
		name, channel, action string
		native, child         bool
		profile               config.EffectiveTurnProfile
		render, echo          bool
	}{
		{"cli", "cli", "", false, false, config.EffectiveTurnProfile{}, false, true},
		{"telegram", "telegram", "", false, false, config.EffectiveTurnProfile{}, false, true},
		{"bridge", "pico", "", false, false, config.EffectiveTurnProfile{}, false, true},
		{"nested", "pico", "", true, true, config.EffectiveTurnProfile{}, false, true},
		{"comparison", "pico", "shortlist", true, false, config.EffectiveTurnProfile{}, true, true},
		{"form", "pico", "save", true, false, config.EffectiveTurnProfile{}, true, true},
		{"custom action", "pico", "lookup", true, false, custom, false, true},
		{"history off", "pico", "", true, false, config.EffectiveTurnProfile{Enabled: true, HistoryMode: config.TurnProfileModeOff}, false, true},
		{"disabled tools", "pico", "save", true, false, off, false, false},
		{"native", "pico", "", true, false, config.EffectiveTurnProfile{}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := &turnState{agent: agent, channel: tc.channel, profile: tc.profile}
			ts.opts.Dispatch.InboundContext = &bus.InboundContext{
				Channel: tc.channel,
			}
			if tc.child {
				ts.depth = 1
			}
			if tc.native {
				ts.opts.Dispatch.InboundContext.Capabilities = bus.NativeClientCapabilities()
			}
			if tc.action != "" {
				ts.opts.Dispatch.InboundContext.Interaction = &bus.Interaction{SurfaceID: "instance", Name: tc.action}
			}
			reserved := ts.toolAccess().promptReserve(agent, "")
			if reserved != EstimateToolDefsTokens(ts.providerTools()) {
				t.Fatalf("incorrect history reserve: %d", reserved)
			}
			usage := contextUsageFromMessages(ts.toolAccess(), nil, "")
			if usage == nil || usage.UsedTokens != reserved {
				t.Fatalf("usage estimate %v, tool reserve %d", usage, reserved)
			}
			visible := map[string]bool{}
			for _, d := range ts.providerTools() {
				visible[d.Function.Name] = true
			}
			batch := &toolBatch{ts: ts}
			for name, want := range map[string]bool{"render_a2ui": tc.render, "read_a2ui_catalog": tc.render, "echo_text": tc.echo} {
				if visible[name] != want || batch.denyUnavailable(&preparedCall{name: name}) == want {
					t.Fatalf("%s: expected visible and callable=%v; tools=%v", name, want, visible)
				}
			}
			if len(registry.ToProviderDefs()) != 3 {
				t.Fatal("mutated shared registry")
			}
		})
	}
}

type interactionTestChannel struct {
	fakeChannel
	checks   chan bus.Interaction
	finished chan string
}

func (c *interactionTestChannel) FinishInteraction(_, id string) { c.finished <- id }

func (c *interactionTestChannel) InteractionCurrent(_ context.Context, chatID string, i bus.Interaction) (bool, error) {
	c.checks <- i
	return chatID == "pico:busy" && i.Revision == "2", nil
}

func TestA2UIInteractionWaitsForItsOwnTurn(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	t.Setenv("PICOCLAW_BUILTIN_SKILLS", t.TempDir())
	b := bus.NewMessageBus()
	t.Cleanup(b.Close)
	provider := &lateSteeringProvider{firstCallStarted: make(chan struct{}), releaseFirstCall: make(chan struct{})}
	loop := NewAgentLoop(testConfig(t), b, provider)
	t.Cleanup(loop.Close)
	renderer := integrationtools.NewA2UITool(nil)
	loop.RegisterTool(renderer)
	channel := &interactionTestChannel{checks: make(chan bus.Interaction, 2), finished: make(chan string, 2)}
	loop.channelManager = &staticChannelManager{channel: channel}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	exited := make(chan error, 1)
	go func() { exited <- loop.Run(ctx) }()
	defer func() {
		select {
		case <-provider.releaseFirstCall:
		default:
			close(provider.releaseFirstCall)
		}
		cancel()
		if err := <-exited; err != nil {
			t.Error(err)
		}
	}()

	base := bus.InboundContext{Channel: "pico", ChatID: "pico:busy", SenderID: "user", ChatType: "direct"}
	send := func(content string, interaction *bus.Interaction) {
		t.Helper()
		m := bus.InboundMessage{Context: base, Content: content}
		m.Context.MessageID = content
		if interaction != nil {
			m.Context.Capabilities = bus.NativeClientCapabilities()
			m.Context.Interaction = interaction
		}
		if err := b.PublishInbound(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	waitFor := func(content string) {
		t.Helper()
		for {
			select {
			case msg := <-b.OutboundChan():
				if strings.Contains(msg.Content, content) {
					return
				}
			case <-ctx.Done():
				t.Fatalf("missing %q", content)
			}
		}
	}
	send("plain connection", nil)
	select {
	case <-provider.firstCallStarted:
	case <-ctx.Done():
		t.Fatal("first turn did not start")
	}
	retired := bus.Interaction{SurfaceID: "x", TargetID: "form", Revision: "1", Name: "search"}
	current := retired
	current.Revision = "2"
	send("retired selection", &retired)
	send("accepted selection", &current)
	send("/help", nil)
	// The command reply is a barrier. Both inputs have reached the busy session.
	waitFor("/help -")
	if len(channel.checks) != 0 {
		t.Fatal("a queued interaction started in the first turn")
	}
	close(provider.releaseFirstCall)
	waitFor("first response")
	waitFor("expired")
	waitFor("continued response")
	for _, want := range []string{"retired selection", "accepted selection"} {
		select {
		case got := <-channel.finished:
			if got != want {
				t.Fatalf("completed %q, want %q", got, want)
			}
		case <-ctx.Done():
			t.Fatal("missed completion")
		}
	}
	for _, want := range []bus.Interaction{retired, current} {
		select {
		case got := <-channel.checks:
			if got != want {
				t.Fatalf("wrong interaction: %+v", got)
			}
		default:
			t.Fatal("missing interaction check")
		}
	}
	provider.mu.Lock()
	defer provider.mu.Unlock()
	messages := provider.secondCallMessages
	if provider.calls != 2 || len(messages) == 0 ||
		!strings.Contains(messages[0].Content, renderer.ClientGuidance(bus.NativeClientCapabilities(), true)) {
		t.Fatal("a queued click lost its connection capabilities or ran a stale turn")
	}
	if messages[len(messages)-1].Content != "accepted selection" {
		t.Fatal("wrong click reached the model")
	}
	for _, m := range messages {
		if strings.Contains(m.Content, "retired selection") {
			t.Fatal("retired input leaked into context")
		}
	}
}

func TestStoppingSessionRetiresQueuedInteractions(t *testing.T) {
	for _, name := range []string{"stop command", "control API"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(config.EnvHome, t.TempDir())
			t.Setenv("PICOCLAW_BUILTIN_SKILLS", t.TempDir())
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			b := bus.NewMessageBus()
			t.Cleanup(b.Close)
			provider := &blockingDirectProvider{firstStarted: make(chan struct{})}
			loop := NewAgentLoop(testConfig(t), b, provider)
			t.Cleanup(loop.Close)
			channel := &interactionTestChannel{checks: make(chan bus.Interaction, 1), finished: make(chan string, 1)}
			loop.channelManager = &staticChannelManager{channel: channel}
			msg := bus.NormalizeInboundMessage(
				bus.InboundMessage{
					Context: bus.InboundContext{
						Channel:  "pico",
						ChatID:   "pico:busy",
						ChatType: "direct",
						SenderID: "user",
					},
					Content: "first turn",
				},
			)
			key, _, _ := loop.resolveSteeringTarget(msg)
			loop.acceptRequest(ctx, msg)
			select {
			case <-provider.firstStarted:
			case <-ctx.Done():
				t.Fatal("first turn did not start")
			}
			click := msg
			click.Context.MessageID, click.MessageID = "queued", "queued"
			click.Context.Interaction = &bus.Interaction{
				SurfaceID: "one",
				TargetID:  "form",
				Revision:  "2",
				Name:      "search",
			}
			click.Context.Capabilities = bus.NativeClientCapabilities()
			click.Content = "queued form"
			loop.acceptRequest(ctx, click)
			if name == "control API" {
				if err := loop.HardAbortAndWait(ctx, key); err != nil {
					t.Fatal(err)
				}
			} else {
				msg.Content = "/stop"
				loop.acceptRequest(ctx, msg)
			}
			select {
			case id := <-channel.finished:
				if id != "queued" {
					t.Fatal(id)
				}
			case <-ctx.Done():
				t.Fatal("queue did not release pending button")
			}
			for {
				loop.scheduler.mu.Lock()
				_, busy := loop.scheduler.sessions[key]
				loop.scheduler.mu.Unlock()
				if !busy {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("session worker did not exit")
				case <-time.After(time.Millisecond):
				}
			}
			if len(channel.checks) != 0 {
				t.Fatal("a queued action ran after stop")
			}
		})
	}
}

// This tool can run by exact name even before discovery exposes its schema.
// Hiding a schema must not erase the capability needed to invoke the tool.
type nativeOnlyEcho struct{ echoTextRewrittenTool }

func (*nativeOnlyEcho) AllowExactNameExecution() bool { return true }
func (*nativeOnlyEcho) RequiredCapabilities(caps bus.ClientCapabilities) bool {
	return caps.HasA2UI()
}
func (*nativeOnlyEcho) ClientGuidance(bus.ClientCapabilities, bool) string { return "native only" }

func TestClientRequirementSurvivesHiddenRegistration(t *testing.T) {
	registry := tools.NewToolRegistry()
	restricted := &nativeOnlyEcho{}
	registry.RegisterHidden(restricted)
	ts := &turnState{agent: &AgentInstance{Tools: registry}}
	injected := []providers.ToolDefinition{{Function: providers.ToolFunctionDefinition{Name: restricted.Name()}}}
	if len(ts.toolAccess().filter(injected)) != 0 {
		t.Error("hook exposed a hidden client tool on a plain connection")
	}
	batch := &toolBatch{ts: ts}
	if !batch.denyUnavailable(&preparedCall{name: restricted.Name()}) {
		t.Error("exact-name execution bypassed the client requirement")
	}
	ts.opts.Dispatch.InboundContext = &bus.InboundContext{Capabilities: bus.NativeClientCapabilities()}
	if batch.denyUnavailable(&preparedCall{name: restricted.Name()}) {
		t.Fatal("native client lost the exact-name tool")
	}
	if len(ts.providerTools()) != 0 {
		t.Fatal("checking access promoted a hidden tool")
	}
	registry.PromoteTools([]string{restricted.Name()}, 1)
	if len(ts.providerTools()) != 1 {
		t.Fatal("promoted tool missing")
	}
	ts.depth = 1
	if len(ts.providerTools()) != 0 {
		t.Fatal("subturn inherited the client")
	}
}

type nativeRenameHook struct {
	toolRenameHook
	approvals int
}

func (h *nativeRenameHook) ApproveTool(context.Context, *ToolApprovalRequest) (ApprovalDecision, error) {
	h.approvals++
	return ApprovalDecision{Approved: true}, nil
}

func TestHookRewriteChecksCapabilityBeforeApproval(t *testing.T) {
	al, agent, cleanup := newHookTestLoop(t, &toolHookProvider{})
	defer cleanup()
	al.RegisterTool(&echoTextTool{})
	al.RegisterTool(&nativeOnlyEcho{})
	hook := &nativeRenameHook{}
	if err := al.MountHook(NamedHook("rename-for-client", hook)); err != nil {
		t.Fatal(err)
	}
	_, err := al.runAgentLoop(t.Context(), agent, processOptions{
		Dispatch:        DispatchRequest{SessionKey: "plain", UserMessage: "use echo"},
		DefaultResponse: defaultResponse,
	})
	if err != nil || hook.approvals != 0 {
		t.Fatalf("a disallowed rewrite reached approval: %d, %v", hook.approvals, err)
	}
}

func TestA2UIAuditRetryLimit(t *testing.T) {
	inbound := &bus.InboundContext{Capabilities: bus.NativeClientCapabilities()}
	ts := &turnState{}
	ts.opts.Dispatch.InboundContext = inbound
	for i := 0; i < 3; i++ {
		if !ts.toolAccess().capabilities.HasA2UI() {
			t.Fatal("repair blocked too early")
		}
		ts.surfaceFailures.Add(1)
	}
	g := ts.toolAccess().capabilities.A2UI
	if g != nil || !inbound.Capabilities.HasA2UI() {
		t.Fatal("retry limit leaked", g)
	}
}
