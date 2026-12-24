package agent

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/providers"
)

func modelConfigIdentityKey(mc *config.ModelConfig) string {
	if mc == nil {
		return ""
	}
	if name := strings.TrimSpace(mc.ModelName); name != "" {
		return "model_name:" + name
	}
	return ""
}

func modelConfigResolutionKey(defaultProvider string, mc *config.ModelConfig) string {
	if mc == nil {
		return ""
	}
	if mc.Account != nil {
		// Runtime identity contains no credentials or credential-derived data.
		return fmt.Sprintf("registry:%s:%d:%s", mc.Account.ID, mc.Account.Generation, mc.ModelName)
	}
	provider, modelID := modelProviderAndIDForResolution(defaultProvider, mc)
	apiKeys := make([]string, len(mc.APIKeys))
	for i := range mc.APIKeys {
		apiKeys[i] = mc.APIKeys[i].String()
	}
	payload, err := json.Marshal(struct {
		ModelName           string                      `json:"model_name"`
		Provider            string                      `json:"provider"`
		Model               string                      `json:"model"`
		APIBase             string                      `json:"api_base"`
		Proxy               string                      `json:"proxy"`
		AuthMethod          string                      `json:"auth_method"`
		ConnectMode         string                      `json:"connect_mode"`
		Workspace           string                      `json:"workspace"`
		APIKeys             []string                    `json:"api_keys"`
		Enabled             bool                        `json:"enabled"`
		UserAgent           string                      `json:"user_agent"`
		RPM                 int                         `json:"rpm"`
		RequestTimeout      int                         `json:"request_timeout"`
		MaxTokensField      string                      `json:"max_tokens_field"`
		ProviderSort        string                      `json:"provider_sort"`
		ThinkingLevel       string                      `json:"thinking_level"`
		ToolSchemaTransform string                      `json:"tool_schema_transform"`
		Streaming           config.ModelStreamingConfig `json:"streaming"`
		ExtraBody           map[string]any              `json:"extra_body"`
		CustomHeaders       map[string]string           `json:"custom_headers"`
	}{
		ModelName: mc.ModelName, Provider: provider, Model: modelID,
		APIBase: mc.APIBase, Proxy: mc.Proxy, AuthMethod: mc.AuthMethod,
		ConnectMode: mc.ConnectMode, Workspace: mc.Workspace, APIKeys: apiKeys,
		Enabled: mc.Enabled, UserAgent: mc.UserAgent, RPM: mc.RPM,
		RequestTimeout: mc.RequestTimeout, MaxTokensField: mc.MaxTokensField,
		ProviderSort:  mc.ProviderSort,
		ThinkingLevel: mc.ThinkingLevel, ToolSchemaTransform: mc.ToolSchemaTransform,
		Streaming: mc.Streaming, ExtraBody: mc.ExtraBody, CustomHeaders: mc.CustomHeaders,
	})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(payload)
	return fmt.Sprintf("config:%x", sum)
}

func effectiveDefaultProvider(defaultProvider string) string {
	defaultProvider = strings.TrimSpace(defaultProvider)
	if defaultProvider == "" {
		return "openai"
	}
	return providers.NormalizeProvider(defaultProvider)
}

func modelProviderAndIDForResolution(defaultProvider string, mc *config.ModelConfig) (provider string, modelID string) {
	if mc == nil {
		return "", ""
	}
	if strings.TrimSpace(mc.Provider) != "" {
		return providers.ExtractProtocol(mc)
	}
	return providers.SplitModelProviderAndID(mc.Model, effectiveDefaultProvider(defaultProvider))
}

func cloneModelConfigForResolution(
	defaultProvider string,
	mc *config.ModelConfig,
	workspace string,
) *config.ModelConfig {
	if mc == nil {
		return nil
	}
	clone := *mc
	if clone.Workspace == "" {
		clone.Workspace = workspace
	}
	return &clone
}

