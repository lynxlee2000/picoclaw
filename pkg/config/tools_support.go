package config

import (
	"runtime"
	"strings"
)

// ToolSupportItem describes one built-in tool's effective status and metadata
// for the Web UI and native control plane.
type ToolSupportItem struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Category     string `json:"category"`
	ConfigKey    string `json:"config_key"`
	Status       string `json:"status"`
	ReasonCode   string `json:"reason_code,omitempty"`
	ReadOnly     bool   `json:"read_only,omitempty"`
	WriteEnabled *bool  `json:"write_enabled,omitempty"`
}

// BuildToolSupport evaluates the effective status of every built-in tool in
// ToolCatalog against cfg and the current host platform.
func BuildToolSupport(cfg *Config) []ToolSupportItem {
	if cfg == nil {
		return nil
	}
	catalog := ToolCatalog()
	items := make([]ToolSupportItem, 0, len(catalog))
	for _, entry := range catalog {
		status := "disabled"
		reasonCode := ""

		switch entry.Name {
		case "find_skills", "install_skill":
			if cfg.Tools.IsToolEnabled(entry.Key()) {
				if cfg.Tools.IsToolEnabled("skills") {
					status = "enabled"
				} else {
					status = "blocked"
					reasonCode = "requires_skills"
				}
			}
		case "spawn", "spawn_status":
			if cfg.Tools.IsToolEnabled(entry.Key()) {
				if cfg.Tools.IsToolEnabled("subagent") {
					status = "enabled"
				} else {
					status = "blocked"
					reasonCode = "requires_subagent"
				}
			}
		case "subagent":
			status, reasonCode = resolveSubagentToolSupport(cfg)
		case "memory":
			if cfg.Agents.Defaults.Memory.Enabled {
				status = "enabled"
			}
		case "short_grep", "short_expand":
			if isSeahorseContextManager(cfg) {
				status = "enabled"
			}
		case "tool_search":
			status, reasonCode = resolveDiscoveryToolSupport(cfg)
		case "web_search":
			status, reasonCode = resolveWebSearchToolSupport(cfg)
		case "i2c", "spi":
			status, reasonCode = resolveHardwareToolSupport(cfg.Tools.IsToolEnabled(entry.Key()))
		case "serial":
			status, reasonCode = resolveSerialToolSupport(cfg.Tools.IsToolEnabled(entry.Key()))
		default:
			if cfg.Tools.IsToolEnabled(entry.Key()) {
				status = "enabled"
			}
		}

		item := ToolSupportItem{
			Name:        entry.Name,
			Description: entry.Description,
			Category:    entry.Category,
			ConfigKey:   entry.Key(),
			Status:      status,
			ReasonCode:  reasonCode,
			ReadOnly:    entry.ReadOnly,
		}
		if entry.Name == "self" {
			writeEnabled := cfg.Tools.Self.Write
			item.WriteEnabled = &writeEnabled
		}
		items = append(items, item)
	}
	return items
}

func resolveSubagentToolSupport(cfg *Config) (string, string) {
	if !cfg.Tools.IsToolEnabled("subagent") {
		return "disabled", ""
	}
	if !cfg.Tools.IsToolEnabled("spawn") && !cfg.Tools.IsToolEnabled("spawn_status") {
		return "blocked", "requires_spawn"
	}
	return "enabled", ""
}

func isSeahorseContextManager(cfg *Config) bool {
	return strings.EqualFold(strings.TrimSpace(cfg.Agents.Defaults.ContextManager), "seahorse")
}

func resolveHardwareToolSupport(enabled bool) (string, string) {
	if !enabled {
		return "disabled", ""
	}
	if runtime.GOOS != "linux" {
		return "blocked", "requires_linux"
	}
	return "enabled", ""
}

func resolveSerialToolSupport(enabled bool) (string, string) {
	if !enabled {
		return "disabled", ""
	}
	switch runtime.GOOS {
	case "linux", "darwin", "windows":
		return "enabled", ""
	default:
		return "blocked", "requires_serial_platform"
	}
}

func resolveDiscoveryToolSupport(cfg *Config) (string, string) {
	if !cfg.Tools.MCP.Enabled || !cfg.Tools.MCP.Discovery.Enabled {
		return "disabled", ""
	}
	return "enabled", ""
}

func resolveWebSearchToolSupport(cfg *Config) (string, string) {
	if !cfg.Tools.IsToolEnabled("web") {
		return "disabled", ""
	}
	return "enabled", ""
}
