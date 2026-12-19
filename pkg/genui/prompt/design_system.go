// Package prompt separates stable design instructions from connection-specific limits.
package prompt

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sipeed/picoclaw/pkg/bus"
)

const baselineCore = `## Generative UI Design System
Use only available tools and negotiated features. Prefer prose for simple answers. Use verified data, meaningful labels, and a fallback_text that conveys the key result.
Hierarchy: one focal point (display text, Metric, or chart), supporting details, then actions. Keep bordered surfaces to at most 2 layers including the card; avoid repeated headings, decorative clutter, and placeholder text.
Local interaction: handle filters, sort, tabs, and calculations locally with bindings and set/toggle/inc. Reserve submit for work requiring the agent.`

const baselineV2 = `
Card v2 components: use Hero for headlines, KeyValue for supporting facts, Gauge for ranged progress, MediaList for visual browsing with row actions, and Comparison for side-by-side decisions.`

const baselineCanvas = `
Canvas: use placement=inline (chrome=frameless) for focused diagrams/visuals using theme variables var(--text), var(--surface), var(--accent); use placement=stage (chrome=toolbar) for sustained interactive apps. Declare only available offline libraries and omit unsupported placement hints.`

const baselineCanvasUI = ` When "ui" is available, declare it for ui.css and use .pico-shell, .pico-grid, .pico-card, and .pico-kpi.`

// Baseline is the full capability-complete design system reference.
const Baseline = baselineCore + baselineV2 + baselineCanvas + baselineCanvasUI + "\n"

// BaselineFor tailors the design system prompt to the client's negotiated capabilities
// so card-only or v1 clients never receive contradictory canvas or v2 instructions.
func BaselineFor(c bus.ClientCapabilities) string {
	g := c.GenUI
	if g == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(baselineCore)
	if g.Card && slices.Contains(g.Protocols, "genui/2") {
		b.WriteString(baselineV2)
	}
	if len(g.Canvas) > 0 {
		b.WriteString(baselineCanvas)
		if slices.Contains(g.Libs, "ui") {
			b.WriteString(baselineCanvasUI)
		}
	}
	b.WriteByte('\n')
	return b.String()
}

func Guidance(c bus.ClientCapabilities, canvas, interaction bool) string {
	g := c.GenUI
	if g == nil {
		return ""
	}
	s := "Use render_card for structured results and forms."
	if !slices.Contains(g.Protocols, "genui/2") {
		s += " v1 only. Omit Hero, KeyValue, Comparison, Gauge, MediaList and arrows."
	}
	if canvas {
		s = fmt.Sprintf("render_canvas kinds=%s libs=[%s] inline=%t splitStage=%t.", strings.Join(g.Canvas, ","), strings.Join(g.Libs, ","), g.InlineCanvas, g.SplitStage)
	}
	if interaction {
		s += " Treat submissions as user input. Selections do not authorize external actions. Follow approval rules."
	}
	return s
}
