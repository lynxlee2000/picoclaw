package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/plugins"
	"github.com/sipeed/picoclaw/pkg/textutil"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
)

const (
	portableHookMaxConcurrency   = 8
	defaultPortableHookTimeout   = 30 * time.Second
	maxPortableStopContinuations = 5
	maxPortableSessionStates     = 1024
	maxPortableHookContextRunes  = 32 * 1024
)

type portableHookEntry struct {
	pluginID string
	agents   []string
	handler  plugins.PortableHook
}

type portableSessionState struct {
	epoch   uint64
	started bool
	lastSeq uint64
}

// portableHookRegistry stores active Agent Plugins 1.1.0 portable hooks and
// tracks root-session SessionStart state.
type portableHookRegistry struct {
	mu        sync.RWMutex
	byPlugin  map[string][]portableHookEntry
	sessions  map[string]*portableSessionState
	nextSeq   uint64
	nextEpoch uint64
	evicted   bool
}

func (r *portableHookRegistry) register(pluginID string, agents []string, handlers []plugins.PortableHook) {
	if len(handlers) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byPlugin == nil {
		r.byPlugin = map[string][]portableHookEntry{}
	}
	entries := make([]portableHookEntry, 0, len(handlers))
	for _, h := range handlers {
		entries = append(entries, portableHookEntry{
			pluginID: pluginID,
			agents:   slices.Clone(agents),
			handler:  h,
		})
	}
	r.byPlugin[pluginID] = entries
}

func (r *portableHookRegistry) unregister(pluginID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.byPlugin, pluginID)
}

func (r *portableHookRegistry) handlersFor(agentID, event string) []portableHookEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.byPlugin) == 0 {
		return nil
	}
	pluginIDs := make([]string, 0, len(r.byPlugin))
	for id := range r.byPlugin {
		pluginIDs = append(pluginIDs, id)
	}
	sort.Strings(pluginIDs)

	var matched []portableHookEntry
	for _, id := range pluginIDs {
		for _, entry := range r.byPlugin[id] {
			if entry.handler.Event != event {
				continue
			}
			if entry.agents != nil && !slices.Contains(entry.agents, agentID) {
				continue
			}
			matched = append(matched, entry)
		}
	}
	return matched
}

func normalizePortableSessionKey(sessionKey string) string {
	if sessionKey == "" {
		return "default"
	}
	return sessionKey
}

func portableSessionMapKey(agentID, sessionKey string) string {
	return agentID + "\x00" + normalizePortableSessionKey(sessionKey)
}

func formatPortableSessionID(sessionKey string, epoch uint64) string {
	sessionKey = normalizePortableSessionKey(sessionKey)
	if epoch > 0 {
		return fmt.Sprintf("%s#%d", sessionKey, epoch)
	}
	return sessionKey
}

func (r *portableHookRegistry) touchLocked(state *portableSessionState) {
	r.nextSeq++
	state.lastSeq = r.nextSeq
}

func (r *portableHookRegistry) pruneSessionsLocked() {
	for len(r.sessions) > maxPortableSessionStates {
		var (
			oldestKey string
			oldestSeq uint64
			found     bool
		)
		for key, state := range r.sessions {
			seq := uint64(0)
			if state != nil {
				seq = state.lastSeq
			}
			if !found || seq < oldestSeq {
				oldestKey, oldestSeq, found = key, seq, true
			}
		}
		if !found {
			return
		}
		delete(r.sessions, oldestKey)
		r.evicted = true
	}
}

func (r *portableHookRegistry) sessionID(agentID, sessionKey string) string {
	sessionKey = normalizePortableSessionKey(sessionKey)
	key := portableSessionMapKey(agentID, sessionKey)
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.sessions[key]
	if state == nil {
		if !r.evicted {
			return sessionKey
		}
		if r.sessions == nil {
			r.sessions = map[string]*portableSessionState{}
		}
		r.nextEpoch++
		state = &portableSessionState{epoch: r.nextEpoch}
		r.sessions[key] = state
		r.touchLocked(state)
		r.pruneSessionsLocked()
		return formatPortableSessionID(sessionKey, state.epoch)
	}
	r.touchLocked(state)
	return formatPortableSessionID(sessionKey, state.epoch)
}

