package agent

import (
	"fmt"
	"strings"

	"github.com/sipeed/picoclaw/pkg/config"
)

// sessionModelKey identifies the session that owns a runtime model override.
// The agent ID is part of the key because the same session key can route to
// different agents.
type sessionModelKey struct {
	agentID    string
	sessionKey string
}

// sessionModelOverride owns the provider instances created for one session.
// Providers are reference-counted: a turn keeps the override alive until it
// finishes, so replacing or clearing it never closes a provider mid-request.
type sessionModelOverride struct {
	modelRuntime

	revision uint64
	refs     int
	retired  bool
}

// newSessionModelOverride resolves a configured model alias and creates the
// provider instances needed to serve it. The caller owns the result until it
// stores it in the AgentLoop session map.
func (al *AgentLoop) newSessionModelOverride(
	cfg *config.Config,
	agent *AgentInstance,
	value string,
) (*sessionModelOverride, error) {
	value = strings.TrimSpace(value)
	if cfg == nil || agent == nil {
		return nil, fmt.Errorf("runtime control is unavailable")
	}
	if value == "" {
		return nil, fmt.Errorf("model name is required")
	}
	if !modelListContains(cfg, value) {
		return nil, fmt.Errorf("unknown or disabled model ID %q", value)
	}

	runtime, err := newModelRuntimeBuilder(
		cfg,
		&cfg.Agents.Defaults,
		agent.Workspace,
		al.providerFactory,
	).build(
		value,
		agent.Fallbacks,
		agent.ImageCandidates,
		agent.LightCandidates,
		agent.CompactionCandidates,
	)
	if err != nil {
		return nil, err
	}
	return &sessionModelOverride{modelRuntime: *runtime, revision: cfg.Revision}, nil
}

// apply returns a shallow copy of agent with the session model and its
// provider set. The copy shares tools, sessions and the context builder with
// the configured agent; only model-owned state changes.
func (o *sessionModelOverride) apply(agent *AgentInstance) *AgentInstance {
	if o == nil || agent == nil {
		return agent
	}
	clone := *agent
	o.modelRuntime.setOn(&clone)
	// An explicit session model must not be replaced by light-model routing.
	clone.Router = nil
	return &clone
}

func (o *sessionModelOverride) close() {
	if o == nil {
		return
	}
	o.modelRuntime.closeProviders()
}

func (al *AgentLoop) setSessionModel(agentID, sessionKey, model string, agent *AgentInstance) error {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return fmt.Errorf("model changes require an active session")
	}
	if agent == nil {
		return fmt.Errorf("runtime control is unavailable")
	}
	if agentID == "" {
		agentID = agent.ID
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return fmt.Errorf("model name is required")
	}

	key := sessionModelKey{agentID: agentID, sessionKey: sessionKey}
	const maxReloadRetries = 3
	for attempt := 0; attempt < maxReloadRetries; attempt++ {
		cfg := al.GetConfig()
		if cfg == nil {
			return fmt.Errorf("runtime control is unavailable")
		}
		currentAgent := agent
		if attempt > 0 {
			reg := al.GetRegistry()
			if reg == nil {
				return fmt.Errorf("runtime control is unavailable")
			}
			refreshed, ok := reg.GetAgent(agentID)
			if !ok || refreshed == nil {
				return fmt.Errorf("runtime control is unavailable")
			}
			currentAgent = refreshed
		}
		// Keep an explicit override for the default model when light-model
		// routing is enabled so override.apply disables Router for this session.
		if model == strings.TrimSpace(agentModelName(currentAgent)) && currentAgent.Router == nil {
			al.clearSessionModelOverride(key)
			return nil
		}

		al.sessionModelsMu.Lock()
		if existing := al.sessionModels[key]; existing != nil && !existing.retired && existing.model == model && existing.revision == cfg.Revision {
			al.sessionModelsMu.Unlock()
			return nil
		}
		al.sessionModelsMu.Unlock()

		override, err := al.newSessionModelOverride(cfg, currentAgent, model)
		if err != nil {
			return err
		}
		override.revision = cfg.Revision

		al.sessionModelsMu.Lock()
		latestCfg := al.GetConfig()
		if latestCfg == nil || latestCfg.Revision != override.revision {
			al.sessionModelsMu.Unlock()
			override.close()
			if latestCfg == nil {
				return fmt.Errorf("runtime control is unavailable")
			}
			continue
		}
		if al.sessionModels == nil {
			al.sessionModels = make(map[sessionModelKey]*sessionModelOverride)
		}
		previous := al.sessionModels[key]
		al.sessionModels[key] = override
		closePrevious := retireSessionModelOverride(previous)
		al.sessionModelsMu.Unlock()

		if closePrevious {
			previous.close()
		}
		return nil
	}
	return fmt.Errorf("configuration changed concurrently while setting session model")
}

