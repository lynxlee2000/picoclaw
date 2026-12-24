package protocol

import (
	"encoding/json"

	"github.com/sipeed/picoclaw/pkg/config"
)

const (
	RegistryCapability     = "model_registry.v1"
	PinnedSpeechCapability = "audio.selection.v1"
)

type AccountView struct {
	config.ProviderAccount
	Configured   bool `json:"configured"`
	ModelCount   int  `json:"model_count"`
	EnabledCount int  `json:"enabled_count"`
	CanFetch     bool `json:"can_fetch"`
}

// ParameterRule reflects the same bounds and choices enforced on PATCH.
// A missing effective value means the transport selects its own default.
type ParameterRule struct {
	Source  string   `json:"source"`
	Minimum *int     `json:"minimum,omitempty"`
	Maximum *int     `json:"maximum,omitempty"`
	Choices []string `json:"choices,omitempty"`
}

type ModelView struct {
	ParameterRules map[string]ParameterRule `json:"parameter_rules"`
	AuthType       string                   `json:"auth_type"`
	config.RegisteredModel
	ProviderName    string             `json:"provider_name"`
	Protocol        string             `json:"protocol"`
	Eligible        []string           `json:"eligible"`
	Problems        map[string]string  `json:"problems"`
	EffectiveParams config.ModelParams `json:"effective_params"`
	Parameters      []string           `json:"parameters"`
}
type AccountInput struct {
	Name      *string  `json:"name,omitempty"`
	Protocol  *string  `json:"protocol,omitempty"`
	APIBase   *string  `json:"api_base,omitempty"`
	AuthType  *string  `json:"auth_type,omitempty"`
	KeyAction string   `json:"key_action,omitempty"`
	APIKeys   []string `json:"api_keys,omitempty"`
}
type RegistryModelInput struct {
	Name       *string                    `json:"name,omitempty"`
	UpstreamID string                     `json:"upstream_id,omitempty"`
	Enabled    *bool                      `json:"enabled,omitempty"`
	Params     map[string]json.RawMessage `json:"params,omitempty"`
	Fallbacks  *[]string                  `json:"fallbacks,omitempty"`
}
type ModelImpact struct {
	ProviderID string                  `json:"provider_id,omitempty"`
	ModelID    string                  `json:"model_id,omitempty"`
	PreviewID  string                  `json:"preview_id,omitempty"`
	Count      int                     `json:"model_count"`
	References []config.ModelReference `json:"references"`
}
type ApplyStatus struct {
	ID        string `json:"operation_id,omitempty"`
	Status    string `json:"status"`
	Target    uint64 `json:"target_revision"`
	Persisted uint64 `json:"persisted_revision"`
	Applied   uint64 `json:"applied_revision"`
	Error     string `json:"error,omitempty"`
}