func (r *portableHookRegistry) markSessionStarted(agentID, sessionKey string) (string, bool) {
	sessionKey = normalizePortableSessionKey(sessionKey)
	key := portableSessionMapKey(agentID, sessionKey)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessions == nil {
		r.sessions = map[string]*portableSessionState{}
	}
	state := r.sessions[key]
	if state == nil {
		var epoch uint64
		if r.evicted {
			r.nextEpoch++
			epoch = r.nextEpoch
		}
		state = &portableSessionState{epoch: epoch}
		r.sessions[key] = state
	}
	r.touchLocked(state)
	r.pruneSessionsLocked()
	if state.started {
		return "", false
	}
	state.started = true
	return formatPortableSessionID(sessionKey, state.epoch), true
}

func (r *portableHookRegistry) rollbackSessionStarted(agentID, sessionKey string) {
	key := portableSessionMapKey(agentID, sessionKey)
	r.mu.Lock()
	defer r.mu.Unlock()
	if state := r.sessions[key]; state != nil {
		state.started = false
		r.touchLocked(state)
	}
}

func (r *portableHookRegistry) clearSessions() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessions = nil
	r.evicted = false
}

func (r *portableHookRegistry) deleteSession(agentID, sessionKey string) {
	sessionKey = normalizePortableSessionKey(sessionKey)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.sessions) == 0 {
		return
	}
	if agentID != "" {
		delete(r.sessions, portableSessionMapKey(agentID, sessionKey))
		return
	}
	suffix := "\x00" + sessionKey
	for key := range r.sessions {
		if strings.HasSuffix(key, suffix) {
			delete(r.sessions, key)
		}
	}
}

func (r *portableHookRegistry) resetSession(agentID, sessionKey string) {
	sessionKey = normalizePortableSessionKey(sessionKey)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextEpoch++
	if agentID != "" {
		if r.sessions == nil {
			r.sessions = map[string]*portableSessionState{}
		}
		key := portableSessionMapKey(agentID, sessionKey)
		state := r.sessions[key]
		if state == nil {
			state = &portableSessionState{}
			r.sessions[key] = state
		}
		state.epoch = r.nextEpoch
		state.started = false
		r.touchLocked(state)
		r.pruneSessionsLocked()
		return
	}
	suffix := "\x00" + sessionKey
	for key, state := range r.sessions {
		if strings.HasSuffix(key, suffix) && state != nil {
			state.epoch = r.nextEpoch
			state.started = false
			r.touchLocked(state)
		}
	}
}

func (r *portableHookRegistry) resetOtherAgentSessions(skipAgentID, sessionKey string) {
	sessionKey = normalizePortableSessionKey(sessionKey)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.sessions) == 0 {
		return
	}
	skipKey := ""
	if skipAgentID != "" {
		skipKey = portableSessionMapKey(skipAgentID, sessionKey)
	}
	suffix := "\x00" + sessionKey
	bumped := false
	for key, state := range r.sessions {
		if key == skipKey || !strings.HasSuffix(key, suffix) || state == nil {
			continue
		}
		if !bumped {
			r.nextEpoch++
			bumped = true
		}
		state.epoch = r.nextEpoch
		state.started = false
		r.touchLocked(state)
	}
}

// Event input wire types per Agent Plugins 1.1.0 schemas/1.1.0/hooks.schema.json.

type portableSessionStartInput struct {
	HookEventName string `json:"hook_event_name"`
	SessionID     string `json:"session_id"`
	Cwd           string `json:"cwd"`
}

type portableUserPromptSubmitInput struct {
	HookEventName string `json:"hook_event_name"`
	SessionID     string `json:"session_id"`
	Cwd           string `json:"cwd"`
	Prompt        string `json:"prompt"`
}

type portablePreToolUseInput struct {
	HookEventName string               `json:"hook_event_name"`
	SessionID     string               `json:"session_id"`
	Cwd           string               `json:"cwd"`
	ToolUseID     string               `json:"tool_use_id"`
	ToolName      string               `json:"tool_name"`
	ToolInput     any                  `json:"tool_input"`
	ToolProfile   *portableToolProfile `json:"tool_profile,omitempty"`
}

type portablePostToolUseInput struct {
	HookEventName string                    `json:"hook_event_name"`
	SessionID     string                    `json:"session_id"`
	Cwd           string                    `json:"cwd"`
	ToolUseID     string                    `json:"tool_use_id"`
	ToolName      string                    `json:"tool_name"`
	ToolInput     any                       `json:"tool_input"`
	ToolResult    any                       `json:"tool_result"`
	ToolProfile   *portableToolAfterProfile `json:"tool_profile,omitempty"`
}

