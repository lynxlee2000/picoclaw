package gateway

import (
	"context"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
)

func TestGatewayReloadLoopCancelsRunningReloadOnSignal(t *testing.T) {
	t.Parallel()

	signals := make(chan os.Signal, 1)
	configChanges := make(chan *config.Config, 1)
	manualReloads := make(chan struct{})
	var reloading atomic.Bool

	started := make(chan struct{})
	canceled := make(chan struct{})
	loop := &gatewayReloadLoop{
		signals:       signals,
		configChanges: configChanges,
		manualReloads: manualReloads,
		reloading:     &reloading,
		reload: func(ctx context.Context, _ *config.Config) error {
			close(started)
			<-ctx.Done()
			close(canceled)
			return ctx.Err()
		},
	}

	done := make(chan struct{})
	go func() {
		loop.run(context.Background())
		close(done)
	}()

	configChanges <- &config.Config{}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("reload did not start")
	}

	signals <- syscall.SIGTERM
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("reload loop did not return after SIGTERM")
	}

	select {
	case <-canceled:
	default:
		t.Fatal("running reload context was not canceled before shutdown")
	}
	if reloading.Load() {
		t.Fatal("reloading flag was not cleared")
	}
}

func TestGatewayReloadLoopCoalescesWatcherReloadsWhileRunning(t *testing.T) {
	t.Parallel()

	signals := make(chan os.Signal, 1)
	configChanges := make(chan *config.Config, 1)
	manualReloads := make(chan struct{})
	var reloading atomic.Bool

	releaseFirst := make(chan struct{})
	started := make(chan *config.Config, 4)
	var calls atomic.Int32
	loop := &gatewayReloadLoop{
		signals:       signals,
		configChanges: configChanges,
		manualReloads: manualReloads,
		reloading:     &reloading,
		reload: func(_ context.Context, cfg *config.Config) error {
			n := calls.Add(1)
			started <- cfg
			if n == 1 {
				<-releaseFirst
			}
			return nil
		},
	}

	done := make(chan struct{})
	go func() {
		loop.run(context.Background())
		close(done)
	}()

	cfg1 := &config.Config{Gateway: config.GatewayConfig{Port: 18081}}
	cfg2 := &config.Config{Gateway: config.GatewayConfig{Port: 18082}}
	cfg3 := &config.Config{Gateway: config.GatewayConfig{Port: 18083}}

	configChanges <- cfg1
	select {
	case got := <-started:
		if got != cfg1 {
			t.Fatalf("first reload got %+v, want cfg1", got)
		}
	case <-time.After(time.Second):
		t.Fatal("first reload did not start")
	}

	// Queue two updates while the first reload is still running. Neither may
	// run concurrently, and they must coalesce so only the latest (cfg3) runs.
	configChanges <- cfg2
	configChanges <- cfg3
	select {
	case got := <-started:
		t.Fatalf("second watcher reload started concurrently while first was running: %+v", got)
	case <-time.After(100 * time.Millisecond):
	}

	close(releaseFirst)
	select {
	case got := <-started:
		if got != cfg3 {
			t.Fatalf("coalesced reload got port %d, want cfg3 (%d)", got.Gateway.Port, cfg3.Gateway.Port)
		}
	case <-time.After(time.Second):
		t.Fatal("coalesced reload did not start after first reload finished")
	}

	deadline := time.Now().Add(time.Second)
	for reloading.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if reloading.Load() {
		t.Fatal("reloading flag remained true after coalesced reload completed")
	}
	if calls.Load() != 2 {
		t.Fatalf("reload calls = %d, want 2", calls.Load())
	}

	signals <- syscall.SIGTERM
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("reload loop did not return after SIGTERM")
	}
}

func TestGatewayReloadLoopStartsManualReloadWithoutRecheckingFlag(t *testing.T) {
	t.Parallel()

	signals := make(chan os.Signal, 1)
	configChanges := make(chan *config.Config)
	manualReloads := make(chan struct{}, 1)
	var reloading atomic.Bool
	// reloadTrigger owns the flag for manual reloads.
	reloading.Store(true)

	called := make(chan struct{})
	loop := &gatewayReloadLoop{
		signals:       signals,
		configChanges: configChanges,
		manualReloads: manualReloads,
		reloading:     &reloading,
		reload: func(_ context.Context, cfg *config.Config) error {
			if cfg != nil {
				t.Errorf("manual reload received non-nil config")
			}
			close(called)
			return nil
		},
	}

	done := make(chan struct{})
	go func() {
		loop.run(context.Background())
		close(done)
	}()

	manualReloads <- struct{}{}
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("manual reload did not start")
	}

	deadline := time.Now().Add(time.Second)
	for reloading.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}

	signals <- syscall.SIGTERM
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("reload loop did not return after SIGTERM")
	}
}
