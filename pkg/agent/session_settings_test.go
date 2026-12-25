package agent

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/session"
)

type sessionThinkingStubProvider struct{}

func (sessionThinkingStubProvider) Chat(context.Context, []providers.Message, []providers.ToolDefinition, string, map[string]any) (*providers.LLMResponse, error) {
	return &providers.LLMResponse{Content: "ok"}, nil
}
func (sessionThinkingStubProvider) GetDefaultModel() string { return "primary" }
func (sessionThinkingStubProvider) SupportsThinking() bool  { return true }

func TestSessionSettingsOverrideAndReadOnlyPolicy(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = tmpDir
	cfg.Agents.Defaults.ModelName = "primary"
	primaryCfg := &config.ModelConfig{ModelName: "primary", Model: "openai/gpt-4o"}
	primaryCfg.SetAPIKey("k1")
	fastCfg := &config.ModelConfig{ModelName: "fast", Model: "openai/gpt-4o-mini"}
	fastCfg.SetAPIKey("k2")
	cfg.ModelList = []*config.ModelConfig{primaryCfg, fastCfg}

	provider := sessionThinkingStubProvider{}
	al := NewAgentLoop(cfg, bus.NewMessageBus(), provider)
	al.providerFactory = func(mc *config.ModelConfig) (providers.LLMProvider, string, error) {
		return provider, mc.Model, nil
	}

	// Session model and thinking overrides work independently of global config.
	fast := "fast"
	high := "high"
	if err := al.SetSessionSettings("session-1", &fast, &high); err != nil {
		t.Fatalf("SetSessionSettings: %v", err)
	}
	gotModel, gotThink := al.SessionSettings("session-1")
	if gotModel != "fast" || gotThink != "high" {
		t.Fatalf("SessionSettings = (%q, %q), want (fast, high)", gotModel, gotThink)
	}
	if gotModel2, gotThink2 := al.SessionSettings("session-2"); gotModel2 != "" || gotThink2 != "" {
		t.Fatalf("unrelated session leaked settings: (%q, %q)", gotModel2, gotThink2)
	}

	// Verify session thinking override takes precedence in applyTurnThinkingOptions.
	exec := &turnExecution{
		llmOpts:           map[string]any{},
		activeModelConfig: &config.ModelConfig{ModelName: "fast", ThinkingLevel: "low"},
	}
	defaultAgent := al.GetRegistry().GetDefaultAgent()
	ts := &turnState{al: al, agent: defaultAgent, agentID: defaultAgent.ID, sessionKey: "session-1"}
	applyTurnThinkingOptions(exec, defaultAgent, provider, true, ts.sessionThinkingOverride())
	if got := exec.llmOpts["thinking_level"]; got != "high" {
		t.Fatalf("thinking_level = %v, want high", got)
	}

	// Clearing overrides returns to defaults.
	empty := ""
	if err := al.SetSessionSettings("session-1", &empty, &empty); err != nil {
		t.Fatalf("clear SetSessionSettings: %v", err)
	}
	if gotModel, gotThink := al.SessionSettings("session-1"); gotModel != "" || gotThink != "" {
		t.Fatalf("cleared SessionSettings = (%q, %q), want empty", gotModel, gotThink)
	}

	// Global read_only security policy blocks mutating tools while keeping read-only tools.
	if err := cfg.ApplySecurityPolicy(config.SecurityPolicyReadOnly); err != nil {
		t.Fatalf("ApplySecurityPolicy(read_only): %v", err)
	}
	access := ts.toolAccess()
	if reason := access.denial("read_file"); reason != "" {
		t.Fatalf("read_file should be allowed in read_only mode, got denial: %s", reason)
	}
	if reason := access.denial("write_file"); reason == "" {
		t.Fatal("write_file should be denied in read_only mode")
	}
	if reason := access.denial("exec"); reason == "" {
		t.Fatal("exec should be denied in read_only mode")
	}

	// Reject invalid thinking level.
	bad := "bogus"
	if err := al.SetSessionSettings("session-1", nil, &bad); err == nil {
		t.Fatal("expected error for invalid thinking level")
	}
}

