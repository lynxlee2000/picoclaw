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
	for _, want := range []string{"kinds=svg", "libs=[test-library]", "inline=true", "splitStage=false", "approval"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if !strings.Contains(Guidance(c, false, false), "v1 only") {
		t.Fatal("legacy client must avoid new components")
	}
	c.GenUI.Protocols = []string{"genui/2"}
	if strings.Contains(Guidance(c, false, false), "v1 only") {
		t.Fatal("negotiated v2 client should use the complete spec")
	}
}

func TestReferenceAndRecipes(t *testing.T) {
	if strings.Count(Baseline+genui.RenderCardDescription(), genui.ComponentReference()) != 1 {
		t.Fatal("expected one catalog")
	}
	for _, term := range []string{"Hero", "Gauge", "Comparison", "MediaList", "KeyValue", "ui.css", ".pico-grid"} {
		if !strings.Contains(Baseline, term) {
			t.Fatal(term)
		}
	}
}