func agentModelName(agent *AgentInstance) string {
	if agent == nil {
		return ""
	}
	return agent.Model
}

func (al *AgentLoop) acquireSessionModelOverride(key sessionModelKey) *sessionModelOverride {
	al.sessionModelsMu.Lock()
	defer al.sessionModelsMu.Unlock()
	override := al.sessionModels[key]
	if override != nil {
		override.refs++
	}
	return override
}

func (al *AgentLoop) releaseSessionModelOverride(override *sessionModelOverride) {
	if override == nil {
		return
	}
	al.sessionModelsMu.Lock()
	if override.refs > 0 {
		override.refs--
	}
	closeOverride := override.retired && override.refs == 0
	al.sessionModelsMu.Unlock()
	if closeOverride {
		override.close()
	}
}

// sessionModel returns the model override for a session, or nil when the
// session follows the agent's configured model.
func (al *AgentLoop) sessionModel(key sessionModelKey) *sessionModelOverride {
	al.sessionModelsMu.Lock()
	defer al.sessionModelsMu.Unlock()
	return al.sessionModels[key]
}

// clearSessionModelOverride drops one session's runtime model so the
// configured agent model applies again. In-flight turns keep it alive until
// they release their reference.
func (al *AgentLoop) clearSessionModelOverride(key sessionModelKey) {
	al.sessionModelsMu.Lock()
	override := al.sessionModels[key]
	delete(al.sessionModels, key)
	closeOverride := retireSessionModelOverride(override)
	al.sessionModelsMu.Unlock()
	if closeOverride {
		override.close()
	}
}

// clearSessionOverridesForSession drops runtime model and thinking overrides
// for sessionKey across all agents. In-flight turns keep retired overrides
// alive until they release their reference.
func (al *AgentLoop) clearSessionOverridesForSession(sessionKey string) {
	trimmed := strings.TrimSpace(sessionKey)
	if trimmed == "" {
		return
	}
	var closeOverrides []*sessionModelOverride
	al.sessionModelsMu.Lock()
	for key, override := range al.sessionModels {
		if key.sessionKey != trimmed {
			continue
		}
		delete(al.sessionModels, key)
		if retireSessionModelOverride(override) {
			closeOverrides = append(closeOverrides, override)
		}
	}
	for key := range al.sessionThinking {
		if key.sessionKey == trimmed {
			delete(al.sessionThinking, key)
		}
	}
	al.sessionModelsMu.Unlock()
	for _, override := range closeOverrides {
		override.close()
	}
}

// clearSessionModelOverrides drops every runtime model and thinking override
// and returns how many sessions had a model override.
func (al *AgentLoop) clearSessionModelOverrides() int {
	al.sessionModelsMu.Lock()
	dropped := len(al.sessionModels)
	closeOverrides := make([]*sessionModelOverride, 0, dropped)
	for key, override := range al.sessionModels {
		delete(al.sessionModels, key)
		if retireSessionModelOverride(override) {
			closeOverrides = append(closeOverrides, override)
		}
	}
	clear(al.sessionThinking)
	al.sessionModelsMu.Unlock()
	for _, override := range closeOverrides {
		override.close()
	}
	return dropped
}