type portableStopInput struct {
	HookEventName      string `json:"hook_event_name"`
	SessionID          string `json:"session_id"`
	Cwd                string `json:"cwd"`
	ContinuationActive bool   `json:"continuation_active"`
}

type portableInvocationOutcome struct {
	entry     portableHookEntry
	raw       []byte
	hasOutput bool
	err       error
}

func (al *AgentLoop) portableHookTimeout() time.Duration {
	if al != nil {
		if cfg := al.GetConfig(); cfg != nil {
			if d := cfg.Plugins.CallTimeout(); d > 0 {
				return d
			}
		}
	}
	return defaultPortableHookTimeout
}

func portableHookCwd(workspace string) string {
	workspace = strings.TrimSpace(workspace)
	if workspace != "" {
		if abs, err := filepath.Abs(workspace); err == nil {
			return abs
		}
	}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		return wd
	}
	return string(filepath.Separator)
}

func rootSessionIdentity(ts *turnState) (agentID, sessionKey string) {
	if ts == nil {
		return "", ""
	}
	cur := ts
	for cur.parentTurnState != nil {
		cur = cur.parentTurnState
	}
	return cur.agentID, cur.sessionKey
}

func (al *AgentLoop) invokePortableHandlers(
	ctx context.Context,
	handlers []portableHookEntry,
	input any,
) []portableInvocationOutcome {
	if len(handlers) == 0 {
		return nil
	}
	timeout := al.portableHookTimeout()
	outcomes := make([]portableInvocationOutcome, len(handlers))
	sem := make(chan struct{}, min(len(handlers), portableHookMaxConcurrency))
	var wg sync.WaitGroup
dispatchLoop:
	for i, entry := range handlers {
		if err := ctx.Err(); err != nil {
			for j := i; j < len(handlers); j++ {
				outcomes[j] = portableInvocationOutcome{entry: handlers[j], err: err}
			}
			break dispatchLoop
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			err := ctx.Err()
			for j := i; j < len(handlers); j++ {
				outcomes[j] = portableInvocationOutcome{entry: handlers[j], err: err}
			}
			break dispatchLoop
		}
		wg.Add(1)
		go func(idx int, e portableHookEntry) {
			defer wg.Done()
			defer func() { <-sem }()
			raw, hasOutput, err := plugins.InvokePortableHook(ctx, e.handler, input, timeout)
			outcomes[idx] = portableInvocationOutcome{
				entry:     e,
				raw:       raw,
				hasOutput: hasOutput,
				err:       err,
			}
		}(i, entry)
	}
	wg.Wait()
	return outcomes
}

func logPortableHookFailure(entry portableHookEntry, err error) {
	logger.WarnCF("plugins", "Portable hook handler failed", map[string]any{
		"plugin": entry.pluginID,
		"hook":   entry.handler.Name,
		"event":  entry.handler.Event,
		"error":  err.Error(),
	})
}

// runPortableSessionStart implements Agent Plugins 1.1.0 §7.3.4.
func (al *AgentLoop) runPortableSessionStart(ctx context.Context, ts *turnState) ([]string, bool) {
	if al == nil || ts == nil || ts.parentTurnState != nil {
		return nil, false
	}
	return al.runPortableSessionStartForAgent(ctx, ts.agent, ts.sessionKey)
}

func (al *AgentLoop) runPortableSessionStartForAgent(ctx context.Context, agent *AgentInstance, sessionKey string) ([]string, bool) {
	if al == nil || agent == nil {
		return nil, false
	}
	handlers := al.portableHooks.handlersFor(agent.ID, plugins.PortableHookEventSessionStart)
	if len(handlers) == 0 {
		return nil, false
	}
	sessionID, first := al.portableHooks.markSessionStarted(agent.ID, sessionKey)
	if !first {
		return nil, false
	}
	input := portableSessionStartInput{
		HookEventName: plugins.PortableHookEventSessionStart,
		SessionID:     sessionID,
		Cwd:           portableHookCwd(agent.Workspace),
	}
	outcomes := al.invokePortableHandlers(ctx, handlers, input)
	var contexts []string
	for _, out := range outcomes {
		if out.err != nil {
			logPortableHookFailure(out.entry, out.err)
			continue
		}
		if !out.hasOutput {
			continue
		}
		text, err := plugins.ParseSessionStartOutput(out.raw)
		if err != nil {
			logPortableHookFailure(out.entry, err)
			continue
		}
		contexts = append(contexts, text)
	}
	return contexts, true
}

