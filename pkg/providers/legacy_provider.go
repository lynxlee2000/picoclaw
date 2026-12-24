// PicoClaw - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 PicoClaw contributors

package providers

import (
	"fmt"
	"strings"

	"github.com/sipeed/picoclaw/pkg/config"
)

// ResolveModelConfig resolves only the internal ID. An upstream name or a
// protocol prefix must never select an account or borrow its credentials.
func ResolveModelConfig(cfg *config.Config, id string) (*config.ModelConfig, error) {
	id = strings.TrimSpace(id)
	if cfg == nil || id == "" {
		return nil, fmt.Errorf("model ID is required")
	}
	mc, err := cfg.GetModelConfig(id)
	if err != nil {
		return nil, err
	}
	clone := *mc
	if strings.TrimSpace(clone.Provider) == "" {
		protocol := strings.TrimSpace(cfg.Agents.Defaults.Provider)
		if protocol == "" {
			protocol = "openai"
		}
		clone.Provider, clone.Model = SplitModelProviderAndID(clone.Model, protocol)
	}
	return &clone, nil
}

// CreateProvider constructs the configured default and returns its upstream ID.
// The caller keeps the internal ID in the config and all persisted selections.
func CreateProvider(cfg *config.Config) (LLMProvider, string, error) {
	model := cfg.Agents.Defaults.GetModelName()

	if len(cfg.ModelList) == 0 {
		return nil, "", fmt.Errorf("no models configured. Add an account and select a default model")
	}

	modelCfg, err := ResolveModelConfig(cfg, model)
	if err != nil {
		return nil, "", err
	}

	if reason := UseProblem(modelCfg, config.PurposeChat); reason != "" {
		return nil, "", fmt.Errorf("default model unavailable: %s", reason)
	}
	// Inject global workspace if not set in model config
	if modelCfg.Workspace == "" {
		modelCfg.Workspace = cfg.WorkspacePath()
	}

	// Use factory to create provider
	provider, modelID, err := CreateProviderFromConfig(modelCfg)
	if err != nil {
		return nil, "", fmt.Errorf("failed to create provider for model %q: %w", model, err)
	}

	return provider, modelID, nil
}
