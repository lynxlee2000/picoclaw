package agent

import (
	"context"
	"slices"
	"strings"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/tools"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
)

func (al *AgentLoop) turnOptions(ctx context.Context, opts processOptions) (processOptions, error) {
	view := al.viewFor(ctx)
	if view == nil {
		return opts, nil
	}
	registry := view.registry
	if registry.profileErr != nil {
		return opts, registry.profileErr
	}
	if registry.profile.Enabled {
		opts.TurnProfile = registry.profile
	}
	if opts.TurnProfile.HistoryMode == config.TurnProfileModeOff {
		opts.NoHistory = true
		opts.EnableSummary = false
	}
	return opts, nil
}

func turnProfileSystemPromptOff(profile config.EffectiveTurnProfile) bool {
	return profile.Enabled && profile.SystemPromptMode == config.TurnProfileModeOff
}

func turnProfileSkillsOff(profile config.EffectiveTurnProfile) bool {
	return profile.Enabled && profile.SkillsMode == config.TurnProfileModeOff
}

func turnProfileCustomSkills(profile config.EffectiveTurnProfile) bool {
	return profile.Enabled && profile.SkillsMode == config.TurnProfileModeCustom
}

// toolAccess is the request's view of the shared registry. Use the same
// policy for prompts, hook output, execution and context accounting.
type toolAccess struct {
	agent        *AgentInstance
	catalog      tools.ProviderCatalog
	allowed      map[string]struct{} // nil allows all, an empty set disables tools
	readOnly     bool
	capabilities bus.ClientCapabilities
}

func defaultToolAccess(agent *AgentInstance) toolAccess {
	access := toolAccess{agent: agent}
	if agent != nil && agent.Tools != nil {
		access.catalog = agent.Tools.ProviderCatalog()
	}
	return access
}

func toolsForRequest(
	cfg *config.Config,
	agent *AgentInstance,
	profile config.EffectiveTurnProfile,
	inbound *bus.InboundContext,
	noHistory bool,
) toolAccess {
	access := defaultToolAccess(agent)
	if cfg != nil && cfg.EffectiveSecurityPolicy() == config.SecurityPolicyReadOnly {
		access.readOnly = true
	}
	if profile.Enabled {
		switch profile.ToolsMode {
		case config.TurnProfileModeOff:
			access.allowed = map[string]struct{}{}
		case config.TurnProfileModeCustom:
			access.allowed = cleanAllowedSet(profile.AllowedTools)
		}
	}
	if inbound != nil {
		access.capabilities = inbound.Capabilities
		if noHistory || profile.HistoryMode == config.TurnProfileModeOff {
			access.capabilities = access.capabilities.WithoutA2UI()
		}
	}
	return access
}

func (ts *turnState) toolAccess() toolAccess {
	inbound := ts.opts.Dispatch.InboundContext
	if ts.depth != 0 {
		inbound = nil
	}
	var cfg *config.Config
	if ts.al != nil {
		cfg = ts.al.GetConfig()
	}
	access := toolsForRequest(cfg, ts.agent, ts.profile, inbound, ts.opts.NoHistory)
	if ts.surfaceFailures.Load() >= 3 {
		access.capabilities = access.capabilities.WithoutA2UI()
	}
	return access
}

func (ts *turnState) providerTools() []providers.ToolDefinition {
	return ts.toolAccess().definitions()
}

func (v toolAccess) definitions() []providers.ToolDefinition {
	defs := v.filter(v.catalog.Definitions())
	if !v.capabilities.HasA2UI() {
		return defs
	}
	// Never specialize the shared provider registry in place. A client on the
	// same session can have different component catalogs on its next turn.
	cloned := false
	for i, d := range defs {
		if tool, ok := v.catalog.ClientTool(d.Function.Name).(interface {
			ClientParameters(bus.ClientCapabilities) map[string]any
		}); ok {
			if !cloned {
				defs = slices.Clone(defs)
				cloned = true
			}
			defs[i].Function.Parameters = tool.ClientParameters(v.capabilities)
		}
	}
	return defs
}

// denial is shared by provider definitions, hook rewrites and execution.
func (v toolAccess) denial(name string) string {
	normalized := strings.ToLower(strings.TrimSpace(name))
	if v.readOnly && !v.isReadOnlyAllowed(name, normalized) {
		return "disabled while security_policy is read_only"
	}
	if v.allowed != nil {
		if _, ok := v.allowed[normalized]; !ok {
			return "not allowed by the active turn profile"
		}
	}
	if tool := v.catalog.ClientTool(name); tool != nil {
		if !tool.RequiredCapabilities(v.capabilities) {
			return "not supported by the client in this turn"
		}
	}
	return ""
}

func (v toolAccess) isReadOnlyAllowed(rawName, normalized string) bool {
	if isReadOnlySecurityTool(normalized) {
		return true
	}
	if v.agent != nil && v.agent.Tools != nil {
		if tool, ok := v.agent.Tools.Get(rawName); ok && tool != nil {
			if ro, ok := tool.(toolshared.ReadOnlySecurityTool); ok && ro.ReadOnlySecurity() {
				return true
			}
		}
	}
	return false
}

// isReadOnlySecurityTool allows inspection, search and UI rendering tools
// while blocking file writes, shell execution, hardware and mutating tools.
func isReadOnlySecurityTool(name string) bool {
	switch name {
	case "read_file", "list_dir", "search_files",
		"web_search", "web_fetch",
		"load_image", "load_video",
		"find_skills", "tool_search",
		"short_grep", "short_expand",
		"read_a2ui_catalog", "render_a2ui":
		return true
	default:
		return false
	}
}

// Return the immutable registry slice unchanged unless a tool is excluded.
func (v toolAccess) filter(defs []providers.ToolDefinition) []providers.ToolDefinition {
	if v.allowed != nil && len(v.allowed) == 0 {
		return nil
	}
	first := slices.IndexFunc(defs, func(d providers.ToolDefinition) bool { return v.denial(d.Function.Name) != "" })
	if first < 0 {
		return defs
	}
	visible := make([]providers.ToolDefinition, first, len(defs)-1)
	copy(visible, defs[:first])
	for _, def := range defs[first+1:] {
		if v.denial(def.Function.Name) == "" {
			visible = append(visible, def)
		}
	}
	return visible
}

func (v toolAccess) nativeSearch(cfg *config.Config, provider providers.LLMProvider) bool {
	if cfg == nil || !cfg.Tools.IsToolEnabled("web") || !cfg.Tools.Web.PreferNative || v.denial("web_search") != "" {
		return false
	}
	native, ok := provider.(providers.NativeSearchCapable)
	return ok && native.SupportsNativeSearch()
}

func toolUseSystemPromptRule() string {
	return "**ALWAYS use tools** - When you need to perform an action (schedule reminders, send messages, execute commands, etc.), you MUST call the appropriate tool. Do NOT just say you'll do it or pretend to do it."
}

func filterNamesByTurnProfile(names []string, allowed []string) []string {
	if len(names) == 0 {
		return nil
	}
	allowedSet := cleanAllowedSet(allowed)
	if len(allowedSet) == 0 {
		return nil
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		if _, ok := allowedSet[strings.ToLower(strings.TrimSpace(name))]; ok {
			out = append(out, name)
		}
	}
	return out
}

func cleanAllowedSet(values []string) map[string]struct{} {
	out := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			continue
		}
		out[value] = struct{}{}
	}
	return out
}
