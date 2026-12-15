package agent

import (
	"context"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/routing"
)

// A published model set is immutable. Swapping one model copies the map and
// replaces one instance. A request and its children see the same set even
// while the registry starts serving new requests.
type runtimeView struct {
	registry  *AgentRegistry
	agents    map[string]*AgentInstance
	defaultID string
	fallback  *providers.FallbackChain

	// A session model belongs to a single request tree. The last child (or
	// reserved spawn slot) releases its reference even if the parent is gone.
	releaseModel func()
}

func (v *runtimeView) agent(id string) *AgentInstance {
	if agent := v.agents[routing.NormalizeAgentID(id)]; agent != nil {
		return agent
	}
	return v.agents[v.defaultID]
}

type runtimeKey struct{}

func runtimeFrom(ctx context.Context) *runtimeView {
	if ctx == nil {
		return nil
	}
	view, _ := ctx.Value(runtimeKey{}).(*runtimeView)
	return view
}

// The group tracks ownership at request boundaries. No lock is held across
// tools, model I/O, nested turns, waiting for work, or closing a resource.
type requestGroup struct {
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	current *runtimeView
	users   map[*runtimeView]int
	retired registryResources
	idle    chan struct{}
}

func newRequestGroup() requestGroup {
	ctx, cancel := context.WithCancel(context.Background())
	return requestGroup{
		ctx:     ctx,
		cancel:  cancel,
		current: &runtimeView{},
		users:   make(map[*runtimeView]int),
		retired: newRegistryResources(),
	}
}

// acquire either starts a request on the published view or extends a parent's
// lifetime for work that can complete independently of it.
func (g *requestGroup) acquire(ctx context.Context, parent *runtimeView) (context.Context, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ctx == nil || g.ctx.Err() != nil {
		return ctx, false
	}
	v := g.current
	if parent != nil {
		if parent != v && g.users[parent] == 0 {
			return ctx, false
		}
		v = parent
	}
	g.users[v]++
	return context.WithValue(ctx, runtimeKey{}, v), true
}

// withModel derives a view from an admitted request. Child admission and
// reservations now extend the registry and the effective model together.
func (g *requestGroup) withModel(ctx context.Context, release func()) context.Context {
	view := *runtimeFrom(ctx)
	view.releaseModel = release
	g.mu.Lock()
	g.users[&view] = 1
	g.mu.Unlock()
	return context.WithValue(ctx, runtimeKey{}, &view)
}

func (g *requestGroup) release(ctx context.Context) {
	v := runtimeFrom(ctx)
	g.mu.Lock()
	if v == nil {
		g.mu.Unlock()
		return
	}
	g.users[v]--
	var unused registryResources
	var releaseModel func()
	if g.users[v] == 0 {
		delete(g.users, v)
		releaseModel = v.releaseModel
		if v != g.current {
			unused = g.collectLocked()
		}
	}
	idle := g.idle
	if len(g.users) == 0 {
		g.idle = nil
	} else {
		idle = nil
	}
	g.mu.Unlock()
	if releaseModel != nil {
		releaseModel()
	}
	unused.close()
	if idle != nil {
		close(idle)
	}
}

// Transfer the old view's resources to the group. Resources shared with any
// other active generation remain there until the last reader releases them.
func (g *requestGroup) publish(view *runtimeView) registryResources {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.current != nil {
		g.retired.include(g.current.resources())
		g.retired.exclude(view.resources())
	}
	g.current = view
	return g.collectLocked()
}

func (g *requestGroup) collectLocked() registryResources {
	if len(g.retired.providers)+len(g.retired.stores) == 0 {
		return registryResources{}
	}
	unused := newRegistryResources()
	unused.include(g.retired)
	for v := range g.users {
		if v != nil && v != g.current {
			unused.exclude(v.resources())
		}
	}
	g.retired.exclude(unused)
	return unused
}

func (g *requestGroup) run(parent context.Context, work func(context.Context)) bool {
	ctx, ok := g.acquire(g.ctx, runtimeFrom(parent))
	if !ok {
		return false
	}
	go func() { defer g.release(ctx); work(ctx) }()
	return true
}

func (g *requestGroup) wait(ctx context.Context, timeout time.Duration) bool {
	g.mu.Lock()
	if len(g.users) == 0 {
		g.mu.Unlock()
		return true
	}
	if g.idle == nil {
		g.idle = make(chan struct{})
	}
	idle := g.idle
	g.mu.Unlock()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	select {
	case <-idle:
		return true
	case <-ctx.Done():
		return false
	}
}

// Synchronous calls reuse the lifetime already held by the caller.
func (g *requestGroup) enter(ctx context.Context) (context.Context, func(), error) {
	if runtimeFrom(ctx) != nil {
		return ctx, func() {}, nil
	}
	bound, ok := g.acquire(ctx, nil)
	if !ok {
		return ctx, nil, context.Canceled
	}
	return bound, func() { g.release(bound) }, nil
}

func (g *requestGroup) retain(ctx context.Context) {
	if v := runtimeFrom(ctx); v != nil {
		g.mu.Lock()
		g.users[v]++
		g.mu.Unlock()
	}
}

// viewFor also serves administrative reads outside a turn.
func (al *AgentLoop) viewFor(ctx context.Context) *runtimeView {
	if v := runtimeFrom(ctx); v != nil {
		return v
	}
	r := al.GetRegistry()
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.view()
}
