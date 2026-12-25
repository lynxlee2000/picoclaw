// PicoClaw - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 PicoClaw contributors

package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type legacyDiagnosticConfig struct {
	Version     int                    `json:"version"`
	Isolation   IsolationConfig        `json:"isolation,omitempty"`
	Agents      legacyDiagnosticAgents `json:"agents,omitempty"`
	Session     SessionConfig          `json:"session,omitempty"`
	Channels    map[string]any         `json:"channels,omitempty"`
	ChannelList ChannelsConfig         `json:"channel_list,omitempty"`
	ModelList   []map[string]any       `json:"model_list,omitempty"`
	Gateway     GatewayConfig          `json:"gateway,omitempty"`
	Hooks       HooksConfig            `json:"hooks,omitempty"`
	Tools       ToolsConfig            `json:"tools,omitempty"`
	Heartbeat   HeartbeatConfig        `json:"heartbeat,omitempty"`
	Devices     DevicesConfig          `json:"devices,omitempty"`
	Voice       VoiceConfig            `json:"voice,omitempty"`
	Bindings    json.RawMessage        `json:"bindings,omitempty"`
	Providers   json.RawMessage        `json:"providers,omitempty"`
}

type legacyDiagnosticAgents struct {
	Defaults legacyDiagnosticAgentDefaults `json:"defaults,omitempty"`
	List     []AgentConfig                 `json:"list,omitempty"`
	Dispatch *DispatchConfig               `json:"dispatch,omitempty"`
}

type legacyDiagnosticAgentDefaults struct {
	AgentDefaults
	LegacyModel string `json:"model,omitempty"`
}

func validateLegacyConfigDiagnostics(data []byte) error {
	var cfg legacyDiagnosticConfig
	return decodeJSONWithDiagnostics(data, &cfg, "config.json")
}

// ParseControlConfig validates a current-version config and loads its companion credentials.
func ParseControlConfig(data []byte, path string) (*Config, error) {
	return parseControlConfig(data, path, func(cfg *Config) error {
		return loadSecurityConfig(cfg, securityPath(path))
	})
}

// ParseControlConfigSnapshot parses the same config and credential bytes used to compute a revision.
func ParseControlConfigSnapshot(path string, data, security []byte) (*Config, error) {
	return parseControlConfig(data, path, func(cfg *Config) error {
		return mergeSecurityConfig(cfg, security, securityPath(path))
	})
}

func parseControlConfig(data []byte, path string, loadSecurity func(*Config) error) (*Config, error) {
	dir := ""
	if path != "" {
		dir = filepath.Dir(path)
	}
	var cfg *Config
	err := withResolver(dir, func() error {
		var err error
		cfg, err = loadConfig(data)
		if err != nil {
			return err
		}
		if cfg.Version != CurrentVersion {
			return fmt.Errorf("unsupported config version: %d", cfg.Version)
		}
		if err := loadSecurity(cfg); err != nil {
			return err
		}
		return InitChannelList(cfg.Channels)
	})
	if err != nil {
		return nil, err
	}
	if err := cfg.ValidateTurnProfile(); err != nil {
		return nil, err
	}
	if err := cfg.Voice.Validate(); err != nil {
		return nil, err
	}
	if err := cfg.ValidateBudgetWarningRatio(); err != nil {
		return nil, err
	}
	if _, err := normalizeGatewayHostInput(cfg.Gateway.Host); err != nil {
		return nil, err
	}
	return cfg, cfg.BindRegistry(path)
}

func loadConfig(data []byte) (*Config, error) {
	cfg := DefaultConfig()
	evolutionModeExplicit := configObjectHasField(data, "evolution", "mode")
	evolutionExplicitWithoutMode := configObjectHasTopLevelField(data, "evolution") && !evolutionModeExplicit

	if err := decodeJSONWithDiagnostics(data, cfg, "config.json"); err != nil {
		return nil, err
	}
	if !configObjectHasTopLevelField(data, "model_registry") {
		// Never resolve a legacy alias against a new account, even if names coincide.
		cfg.clearObsoleteSelections()
	} else if cfg.ModelRegistry == nil {
		return nil, fmt.Errorf("model_registry must be an object")
	}
	if evolutionExplicitWithoutMode {
		cfg.Evolution.Mode = ""
	}
	return cfg, nil
}

func configObjectHasTopLevelField(data []byte, field string) bool {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return false
	}
	_, ok := raw[field]
	return ok
}

