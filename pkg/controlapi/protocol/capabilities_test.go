package protocol

import (
	"slices"
	"testing"
)

func TestNegotiationIntersectsAndIsolatesCapabilities(t *testing.T) {
	c := NativeClientCapabilities()
	a := DefaultAgentCapabilities("test", false)
	a.Custom.LiveOutput = false
	a.Multimodal.Output = MultimodalClientCap{Audio: true}
	a.HumanInTheLoop.Approvals = false
	a.Custom.Steering = false
	n := NegotiateCapabilities(c, a)
	if n.Streaming || !n.Reasoning || n.ToolActivity.LiveOutput || !n.ToolActivity.Results || !n.HasGenUI() ||
		n.Approvals != ApprovalNone ||
		n.Steering ||
		n.Multimodal.Image ||
		!n.Multimodal.Audio {
		t.Fatal(n)
	}
	n.GenUI.Canvas[0] = "changed"
	n.EphemeralUI[0] = "changed"
	if c.GenUI.Canvas[0] != "html" || c.EphemeralUI[0] == "changed" || !c.Streaming {
		t.Fatal("negotiation mutated client")
	}
	c.GenUI.Card = false
	c.GenUI.Canvas = []string{"unknown"}
	if NegotiateCapabilities(c, a).HasGenUI() {
		t.Fatal("incompatible catalog accepted")
	}
	if n = NegotiateCapabilities(c, AgentCapabilities{}); n.HasStructuredActivity() || n.Steering || n.Attachments || n.Streaming {
		t.Fatal(n)
	}
}

func TestGenUIExtensionsNegotiatedOnlyWhenSupported(t *testing.T) {
	if !WebClientCapabilities().HasGenUI() {
		t.Fatal("web renderer missing")
	}
	c := NativeClientCapabilities()
	c.GenUI.Libs = []string{"chart", "d3"}
	c.GenUI.Protocols = []string{"genui/3"}
	c.GenUI.InlineCanvas, c.GenUI.SplitStage, c.GenUI.MCPApps = true, true, true
	a := DefaultAgentCapabilities("test", true)
	a.Custom.GenUI.Libs = []string{"chart"}
	a.Custom.GenUI.Protocols = []string{"genui/3"}
	a.Custom.GenUI.MCPApps = false
	a.Custom.GenUI.SplitStage = false
	g := NegotiateCapabilities(c, a).GenUI
	if len(g.Libs) != 1 || g.Libs[0] != "chart" || len(g.Protocols) != 1 || !g.InlineCanvas || g.SplitStage || g.MCPApps {
		t.Fatal(g)
	}
	g.Libs[0] = "changed"
	if c.GenUI.Libs[0] != "chart" {
		t.Fatal("mutated caller")
	}
}

func TestAppsRequireHTMLAndMutualProtocol(t *testing.T) {
	for _, mode := range []string{"native", "svg", "missing", "disabled", "server"} {
		c, s := NativeClientCapabilities(), DefaultAgentCapabilities("", true)
		switch mode {
		case "svg":
			c.GenUI.Canvas = []string{"svg"}
		case "missing":
			c.GenUI.Protocols = []string{"genui/3"}
		case "disabled":
			c.GenUI.MCPApps = false
		case "server":
			s.Custom.GenUI.MCPApps = false
		}
		g := NegotiateCapabilities(c, s).GenUI
		if g.MCPApps != (mode == "native") || slices.Contains(g.Protocols, "mcp-apps/1.0") != g.MCPApps {
			t.Fatal(mode, g)
		}
	}
}
