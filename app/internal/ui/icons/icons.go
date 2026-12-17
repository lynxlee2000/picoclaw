// Package icons holds the app's outline glyphs.
package icons

import "github.com/egoist/mygo/ui"

func parse(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

var glyphs = map[string]*ui.SVG{
	"mic":          parse(`<rect x="9" y="2" width="6" height="13" rx="3"/><path d="M5 10v2a7 7 0 0 0 14 0v-2M12 19v3"/>`),
	"stop":         parse(`<rect x="5" y="5" width="14" height="14" rx="2" fill="currentColor"/>`),
	"quote":        parse(`<path d="M4 5h6v7a7 7 0 0 1-6 7v-2a5 5 0 0 0 4-5H4zM14 5h6v7a7 7 0 0 1-6 7v-2a5 5 0 0 0 4-5h-4z"/>`),
	"globe":        parse(`<circle cx="12" cy="12" r="9.5"/><ellipse cx="12" cy="12" rx="4.5" ry="9.5"/><path d="M3 9h18M3 15h18"/>`),
	"external":     parse(`<path d="M14 4h6v6m0-6L10 14m0-9H6a2 2 0 0 0-2 2v11a2 2 0 0 0 2 2h11a2 2 0 0 0 2-2v-4"/>`),
	"brain":        parse(`<path d="M12 6a3.5 3.5 0 0 0-7 0v.5a4 4 0 0 0-1.7 6.8A4.2 4.2 0 0 0 6 19.5a3.3 3.3 0 0 0 6-2V6a3.5 3.5 0 0 1 7 0v.5a4 4 0 0 1 1.7 6.8 4.2 4.2 0 0 1-2.7 6.2 3.3 3.3 0 0 1-6-2M5 6.5l2 .8m12-.8-2 .8m-5 2a4 4 0 0 1-4 4m4-4a4 4 0 0 0 4 4M6 19.5l.5-2m11.5 2-.5-2"/>`),
	"terminal":     parse(`<rect x="2" y="4" width="20" height="16" rx="3"/><path d="m6 9 3 3-3 3m6 0h5"/>`),
	"wrench":       parse(`<path d="M14 4a5.5 5.5 0 0 0-2 6L3.7 18.3a2 2 0 0 0 3 3L15 13a5.5 5.5 0 0 0 6-7l-3.5 3.5-3-3L18 3a5.5 5.5 0 0 0-4 1Z"/>`),
	"warning":      parse(`<circle cx="12" cy="12" r="9"/><path d="M12 7v6m0 4v-.2"/>`),
	"shield-clock": parse(`<path d="M12 2 3.5 5.5V11c0 5.1 3.4 8.8 8.5 11 5.1-2.2 8.5-5.9 8.5-11V5.5L12 2Z"/><path d="M12 7.5v4l2.7 1.7"/>`),
	"collapse":     parse(`<path d="m6 9 6 6 6-6"/>`),
	"copy":         parse(`<rect x="8" y="8" width="13" height="13" rx="2.5"/><path d="M15 5V4a1 1 0 0 0-1-1H5a2 2 0 0 0-2 2v9a1 1 0 0 0 1 1h1"/>`),
	"expand":       parse(`<path d="M14 4h6v6m0-6-7 7m-3 9H4v-6m0 6 7-7"/>`),
	"check":        parse(`<path d="m5 12 4.5 4.5L19 7"/>`),
	"clock":        parse(`<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>`),
	"chat":         parse(`<path d="M7.9 20A9 9 0 1 0 4 16.1L2 22Z"/>`),
	"feed":         parse(`<path d="M4 11a9 9 0 0 1 9 9"/><path d="M4 4a16 16 0 0 1 16 16"/><circle cx="5" cy="19" r="1"/>`),
	"grid":         parse(`<rect x="3" y="3" width="7" height="7" rx="3"/><rect x="14" y="3" width="7" height="7" rx="3"/><rect x="3" y="14" width="7" height="7" rx="3"/><rect x="14" y="14" width="7" height="7" rx="3"/>`),
	"menu":         parse(`<path d="M4 7h16"/><path d="M4 12h16"/><path d="M4 17h16"/>`),
	"panel":        parse(`<rect x="3" y="4" width="18" height="16" rx="4"/><path d="M15 4v16"/>`),
	"chev-r":       parse(`<path d="m9 18 6-6-6-6"/>`),
	"sun":          parse(`<circle cx="12" cy="12" r="4"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/>`),
	"moon":         parse(`<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/>`),
	"x":            parse(`<path d="M18 6 6 18"/><path d="m6 6 12 12"/>`),
	"paperclip":    parse(`<path d="m20.2 12.1-8.1 8.1a5 5 0 0 1-7.1-7.1l9.2-9.2a3.5 3.5 0 0 1 5 5l-9 9a2 2 0 0 1-2.8-2.8l8.1-8.1"/>`),
	"arrow-down":   parse(`<path d="M12 5v14m-6-6 6 6 6-6"/>`),
	"arrow-up":     parse(`<path d="M12 19V5m-6 6 6-6 6 6"/>`),
	"file":         parse(`<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><path d="M14 2v6h6M8 13h8m-8 4h6"/>`),
	"image":        parse(`<rect x="3" y="3" width="18" height="18" rx="3"/><circle cx="8.5" cy="8.5" r="1.5"/><path d="m21 15-5-5L5 21"/>`),
	"download":     parse(`<path d="M12 3v12m-5-5 5 5 5-5M5 20h14"/>`),
	"play":         parse(`<path d="M7 5.5v13l11-6.5Z" fill="currentColor"/>`),
	"pause":        parse(`<rect x="6" y="5" width="4" height="14" rx="1" fill="currentColor"/><rect x="14" y="5" width="4" height="14" rx="1" fill="currentColor"/>`),
	"volume":       parse(`<path d="M11 5 6 9H3v6h3l5 4V5Z"/><path d="M15.5 8.5a5 5 0 0 1 0 7M18.5 6a8.5 8.5 0 0 1 0 12"/>`),
	"chart-bar":    parse(`<path d="M4 20h16"/><rect x="5" y="12" width="3" height="8" rx="1"/><rect x="10.5" y="8" width="3" height="12" rx="1"/><rect x="16" y="4" width="3" height="16" rx="1"/>`),
	"code":         parse(`<path d="m16 18 6-6-6-6M8 6l-6 6 6 6"/>`),
	"eye":          parse(`<path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7-10-7-10-7Z"/><circle cx="12" cy="12" r="3"/>`),
	"refresh":      parse(`<path d="M21 12a9 9 0 1 1-2.64-6.36L21 8"/><path d="M21 3v5h-5"/>`),
	"undo":         parse(`<path d="M9 14 4 9l5-5"/><path d="M4 9h10.5a5.5 5.5 0 0 1 0 11H11"/>`),
	"redo":         parse(`<path d="m15 14 5-5-5-5"/><path d="M20 9H9.5a5.5 5.5 0 0 0 0 11H13"/>`),
}

func Draw(c *ui.Context, name string, size float32, color ui.Color) ui.Element {
	glyph := glyphs[name]
	if glyph == nil {
		glyph = glyphs["grid"]
	}
	return ui.Icon(c, glyph).Size(size, size).TextColor(color)
}

// Tool selects an outline glyph for a tool category. Unknown or plugin
// tools share the generic glyph.
func Tool(name string) string {
	switch name {
	case "exec":
		return "terminal"
	case "web_search", "web_fetch":
		return "globe"
	case "read_file", "write_file", "edit_file":
		return "file"
	default:
		return "wrench"
	}
}
