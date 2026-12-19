// Package skills serves the GenUI manuals from the binary, scoped to one connection.
package skills

import (
	"embed"
	"slices"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/genui"
)

//go:embed genui-*/SKILL.md
var files embed.FS

func Names(g bus.GenUIClientCap) []string {
	var names []string
	if g.Card {
		names = append(names, genui.PackCharts, genui.PackWorkspace, genui.PackForms)
	}
	if len(g.Canvas) > 0 {
		names = append(names, "genui-canvas")
	}
	return names
}

func Read(g bus.GenUIClientCap, name string) (string, bool) {
	if !slices.Contains(Names(g), name) {
		return "", false
	}
	b, err := files.ReadFile(name + "/SKILL.md")
	if err != nil {
		return "", false
	}
	return string(b), true
}
