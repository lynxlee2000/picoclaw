package agent

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels/pico"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/session"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
)

type countingSessionStore struct {
	session.SessionStore
	closes int
}

func (s *countingSessionStore) Close() error {
	s.closes++
	return nil
}

func TestRegistryClosesSharedResourcesOnce(t *testing.T) {
	primary, shared := &countingStatefulProvider{}, &countingStatefulProvider{}
	store := &countingSessionStore{}
	registry := &AgentRegistry{agents: map[string]*AgentInstance{
		"a": {Provider: primary, LightProvider: shared, Sessions: store},
		"b": {
			Provider: primary, Sessions: store, titleTarget: auxTarget{provider: shared},
			CandidateProviders: map[string]providers.LLMProvider{"candidate": shared},
		},
	}}
	registry.Close()
	if primary.closeCount != 1 || shared.closeCount != 1 || store.closes != 1 {
		t.Fatalf("closed primary=%d shared=%d store=%d", primary.closeCount, shared.closeCount, store.closes)
	}
}

func TestReloadReleasesOnlyUnusedRegistryResources(t *testing.T) {
	cfg := auxTestConfig(t, config.AuxiliaryModels{})
	primary, light, fallback := &countingStatefulProvider{}, &countingStatefulProvider{}, &countingStatefulProvider{}
	al := NewAgentLoop(cfg, bus.NewMessageBus(), primary)
	defer al.Close()
	agent := al.GetRegistry().GetDefaultAgent()
	agent.LightProvider = light
	agent.CandidateProviders = map[string]providers.LLMProvider{
		"main": primary, "light": light, "fallback": fallback,
	}
	shared := &countingSessionStore{SessionStore: agent.Sessions}
	agent.Sessions = shared
	if err := al.ReloadProviderAndConfig(t.Context(), primary, cfg); err != nil {
		t.Fatal(err)
	}
	if primary.closeCount != 0 || shared.closes != 0 || light.closeCount != 1 || fallback.closeCount != 1 {
		t.Fatalf("closed primary=%d shared=%d light=%d fallback=%d",
			primary.closeCount, shared.closes, light.closeCount, fallback.closeCount)
	}
}

func TestModelSwapRetainsProviderUntilLastAgentMoves(t *testing.T) {
	shared := &countingStatefulProvider{}
	a := &AgentInstance{ID: "a", Provider: shared}
	b := &AgentInstance{ID: "b", Provider: shared}
	registry := &AgentRegistry{agents: map[string]*AgentInstance{"a": a, "b": b}}
	defer registry.Close()
	for index, agent := range []*AgentInstance{a, b} {
		if _, err := registry.swapModel(
			agent,
			&modelRuntime{model: "new", provider: &countingStatefulProvider{}},
		); err != nil {
			t.Fatal(err)
		}
		if shared.closeCount != index {
			t.Fatalf("after switching %s: closed %d times, want %d", agent.ID, shared.closeCount, index)
		}
	}
}

func TestDiscardRegistryOnlyReleasesNewResources(t *testing.T) {
	injected, staging, current := &countingStatefulProvider{}, &countingStatefulProvider{}, &countingStatefulProvider{}
	shared, created := &countingSessionStore{}, &countingSessionStore{}
	live := &AgentRegistry{agents: map[string]*AgentInstance{"main": {Provider: current, Sessions: shared}}}
	trial := &AgentRegistry{agents: map[string]*AgentInstance{
		"main": {Provider: injected, Sessions: shared, LightProvider: current},
		"new":  {Provider: staging, Sessions: created},
	}}
	trial.discard(live, injected)
	if staging.closeCount != 1 || created.closes != 1 {
		t.Fatalf("discarded provider=%d store=%d", staging.closeCount, created.closes)
	}
	if injected.closeCount != 0 || current.closeCount != 0 || shared.closes != 0 {
		t.Fatal("discard closed a provider or session store it did not own")
	}
}

func TestLateModelSwapCannotReopenRetiredRegistry(t *testing.T) {
	first, next := &countingStatefulProvider{}, &countingStatefulProvider{}
	agent := &AgentInstance{ID: "main", Provider: first}
	r := &AgentRegistry{agents: map[string]*AgentInstance{"main": agent}}
	r.Close()
	if _, err := r.swapModel(agent, &modelRuntime{provider: next}); err == nil {
		t.Fatal("model entered a retired registry")
	}
	r.Close()
	if agent.Provider != first || first.closeCount != 1 || next.closeCount != 1 {
		t.Fatalf("closed first=%d late=%d", first.closeCount, next.closeCount)
	}
}