func TestReloadPreservesSessionThinkingAndValidModelOverride(t *testing.T) {
	tmpDir := t.TempDir()
	makeCfg := func(includeFast bool, policy string) *config.Config {
		cfg := config.DefaultConfig()
		cfg.Agents.Defaults.Workspace = tmpDir
		cfg.Agents.Defaults.ModelName = "primary"
		primaryCfg := &config.ModelConfig{ModelName: "primary", Model: "openai/gpt-4o"}
		primaryCfg.SetAPIKey("k1")
		cfg.ModelList = []*config.ModelConfig{primaryCfg}
		if includeFast {
			fastCfg := &config.ModelConfig{ModelName: "fast", Model: "openai/gpt-4o-mini"}
			fastCfg.SetAPIKey("k2")
			cfg.ModelList = append(cfg.ModelList, fastCfg)
		}
		if policy != "" {
			if err := cfg.ApplySecurityPolicy(policy); err != nil {
				t.Fatalf("ApplySecurityPolicy(%q): %v", policy, err)
			}
		}
		return cfg
	}

	provider := sessionThinkingStubProvider{}
	al := NewAgentLoop(makeCfg(true, config.SecurityPolicyDefault), bus.NewMessageBus(), provider)
	defer al.Close()
	al.providerFactory = func(mc *config.ModelConfig) (providers.LLMProvider, string, error) {
		return provider, mc.Model, nil
	}

	fast := "fast"
	high := "high"
	if err := al.SetSessionSettings("session-1", &fast, &high); err != nil {
		t.Fatalf("SetSessionSettings: %v", err)
	}

	// Reloading after changing global security policy must preserve both
	// the session's thinking level and its still-valid model override.
	if err := al.ReloadProviderAndConfig(
		context.Background(),
		provider,
		makeCfg(true, config.SecurityPolicyFullAccess),
	); err != nil {
		t.Fatalf("ReloadProviderAndConfig (policy change): %v", err)
	}
	gotModel, gotThink := al.SessionSettings("session-1")
	if gotModel != "fast" || gotThink != "high" {
		t.Fatalf("after security policy reload: SessionSettings = (%q, %q), want (fast, high)", gotModel, gotThink)
	}

	// If the overridden model is removed from config on reload, the model
	// override is dropped while the session thinking level remains intact.
	if err := al.ReloadProviderAndConfig(
		context.Background(),
		provider,
		makeCfg(false, config.SecurityPolicyFullAccess),
	); err != nil {
		t.Fatalf("ReloadProviderAndConfig (model removed): %v", err)
	}
	gotModel, gotThink = al.SessionSettings("session-1")
	if gotModel != "" || gotThink != "high" {
		t.Fatalf("after removing overridden model: SessionSettings = (%q, %q), want (\"\", high)", gotModel, gotThink)
	}
}

type closeTrackingProvider struct {
	sessionThinkingStubProvider
	closed *atomic.Int32
}

func (p closeTrackingProvider) Close() { p.closed.Add(1) }

