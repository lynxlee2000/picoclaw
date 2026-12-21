package protocol

import (
	"slices"

	"github.com/sipeed/picoclaw/pkg/bus"
)

// Client capability types are shared directly with pkg/bus so the gateway
// core, channel projectors, and native client share one canonical definition.
type (
	ApprovalMode        = bus.ApprovalMode
	ToolActivityCap     = bus.ToolActivityCap
	GenUIClientCap      = bus.GenUIClientCap
	MultimodalClientCap = bus.MultimodalClientCap
	ClientCapabilities  = bus.ClientCapabilities
)

const (
	ApprovalNone        = bus.ApprovalNone
	ApprovalText        = bus.ApprovalText
	ApprovalInteractive = bus.ApprovalInteractive

	EphemeralContextUsage    = bus.EphemeralContextUsage
	EphemeralCompaction      = bus.EphemeralCompaction
	EphemeralModelFailover   = bus.EphemeralModelFailover
	EphemeralSessionActivity = bus.EphemeralSessionActivity
)

// NativeClientCapabilities returns the full native PicoBot client capability set.
func NativeClientCapabilities() ClientCapabilities {
	return bus.NativeClientCapabilities()
}

// WebClientCapabilities returns the standard Web UI client capability set.
func WebClientCapabilities() ClientCapabilities {
	return bus.WebClientCapabilities()
}

// AgentCapabilities uses AG-UI discovery names. Pico-specific features
// belong in custom, separate from the WebSocket handshake version.
type AgentCapabilities struct {
	Identity       *AgentIdentityCap   `json:"identity,omitempty"`
	Transport      *AgentTransportCap  `json:"transport,omitempty"`
	Tools          *AgentToolsCap      `json:"tools,omitempty"`
	State          *AgentStateCap      `json:"state,omitempty"`
	Reasoning      *AgentReasoningCap  `json:"reasoning,omitempty"`
	Multimodal     *AgentMultimodalCap `json:"multimodal,omitempty"`
	MultiAgent     *AgentMultiAgentCap `json:"multiAgent,omitempty"`
	HumanInTheLoop *AgentHITLCap       `json:"humanInTheLoop,omitempty"`
	Custom         AgentExtensions     `json:"custom,omitzero"`
}

type AgentIdentityCap struct {
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
}

type AgentTransportCap struct {
	WebSocket bool `json:"websocket"`
	Streaming bool `json:"streaming"`
	Resumable bool `json:"resumable"`
}

type AgentToolsCap struct {
	Supported      bool `json:"supported"`
	ClientProvided bool `json:"clientProvided"`
}

type AgentStateCap struct {
	PersistentState bool `json:"persistentState"`
}

type AgentReasoningCap struct {
	Supported bool `json:"supported"`
	Streaming bool `json:"streaming"`
}

type AgentMultimodalCap struct {
	Input  MultimodalClientCap `json:"input"`
	Output MultimodalClientCap `json:"output"`
}

type AgentMultiAgentCap struct {
	Supported  bool `json:"supported"`
	Delegation bool `json:"delegation"`
}

type AgentHITLCap struct {
	Approvals  bool `json:"approvals"`
	Interrupts bool `json:"interrupts"`
}

type AgentExtensions struct {
	Steering          bool            `json:"steering,omitempty"`
	IdempotentSend    bool            `json:"idempotentSend,omitempty"`
	LiveOutput        bool            `json:"liveOutput,omitempty"`
	ToolFeedback      bool            `json:"toolFeedback,omitempty"`
	HistoryPagination bool            `json:"historyPagination,omitempty"`
	Fork              bool            `json:"fork,omitempty"`
	ExactTurnStop     bool            `json:"exactTurnStop,omitempty"`
	GenUI             *GenUIClientCap `json:"genui,omitempty"`
}