func candidateFromModelConfig(
	defaultProvider string,
	mc *config.ModelConfig,
) (providers.FallbackCandidate, bool) {
	if mc == nil {
		return providers.FallbackCandidate{}, false
	}

	protocol, modelID := modelProviderAndIDForResolution(defaultProvider, mc)
	if strings.TrimSpace(modelID) == "" {
		return providers.FallbackCandidate{}, false
	}

	return providers.FallbackCandidate{
		Provider:    protocol,
		Model:       modelID,
		DisplayName: strings.TrimSpace(mc.ModelName),
		RPM:         mc.RPM,
		IdentityKey: modelConfigIdentityKey(mc),
		ConfigKey:   modelConfigResolutionKey(defaultProvider, mc),
	}, true
}

func lookupModelConfigByRef(cfg *config.Config, raw string, defaultProvider ...string) *config.ModelConfig {
	raw = strings.TrimSpace(raw)
	if raw == "" || cfg == nil {
		return nil
	}

	if mc, err := cfg.GetModelConfig(raw); err == nil && mc != nil && strings.TrimSpace(mc.Model) != "" {
		return mc
	}

	return nil
}

func resolveModelCandidate(
	cfg *config.Config,
	defaultProvider string,
	raw string,
) (providers.FallbackCandidate, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return providers.FallbackCandidate{}, false
	}
	defaultProvider = effectiveDefaultProvider(defaultProvider)

	if mc := lookupModelConfigByRef(cfg, raw, defaultProvider); mc != nil {
		candidate, ok := candidateFromModelConfig(defaultProvider, mc)
		if !ok {
			return providers.FallbackCandidate{}, false
		}
		for index, modelCfg := range cfg.ModelList {
			if modelCfg == mc {
				candidate.ConfigIndex = index + 1
				candidate.ConfigKey = modelConfigResolutionKey(defaultProvider, modelCfg)
				break
			}
		}
		return candidate, true
	}

	if cfg.HasRegistry() {
		return providers.FallbackCandidate{}, false
	}
	ref := providers.ParseModelRef(raw, defaultProvider)
	if ref == nil {
		return providers.FallbackCandidate{}, false
	}

	return providers.FallbackCandidate{
		Provider:    ref.Provider,
		Model:       ref.Model,
		DisplayName: raw,
	}, true
}

func resolveModelCandidates(
	cfg *config.Config,
	defaultProvider string,
	primary string,
	fallbacks []string,
) []providers.FallbackCandidate {
	return resolveCandidatesForPurpose(cfg, defaultProvider, primary, fallbacks, config.PurposeChat)
}

func resolveCandidatesForPurpose(
	cfg *config.Config,
	defaultProvider, primary string,
	fallbacks []string,
	purpose string,
) []providers.FallbackCandidate {
	if cfg.HasRegistry() {
		return registeredCandidates(cfg, primary, fallbacks, purpose)
	}
	seen := make(map[string]bool)
	candidates := make([]providers.FallbackCandidate, 0, 1+len(fallbacks))

	addCandidate := func(candidate providers.FallbackCandidate) {
		key := candidate.StableKey()
		if seen[key] {
			return
		}
		seen[key] = true
		candidates = append(candidates, candidate)
	}

	primaryCandidate, ok := resolveModelCandidate(cfg, defaultProvider, primary)
	if !ok {
		return candidates
	}
	addCandidate(primaryCandidate)
	primaryProvider := providers.NormalizeProvider(primaryCandidate.Provider)

	for _, fallback := range fallbacks {
		candidate, ok := resolveModelCandidate(cfg, defaultProvider, fallback)
		if !ok {
			continue
		}
		if fallbackNeedsConfiguredProvider(cfg, candidate, primaryProvider) {
			if _, err := providers.ResolveModelConfig(cfg, fallback); err != nil {
				logger.WarnCF("agent", "Ignoring fallback model without a configured provider",
					map[string]any{
						"fallback": strings.TrimSpace(fallback),
						"resolved": candidate.Provider + "/" + candidate.Model,
						"error":    err.Error(),
					})
				continue
			}
		}
		addCandidate(candidate)
	}

	return candidates
}

