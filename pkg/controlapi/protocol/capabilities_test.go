package protocol

import "testing"

func TestNegotiationIntersectsAndIsolatesCapabilities(t *testing.T) {
	c := NativeClientCapabilities()
	a := DefaultAgentCapabilities("test", false)
	a.Tools.LiveOutput = false
	a.Multimodal.Output = []string{"audio"}
	a.HumanInTheLoop.Approvals = false
	a.Transport.Steering = false
	n := NegotiateCapabilities(c, a)
	if n.Streaming || !n.Reasoning || n.ToolActivity.LiveOutput || !n.ToolActivity.Results || !n.HasGenUI() || n.Approvals != ApprovalNone || n.Steering || n.Multimodal.Image || !n.Multimodal.Audio {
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
