package prompt

import (
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/genui"
)

func TestNegotiatedGuidance(t *testing.T) {
	c := bus.ClientCapabilities{GenUI: &bus.GenUIClientCap{Card: true, Canvas: []string{"svg"}, Libs: []string{"test-library"}, InlineCanvas: true}}
	if strings.Contains(Baseline, "test-library") || Guidance(bus.ClientCapabilities{}, true, false) != "" {
		t.Fatal("unexpected capability disclosure")
	}
	got := Guidance(c, true, true)
	for _, want := range []string{
		"kinds=svg", "libs=[test-library]", "inline=true", "splitStage=false", "approval",
		"only for diagrams", "2D/3D", "render_card cannot express", "id + edits",
		"Never mirror or replace with write_file + send_file", "file export",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	got = Guidance(bus.NativeClientCapabilities(), false, false)
	for _, want := range []string{"Default to render_card", "dashboards", "explorers", "code/diff editors"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
}

func TestSlimPrompt(t *testing.T) {
	d := genui.RenderCardDescription()
	t.Logf("bytes: baseline=%d card=%d reference=%d", len(Baseline), len(d), len(genui.ComponentReference()))
	if len(d)*5 >= len(genui.ComponentReference())*2 || len(Baseline) > 350 {
		t.Fatal(len(d), len(Baseline))
	}
	for _, term := range []string{"Prefer native render_card", "Reserve render_canvas", "send_file only for explicit .html export requests", "read_genui_skill"} {
		if !strings.Contains(Baseline, term) {
			t.Error(term)
		}
	}
	for _, term := range []string{"Hero", "KeyValue", "Stack", "genui-*", "patch", "action"} {
		if !strings.Contains(d, term) {
			t.Error(term)
		}
	}
	for _, term := range []string{"referenceLines", "Gauge", "Comparison", "MediaList", "ui.css", ".pico-grid"} {
		if strings.Contains(Baseline+d, term) {
			t.Error(term)
		}
	}
	if BaselineFor(bus.TextOnlyCapabilities()) != "" {
		t.Fatal("text client received design system")
	}
}
