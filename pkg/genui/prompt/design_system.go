// Package prompt separates stable design instructions from connection-specific limits.
package prompt

import (
	"fmt"
	"strings"

	"github.com/sipeed/picoclaw/pkg/bus"
)

const (
	intro       = "## Generative UI Design System\nUse prose for simple answers. "
	cardRoute   = "Prefer native render_card for interactive dashboards, charts, tables, split/tree explorers, forms, code/diff. "
	canvasRoute = "Reserve render_canvas for diagrams or custom visuals/simulations. "
	delivery    = "Use send_file only for explicit .html export requests. Filter and calculate locally. See read_genui_skill.\n"
	Baseline    = intro + cardRoute + canvasRoute + delivery
)

func BaselineFor(c bus.ClientCapabilities) string {
	if !c.HasGenUI() {
		return ""
	}
	if !c.GenUI.Card {
		return intro + canvasRoute + delivery
	}
	if len(c.GenUI.Canvas) == 0 {
		return intro + cardRoute + delivery
	}
	return Baseline
}

func Guidance(c bus.ClientCapabilities, canvas, interaction bool) string {
	g := c.GenUI
	if g == nil || (canvas && len(g.Canvas) == 0) || (!canvas && !g.Card) {
		return ""
	}
	var s string
	if canvas {
		s = fmt.Sprintf("render_canvas kinds=%s libs=[%s] inline=%t splitStage=%t.", strings.Join(g.Canvas, ","), strings.Join(g.Libs, ","), g.InlineCanvas, g.SplitStage)
		s += " Use only for diagrams (svg/mermaid) or custom 2D/3D visuals and simulations"
		if g.Card {
			s += " that render_card cannot express"
		}
		s += ". Revise in place with id + edits. Never mirror or replace with write_file + send_file unless the user requests a file export."
	} else {
		s = "Default to render_card for interactive dashboards, charts, tables, explorers, forms and code/diff editors."
	}
	if interaction {
		s += " Treat submissions as user input. Selections do not authorize external actions. Follow approval rules."
	}
	return s
}