// reloadSessionModelOverrides rebuilds active session model overrides against
// the reloaded config and registry, retiring stale provider handles while
// preserving still-valid session model and thinking-level selections.
// It returns how many session model overrides had to be dropped because their
// target agent or model is no longer available.
func (al *AgentLoop) reloadSessionModelOverrides(cfg *config.Config, registry *AgentRegistry) int {
	type snapshotEntry struct {
		key      sessionModelKey
		override *sessionModelOverride
		model    string
	}

	al.sessionModelsMu.Lock()
	snapshot := make([]snapshotEntry, 0, len(al.sessionModels))
	for key, override := range al.sessionModels {
		if override == nil {
			delete(al.sessionModels, key)
			continue
		}
		snapshot = append(snapshot, snapshotEntry{
			key:      key,
			override: override,
			model:    override.model,
		})
	}
	al.sessionModelsMu.Unlock()

	type rebuiltEntry struct {
		override       *sessionModelOverride
		matchesDefault bool
	}
	rebuilt := make(map[sessionModelKey]rebuiltEntry, len(snapshot))
	for _, entry := range snapshot {
		if registry == nil || cfg == nil {
			continue
		}
		agent, ok := registry.GetAgent(entry.key.agentID)
		if !ok || agent == nil {
			continue
		}
		if entry.model == strings.TrimSpace(agentModelName(agent)) && agent.Router == nil {
			rebuilt[entry.key] = rebuiltEntry{matchesDefault: true}
			continue
		}
		next, err := al.newSessionModelOverride(cfg, agent, entry.model)
		if err != nil {
			continue
		}
		next.revision = cfg.Revision
		rebuilt[entry.key] = rebuiltEntry{override: next}
	}

	dropped := 0
	closeOverrides := make([]*sessionModelOverride, 0, len(snapshot))

	al.sessionModelsMu.Lock()
	for _, entry := range snapshot {
		result := rebuilt[entry.key]
		if al.sessionModels[entry.key] != entry.override {
			if result.override != nil {
				closeOverrides = append(closeOverrides, result.override)
			}
			continue
		}
		if result.override != nil {
			al.sessionModels[entry.key] = result.override
		} else {
			delete(al.sessionModels, entry.key)
			if !result.matchesDefault {
				dropped++
			}
		}
		if retireSessionModelOverride(entry.override) {
			closeOverrides = append(closeOverrides, entry.override)
		}
	}
	if registry != nil {
		for key := range al.sessionThinking {
			if _, ok := registry.GetAgent(key.agentID); !ok {
				delete(al.sessionThinking, key)
			}
		}
	}
	al.sessionModelsMu.Unlock()

	for _, override := range closeOverrides {
		override.close()
	}
	return dropped
}

func retireSessionModelOverride(override *sessionModelOverride) bool {
	if override == nil {
		return false
	}
	override.retired = true
	return override.refs == 0
}

// SessionModelReferences reports explicit, currently live bindings only.
func (al *AgentLoop) SessionModelReferences() []config.ModelReference {
	al.sessionModelsMu.Lock()
	defer al.sessionModelsMu.Unlock()
	refs := []config.ModelReference{}
	for key, override := range al.sessionModels {
		if override != nil && !override.retired {
			refs = append(refs, config.ModelReference{ModelID: override.model, Purpose: config.PurposeChat, Path: fmt.Sprintf("sessions[%s].model", key.sessionKey)})
		}
	}
	return refs
}

// SessionOverrideCount reports the distinct number of sessions that currently
// hold either a live runtime model override or a thinking-level override.
func (al *AgentLoop) SessionOverrideCount() int {
	al.sessionModelsMu.Lock()
	defer al.sessionModelsMu.Unlock()
	seen := make(map[sessionModelKey]struct{}, len(al.sessionModels)+len(al.sessionThinking))
	for key, override := range al.sessionModels {
		if override != nil && !override.retired {
			seen[key] = struct{}{}
		}
	}
	for key, level := range al.sessionThinking {
		if level != "" {
			seen[key] = struct{}{}
		}
	}
	return len(seen)
}

