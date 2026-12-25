package protocol

import (
	modeltypes "github.com/sipeed/picoclaw/pkg/modelregistry/types"
)

const (
	RegistryCapability     = "model_registry.v1"
	PinnedSpeechCapability = "audio.selection.v1"
)

type (
	AccountView        = modeltypes.AccountView
	ParameterRule      = modeltypes.ParameterRule
	ModelView          = modeltypes.ModelView
	AccountInput       = modeltypes.AccountInput
	RegistryModelInput = modeltypes.RegistryModelInput
	ModelImpact        = modeltypes.ModelImpact
)

type ApplyStatus struct {
	ID        string `json:"operation_id,omitempty"`
	Status    string `json:"status"`
	Target    uint64 `json:"target_revision"`
	Persisted uint64 `json:"persisted_revision"`
	Applied   uint64 `json:"applied_revision"`
	Error     string `json:"error,omitempty"`
}
