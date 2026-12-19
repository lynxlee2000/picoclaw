package bus

import (
	"slices"
	"strings"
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

// GenUIClientCap declares native declarative card support.
type GenUIClientCap struct {
	Libs         []string `json:"libs,omitempty"`
	InlineCanvas bool     `json:"inlineCanvas,omitempty"`
	SplitStage   bool     `json:"splitStage,omitempty"`
	MCPApps      bool     `json:"mcpApps,omitempty"`
	Protocols    []string `json:"protocols,omitempty"`
	Card         bool     `json:"card,omitempty"`
	Canvas       []string `json:"canvas,omitempty"`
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
	GenUI        *GenUIClientCap     `json:"genui,omitempty"`
	Multimodal   MultimodalClientCap `json:"multimodal,omitempty"`
	EphemeralUI  []string            `json:"ephemeral_ui,omitempty"`
	Steering     bool                `json:"steering,omitempty"`
	Attachments  bool                `json:"attachments,omitempty"`
}

// HasGenUI reports whether the client accepts native GenUI cards.
func (c ClientCapabilities) HasGenUI() bool {
	return c.GenUI != nil && (c.GenUI.Card || len(c.GenUI.Canvas) > 0)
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
		c.HasGenUI()
}

// IsZero reports whether no capabilities were declared.
func (c ClientCapabilities) IsZero() bool {
	return !c.Streaming &&
		!c.Reasoning &&
		c.ToolActivity == (ToolActivityCap{}) &&
		c.Approvals == "" &&
		c.GenUI == nil &&
		c.Multimodal == (MultimodalClientCap{}) &&
		len(c.EphemeralUI) == 0 &&
		!c.Steering &&
		!c.Attachments
}

// Clone returns a deep copy of slice and pointer fields.
func (c ClientCapabilities) Clone() ClientCapabilities {
	out := c
	if c.GenUI != nil {
		cp := *c.GenUI
		cp.Libs = slices.Clone(c.GenUI.Libs)
		cp.Protocols = slices.Clone(c.GenUI.Protocols)
		cp.Canvas = slices.Clone(c.GenUI.Canvas)
		out.GenUI = &cp
	}
	out.EphemeralUI = slices.Clone(c.EphemeralUI)
	return out
}

// WithoutGenUI returns a copy with native GenUI disabled (e.g. for NoHistory turns).
func (c ClientCapabilities) WithoutGenUI() ClientCapabilities {
	out := c.Clone()
	out.GenUI = nil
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
		GenUI:     DefaultGenUI(),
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

// WebClientCapabilities mirrors the web hello including the sandboxed canvas runtime.
func WebClientCapabilities() ClientCapabilities {
	c := NativeClientCapabilities()
	c.GenUI.Protocols = []string{"genui/3", "mcp-apps/1.0"}
	return c
}

// TextOnlyCapabilities returns a minimal capability set suitable for simple
// text bridges or peer relays.
func TextOnlyCapabilities() ClientCapabilities {
	return ClientCapabilities{
		Approvals: ApprovalText,
	}
}

// SupportsGenUI checks a specific presentation against negotiated capabilities.
func (c ClientCapabilities) SupportsGenUI(kind, canvasKind string) bool {
	if c.GenUI == nil {
		return false
	}
	switch kind {
	case "card":
		return c.GenUI.Card
	case "canvas":
		return slices.Contains(c.GenUI.Canvas, canvasKind)
	}
	return false
}

func DefaultGenUI() *GenUIClientCap {
	return &GenUIClientCap{MCPApps: true, Protocols: []string{"genui/3", "a2ui/1.0", "mcp-apps/1.0"}, Libs: []string{"ui", "lucide", "chart", "katex", "mermaid", "d3"}, Card: true, InlineCanvas: true, SplitStage: true, Canvas: []string{"html", "svg", "mermaid"}}
}

func (c ClientCapabilities) A2UIOnly() bool {
	return c.GenUI != nil && slices.Contains(c.GenUI.Protocols, "a2ui/1.0") && !slices.Contains(c.GenUI.Protocols, "genui/3")
}