// The explicit chain comes first. Each model may name further chat fallbacks.
// Resolve those breadth first, once per ID, without adding chat fallbacks to
// vision requests. An invalid primary never promotes another account.
func registeredCandidates(cfg *config.Config, primary string, fallbacks []string, purpose string) []providers.FallbackCandidate {
	if !providers.Eligible(cfg, primary, purpose) {
		return nil
	}
	pending := append([]string{primary}, fallbacks...)
	seen := make(map[string]bool)
	var candidates []providers.FallbackCandidate
	for len(pending) != 0 {
		id := pending[0]
		pending = pending[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		mc, err := cfg.GetModelConfig(id)
		if err != nil || providers.UseProblem(mc, purpose) != "" {
			continue
		}
		candidate, ok := resolveModelCandidate(cfg, "", id)
		if !ok {
			continue
		}
		candidates = append(candidates, candidate)
		if purpose == config.PurposeChat {
			pending = append(pending, mc.Fallbacks...)
		}
	}
	return candidates
}

// fallbackNeedsConfiguredProvider reports whether a fallback candidate cannot
// inherit an injected provider and therefore needs its own configuration.
// Unresolved bare references otherwise
// become phantom candidates prefixed with the default provider, which fail
// before any request is sent.
func fallbackNeedsConfiguredProvider(
	cfg *config.Config,
	candidate providers.FallbackCandidate,
	primaryProvider string,
) bool {
	return cfg != nil &&
		candidate.ConfigKey == "" &&
		candidate.ConfigIndex == 0 &&
		providers.NormalizeProvider(candidate.Provider) != primaryProvider
}

func resolvedCandidateModel(candidates []providers.FallbackCandidate, fallback string) string {
	if len(candidates) > 0 && strings.TrimSpace(candidates[0].Model) != "" {
		return candidates[0].Model
	}
	return fallback
}

func resolvedCandidateProvider(candidates []providers.FallbackCandidate, fallback string) string {
	if len(candidates) > 0 && strings.TrimSpace(candidates[0].Provider) != "" {
		return candidates[0].Provider
	}
	return fallback
}

func resolvedCandidateModelName(candidates []providers.FallbackCandidate, fallback string) string {
	if len(candidates) > 0 {
		if name := modelAliasFromCandidateIdentityKey(candidates[0].IdentityKey); strings.TrimSpace(name) != "" {
			return name
		}
		if displayName := strings.TrimSpace(candidates[0].DisplayName); displayName != "" {
			return displayName
		}
	}
	return strings.TrimSpace(fallback)
}

func resolvedRuntimeModelConfig(cfg *config.Config, modelName, workspace string) (*config.ModelConfig, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config is nil")
	}

	modelCfg, err := providers.ResolveModelConfig(cfg, strings.TrimSpace(modelName))
	if err != nil {
		return nil, err
	}
	if modelCfg.Workspace == "" {
		modelCfg.Workspace = workspace
	}
	return modelCfg, nil
}

func resolveActiveModelConfig(
	cfg *config.Config,
	workspace string,
	candidates []providers.FallbackCandidate,
	activeModel string,
	defaultProvider string,
) *config.ModelConfig {
	if cfg == nil {
		return nil
	}
	defaultProvider = effectiveDefaultProvider(defaultProvider)

	if len(candidates) > 0 {
		candidate := candidates[0]
		if modelCfg, err := resolvedCandidateModelConfig(cfg, candidate, workspace); err == nil {
			return modelCfg
		}
		if cfg.HasRegistry() {
			return nil
		}
		identityKey := strings.TrimSpace(candidate.IdentityKey)
		if identityKey != "" {
			for _, mc := range cfg.ModelList {
				if mc == nil || modelConfigIdentityKey(mc) != identityKey {
					continue
				}
				protocol, modelID := modelProviderAndIDForResolution(defaultProvider, mc)
				if providers.ModelKey(protocol, modelID) == providers.ModelKey(candidate.Provider, candidate.Model) {
					return cloneModelConfigForResolution(defaultProvider, mc, workspace)
				}
			}
		}
		for _, mc := range cfg.ModelList {
			if mc == nil {
				continue
			}
			protocol, modelID := modelProviderAndIDForResolution(defaultProvider, mc)
			if providers.ModelKey(protocol, modelID) == providers.ModelKey(candidate.Provider, candidate.Model) {
				return cloneModelConfigForResolution(defaultProvider, mc, workspace)
			}
		}
		return nil
	}

	if mc := lookupModelConfigByRef(cfg, activeModel, defaultProvider); mc != nil {
		return cloneModelConfigForResolution(defaultProvider, mc, workspace)
	}

	return nil
}
