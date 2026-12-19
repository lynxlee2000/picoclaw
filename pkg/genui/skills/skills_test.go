package skills

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/genui/audit"
)

func TestSkillCardsMatchCatalog(t *testing.T) {
	g := *bus.DefaultGenUI()
	for _, name := range Names(g) {
		body, ok := Read(g, name)
		raw, err := files.ReadFile(name + "/SKILL.md")
		if !ok || err != nil || body != string(raw) || !strings.Contains(body, "name: "+name+"\n") {
			t.Fatal(name)
		}
		if name == "genui-canvas" {
			for _, rule := range []string{"render_canvas", "revise in place", "Never scrape session logs", "send_file", "explicitly requests an export"} {
				if !strings.Contains(body, rule) {
					t.Errorf("missing canvas rule %q", rule)
				}
			}
			continue
		}
		terms := map[string][]string{
			genui.PackCharts:    {"autoExtrema", "referenceLines", "yAxisRight", "coalesce"},
			genui.PackWorkspace: {"Split", "Tree", "Accordion", "Breadcrumbs", "Popover", "rowKey", "itemKey", "sparkline", "precision"},
			genui.PackForms:     {"RangeSlider", "Combobox", "TokenField", "Calendar", "NumberInput", "Rating", "ColorPicker", "ToggleGroup", "editable", "Code", "Diff"},
		}
		for _, term := range terms[name] {
			if !strings.Contains(body, term) || strings.Contains(genui.RenderCardDescription(), term) {
				t.Errorf("%s: wrong exposure for %s", name, term)
			}
		}
		parts := strings.Split(body, "```json")
		if len(parts) < 2 {
			t.Fatal(name)
		}
		for _, example := range parts[1:] {
			src, _, ok := strings.Cut(example, "```")
			var c genui.CardDoc
			if err := json.Unmarshal([]byte(src), &c); err != nil || !ok {
				t.Fatal(name, err)
			}
			if err := c.Validate(); err != nil {
				t.Fatal(name, err)
			}
			if f := audit.AuditCard(&c); len(f) > 0 {
				t.Fatal(name, f)
			}
		}
	}
}
