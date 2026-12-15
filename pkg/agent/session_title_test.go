package agent

import (
	"context"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels/pico"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/session"
)

type titleChannel struct {
	fakeChannel
	notifications chan string
}

func (ch *titleChannel) NotifySessionTitle(id string) { ch.notifications <- id }

type blockingTitleProvider struct {
	auxRecorder
	release chan struct{}
}

func (p *blockingTitleProvider) Chat(
	ctx context.Context,
	messages []providers.Message,
	tools []providers.ToolDefinition,
	model string,
	opts map[string]any,
) (*providers.LLMResponse, error) {
	select {
	case <-p.release:
		return p.auxRecorder.Chat(ctx, messages, tools, model, opts)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestPicoSessionTitleGeneratedOnceAfterReply(t *testing.T) {
	cfg := auxTestConfig(t, config.AuxiliaryModels{Title: "cheap"})
	al := NewAgentLoop(cfg, bus.NewMessageBus(), &auxRecorder{})
	defer al.Close()
	ch := &titleChannel{notifications: make(chan string, 4)}
	al.channelManager = &staticChannelManager{channel: ch}
	agent := al.registry.GetDefaultAgent()
	if agent.titleTarget.provider == nil || agent.titleTarget.model != "gpt-4o-mini" {
		t.Fatalf("title model = %q", agent.titleTarget.model)
	}
	provider := &blockingTitleProvider{release: make(chan struct{})}
	agent.titleTarget.provider = provider
	_, updates, err := al.RuntimeEventBus().Channel().OfKind(events.KindControlSessionUpdated).SubscribeChan(
		t.Context(), events.SubscribeOptions{Name: "title", Buffer: 4})
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := al.SessionFor(pico.SessionMessage("title", ""))
	if err != nil {
		t.Fatal(err)
	}
	store := agent.Sessions.(*session.JSONLBackend).JSONLStore()
	send := func(text string) {
		t.Helper()
		if _, sendErr := al.ProcessDirectWithChannel(t.Context(), text, "", "pico", "pico:title"); sendErr != nil {
			t.Fatal(sendErr)
		}
	}
	send("第一条\n 消息")
	send("第二条")
	before, err := store.GetSessionMeta(t.Context(), key)
	close(provider.release)
	if err != nil || before.Title != "第一条 消息" {
		t.Fatalf("preview = %q, err = %v", before.Title, err)
	}
	if !al.requests.wait(t.Context(), 3*time.Second) {
		t.Fatal("title generation did not finish")
	}
	after, err := store.GetSessionMeta(t.Context(), key)
	if err != nil || after.Title != "summary" || !after.UpdatedAt.Equal(before.UpdatedAt) ||
		after.Count != before.Count {
		t.Fatalf("generated title metadata = %+v, err = %v", after, err)
	}
	if len(provider.models) != 1 {
		t.Fatalf("title requests = %v", provider.models)
	}
	if len(ch.notifications) != 2 {
		t.Fatalf("channel notifications: %d", len(ch.notifications))
	}
	for range 2 {
		select {
		case event := <-updates:
			if event.Scope.SessionKey != key || event.Scope.Channel != "pico" || event.Scope.ChatID != "pico:title" {
				t.Fatalf("unexpected title event %+v", event)
			}
		case <-time.After(time.Second):
			t.Fatal("missing session update")
		}
	}
}

type cancellableTestProvider struct {
	auxRecorder
	started, finished chan struct{}
	closedEarly       bool
}

func (p *cancellableTestProvider) Chat(
	ctx context.Context,
	_ []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
) (*providers.LLMResponse, error) {
	close(p.started)
	defer close(p.finished)
	select {
	case <-ctx.Done():
		return &providers.LLMResponse{Content: "late title"}, nil
	case <-time.After(3 * time.Second):
		return &providers.LLMResponse{Content: "unexpected timeout"}, nil
	}
}

func (p *cancellableTestProvider) Close() {
	select {
	case <-p.finished:
	default:
		p.closedEarly = true
	}
}

func TestCloseJoinsTitleGenerationBeforeProviderClose(t *testing.T) {
	al := NewAgentLoop(auxTestConfig(t, config.AuxiliaryModels{}), bus.NewMessageBus(), &auxRecorder{})
	ch := &titleChannel{notifications: make(chan string, 4)}
	al.channelManager = &staticChannelManager{channel: ch}
	provider := &cancellableTestProvider{started: make(chan struct{}), finished: make(chan struct{})}
	agent := al.GetRegistry().GetDefaultAgent()
	agent.titleTarget = auxTarget{provider: provider, model: "test"}
	key, _, err := al.SessionFor(pico.SessionMessage("title", ""))
	if err != nil {
		t.Fatal(err)
	}
	store := agent.Sessions.(*session.JSONLBackend).JSONLStore()
	if _, err = al.ProcessDirectWithChannel(t.Context(), "preview", "", "pico", "pico:title"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-provider.started:
	case <-time.After(time.Second):
		t.Fatal("title not started")
	}
	al.Stop()
	al.Close()
	select {
	case <-provider.finished:
	default:
		t.Error("title outlived Close")
	}
	meta, readErr := store.GetSessionMeta(t.Context(), key)
	if readErr != nil || meta.Title != "preview" || meta.TitleRequest != "" {
		t.Fatalf("stale title job: %+v %v", meta, readErr)
	}
	if provider.closedEarly || len(ch.notifications) != 1 {
		t.Fatalf("closed during use=%t, notifications=%d", provider.closedEarly, len(ch.notifications))
	}
}

func TestReloadRetiresIndependentTitleProvider(t *testing.T) {
	cfg := auxTestConfig(t, config.AuxiliaryModels{})
	mainProvider := &countingStatefulProvider{}
	title := &countingStatefulProvider{}
	al := NewAgentLoop(cfg, bus.NewMessageBus(), mainProvider)
	defer al.Close()
	al.GetRegistry().GetDefaultAgent().titleTarget = auxTarget{provider: title, model: "title"}
	if err := al.ReloadProviderAndConfig(t.Context(), mainProvider, cfg); err != nil {
		t.Fatal(err)
	}
	if title.closeCount != 1 || mainProvider.closeCount != 0 {
		t.Fatalf("closed title=%d retained main=%d", title.closeCount, mainProvider.closeCount)
	}
}