func TestSetSessionModelNilConfigAndConcurrentReloadRetry(t *testing.T) {
	// Nil config must fail cleanly without panicking.
	alNil := &AgentLoop{}
	if err := alNil.setSessionModel("main", "s1", "fast", &AgentInstance{ID: "main", Model: "primary"}); err == nil {
		t.Fatal("expected error when al.GetConfig() is nil")
	}

	tmpDir := t.TempDir()
	makeCfg := func(rev uint64) *config.Config {
		cfg := config.DefaultConfig()
		cfg.Revision = rev
		cfg.Agents.Defaults.Workspace = tmpDir
		cfg.Agents.Defaults.ModelName = "primary"
		p := &config.ModelConfig{ModelName: "primary", Model: "openai/gpt-4o"}
		p.SetAPIKey("k1")
		f := &config.ModelConfig{ModelName: "fast", Model: "openai/gpt-4o-mini"}
		f.SetAPIKey("k2")
		cfg.ModelList = []*config.ModelConfig{p, f}
		return cfg
	}

	cfg1 := makeCfg(1)
	cfg2 := makeCfg(2)
	al := NewAgentLoop(cfg1, bus.NewMessageBus(), sessionThinkingStubProvider{})
	defer al.Close()

	var staleClosed atomic.Int32
	var buildCalls atomic.Int32
	al.providerFactory = func(mc *config.ModelConfig) (providers.LLMProvider, string, error) {
		n := buildCalls.Add(1)
		if n == 1 {
			// Simulate concurrent config revision advance while building override.
			al.mu.Lock()
			al.cfg = cfg2
			al.mu.Unlock()
			return closeTrackingProvider{closed: &staleClosed}, mc.Model, nil
		}
		return sessionThinkingStubProvider{}, mc.Model, nil
	}

	ag := al.GetRegistry().GetDefaultAgent()
	if err := al.setSessionModel(ag.ID, "s-race", "fast", ag); err != nil {
		t.Fatalf("setSessionModel after concurrent reload: %v", err)
	}
	if buildCalls.Load() != 2 {
		t.Fatalf("expected retry on revision mismatch: buildCalls=%d", buildCalls.Load())
	}
	if staleClosed.Load() != 1 {
		t.Fatalf("stale override provider was not closed: closed=%d", staleClosed.Load())
	}
	override := al.sessionModel(sessionModelKey{agentID: ag.ID, sessionKey: "s-race"})
	if override == nil || override.revision != 2 {
		t.Fatalf("stored override = %+v, want revision 2", override)
	}

	// Reload to revision 3 must stamp rebuilt override's revision = 3.
	cfg3 := makeCfg(3)
	if err := al.ReloadProviderAndConfig(context.Background(), sessionThinkingStubProvider{}, cfg3); err != nil {
		t.Fatalf("ReloadProviderAndConfig(3): %v", err)
	}
	override = al.sessionModel(sessionModelKey{agentID: ag.ID, sessionKey: "s-race"})
	if override == nil || override.revision != 3 {
		t.Fatalf("reloaded override = %+v, want revision 3", override)
	}
}

func TestSetSessionModelExplicitDefaultPreservesOverrideWhenRouterActive(t *testing.T) {
	tmpDir := t.TempDir()
	makeCfg := func(rev uint64) *config.Config {
		cfg := config.DefaultConfig()
		cfg.Revision = rev
		cfg.Agents.Defaults.Workspace = tmpDir
		cfg.Agents.Defaults.ModelName = "primary"
		cfg.Agents.Defaults.Routing = &config.RoutingConfig{
			Enabled:    true,
			LightModel: "fast",
			Threshold:  0.8,
		}
		p := &config.ModelConfig{ModelName: "primary", Model: "openai/gpt-4o"}
		p.SetAPIKey("k1")
		f := &config.ModelConfig{ModelName: "fast", Model: "openai/gpt-4o-mini"}
		f.SetAPIKey("k2")
		cfg.ModelList = []*config.ModelConfig{p, f}
		return cfg
	}

	provider := sessionThinkingStubProvider{}
	al := NewAgentLoop(makeCfg(1), bus.NewMessageBus(), provider)
	defer al.Close()
	al.providerFactory = func(mc *config.ModelConfig) (providers.LLMProvider, string, error) {
		return provider, mc.Model, nil
	}
	if err := al.ReloadProviderAndConfig(context.Background(), provider, makeCfg(2)); err != nil {
		t.Fatalf("ReloadProviderAndConfig: %v", err)
	}

	ag := al.GetRegistry().GetDefaultAgent()
	if ag.Router == nil {
		t.Fatal("expected agent.Router to be configured")
	}

	// Explicitly selecting the primary/default model when Router != nil must
	// keep an override whose apply() disables light-model routing.
	primary := "primary"
	if err := al.SetSessionSettings("s-router", &primary, nil); err != nil {
		t.Fatalf("SetSessionSettings(primary): %v", err)
	}
	override := al.sessionModel(sessionModelKey{agentID: ag.ID, sessionKey: "s-router"})
	if override == nil || override.model != "primary" {
		t.Fatalf("expected primary override to be retained when router active, got %+v", override)
	}
	if applied := override.apply(ag); applied.Router != nil {
		t.Fatal("override.apply did not disable Router")
	}

	// Reloading with Router still active must preserve the explicit default override.
	if err := al.ReloadProviderAndConfig(context.Background(), provider, makeCfg(3)); err != nil {
		t.Fatalf("ReloadProviderAndConfig(3): %v", err)
	}
	if gotModel, _ := al.SessionSettings("s-router"); gotModel != "primary" {
		t.Fatalf("reload dropped explicit primary override under router: got %q", gotModel)
	}
}

