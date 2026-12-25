// Package plugins hosts Agent Plugins 1.0.0 and 1.1.0 packages without loading
// native code into the PicoClaw process. Portable capabilities are skills, MCP
// servers, and 1.1.0 portable hooks.
package plugins

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/skills"
)

const (
	SpecVersion100 = "1.0.0"
	SpecVersion110 = "1.1.0"

	ManifestSchema100 = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"
	ManifestSchema110 = "https://agent-plugins.org/schemas/1.1.0/plugin.schema.json"
	MCPSchema100      = "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json"
	MCPSchema110      = "https://agent-plugins.org/schemas/1.1.0/mcp.schema.json"
	HooksSchema110    = "https://agent-plugins.org/schemas/1.1.0/hooks.schema.json"

	// ManifestSchema, MCPSchema, and HooksSchema identify the latest supported
	// Agent Plugins specification release (1.1.0).
	ManifestSchema     = ManifestSchema110
	MCPSchema          = MCPSchema110
	HooksSchema        = HooksSchema110
	ExtensionNamespace = "com.sipeed.picoclaw"
)

type PluginManifest struct {
	Schema            string                     `json:"$schema"`
	Name              string                     `json:"name"`
	DisplayName       string                     `json:"displayName,omitempty"`
	Version           string                     `json:"version,omitempty"`
	Description       string                     `json:"description,omitempty"`
	Author            *Author                    `json:"author,omitempty"`
	Homepage          string                     `json:"homepage,omitempty"`
	Repository        string                     `json:"repository,omitempty"`
	License           string                     `json:"license,omitempty"`
	PrivacyPolicyURL  string                     `json:"privacyPolicyUrl,omitempty"`
	TermsOfServiceURL string                     `json:"termsOfServiceUrl,omitempty"`
	Keywords          []string                   `json:"keywords,omitempty"`
	Extensions        map[string]json.RawMessage `json:"extensions,omitempty"`
}

// SpecVersion returns the Agent Plugins specification version declared by the
// manifest's $schema identifier, or empty string if unrecognized.
func (m PluginManifest) SpecVersion() string {
	switch m.Schema {
	case ManifestSchema100:
		return SpecVersion100
	case ManifestSchema110:
		return SpecVersion110
	default:
		return ""
	}
}

// EffectiveDisplayName returns DisplayName when present and non-whitespace,
// falling back to the portable plugin name per Agent Plugins 1.1.0 §5.4.
func (m PluginManifest) EffectiveDisplayName() string {
	if s := strings.TrimSpace(m.DisplayName); s != "" {
		return s
	}
	return m.Name
}

type Author struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email,omitempty"`
	URL   string `json:"url,omitempty"`
}

type State string

const (
	Discovered State = "discovered"
	Loading    State = "loading"
	Ready      State = "ready"
	Degraded   State = "degraded"
	Failed     State = "failed"
	Closed     State = "closed"
)

type Diagnostic struct {
	Plugin    string `json:"plugin"`
	Component string `json:"component"`
	Message   string `json:"message"`
}

type Status struct {
	ID          string       `json:"id"`
	Root        string       `json:"root"`
	Name        string       `json:"name,omitempty"`
	DisplayName string       `json:"display_name,omitempty"`
	Icon        string       `json:"icon,omitempty"`
	State       State        `json:"state"`
	Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
}

// PluginContext is host-owned. No global configuration or message bus is exposed.
type PluginContext struct {
	Context     context.Context
	ID          string
	Root        string
	DataDir     string
	Logger      *slog.Logger
	Config      map[string]string
	AllowHooks  bool
	InitTimeout time.Duration
	CallTimeout time.Duration
}

type Plugin interface {
	Manifest() PluginManifest
	Initialize(context PluginContext) error
	Close() error
}

// Capabilities is an immutable snapshot passed to the host after discovery.
type Capabilities struct {
	ID            string
	Root          string
	Entry         config.PluginEntryConfig
	Tools         []*PluginTool
	Skills        []skills.PluginSkill
	Hooks         []Hook
	PortableHooks []PortableHook
	// HasResources reports bundled, readable resources (valid skills or a
	// references directory) so the host can expose the resource tool even when
	// no skill is loaded.
	HasResources bool
}

type Hook struct {
	Name      string
	Command   []string
	Dir       string
	Env       []string
	Observe   []string
	Intercept []string
	Config    map[string]string
	MCP       *MCPHookAction
}

// MCPHookAction maps declared PicoClaw hook events to a tool on the plugin's
// MCP server. Result selects how the tool output affects the active hook.
type MCPHookAction struct {
	Server    string         `json:"server"`
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments,omitempty"`
	Result    string         `json:"result,omitempty"`
}
