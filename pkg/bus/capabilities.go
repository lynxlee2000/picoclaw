package bus

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/sipeed/picoclaw/pkg/a2ui"
)

// ApprovalMode describes how a client or channel renders execution approvals.
type ApprovalMode string

const (
	ApprovalNone        ApprovalMode = "none"
	ApprovalText        ApprovalMode = "text"
	ApprovalInteractive ApprovalMode = "interactive"
)

// ToolActivityCap declares which tool execution events a client or channel accepts.
type ToolActivityCap struct {
	Calls      bool `json:"calls,omitempty"`
	Results    bool `json:"results,omitempty"`
	LiveOutput bool `json:"live_output,omitempty"`
	Feedback   bool `json:"feedback,omitempty"`
}

type RendererV1 struct {
	SupportedCatalogIDs []string `json:"supportedCatalogIds"`
}
type A2UICapabilities struct {
	V1 RendererV1 `json:"1.0"`
}

// MultimodalClientCap declares which non-text assistant media modalities the
// client can render natively without text fallback.
type MultimodalClientCap struct {
	Image bool `json:"image,omitempty"`
	Audio bool `json:"audio,omitempty"`
	Video bool `json:"video,omitempty"`
	File  bool `json:"file,omitempty"`
}

// Ephemeral UI event capability tokens.
const (
	EphemeralContextUsage    = "context_usage"
	EphemeralCompaction      = "compaction"
	EphemeralModelFailover   = "model_failover"
	EphemeralSessionActivity = "session_activity"
)

// ClientCapabilities is the unified capability declaration sent by a client
// during handshake or registered statically by a channel. Its zero value
// represents the most conservative text-only, non-streaming receiver.
type ClientCapabilities struct {
	Streaming    bool                `json:"streaming,omitempty"`
	Reasoning    bool                `json:"reasoning,omitempty"`
	ToolActivity ToolActivityCap     `json:"tool_activity,omitempty"`
	Approvals    ApprovalMode        `json:"approvals,omitempty"`
	A2UI         *A2UICapabilities   `json:"a2uiRendererCapabilities,omitempty"`
	Multimodal   MultimodalClientCap `json:"multimodal,omitempty"`
	EphemeralUI  []string            `json:"ephemeral_ui,omitempty"`
	Steering     bool                `json:"steering,omitempty"`
	Attachments  bool                `json:"attachments,omitempty"`
}

func (c ClientCapabilities) HasA2UI() bool {
	return c.A2UI != nil && len(c.A2UI.V1.SupportedCatalogIDs) > 0
}
func (c ClientCapabilities) SupportsCatalog(id string) bool {
	return c.A2UI != nil && slices.Contains(c.A2UI.V1.SupportedCatalogIDs, id)
}

// SupportsEphemeral reports whether the client opted into the given ephemeral
// UI state stream (e.g. context_usage, compaction, model_failover).
func (c ClientCapabilities) SupportsEphemeral(name string) bool {
	return slices.Contains(c.EphemeralUI, name)
}

// SupportsMultimodal reports whether the client can render the given media kind
// natively ("image", "audio", "video", "file").
func (c ClientCapabilities) SupportsMultimodal(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "image":
		return c.Multimodal.Image
	case "audio", "voice":
		return c.Multimodal.Audio
	case "video":
		return c.Multimodal.Video
	case "file", "artifact":
		return c.Multimodal.File
	default:
		return false
	}
}

// HasStructuredActivity reports whether the client or channel understands
// structured agent execution records (reasoning, tools, interactive approvals,
// or native cards).
func (c ClientCapabilities) HasStructuredActivity() bool {
	return c.Reasoning ||
		c.ToolActivity.Calls ||
		c.ToolActivity.Results ||
		c.ToolActivity.LiveOutput ||
		c.ToolActivity.Feedback ||
		c.Approvals == ApprovalInteractive ||
		c.HasA2UI()
}

// IsZero reports whether no capabilities were declared.
func (c ClientCapabilities) IsZero() bool {
	return !c.Streaming &&
		!c.Reasoning &&
		c.ToolActivity == (ToolActivityCap{}) &&
		c.Approvals == "" &&
		c.A2UI == nil &&
		c.Multimodal == (MultimodalClientCap{}) &&
		len(c.EphemeralUI) == 0 &&
		!c.Steering &&
		!c.Attachments
}

// Clone returns a deep copy of slice and pointer fields.
func (c ClientCapabilities) Clone() ClientCapabilities {
	out := c
	if c.A2UI != nil {
		cp := *c.A2UI
		cp.V1.SupportedCatalogIDs = slices.Clone(c.A2UI.V1.SupportedCatalogIDs)
		out.A2UI = &cp
	}
	out.EphemeralUI = slices.Clone(c.EphemeralUI)
	return out
}

// WithoutA2UI returns a copy with native A2UI disabled (e.g. for NoHistory turns).
func (c ClientCapabilities) WithoutA2UI() ClientCapabilities {
	out := c.Clone()
	out.A2UI = nil
	return out
}

// NativeClientCapabilities returns the full capability set for the native
// PicoBot desktop/mobile app.
func NativeClientCapabilities() ClientCapabilities {
	return ClientCapabilities{
		Streaming: true,
		Reasoning: true,
		ToolActivity: ToolActivityCap{
			Calls:      true,
			Results:    true,
			LiveOutput: true,
			Feedback:   true,
		},
		Approvals: ApprovalInteractive,
		A2UI:      DefaultA2UI(),
		Multimodal: MultimodalClientCap{
			Image: true,
			Audio: true,
			Video: true,
			File:  true,
		},
		EphemeralUI: []string{
			EphemeralContextUsage,
			EphemeralCompaction,
			EphemeralModelFailover,
			EphemeralSessionActivity,
		},
		Steering:    true,
		Attachments: true,
	}
}

func WebClientCapabilities() ClientCapabilities { return NativeClientCapabilities() }

// TextOnlyCapabilities returns a minimal capability set suitable for simple
// text bridges or peer relays.
func TextOnlyCapabilities() ClientCapabilities {
	return ClientCapabilities{
		Approvals: ApprovalText,
	}
}

func DefaultA2UI() *A2UICapabilities {
	return &A2UICapabilities{V1: RendererV1{SupportedCatalogIDs: []string{a2ui.BasicCatalog, a2ui.CustomCatalog, a2ui.MCPCatalog, a2ui.LegacyCustomCatalog}}}
}

func (c *A2UICapabilities) UnmarshalJSON(raw []byte) error {
	if e := a2ui.ValidateRenderer(raw); e != nil {
		return e
	}
	type wire A2UICapabilities
	return json.Unmarshal(raw, (*wire)(c))
}