// runPortableUserPromptSubmit implements Agent Plugins 1.1.0 §7.3.5.
func (al *AgentLoop) runPortableUserPromptSubmit(
	ctx context.Context,
	agent *AgentInstance,
	sessionKey, prompt string,
) (additionalContext []string, denied bool, denyReason string) {
	if al == nil || agent == nil {
		return nil, false, ""
	}
	handlers := al.portableHooks.handlersFor(agent.ID, plugins.PortableHookEventUserPromptSubmit)
	if len(handlers) == 0 {
		return nil, false, ""
	}
	input := portableUserPromptSubmitInput{
		HookEventName: plugins.PortableHookEventUserPromptSubmit,
		SessionID:     al.portableHooks.sessionID(agent.ID, sessionKey),
		Cwd:           portableHookCwd(agent.Workspace),
		Prompt:        prompt,
	}
	outcomes := al.invokePortableHandlers(ctx, handlers, input)
	var contexts []string
	var denyReasons []string
	for _, out := range outcomes {
		if out.err != nil {
			logPortableHookFailure(out.entry, out.err)
			continue
		}
		if !out.hasOutput {
			continue
		}
		dec, err := plugins.ParseUserPromptSubmitOutput(out.raw)
		if err != nil {
			logPortableHookFailure(out.entry, err)
			continue
		}
		if dec.Decision == "deny" {
			denyReasons = append(denyReasons, dec.Reason)
		} else if dec.AdditionalContext != "" {
			contexts = append(contexts, dec.AdditionalContext)
		}
	}
	if len(denyReasons) > 0 {
		return nil, true, strings.Join(denyReasons, "; ")
	}
	return contexts, false, ""
}

// runPortablePreToolUse implements Agent Plugins 1.1.0 §7.3.6.
func (al *AgentLoop) runPortablePreToolUse(
	ctx context.Context,
	ts *turnState,
	toolUseID, toolName string,
	toolArgs map[string]any,
) (allow bool, deny bool, denyReason string) {
	if al == nil || ts == nil || ts.agent == nil {
		return false, false, ""
	}
	rootAgentID, rootKey := rootSessionIdentity(ts)
	var tool toolshared.Tool
	if ts.agent.Tools != nil {
		tool, _ = ts.agent.Tools.Get(toolName)
	}
	return al.runPortablePreToolUseForAgent(ctx, ts.agent, rootAgentID, rootKey, toolUseID, toolName, tool, toolArgs)
}

func (al *AgentLoop) runPortablePreToolUseForAgent(
	ctx context.Context,
	agent *AgentInstance,
	rootAgentID, rootKey, toolUseID, toolName string,
	tool toolshared.Tool,
	toolArgs map[string]any,
) (allow bool, deny bool, denyReason string) {
	if al == nil || agent == nil {
		return false, false, ""
	}
	handlers := al.portableHooks.handlersFor(agent.ID, plugins.PortableHookEventPreToolUse)
	if len(handlers) == 0 {
		return false, false, ""
	}
	if rootAgentID == "" {
		rootAgentID = agent.ID
	}
	input := portablePreToolUseInput{
		HookEventName: plugins.PortableHookEventPreToolUse,
		SessionID:     al.portableHooks.sessionID(rootAgentID, rootKey),
		Cwd:           portableHookCwd(agent.Workspace),
		ToolUseID:     toolUseID,
		ToolName:      toolName,
		ToolInput:     toolshared.PortableArgsMap(toolArgs),
		ToolProfile:   portableToolProfileBefore(tool, toolArgs),
	}
	outcomes := al.invokePortableHandlers(ctx, handlers, input)
	var denyReasons []string
	anyAllow := false
	for _, out := range outcomes {
		if out.err != nil {
			logPortableHookFailure(out.entry, out.err)
			continue
		}
		if !out.hasOutput {
			continue
		}
		dec, err := plugins.ParsePreToolUseOutput(out.raw)
		if err != nil {
			logPortableHookFailure(out.entry, err)
			continue
		}
		switch dec.Decision {
		case "deny":
			denyReasons = append(denyReasons, dec.Reason)
		case "allow":
			anyAllow = true
		}
	}
	if len(denyReasons) > 0 {
		return false, true, strings.Join(denyReasons, "; ")
	}
	return anyAllow, false, ""
}

