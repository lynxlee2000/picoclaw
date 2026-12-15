package agent

import (
	"errors"
	"maps"

	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/session"
)

// Provider roles and candidate keys can all refer to the same instance.
// Ownership follows the instance, including when it changes role on reload.
type providerSet map[providers.StatefulProvider]struct{}

func (set providerSet) add(list ...providers.LLMProvider) {
	for _, p := range list {
		if stateful, ok := p.(providers.StatefulProvider); ok {
			set[stateful] = struct{}{}
		}
	}
}

func modelProviders(primary providers.LLMProvider, candidates map[string]providers.LLMProvider) providerSet {
	set := make(providerSet)
	set.add(primary)
	for _, p := range candidates {
		set.add(p)
	}
	return set
}

func (a *AgentInstance) modelProviders() providerSet {
	set := modelProviders(a.Provider, a.CandidateProviders)
	set.add(a.LightProvider, a.titleTarget.provider)
	return set
}

func (set providerSet) exclude(live providerSet) {
	for p := range live {
		delete(set, p)
	}
}

func (set providerSet) close() {
	for p := range set {
		p.Close()
	}
}

// The registry owns shared providers and stores collectively. Snapshot the
// references while locked and run external Close methods after unlocking.
type registryResources struct {
	providers providerSet
	stores    map[session.SessionStore]struct{}
}

func (r *AgentRegistry) resources() registryResources {
	if r == nil {
		return newRegistryResources()
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.view().resources()
}

// Detach ownership once. A model prepared concurrently can finish after
// reconfiguration, but it can no longer enter the retired registry.
func (r *AgentRegistry) takeResources() registryResources {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.retired {
		return newRegistryResources()
	}
	r.retired = true
	return r.view().resources()
}

func newRegistryResources() registryResources {
	return registryResources{providers: make(providerSet), stores: make(map[session.SessionStore]struct{})}
}

func (v *runtimeView) resources() registryResources {
	r := resourcesOf(v.agents)
	if v.registry != nil && v.registry.sharedProvider != nil {
		r.providers.add(v.registry.sharedProvider)
	}
	return r
}

func resourcesOf(agents map[string]*AgentInstance) registryResources {
	result := newRegistryResources()
	for _, agent := range agents {
		maps.Copy(result.providers, agent.modelProviders())
		if agent.Sessions != nil {
			result.stores[agent.Sessions] = struct{}{}
		}
	}
	return result
}

// install is called once, before exposing a new registry to requests.
func (r *AgentRegistry) install(group *requestGroup, fallback *providers.FallbackChain) registryResources {
	r.group, r.fallback = group, fallback
	return group.publish(r.view())
}

func (r *AgentRegistry) view() *runtimeView {
	return &runtimeView{registry: r, agents: r.agents, defaultID: r.defaultAgentIDLocked(), fallback: r.fallback}
}

// Model construction and disposal happen outside the publication lock. A
// running turn keeps the old instance, including its candidate providers.
func (r *AgentRegistry) swapModel(agent *AgentInstance, next *modelRuntime) (string, error) {
	r.mu.Lock()
	if r.retired || r.agents[agent.ID] != agent {
		r.mu.Unlock()
		next.closeProviders()
		return "", errors.New("agent configuration changed while preparing model")
	}
	updated := *agent
	preserveExtraCandidateProviders(agent, next)
	next.setOn(&updated)
	r.agents = maps.Clone(r.agents)
	r.agents[agent.ID] = &updated
	var unused registryResources
	if r.group != nil {
		unused = r.group.publish(r.view())
	} else {
		unused.providers = agent.modelProviders()
		unused.providers.exclude(r.view().resources().providers)
	}
	r.mu.Unlock()
	unused.close()
	return agent.Model, nil
}

func (r registryResources) include(other registryResources) {
	maps.Copy(r.providers, other.providers)
	maps.Copy(r.stores, other.stores)
}

func (r registryResources) exclude(live registryResources) {
	r.providers.exclude(live.providers)
	for store := range live.stores {
		delete(r.stores, store)
	}
}

func (r registryResources) close() {
	r.providers.close()
	for store := range r.stores {
		if err := store.Close(); err != nil {
			logger.WarnCF("agent", "Failed to close session store", map[string]any{"error": err.Error()})
		}
	}
}

// Until installation the caller owns the injected provider. A failed
// replacement also borrows any stores reused from the live registry.
func (r *AgentRegistry) discard(live *AgentRegistry, injected providers.LLMProvider) {
	pending := r.takeResources()
	keep := live.resources()
	keep.providers.add(injected)
	pending.exclude(keep)
	pending.close()
}
