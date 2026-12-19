package integrationtools

import (
	"context"
	"strings"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/genui/skills"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
)

// GenUISkillTool keeps connection-specific manuals out of the cached filesystem catalog.
type GenUISkillTool struct{ Card, Canvas bool }

func (GenUISkillTool) Name() string        { return "read_genui_skill" }
func (GenUISkillTool) Description() string { return "Read one available GenUI skill by name." }
func (GenUISkillTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}}, "required": []string{"name"}, "additionalProperties": false}
}

func (t GenUISkillTool) scope(g bus.GenUIClientCap) bus.GenUIClientCap {
	g.Card = g.Card && t.Card
	if !t.Canvas {
		g.Canvas = nil
	}
	return g
}

func (t GenUISkillTool) RequiredCapabilities(c bus.ClientCapabilities) bool {
	return c.HasGenUI() && len(skills.Names(t.scope(*c.GenUI))) > 0
}

func (t GenUISkillTool) ClientGuidance(c bus.ClientCapabilities, _ bool) string {
	if !c.HasGenUI() {
		return ""
	}
	g := t.scope(*c.GenUI)
	names := skills.Names(g)
	if len(names) == 0 {
		return ""
	}
	hints := map[string]string{
		genui.PackCharts:    "dashboards, charts",
		genui.PackWorkspace: "split/tree explorers, tables",
		genui.PackForms:     "controls, bindings, code/diff editors",
		"genui-canvas":      "diagrams, simulations",
	}
	for i, name := range names {
		names[i] += " (" + hints[name] + ")"
	}
	return "read_genui_skill(name): " + strings.Join(names, "; ")
}

func (t GenUISkillTool) Execute(ctx context.Context, args map[string]any) *toolshared.ToolResult {
	p, _ := ctx.Value(presentationKey{}).(presentation)
	name, _ := args["name"].(string)
	body, ok := skills.Read(t.scope(p.caps), name)
	if !ok || len(args) != 1 {
		return toolshared.ErrorResult("Unavailable GenUI skill")
	}
	return toolshared.SilentResult(body)
}
