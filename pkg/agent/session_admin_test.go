package agent

import (
	"context"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/providers"
)

func TestResolveExecApprovalSingleOwnerDecision(t *testing.T) {
	loop := &AgentLoop{}
	item := ExecApproval{Token: "test", ExpiresAt: time.Now().Add(time.Minute)}
	pending := &pendingExecApproval{item: item, expires: item.ExpiresAt, decision: make(chan bool, 1)}
	loop.pendingExecApprovals.Store(item.Token, pending)
	if loop.ResolveExecApproval(item.Token, true, "guest") {
		t.Fatal("non-owner resolved the approval")
	}
	winners := make(chan bool, 2)
	var group sync.WaitGroup
	for _, approve := range []bool{true, false} {
		group.Go(func() {
			if loop.ResolveExecApproval(item.Token, approve, "owner") {
				winners <- approve
			}
		})
	}
	group.Wait()
	if len(winners) != 1 || len(pending.decision) != 1 {
		t.Fatal("the approval had an incorrect number of decisions")
	}
	if <-winners != <-pending.decision {
		t.Fatal("the delivered decision was not the winner")
	}
	if len(loop.ListPendingApprovals()) != 0 {
		t.Fatal("decided approval is still pending")
	}
}

func TestExecApprovalTimeoutRacesWithResolution(t *testing.T) {
	al, mgr, origin, cleanup := newExecApprovalTestLoop(t)
	defer cleanup()
	sub, delivered, err := al.RuntimeEventBus().Channel().SubscribeChan(t.Context(), events.SubscribeOptions{
		Name: "approval-resolution-test", Buffer: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	decision := make(chan ApprovalDecision, 1)
	go func() {
		resolved, err := (&execUnknownCommandApprovalHook{agent: al}).ask(
			ctx, execApprovalRequest(origin, "test-command"), "test-command", "test")
		if err != nil {
			t.Error(err)
		}
		decision <- resolved
	}()
	token := execApprovalToken(t, waitExecApprovalPrompt(t, mgr))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			<-ctx.Done()
			if al.ResolveExecApproval(token, true, "owner") {
				t.Error("an expired approval was accepted")
			}
		})
	}
	wg.Wait()
	select {
	case got := <-decision:
		if got.Approved {
			t.Fatal("an expired approval was granted")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("approval did not finish")
	}
	if err := sub.Close(); err != nil {
		t.Fatal(err)
	}
	var resolutions int
	for event := range delivered {
		if event.Kind == events.KindAgentApprovalResolved {
			resolutions++
			payload, ok := event.Payload.(map[string]string)
			if !ok || payload["status"] != "expired" || payload["token"] != token {
				t.Errorf("unexpected resolution payload: %+v", event.Payload)
			}
		}
	}
	if resolutions != 1 || len(al.ListPendingApprovals()) != 0 {
		t.Fatalf("got %d resolution events, pending: %+v", resolutions, al.ListPendingApprovals())
	}
}

func TestReloadProviderAndConfigDuringActiveTurnWithConcurrentReads(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = t.TempDir()
	provider := &reloadBlockingProvider{
		chatStarted: make(chan struct{}),
		releaseChat: make(chan struct{}),
		closeCalled: make(chan struct{}),
	}
	al := NewAgentLoop(cfg, bus.NewMessageBus(), provider)
	defer al.Close()
	turn := make(chan error, 1)
	go func() {
		_, err := al.ProcessDirect(ctx, "hold this turn", "reload-test")
		turn <- err
	}()
	select {
	case <-provider.chatStarted:
	case <-ctx.Done():
		t.Fatal("provider did not enter the active turn")
	}

	next := config.DefaultConfig()
	next.Agents.Defaults.Workspace = cfg.Agents.Defaults.Workspace
	next.Gateway.Port++
	var readers sync.WaitGroup
	stop := make(chan struct{})
	for range 4 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					if got := al.GetConfig(); got != cfg && got != next {
						t.Errorf("unexpected config snapshot: %p", got)
						return
					}
					if al.GetRegistry().GetDefaultAgent() == nil {
						t.Error("registry did not contain the default agent")
						return
					}
					_ = al.ListPendingApprovals()
					_, _ = al.tokenBudgetBlockedNotice("reload-test", "pico", "sender")
					al.recordTokenBudgetUsage(&turnState{}, &providers.UsageInfo{})
					runtime.Gosched()
				}
			}
		})
	}
	defer func() {
		close(stop)
		readers.Wait()
	}()
	reloaded := make(chan error, 1)
	go func() { reloaded <- al.ReloadProviderAndConfig(ctx, &mockProvider{}, next) }()
	for al.GetConfig() != next {
		select {
		case <-ctx.Done():
			t.Fatal("reload did not publish its config during the active turn")
		case <-time.After(time.Millisecond):
		}
	}
	select {
	case <-provider.closeCalled:
		t.Fatal("reload closed the provider during its active turn")
	default:
	}
	close(provider.releaseChat)
	for _, result := range []<-chan error{turn, reloaded} {
		select {
		case err := <-result:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("turn or reload did not finish")
		}
	}
}