// runPortablePostToolUse implements Agent Plugins 1.1.0 §7.3.7.
func (al *AgentLoop) runPortablePostToolUse(
	ctx context.Context,
	ts *turnState,
	toolUseID, toolName string,
	toolArgs map[string]any,
	toolResult *toolshared.ToolResult,
) []string {
	if al == nil || ts == nil || ts.agent == nil || toolResult == nil {
		return nil
	}
	rootAgentID, rootKey := rootSessionIdentity(ts)
	var tool toolshared.Tool
	if ts.agent.Tools != nil {
		tool, _ = ts.agent.Tools.Get(toolName)
	}
	return al.runPortablePostToolUseForAgent(ctx, ts.agent, rootAgentID, rootKey, toolUseID, toolName, tool, toolArgs, toolResult)
}

func (al *AgentLoop) runPortablePostToolUseForAgent(
	ctx context.Context,
	agent *AgentInstance,
	rootAgentID, rootKey, toolUseID, toolName string,
	tool toolshared.Tool,
	toolArgs map[string]any,
	toolResult *toolshared.ToolResult,
) []string {
	if al == nil || agent == nil || toolResult == nil {
		return nil
	}
	handlers := al.portableHooks.handlersFor(agent.ID, plugins.PortableHookEventPostToolUse)
	if len(handlers) == 0 {
		return nil
	}
	if rootAgentID == "" {
		rootAgentID = agent.ID
	}
	input := portablePostToolUseInput{
		HookEventName: plugins.PortableHookEventPostToolUse,
		SessionID:     al.portableHooks.sessionID(rootAgentID, rootKey),
		Cwd:           portableHookCwd(agent.Workspace),
		ToolUseID:     toolUseID,
		ToolName:      toolName,
		ToolInput:     toolshared.PortableArgsMap(toolArgs),
		ToolResult:    toolResult.ContentForLLM(),
		ToolProfile:   portableToolProfileAfter(tool, toolArgs, toolResult),
	}
	outcomes := al.invokePortableHandlers(ctx, handlers, input)
	var contexts []string
	for _, out := range outcomes {
		if out.err != nil {
			logPortableHookFailure(out.entry, out.err)
			continue
		}
		if !out.hasOutput {
			continue
		}
		text, err := plugins.ParsePostToolUseOutput(out.raw)
		if err != nil {
			logPortableHookFailure(out.entry, err)
			continue
		}
		contexts = append(contexts, text)
	}
	return contexts
}

// runPortableStop implements Agent Plugins 1.1.0 §7.3.8.
func (al *AgentLoop) runPortableStop(
	ctx context.Context,
	ts *turnState,
	continuationActive bool,
) (bool, []string) {
	if al == nil || ts == nil || ts.parentTurnState != nil {
		return false, nil
	}
	handlers := al.portableHooks.handlersFor(ts.agentID, plugins.PortableHookEventStop)
	if len(handlers) == 0 {
		return false, nil
	}
	input := portableStopInput{
		HookEventName:      plugins.PortableHookEventStop,
		SessionID:          al.portableHooks.sessionID(ts.agentID, ts.sessionKey),
		Cwd:                portableHookCwd(ts.workspace),
		ContinuationActive: continuationActive,
	}
	outcomes := al.invokePortableHandlers(ctx, handlers, input)
	var reasons []string
	for _, out := range outcomes {
		if out.err != nil {
			logPortableHookFailure(out.entry, out.err)
			continue
		}
		if !out.hasOutput {
			continue
		}
		dec, err := plugins.ParseStopOutput(out.raw)
		if err != nil {
			logPortableHookFailure(out.entry, err)
			continue
		}
		if dec.Decision == "continue" {
			reasons = append(reasons, dec.Reason)
		}
	}
	return len(reasons) > 0, reasons
}

func formatPortableHookContext(contexts []string) string {
	if len(contexts) == 0 {
		return ""
	}
	joined := strings.Join(contexts, "\n\n")
	joined = textutil.TruncateRunesWithSuffix(joined, maxPortableHookContextRunes, "\n... [plugin hook context truncated]")
	return "<plugin_hook_context>\n" + joined + "\n</plugin_hook_context>"
}

func formatPortableStopContinuation(reasons []string) string {
	if len(reasons) == 0 {
		return ""
	}
	return "<plugin_hook_continuation>\n" + strings.Join(reasons, "\n\n") + "\n</plugin_hook_continuation>"
}
