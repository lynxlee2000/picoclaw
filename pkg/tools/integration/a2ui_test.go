package integrationtools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

func TestA2UIToolGuidance(t *testing.T) {
	tool := NewA2UITool(nil)
	if tool.ClientGuidance(bus.TextOnlyCapabilities(), false) != "" || tool.RequiredCapabilities(bus.TextOnlyCapabilities()) {
		t.Fatal("advertised to text client")
	}
	c := bus.NativeClientCapabilities()
	guidance := tool.ClientGuidance(c, true)
	for _, word := range []string{"createSurface", "TextField", "@path", "@catalogId", "untrusted", "MCP", "Chart", "Diff", "Table"} {
		if !strings.Contains(guidance, word) {
			t.Errorf("missing %q", word)
		}
	}
	c.A2UI.V1.SupportedCatalogIDs = []string{a2ui.BasicCatalog}
	if strings.Contains(tool.ClientGuidance(c, false), a2ui.CustomCatalog) {
		t.Fatal("leaked custom catalog")
	}
}

func TestA2UIToolCommitsOnlyWholeValidMessages(t *testing.T) {
	var view a2ui.State
	var calls int
	tool := NewA2UITool(func(_ context.Context, p bus.Presentation, text string) error {
		d := p.(*a2ui.Delivery)
		out := transcript.Output{Messages: d.Messages, Fallback: text}
		next, _, err := out.Apply(view)
		if err == nil {
			view = next
			calls++
		}
		return err
	})
	ctx := WithPresentation(t.Context(), bus.NativeClientCapabilities(), nil)
	publish := func(summary string, raw ...string) bool {
		msgs := make([]json.RawMessage, len(raw))
		for i, m := range raw {
			msgs[i] = json.RawMessage(m)
		}
		r := tool.Execute(ctx, map[string]any{"text": summary, "messages": msgs})
		if !r.IsError && !r.Silent {
			t.Fatal("duplicate model reply")
		}
		return !r.IsError
	}
	create := fmt.Sprintf(`{"version":"1.0","createSurface":{"surfaceId":"weather","catalogId":%q,"components":[{"id":"root","component":"Text","text":{"@path":"/label"}}],"dataModel":{"label":"cloudy"}}}`, a2ui.BasicCatalog)
	if publish("", create) || publish("invalid", strings.Replace(create, "1.0", "0.9", 1)) || publish("bad", strings.Replace(create, "Text", "UnknownType", 1)) || calls != 0 {
		t.Fatal("invalid arguments published")
	}
	if !publish("initial", create) || calls != 1 {
		t.Fatal("failed to create")
	}
	update := `{"version":"1.0","updateDataModel":{"surfaceId":"weather","path":"/label","value":"clear"}}`
	invalid := `{"version":"1.0","updateComponents":{"surfaceId":"weather","components":[{"id":"root","component":"Column","children":["root"]}]}}`
	if publish("rollback", update, invalid) || view.Surfaces[0].DataModel()["label"] != "cloudy" || calls != 1 {
		t.Fatal("partial update committed")
	}
	if !publish("updated", update) || view.Surfaces[0].DataModel()["label"] != "clear" || view.Surfaces[0].Fallback != "updated" {
		t.Fatal("missing data update")
	}
	if !publish("changed", `{"version":"1.0","updateComponents":{"surfaceId":"weather","components":[{"id":"root","component":"Divider"}]}}`) || view.Surfaces[0].Components()[0]["component"] != "Divider" {
		t.Fatal("missing component update")
	}
	if !publish("removed", `{"version":"1.0","deleteSurface":{"surfaceId":"weather"}}`) || len(view.Surfaces) != 0 || calls != 4 {
		t.Fatal("not removed")
	}
}

func TestMCPAgentCatalogLimitsAdvertisedCapabilities(t *testing.T) {
	ctx := WithPresentation(t.Context(), bus.NativeClientCapabilities(), nil)
	result := (CatalogTool{}).Execute(ctx, map[string]any{"catalogId": a2ui.MCPCatalog})
	if result.IsError || !json.Valid([]byte(result.ForLLM)) {
		t.Fatal(result.ForLLM)
	}
	for _, key := range []string{"permissions", "allowedFunctions", "callMcpTool", "functions"} {
		if strings.Contains(result.ForLLM, key) {
			t.Fatal("advertised unsupported MCP capability", key)
		}
	}
	for _, key := range []string{"trusted registered MCP tool", "McpApp", "/shared", "data", "allowedTools", "csp", "htmlContent"} {
		if !strings.Contains(result.ForLLM, key) {
			t.Fatal("missing host contract", key)
		}
	}
	if !strings.Contains(string(a2ui.CatalogSchema(a2ui.MCPCatalog)), "allowedFunctions") {
		t.Fatal("renderer schema was changed")
	}
}

func TestCatalogComponentDocs(t *testing.T) {
	ctx := WithPresentation(t.Context(), bus.NativeClientCapabilities(), nil)
	args := map[string]any{"catalogId": a2ui.CustomCatalog, "components": []any{"Graphic", "Code", "Tree"}}
	result := (CatalogTool{}).Execute(ctx, args)
	if result.IsError || !json.Valid([]byte(result.ForLLM)) {
		t.Fatal(result.ForLLM)
	}
	for _, key := range []string{"GraphicElement", "GraphicAttribute", "TreeNode", "examples", `"tag":"rect"`, `"code"`} {
		if !strings.Contains(result.ForLLM, key) {
			t.Error("missing", key)
		}
	}
	if strings.Contains(result.ForLLM, "Chart") {
		t.Fatal("included unrelated definitions")
	}
	args["components"] = []any{"Unknown"}
	if !(CatalogTool{}).Execute(ctx, args).IsError {
		t.Fatal("unknown component")
	}
}

func TestCustomCatalogNegotiation(t *testing.T) {
	caps := bus.NativeClientCapabilities()
	tool := NewA2UITool(nil)
	if guidance := tool.ClientGuidance(caps, false); !strings.Contains(guidance, a2ui.CustomCatalog) || strings.Contains(guidance, a2ui.LegacyCustomCatalog) {
		t.Fatal("expected only current custom catalog in new prompts")
	}
	caps.A2UI.V1.SupportedCatalogIDs = []string{a2ui.BasicCatalog, a2ui.LegacyCustomCatalog}
	if guidance := tool.ClientGuidance(caps, false); !strings.Contains(guidance, a2ui.LegacyCustomCatalog) || strings.Contains(guidance, a2ui.CustomCatalog) {
		t.Fatal("legacy-only renderer did not get v1")
	}
	ctx := WithPresentation(t.Context(), caps, nil)
	if !(CatalogTool{}).Execute(ctx, map[string]any{"catalogId": a2ui.CustomCatalog, "components": []string{"Graphic"}}).IsError {
		t.Fatal("unexpected v2 for v1 renderer")
	}
}
