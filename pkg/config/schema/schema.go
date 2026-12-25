// Package schema contains pure, dependency-free configuration constants and
// wire DTOs shared between pkg/config and pkg/controlapi/protocol.
package schema

import (
	"fmt"
	"strings"
)

// DefaultSpeechModel is the default local ASR model identifier.
const DefaultSpeechModel = "qwen3-asr-0.6b-q8"

// Exec foreground and approval timeout defaults.
const (
	// DefaultExecTimeoutSeconds is the foreground command timeout used when
	// tools.exec.timeout_seconds is unset or zero.
	DefaultExecTimeoutSeconds = 180

	// DefaultExecApprovalTimeoutSeconds is how long an unknown-command approval
	// prompt waits when tools.exec.approval_timeout_seconds is unset or zero.
	DefaultExecApprovalTimeoutSeconds = 300

	// MaxExecForegroundTimeoutSeconds caps a single foreground exec invocation.
	// Requests above the cap are promoted to a tracked background session.
	MaxExecForegroundTimeoutSeconds = 600

	// DefaultExecMaxOutputChars bounds foreground exec output before it is
	// truncated to a head+tail window with an omission notice.
	DefaultExecMaxOutputChars = 50000
)

// Unknown command policies.
const (
	ExecUnknownCommandAsk   = "ask"
	ExecUnknownCommandAllow = "allow"
	ExecUnknownCommandBlock = "block"
)

// ParseExecUnknownCommandPolicy validates and normalizes an unknown-command
// policy. An empty value means ask.
func ParseExecUnknownCommandPolicy(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", ExecUnknownCommandAsk:
		return ExecUnknownCommandAsk, nil
	case ExecUnknownCommandAllow:
		return ExecUnknownCommandAllow, nil
	case ExecUnknownCommandBlock:
		return ExecUnknownCommandBlock, nil
	default:
		return ExecUnknownCommandAsk, fmt.Errorf(
			"unknown command policy %q, must be one of: ask, allow, block", value,
		)
	}
}

// Global security policy presets.
const (
	SecurityPolicyDefault    = "default"
	SecurityPolicyReadOnly   = "read_only"
	SecurityPolicyFullAccess = "full_access"
)

// ParseSecurityPolicy validates and normalizes a global security policy preset.
// Empty string normalizes to SecurityPolicyDefault.
func ParseSecurityPolicy(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", SecurityPolicyDefault:
		return SecurityPolicyDefault, nil
	case SecurityPolicyReadOnly:
		return SecurityPolicyReadOnly, nil
	case SecurityPolicyFullAccess:
		return SecurityPolicyFullAccess, nil
	default:
		return "", fmt.Errorf("security policy %q, must be one of: read_only, default, full_access", value)
	}
}

// MCPOAuthConfig enables browser-based OAuth for a remote MCP server.
// Empty client_id uses dynamic client registration.
type MCPOAuthConfig struct {
	ClientID     string   `json:"client_id,omitempty"`
	Issuer       string   `json:"issuer,omitempty"`
	Scopes       []string `json:"scopes,omitempty"`
	CallbackPort int      `json:"callback_port,omitempty"`
}

// WebSearchProviderSettings is the editable configuration of one web-search
// provider. Secret values are never populated on read; APIKeySet only reports
// whether a credential is stored.
type WebSearchProviderSettings struct {
	Enabled    bool     `json:"enabled"`
	MaxResults int      `json:"max_results"`
	BaseURL    string   `json:"base_url,omitempty"`
	APIKey     string   `json:"api_key,omitempty"`
	APIKeys    []string `json:"api_keys,omitempty"`
	Model      string   `json:"model,omitempty"`
	APIKeySet  bool     `json:"api_key_set,omitempty"`
}

var webSearchProviderNames = []string{
	"sogou",
	"duckduckgo",
	"gemini",
	"brave",
	"tavily",
	"kagi",
	"keenable",
	"perplexity",
	"searxng",
	"glm_search",
	"baidu_search",
}

// WebSearchProviderNames returns the selectable web-search provider IDs.
//
// The returned slice is shared and must be treated as read-only.
func WebSearchProviderNames() []string {
	return webSearchProviderNames
}

// NormalizeWebSearchProviderName canonicalizes a provider name from the API.
// "auto" and "multi" are virtual providers and are accepted as-is.
func NormalizeWebSearchProviderName(provider string) (string, bool) {
	normalized := strings.ToLower(strings.TrimSpace(provider))
	switch normalized {
	case "", "auto":
		return "auto", true
	case "multi":
		return "multi", true
	}
	for _, name := range webSearchProviderNames {
		if normalized == name {
			return normalized, true
		}
	}
	return "", false
}