func TestReloadCanReuseProviderFromDeferredRetirement(t *testing.T) {
	primary, temporary := &countingStatefulProvider{}, &countingStatefulProvider{}
	al := NewAgentLoop(auxTestConfig(t, config.AuxiliaryModels{}), bus.NewMessageBus(), primary)
	defer al.Close()
	first := al.GetRegistry()
	second := &AgentRegistry{agents: map[string]*AgentInstance{"main": {Provider: temporary}}}
	third := &AgentRegistry{agents: map[string]*AgentInstance{"main": {Provider: primary}}}

	held, ok := al.requests.acquire(t.Context(), nil)
	if !ok {
		t.Fatal("request admission failed")
	}
	first.takeResources()
	second.install(&al.requests, nil).close()
	if primary.closeCount != 0 {
		t.Fatal("closed a provider while a request was active")
	}
	second.takeResources()
	third.install(&al.requests, nil).close()
	al.requests.release(held)
	if primary.closeCount != 0 || temporary.closeCount != 1 {
		t.Fatalf("closed reused=%d temporary=%d", primary.closeCount, temporary.closeCount)
	}
	third.Close()
}

func TestCloseWaitsForDirectTurnBeforeProviderClose(t *testing.T) {
	p := &cancellableTestProvider{started: make(chan struct{}), finished: make(chan struct{})}
	al := NewAgentLoop(auxTestConfig(t, config.AuxiliaryModels{}), bus.NewMessageBus(), p)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = al.ProcessDirect(t.Context(), "work", "direct")
	}()
	select {
	case <-p.started:
	case <-time.After(2 * time.Second):
		t.Fatal("direct turn did not reach provider")
	}
	al.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("direct request was not canceled")
	}
	if p.closedEarly {
		t.Fatal("provider closed before direct request finished")
	}
}

// Pause at the first operation after routing so a reload can land before
// the turn is visible to the scheduler.
type pausedMessageTool struct {
	toolshared.Tool
	started, resume chan struct{}
}

func (*pausedMessageTool) Name() string { return "message" }
func (t *pausedMessageTool) ResetSentInRound(string) {
	close(t.started)
	<-t.resume
}

type lifetimeProvider struct {
	closed atomic.Bool
	onChat func(context.Context)
}

func (p *lifetimeProvider) GetDefaultModel() string { return "primary" }
func (p *lifetimeProvider) Close()                  { p.closed.Store(true) }

func (p *lifetimeProvider) Chat(
	ctx context.Context,
	_ []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
) (*providers.LLMResponse, error) {
	if p.closed.Load() {
		return nil, errors.New("provider used after release")
	}
	if p.onChat != nil {
		p.onChat(ctx)
	}
	return &providers.LLMResponse{Content: "ok", FinishReason: "stop"}, nil
}

func TestRequestKeepsProviderBeforeTurnRegistration(t *testing.T) {
	cfg := auxTestConfig(t, config.AuxiliaryModels{})
	provider := new(lifetimeProvider)
	al := NewAgentLoop(cfg, bus.NewMessageBus(), provider)
	defer al.Close()
	agent := al.GetRegistry().GetDefaultAgent()
	tool := &pausedMessageTool{started: make(chan struct{}), resume: make(chan struct{})}
	tool.Tool, _ = agent.Tools.Get("message")
	if tool.Tool == nil {
		tool.Tool = &interruptibleTool{name: "message"}
	}
	agent.Tools.Register(tool)
	done := make(chan error, 1)
	go func() { _, err := al.ProcessDirect(t.Context(), "hello", "room"); done <- err }()
	select {
	case <-tool.started:
	case <-time.After(2 * time.Second):
		close(tool.resume)
		t.Fatal("routing did not finish")
	}
	err := al.ReloadProviderAndConfig(t.Context(), new(lifetimeProvider), cfg)
	closed := provider.closed.Load()
	close(tool.resume)
	result := <-done
	if err != nil || closed || result != nil || !provider.closed.Load() {
		t.Fatalf("reload=%v premature close=%t request=%v released=%t", err, closed, result, provider.closed.Load())
	}
}

