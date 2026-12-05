// Package icons holds minimal 1.75px outline SVG glyphs for the app shell.
package icons

import "github.com/egoist/mygo/ui"

func parse(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

var glyphs = map[string]*ui.SVG{
	"chat":   parse(`<path d="M7.9 20A9 9 0 1 0 4 16.1L2 22Z"/>`),
	"feed":   parse(`<path d="M4 11a9 9 0 0 1 9 9"/><path d="M4 4a16 16 0 0 1 16 16"/><circle cx="5" cy="19" r="1"/>`),
	"grid":   parse(`<rect x="3" y="3" width="7" height="7" rx="3"/><rect x="14" y="3" width="7" height="7" rx="3"/><rect x="3" y="14" width="7" height="7" rx="3"/><rect x="14" y="14" width="7" height="7" rx="3"/>`),
	"menu":   parse(`<path d="M4 7h16"/><path d="M4 12h16"/><path d="M4 17h16"/>`),
	"panel":  parse(`<rect x="3" y="4" width="18" height="16" rx="4"/><path d="M15 4v16"/>`),
	"chev-r": parse(`<path d="m9 18 6-6-6-6"/>`),
	"sun":    parse(`<circle cx="12" cy="12" r="4"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/>`),
	"moon":   parse(`<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/>`),
	"x":      parse(`<path d="M18 6 6 18"/><path d="m6 6 12 12"/>`),
}

func Draw(c *ui.Context, name string, size float32, color ui.Color) ui.Element {
	glyph := glyphs[name]
	if glyph == nil {
		glyph = glyphs["grid"]
	}
	return ui.Icon(c, glyph).Size(size, size).TextColor(color)
}