func TestDeleteSessionClearsOwnerAndAllAgentState(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = tmpDir
	cfg.Agents.Defaults.ModelName = "primary"
	p := &config.ModelConfig{ModelName: "primary", Model: "openai/gpt-4o"}
	p.SetAPIKey("k1")
	f := &config.ModelConfig{ModelName: "fast", Model: "openai/gpt-4o-mini"}
	f.SetAPIKey("k2")
	cfg.ModelList = []*config.ModelConfig{p, f}
	cfg.Agents.List = []config.AgentConfig{
		{ID: "main", Default: true},
		{ID: "helper"},
	}

	provider := sessionThinkingStubProvider{}
	al := NewAgentLoop(cfg, bus.NewMessageBus(), provider)
	defer al.Close()
	al.providerFactory = func(mc *config.ModelConfig) (providers.LLMProvider, string, error) {
		return provider, mc.Model, nil
	}

	mainAgent, _ := al.GetRegistry().GetAgent("main")
	helperAgent, _ := al.GetRegistry().GetAgent("helper")
	const sessKey = "agent:main:pico:direct:u1"

	// Persist session metadata on mainAgent's store so agentForSession resolves mainAgent before deletion.
	ensureSessionMetadata(mainAgent.Sessions, sessKey, &session.SessionScope{
		Version: 1, AgentID: "main", Channel: "pico", Dimensions: []string{"direct"}, Values: map[string]string{"direct": "u1"},
	}, nil)
	if err := mainAgent.Sessions.AddFullMessage(context.Background(), sessKey, providers.Message{Role: "user", Content: "hi"}); err != nil {
		t.Fatalf("AddFullMessage: %v", err)
	}

	// Seed overrides and usage anchors on BOTH agents for the same sessionKey.
	if err := al.setSessionModel(mainAgent.ID, sessKey, "fast", mainAgent); err != nil {
		t.Fatalf("setSessionModel(main): %v", err)
	}
	if err := al.setSessionThinking(mainAgent.ID, sessKey, "high"); err != nil {
		t.Fatalf("setSessionThinking(main): %v", err)
	}
	if err := al.setSessionModel(helperAgent.ID, sessKey, "fast", helperAgent); err != nil {
		t.Fatalf("setSessionModel(helper): %v", err)
	}
	if err := al.setSessionThinking(helperAgent.ID, sessKey, "low"); err != nil {
		t.Fatalf("setSessionThinking(helper): %v", err)
	}
	al.usageAnchors.record(usageAnchorKey{agentID: mainAgent.ID, sessionKey: sessKey}, usageAnchor{promptTokens: 100})
	al.usageAnchors.record(usageAnchorKey{agentID: helperAgent.ID, sessionKey: sessKey}, usageAnchor{promptTokens: 200})

	if got := al.SessionOverrideCount(); got != 2 {
		t.Fatalf("SessionOverrideCount before delete = %d, want 2", got)
	}

	deleter, ok := mainAgent.Sessions.(sessionDeleter)
	if !ok {
		t.Fatal("session store does not implement sessionDeleter")
	}
	if err := al.DeleteSession(context.Background(), deleter, sessKey, false); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}

	if got := al.SessionOverrideCount(); got != 0 {
		t.Fatalf("SessionOverrideCount after delete = %d, want 0", got)
	}
	if _, ok := al.usageAnchors.load(usageAnchorKey{agentID: mainAgent.ID, sessionKey: sessKey}); ok {
		t.Fatal("main agent usage anchor leaked after DeleteSession")
	}
	if _, ok := al.usageAnchors.load(usageAnchorKey{agentID: helperAgent.ID, sessionKey: sessKey}); ok {
		t.Fatal("helper agent usage anchor leaked after DeleteSession")
	}
}