func TestModelSwitchDoesNotBlockParentAndChild(t *testing.T) {
	old, next := new(lifetimeProvider), new(lifetimeProvider)
	al := NewAgentLoop(auxTestConfig(t, config.AuxiliaryModels{}), bus.NewMessageBus(), old)
	defer al.Close()
	reg := al.GetRegistry()
	parent := reg.GetDefaultAgent()
	var calls atomic.Int32
	old.onChat = func(ctx context.Context) {
		if calls.Add(1) != 1 {
			return
		}
		changed := make(chan error, 1)
		go func() { _, err := reg.swapModel(parent, &modelRuntime{model: "next", provider: next}); changed <- err }()
		select {
		case err := <-changed:
			if err != nil {
				t.Error(err)
				return
			}
		case <-time.After(2 * time.Second):
			t.Error("switch blocked on the running turn")
			return
		}
		if _, err := SpawnSubTurn(ctx, SubTurnConfig{Goal: "child", Timeout: 2 * time.Second}); err != nil {
			t.Error(err)
		}
	}
	if _, err := al.ProcessDirectWithChannel(t.Context(), "parent", "room", "test", "chat"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || !old.closed.Load() || next.closed.Load() || reg.GetDefaultAgent().Provider != next {
		t.Fatalf(
			"calls on original=%d original closed=%t new closed=%t",
			calls.Load(),
			old.closed.Load(),
			next.closed.Load(),
		)
	}
}

func TestQueuedRequestKeepsOriginalRouteAcrossReload(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cfg := auxTestConfig(t, config.AuxiliaryModels{})
	cfg.Agents.Defaults.MaxParallelTurns = 1
	msgBus := bus.NewMessageBus()
	first := &countingStatefulProvider{}
	al := NewAgentLoop(cfg, msgBus, first)
	defer al.Close()
	msg := pico.SessionMessage("team", "msg-queued")
	msg.Content = "work"
	msg.Context.Stream = new(false)
	old, id, _ := al.resolveSteeringTarget(msg)
	al.workerSem <- struct{}{}
	al.acceptRequest(ctx, msg)
	updated := auxTestConfig(t, config.AuxiliaryModels{})
	updated.Agents.Defaults.Workspace = cfg.Agents.Defaults.Workspace
	updated.Agents.List = []config.AgentConfig{{ID: "other", Default: true}}
	err := al.ReloadProviderAndConfig(ctx, &countingStatefulProvider{}, updated)
	newKey, newID, _ := al.resolveSteeringTarget(msg)
	<-al.workerSem
	if err != nil {
		t.Fatal(err)
	}
	if old == newKey {
		t.Errorf("setup: unchanged key for %s,%s", id, newID)
	}
	select {
	case m := <-msgBus.OutboundChan():
		store := al.GetRegistry().GetDefaultAgent().Sessions
		before, err := store.GetHistory(ctx, old)
		if err != nil {
			t.Fatal(err)
		}
		after, err := store.GetHistory(ctx, newKey)
		if err != nil {
			t.Fatal(err)
		}
		if m.SessionKey != old || len(before) != 2 || len(after) != 0 {
			t.Fatalf("outbound key=%s old=%d new=%d", m.SessionKey, len(before), len(after))
		}
	case <-ctx.Done():
		t.Fatal("no outbound")
	}
}

func TestReservedChildKeepsSessionModelThroughRelease(t *testing.T) {
	al := NewAgentLoop(auxTestConfig(t, config.AuxiliaryModels{}), bus.NewMessageBus(), new(lifetimeProvider))
	defer al.Close()
	base := al.GetRegistry().GetDefaultAgent()
	override := new(lifetimeProvider)
	al.providerFactory = func(*config.ModelConfig) (providers.LLMProvider, string, error) { return override, "cheap", nil }
	key := sessionModelKey{agentID: base.ID, sessionKey: "overridden"}
	if err := al.setSessionModel(base.ID, key.sessionKey, "cheap", base); err != nil {
		t.Fatal(err)
	}
	var spawn func() (*toolshared.ToolResult, error)
	var release func()
	spawner := NewSubTurnSpawner(al)
	override.onChat = func(ctx context.Context) {
		if turnStateFromContext(ctx).depth == 0 {
			var err error
			release, err = spawner.WaitForSubTurnSlot(ctx)
			if err != nil {
				t.Error(err)
			}
			spawn = func() (*toolshared.ToolResult, error) {
				return spawner.SpawnSubTurn(ctx, SubTurnConfig{
					Goal: "child", Critical: true, Timeout: 3 * time.Second, SlotHeld: true, SlotRelease: release,
				})
			}
		}
	}
	_, err := al.runAgentLoop(t.Context(), base, processOptions{
		Dispatch: DispatchRequest{SessionKey: key.sessionKey, UserMessage: "parent"},
	})
	if release != nil {
		defer release()
	}
	if err != nil || release == nil {
		t.Fatalf("parent did not reserve its child: %v", err)
	}
	al.clearSessionModelOverride(key)
	if override.closed.Load() {
		t.Fatal("provider retired with an outstanding reservation")
	}
	result, err := spawn()
	if err != nil || result == nil || result.ForLLM != "ok" || !override.closed.Load() {
		t.Fatalf("child result=%+v err=%v provider closed=%t", result, err, override.closed.Load())
	}
}