func configObjectHasField(data []byte, objectField, nestedField string) bool {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return false
	}
	objectData, ok := raw[objectField]
	if !ok {
		return false
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(objectData, &object); err != nil {
		return false
	}
	_, ok = object[nestedField]
	return ok
}

func compareInt(v any, expected int) bool {
	switch val := v.(type) {
	case int:
		return val == expected
	case float64:
		return val == float64(expected)
	case nil:
		return expected == 0
	default:
		return false
	}
}

// migrateV2ToV3 converts a V2 config JSON to V3 format:
//  1. Renames "channels" key to "channel_list"
//  2. Converts flat-format channel entries to nested format (wrapping
//     channel-specific fields in "settings")
//  3. Sets version to 3
func migrateV2ToV3(m map[string]any) error {
	if !compareInt(m["version"], 2) {
		return fmt.Errorf("migrateV2ToV3: expected version 2, got %v", m["version"])
	}

	delete(m, "model_list")
	delete(m, "providers")
	if agents, ok := m["agents"].(map[string]any); ok {
		if d, ok := agents["defaults"].(map[string]any); ok {
			delete(d, "model")
		}
	}
	delete(m, "bindings")

	// Rename channels → channel_list
	if channels, ok := m["channels"]; ok {
		delete(m, "channels")

		// Convert each channel from flat to nested format
		if chMap, ok := channels.(map[string]any); ok {
			for k, ch := range chMap {
				if chVal, ok := ch.(map[string]any); ok {
					chVal["type"] = k
					// If already has "settings" key, leave as-is
					if _, hasSettings := chVal["settings"]; hasSettings {
						continue
					}

					// Migrate Onebot "group_trigger_prefix" → "group_trigger.prefixes"
					if gtp, hasGTP := chVal["group_trigger_prefix"]; hasGTP {
						if gt, hasGT := chVal["group_trigger"].(map[string]any); hasGT {
							if _, hasPrefixes := gt["prefixes"]; !hasPrefixes {
								gt["prefixes"] = gtp
							}
						} else {
							chVal["group_trigger"] = map[string]any{"prefixes": gtp}
						}
						delete(chVal, "group_trigger_prefix")
					}

					// Separate channel-specific fields into "settings"
					settings := make(map[string]any)
					for fieldKey, v := range chVal {
						if _, exists := BaseFieldNames[fieldKey]; !exists {
							settings[fieldKey] = v
							delete(chVal, fieldKey)
						}
					}
					if len(settings) > 0 {
						chVal["settings"] = settings
					}
				}
			}
		}

		m["channel_list"] = channels
	}

	m["version"] = CurrentVersion

	return nil
}

func loadConfigMap(path string) (map[string]any, error) {
	var m1, m2 map[string]any
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return m1, nil
		}
		return nil, fmt.Errorf("failed to read config: %w", err)
	}
	if err = json.Unmarshal(data, &m1); err != nil {
		return nil, wrapJSONError(data, err, "config.json")
	}
	secPath := securityPath(path)
	data, err = os.ReadFile(secPath)
	if err != nil {
		if os.IsNotExist(err) {
			return m1, nil
		}
		return nil, fmt.Errorf("failed to read security config: %w", err)
	}
	if err = yaml.Unmarshal(data, &m2); err != nil {
		return nil, fmt.Errorf("failed to parse security config: %w", err)
	}
	if m2["web"] != nil || m2["skills"] != nil {
		m3 := make(map[string]any)
		if m2["web"] != nil {
			m3["web"] = m2["web"]
			delete(m2, "web")
		}
		if m2["skills"] != nil {
			m3["skills"] = m2["skills"]
			delete(m2, "skills")
			if m, ok := m3["skills"].(map[string]any); ok {
				if m["clawhub"] != nil {
					m["registries"] = map[string]any{"clawhub": m["clawhub"]}
					delete(m, "clawhub")
				}
				if gh, ok := m["github"].(map[string]any); ok {
					registries, _ := m["registries"].(map[string]any)
					if registries == nil {
						registries = map[string]any{}
					}
					githubRegistry := map[string]any{}
					for k, v := range gh {
						githubRegistry[k] = v
					}
					if token, ok := githubRegistry["token"]; ok {
						githubRegistry["auth_token"] = token
					}
					registries["github"] = githubRegistry
					m["registries"] = registries
				}
			}
		}
		m2["tools"] = m3
	}

	delete(m1, "model_list")
	delete(m2, "model_list")
	m := mergeMap(m1, m2)
	return m, nil
}
