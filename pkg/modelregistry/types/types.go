package types

import "encoding/json"

type AccountView struct {
	KeyPreviews []string `json:"key_previews,omitempty"`
	ProviderAccount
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
	Metadata          ModelMetadata            `json:"metadata"`
	Capabilities      PurposeEvidence          `json:"capabilities"`
	CapabilitySources map[string]string        `json:"capability_sources,omitempty"`
	ParameterRules    map[string]ParameterRule `json:"parameter_rules"`
	AuthType          string                   `json:"auth_type"`
	RegisteredModel
	ProviderName    string            `json:"provider_name"`
	Protocol        string            `json:"protocol"`
	Eligible        []string          `json:"eligible"`
	Problems        map[string]string `json:"problems"`
	EffectiveParams ModelParams       `json:"effective_params"`
	Parameters      []string          `json:"parameters"`
}

type AccountInput struct {
	RemoveSlots []int    `json:"remove_slots,omitempty"`
	Name        *string  `json:"name,omitempty"`
	Protocol    *string  `json:"protocol,omitempty"`
	ChatFormat  *string  `json:"chat_format,omitempty"`
	APIBase     *string  `json:"api_base,omitempty"`
	AuthType    *string  `json:"auth_type,omitempty"`
	KeyAction   string   `json:"key_action,omitempty"`
	APIKeys     []string `json:"api_keys,omitempty"`
}

type RegistryModelInput struct {
	Overrides  *ModelOverrides            `json:"capability_overrides,omitempty"`
	Name       *string                    `json:"name,omitempty"`
	UpstreamID string                     `json:"upstream_id,omitempty"`
	Enabled    *bool                      `json:"enabled,omitempty"`
	Params     map[string]json.RawMessage `json:"params,omitempty"`
	Fallbacks  *[]string                  `json:"fallbacks,omitempty"`
}

type ModelImpact struct {
	ProviderID string           `json:"provider_id,omitempty"`
	ModelID    string           `json:"model_id,omitempty"`
	PreviewID  string           `json:"preview_id,omitempty"`
	Count      int              `json:"model_count"`
	References []ModelReference `json:"references"`
}
