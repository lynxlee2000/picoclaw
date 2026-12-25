package gateway

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/agent"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/cron"
	"github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/heartbeat"
	"github.com/sipeed/picoclaw/pkg/media"
)

// ErrReloadBusy reports that a manual reload is already running or queued.
var ErrReloadBusy = errors.New("reload already in progress")

type ControlPlaneOptions struct {
	Home, ConfigPath, PIDToken string
	SuppressBootstrapToken     bool
	BindHosts                  []string
	StartedAt                  time.Time
	Agent                      *agent.AgentLoop
	TriggerReload              func() error
	QueueReload                func() error
	TrackReload                bool
	Cron                       func() *cron.CronService
	Heartbeat                  func() *heartbeat.HeartbeatService
	Channels                   func() *channels.Manager
}

type ControlPlane struct {
	Handler        http.Handler
	PicoAccess     channels.PicoAccess
	Close          func()
	ConfigChanged  func(*config.Config)
	ReloadFinished func(uint64, error)
}

type ControlPlaneRegistrar func(context.Context, ControlPlaneOptions) (*ControlPlane, error)

// Runtime owns one gateway lifecycle. A Runtime instance can be started once.
type Runtime struct {
	Home, ConfigPath              string
	Debug, AllowEmpty, EnablePico bool
	Embedded                      bool // Other processes can connect but must not stop the host application.
	HostOverride                  string
	RegisterControlPlane          ControlPlaneRegistrar
	SuppressBootstrapToken        bool
	mu                            sync.Mutex
	ready, done                   chan struct{}
	cancel                        context.CancelFunc
	err                           error
	agent                         *agent.AgentLoop
	services                      *services
	reload                        func() error
}

func (r *Runtime) AgentLoop() *agent.AgentLoop { r.mu.Lock(); defer r.mu.Unlock(); return r.agent }

func (r *Runtime) ConfigSnapshot() *config.Config {
	if al := r.AgentLoop(); al != nil {
		return al.GetConfig()
	}
	return nil
}

func (r *Runtime) EventBus() events.Bus {
	if al := r.AgentLoop(); al != nil {
		return al.RuntimeEventBus()
	}
	return nil
}

func (r *Runtime) CronService() *cron.CronService {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.services == nil {
		return nil
	}
	return r.services.getCronService()
}

func (r *Runtime) HeartbeatService() *heartbeat.HeartbeatService {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.services == nil {
		return nil
	}
	return r.services.heartbeat.Load()
}

func (r *Runtime) ChannelManager() *channels.Manager {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.services == nil {
		return nil
	}
	return r.services.ChannelManager
}

func (r *Runtime) MediaStore() media.MediaStore {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.services == nil {
		return nil
	}
	return r.services.MediaStore
}

func (r *Runtime) TriggerReload() error {
	r.mu.Lock()
	trigger := r.reload
	r.mu.Unlock()
	if trigger == nil {
		return errors.New("gateway runtime is not running")
	}
	return trigger()
}

func (r *Runtime) Start(ctx context.Context) error {
	r.mu.Lock()
	if r.done != nil {
		r.mu.Unlock()
		return errors.New("gateway runtime already started")
	}
	ctx, r.cancel = context.WithCancel(ctx)
	r.ready, r.done = make(chan struct{}), make(chan struct{})
	r.mu.Unlock()
	go func() {
		defer r.cancel()
		r.err = r.run(ctx)
		close(r.done)
	}()
	select {
	case <-r.ready:
		return nil
	case <-r.done:
		return r.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Runtime) Stop(ctx context.Context) error {
	r.mu.Lock()
	done, cancel := r.done, r.cancel
	r.mu.Unlock()
	if done == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return r.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Runtime) Wait() error {
	r.mu.Lock()
	done := r.done
	r.mu.Unlock()
	if done == nil {
		return errors.New("gateway runtime has not started")
	}
	<-done
	return r.err
}

func (r *Runtime) prepareConfig(cfg *config.Config) {
	if r.HostOverride != "" {
		cfg.Gateway.Host = r.HostOverride
	}
	if !r.EnablePico || r.RegisterControlPlane == nil || !cfg.Gateway.ControlPlane.Enabled {
		return
	}
	if current := cfg.Channels.GetByType(config.ChannelPico); current != nil {
		current.Enabled = true
	}
}