func DefaultAgentCapabilities(version string, streaming bool) AgentCapabilities {
	return AgentCapabilities{
		Identity:  &AgentIdentityCap{Name: "picoclaw", Version: version},
		Transport: &AgentTransportCap{WebSocket: true, Streaming: streaming, Resumable: true},
		Tools:     &AgentToolsCap{Supported: true},
		State:     &AgentStateCap{PersistentState: true},
		Reasoning: &AgentReasoningCap{Supported: true, Streaming: streaming},
		Multimodal: &AgentMultimodalCap{
			Input:  MultimodalClientCap{Image: true, Audio: true, File: true},
			Output: MultimodalClientCap{Image: true, Audio: true, Video: true, File: true},
		},
		MultiAgent:     &AgentMultiAgentCap{Supported: true, Delegation: true},
		HumanInTheLoop: &AgentHITLCap{Approvals: true},
		Custom: AgentExtensions{
			Steering: true, IdempotentSend: true, LiveOutput: true, ToolFeedback: true,
			HistoryPagination: true, Fork: true, ExactTurnStop: true, GenUI: bus.DefaultGenUI(),
		},
	}
}

// NegotiateCapabilities intersects a client's declared capabilities with the
// Gateway's active capabilities.
func NegotiateCapabilities(client ClientCapabilities, server AgentCapabilities) ClientCapabilities {
	out := client.Clone()
	if server.Multimodal == nil {
		out.Multimodal = MultimodalClientCap{}
		out.Attachments = false
	} else {
		outputs := server.Multimodal.Output
		out.Multimodal.Image = out.Multimodal.Image && outputs.Image
		out.Multimodal.Audio = out.Multimodal.Audio && outputs.Audio
		out.Multimodal.Video = out.Multimodal.Video && outputs.Video
		out.Multimodal.File = out.Multimodal.File && outputs.File
		out.Attachments = out.Attachments && server.Multimodal.Input != (MultimodalClientCap{})
	}
	out.Reasoning = out.Reasoning && server.Reasoning != nil && server.Reasoning.Supported
	out.Streaming = out.Streaming && server.Transport != nil && server.Transport.Streaming
	if server.Tools == nil || !server.Tools.Supported {
		out.ToolActivity = ToolActivityCap{}
	} else {
		out.ToolActivity.LiveOutput = out.ToolActivity.LiveOutput && server.Custom.LiveOutput
		out.ToolActivity.Feedback = out.ToolActivity.Feedback && server.Custom.ToolFeedback
	}
	if server.HumanInTheLoop == nil || !server.HumanInTheLoop.Approvals {
		out.Approvals = ApprovalNone
	}
	if out.GenUI != nil {
		if server.Custom.GenUI == nil {
			out.GenUI = nil
		} else {
			out.GenUI.Card = out.GenUI.Card && server.Custom.GenUI.Card
			out.GenUI.Canvas = intersectStrings(out.GenUI.Canvas, server.Custom.GenUI.Canvas)
			g, s := out.GenUI, server.Custom.GenUI
			g.Protocols = intersectStrings(g.Protocols, s.Protocols)
			if out.A2UIOnly() {
				g.Card = s.Card
				g.Canvas = nil
			}
			g.InlineCanvas = len(g.Canvas) > 0 && g.InlineCanvas && s.InlineCanvas
			g.SplitStage = len(g.Canvas) > 0 && g.SplitStage && s.SplitStage
			g.MCPApps = slices.Contains(g.Canvas, "html") && g.MCPApps && s.MCPApps && slices.Contains(g.Protocols, "mcp-apps/1.0")
			if !g.MCPApps {
				g.Protocols = slices.DeleteFunc(g.Protocols, func(v string) bool { return v == "mcp-apps/1.0" })
			}
			g.Libs = intersectStrings(g.Libs, s.Libs)
			if len(g.Canvas) == 0 {
				g.Libs = nil
			}
			if !out.HasGenUI() {
				out.GenUI = nil
			}
		}
	}
	if server.Transport == nil || !server.Custom.Steering {
		out.Steering = false
	}
	return out
}

func intersectStrings(a, b []string) []string {
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(a), len(b)))
	for _, v := range a {
		if slices.Contains(b, v) && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}