func (al *AgentLoop) setSessionThinking(agentID, sessionKey, level string) error {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return fmt.Errorf("thinking changes require an active session")
	}
	trimmed := strings.TrimSpace(level)
	key := sessionModelKey{agentID: agentID, sessionKey: sessionKey}
	if trimmed == "" || strings.EqualFold(trimmed, "auto") {
		al.clearSessionThinkingOverride(key)
		return nil
	}
	if !isConfiguredThinkingLevel(trimmed) {
		return fmt.Errorf("invalid thinking_level %q", level)
	}
	parsed := parseThinkingLevel(trimmed)
	al.sessionModelsMu.Lock()
	if al.sessionThinking == nil {
		al.sessionThinking = make(map[sessionModelKey]ThinkingLevel)
	}
	al.sessionThinking[key] = parsed
	al.sessionModelsMu.Unlock()
	return nil
}

func (al *AgentLoop) clearSessionThinkingOverride(key sessionModelKey) {
	al.sessionModelsMu.Lock()
	delete(al.sessionThinking, key)
	al.sessionModelsMu.Unlock()
}

func (al *AgentLoop) sessionThinkingOverride(key sessionModelKey) thinkingSettings {
	al.sessionModelsMu.Lock()
	level, ok := al.sessionThinking[key]
	al.sessionModelsMu.Unlock()
	if !ok {
		return thinkingSettings{}
	}
	return thinkingSettings{level: level, configured: true}
}

func (ts *turnState) sessionThinkingOverride() thinkingSettings {
	if ts == nil || ts.al == nil || ts.sessionKey == "" {
		return thinkingSettings{}
	}
	return ts.al.sessionThinkingOverride(sessionModelKey{agentID: ts.agentID, sessionKey: ts.sessionKey})
}

func (al *AgentLoop) resolveSessionAgent(sessionKey string) *AgentInstance {
	if al == nil {
		return nil
	}
	if agent := al.agentForSession(sessionKey); agent != nil {
		return agent
	}
	if reg := al.GetRegistry(); reg != nil {
		return reg.GetDefaultAgent()
	}
	return nil
}

// SessionSettings returns the active runtime model and thinking-level overrides
// for sessionKey. Empty strings mean the session follows the configured default.
func (al *AgentLoop) SessionSettings(sessionKey string) (modelID, thinkingLevel string) {
	trimmed := strings.TrimSpace(sessionKey)
	agent := al.resolveSessionAgent(trimmed)
	if agent == nil || trimmed == "" {
		return "", ""
	}
	key := sessionModelKey{agentID: agent.ID, sessionKey: trimmed}
	al.sessionModelsMu.Lock()
	defer al.sessionModelsMu.Unlock()
	if override := al.sessionModels[key]; override != nil && !override.retired {
		modelID = override.model
	}
	if level, ok := al.sessionThinking[key]; ok {
		thinkingLevel = string(level)
	}
	return modelID, thinkingLevel
}

// SetSessionSettings updates the runtime model and/or thinking-level override
// for a single session without mutating global configuration.
func (al *AgentLoop) SetSessionSettings(sessionKey string, modelID, thinkingLevel *string) error {
	trimmed := strings.TrimSpace(sessionKey)
	if trimmed == "" {
		return fmt.Errorf("session key is required")
	}
	agent := al.resolveSessionAgent(trimmed)
	if agent == nil {
		return fmt.Errorf("runtime control is unavailable")
	}
	key := sessionModelKey{agentID: agent.ID, sessionKey: trimmed}
	// Validate thinkingLevel before mutating modelID so a rejected request
	// never leaves partial state behind.
	if thinkingLevel != nil {
		level := strings.TrimSpace(*thinkingLevel)
		if level != "" && !strings.EqualFold(level, "auto") && !isConfiguredThinkingLevel(level) {
			return fmt.Errorf("invalid thinking_level %q", *thinkingLevel)
		}
	}
	if modelID != nil {
		target := strings.TrimSpace(*modelID)
		if target == "" {
			al.clearSessionModelOverride(key)
		} else if err := al.setSessionModel(agent.ID, trimmed, target, agent); err != nil {
			return err
		}
	}
	if thinkingLevel != nil {
		if err := al.setSessionThinking(agent.ID, trimmed, *thinkingLevel); err != nil {
			return err
		}
	}
	return nil
}
