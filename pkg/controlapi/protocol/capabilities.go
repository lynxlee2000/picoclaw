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

// AgentCapabilities mirrors the AG-UI AgentCapabilities discovery model so
// clients know what a Gateway supports before opening or driving a session.
type AgentCapabilities struct {
	ProtocolVersion string              `json:"protocol_version"`
	Identity        *AgentIdentityCap   `json:"identity,omitempty"`
	Transport       *AgentTransportCap  `json:"transport,omitempty"`
	Tools           *AgentToolsCap      `json:"tools,omitempty"`
	State           *AgentStateCap      `json:"state,omitempty"`
	Reasoning       *AgentReasoningCap  `json:"reasoning,omitempty"`
	Multimodal      *AgentMultimodalCap `json:"multimodal,omitempty"`
	MultiAgent      *AgentMultiAgentCap `json:"multi_agent,omitempty"`
	HumanInTheLoop  *AgentHITLCap       `json:"human_in_the_loop,omitempty"`
	GenUI           *AgentGenUICap      `json:"genui,omitempty"`
}

type AgentIdentityCap struct {
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
}

type AgentTransportCap struct {
	WebSocket      bool `json:"websocket"`
	Resumable      bool `json:"resumable"`
	Steering       bool `json:"steering"`
	IdempotentSend bool `json:"idempotent_send"`
}

type AgentToolsCap struct {
	Supported  bool `json:"supported"`
	LiveOutput bool `json:"live_output,omitempty"`
	Feedback   bool `json:"feedback,omitempty"`
}

type AgentStateCap struct {
	PersistentSessions bool `json:"persistent_sessions"`
	HistoryPagination  bool `json:"history_pagination"`
	Fork               bool `json:"fork"`
}

type AgentReasoningCap struct {
	Supported bool `json:"supported"`
	Streaming bool `json:"streaming"`
}

type AgentMultimodalCap struct {
	Input  []string `json:"input,omitempty"`
	Output []string `json:"output,omitempty"`
}

type AgentMultiAgentCap struct {
	Subagents bool `json:"subagents"`
}

type AgentHITLCap struct {
	Approvals     bool `json:"approvals"`
	Interrupts    bool `json:"interrupts"`
	ExactTurnStop bool `json:"exact_turn_stop"`
}

type AgentGenUICap = GenUIClientCap

// DefaultAgentCapabilities describes the capabilities offered by a PicoClaw Gateway.
func DefaultAgentCapabilities(version string, streaming bool) AgentCapabilities {
	return AgentCapabilities{
		ProtocolVersion: StreamProtocolVersion,
		Identity: &AgentIdentityCap{
			Name:    "picoclaw",
			Version: version,
		},
		Transport: &AgentTransportCap{
			WebSocket:      true,
			Resumable:      true,
			Steering:       true,
			IdempotentSend: true,
		},
		Tools: &AgentToolsCap{
			Supported:  true,
			LiveOutput: true,
			Feedback:   true,
		},
		State: &AgentStateCap{
			PersistentSessions: true,
			HistoryPagination:  true,
			Fork:               true,
		},
		Reasoning: &AgentReasoningCap{
			Supported: true,
			Streaming: streaming,
		},
		Multimodal: &AgentMultimodalCap{
			Input:  []string{"image", "audio", "file"},
			Output: []string{"image", "audio", "video", "file"},
		},
		MultiAgent: &AgentMultiAgentCap{
			Subagents: true,
		},
		HumanInTheLoop: &AgentHITLCap{
			Approvals:     true,
			Interrupts:    true,
			ExactTurnStop: true,
		},
		GenUI: bus.DefaultGenUI(),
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
		supports := func(kind string) bool { return slices.Contains(server.Multimodal.Output, kind) }
		out.Multimodal.Image = out.Multimodal.Image && supports("image")
		out.Multimodal.Audio = out.Multimodal.Audio && supports("audio")
		out.Multimodal.Video = out.Multimodal.Video && supports("video")
		out.Multimodal.File = out.Multimodal.File && supports("file")
		out.Attachments = out.Attachments && len(server.Multimodal.Input) > 0
	}
	out.Reasoning = out.Reasoning && server.Reasoning != nil && server.Reasoning.Supported
	out.Streaming = out.Streaming && server.Reasoning != nil && server.Reasoning.Streaming
	if server.Tools == nil || !server.Tools.Supported {
		out.ToolActivity = ToolActivityCap{}
	} else {
		out.ToolActivity.LiveOutput = out.ToolActivity.LiveOutput && server.Tools.LiveOutput
		out.ToolActivity.Feedback = out.ToolActivity.Feedback && server.Tools.Feedback
	}
	if server.HumanInTheLoop == nil || !server.HumanInTheLoop.Approvals {
		out.Approvals = ApprovalNone
	}
	if out.GenUI != nil {
		if server.GenUI == nil {
			out.GenUI = nil
		} else {
			out.GenUI.Card = out.GenUI.Card && server.GenUI.Card
			out.GenUI.Canvas = intersectStrings(out.GenUI.Canvas, server.GenUI.Canvas)
			g, s := out.GenUI, server.GenUI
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
	if server.Transport == nil || !server.Transport.Steering {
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
