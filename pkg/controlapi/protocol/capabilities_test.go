package protocol

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/sipeed/picoclaw/pkg/a2ui"
)

func TestNegotiationIntersectsAndIsolatesCapabilities(t *testing.T) {
	c := NativeClientCapabilities()
	a := DefaultAgentCapabilities("test", false)
	a.Custom.LiveOutput = false
	a.Multimodal.Output = MultimodalClientCap{Audio: true}
	a.HumanInTheLoop.Approvals = false
	a.Custom.Steering = false
	n := NegotiateCapabilities(c, a)
	if n.Streaming || !n.Reasoning || n.ToolActivity.LiveOutput || !n.ToolActivity.Results || !n.HasA2UI() ||
		n.Approvals != ApprovalNone ||
		n.Steering ||
		n.Multimodal.Image ||
		!n.Multimodal.Audio {
		t.Fatal(n)
	}
	n.A2UI.V1.SupportedCatalogIDs[0] = "changed"
	n.EphemeralUI[0] = "changed"
	if c.A2UI.V1.SupportedCatalogIDs[0] != a2ui.BasicCatalog || c.EphemeralUI[0] == "changed" || !c.Streaming {
		t.Fatal("negotiation mutated client")
	}

	c.A2UI.V1.SupportedCatalogIDs = []string{"unknown"}
	if NegotiateCapabilities(c, a).HasA2UI() {
		t.Fatal("incompatible catalog accepted")
	}
	if n = NegotiateCapabilities(c, AgentCapabilities{}); n.HasStructuredActivity() || n.Steering || n.Attachments || n.Streaming {
		t.Fatal(n)
	}
}

func TestCatalogNegotiation(t *testing.T) {
	for _, id := range []string{a2ui.BasicCatalog, a2ui.MCPCatalog, a2ui.CustomCatalog, a2ui.LegacyCustomCatalog} {
		c := WebClientCapabilities()
		server := DefaultAgentCapabilities("test", true)
		if n := NegotiateCapabilities(c, server); !n.SupportsCatalog(a2ui.MCPCatalog) || !n.SupportsCatalog(a2ui.BasicCatalog) {
			t.Fatal(n)
		}
		server.Custom.A2UI.V1.SupportedCatalogIDs = []string{id}
		n := NegotiateCapabilities(c, server)
		if !slices.Equal(n.A2UI.V1.SupportedCatalogIDs, []string{id}) || len(c.A2UI.V1.SupportedCatalogIDs) != 4 {
			t.Fatal(n)
		}
		c.A2UI.V1.SupportedCatalogIDs = []string{"unknown"}
		if NegotiateCapabilities(c, server).HasA2UI() {
			t.Fatal("unnegotiated catalog")
		}
	}
}

func TestPublishedRendererCapabilitiesSchema(t *testing.T) {
	for _, client := range []ClientCapabilities{WebClientCapabilities(), NativeClientCapabilities()} {
		data, err := json.Marshal(client)
		if err != nil {
			t.Fatal(err)
		}
		var hello map[string]json.RawMessage
		if err = json.Unmarshal(data, &hello); err != nil {
			t.Fatal(err)
		}
		if err = a2ui.ValidateRenderer(hello["a2uiRendererCapabilities"]); err != nil {
			t.Fatal(err)
		}
	}
}
