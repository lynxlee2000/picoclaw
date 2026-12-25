package protocol

import (
	"github.com/sipeed/picoclaw/pkg/config/schema"
	modeltypes "github.com/sipeed/picoclaw/pkg/modelregistry/types"
)

const (
	PurposeChat   = modeltypes.PurposeChat
	PurposeVision = modeltypes.PurposeVision
	PurposeImage  = modeltypes.PurposeImage
	PurposeASR    = modeltypes.PurposeASR
	PurposeTTS    = modeltypes.PurposeTTS
	PurposeVideo  = modeltypes.PurposeVideo

	DefaultModelMaxTokens = modeltypes.DefaultModelMaxTokens
	DefaultSpeechModel    = schema.DefaultSpeechModel

	DefaultExecTimeoutSeconds         = schema.DefaultExecTimeoutSeconds
	DefaultExecApprovalTimeoutSeconds = schema.DefaultExecApprovalTimeoutSeconds
	MaxExecForegroundTimeoutSeconds   = schema.MaxExecForegroundTimeoutSeconds
	DefaultExecMaxOutputChars         = schema.DefaultExecMaxOutputChars

	ExecUnknownCommandAsk   = schema.ExecUnknownCommandAsk
	ExecUnknownCommandAllow = schema.ExecUnknownCommandAllow
	ExecUnknownCommandBlock = schema.ExecUnknownCommandBlock

	SecurityPolicyDefault    = schema.SecurityPolicyDefault
	SecurityPolicyReadOnly   = schema.SecurityPolicyReadOnly
	SecurityPolicyFullAccess = schema.SecurityPolicyFullAccess
)

type (
	ProviderAccount           = modeltypes.ProviderAccount
	RegisteredModel           = modeltypes.RegisteredModel
	ModelParams               = modeltypes.ModelParams
	ModelReference            = modeltypes.ModelReference
	ModelMetadata             = modeltypes.ModelMetadata
	TokenLimits               = modeltypes.TokenLimits
	ReasoningOption           = modeltypes.ReasoningOption
	TokenPricing              = modeltypes.TokenPricing
	Modalities                = modeltypes.Modalities
	PurposeEvidence           = modeltypes.PurposeEvidence
	ModelOverrides            = modeltypes.ModelOverrides
	MCPOAuthConfig            = schema.MCPOAuthConfig
	WebSearchProviderSettings = schema.WebSearchProviderSettings
)

func ModelPurposes() []string                  { return modeltypes.ModelPurposes() }
func ParameterChoices(name string) []string    { return modeltypes.ParameterChoices(name) }
func ProtocolFamily(id string) string          { return modeltypes.ProtocolFamily(id) }
func GenericChatFormats(prov string) []string  { return modeltypes.GenericChatFormats(prov) }
func WebSearchProviderNames() []string         { return schema.WebSearchProviderNames() }
func NormalizeWebSearchProviderName(s string) (string, bool) {
	return schema.NormalizeWebSearchProviderName(s)
}
