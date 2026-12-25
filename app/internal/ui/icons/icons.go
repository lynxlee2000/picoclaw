// Package icons holds the app's outline glyphs.
package icons

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

func parse(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

func Known(name string) bool {
	_, ok := glyphBodies[name]
	return ok
}

var (
	glyphMu     sync.RWMutex
	glyphCache  = map[string]*ui.SVG{}
	glyphBodies = map[string]string{
		"sliders":  `<path d="M3 6h4m4 0h10M3 18h10m4 0h4M9 4a2 2 0 1 0 0 4 2 2 0 1 0 0-4M15 16a2 2 0 1 0 0 4 2 2 0 1 0 0-4M3 12h18"/>`,
		"messages": `<path d="M4 19l1-4a9 8 0 1 1 4 4z M8 10h8m-8 4h5"/>`,
		"cube":     `<path d="M12 2l9 5v10l-9 5-9-5V7zM3 7l9 5 9-5m-9 5v10"/>`,
		"server":   `<path d="M3 4h18v6H3zM3 14h18v6H3zM6 7h1m-1 10h1"/>`,
		"plug":     `<path d="M6 4v5m6-5v5M3 9h12v2a6 6 0 0 1-12 0zM9 17v1a3 3 0 0 0 6 0v-2a3 3 0 0 1 3-3h3"/>`,
		"monitor":    `<path d="M3 4h18v13H3zM8 21h8m-4-4v4"/>`,
		"laptop":     `<rect x="4" y="5" width="16" height="11" rx="2"/><path d="M2 19h20"/>`,
		"smartphone": `<rect x="6" y="2.5" width="12" height="19" rx="2.5"/><path d="M10.5 18h3"/>`,
		"devices":    `<path d="M3 6a2 2 0 0 1 2-2h11a2 2 0 0 1 2 2v2M2 16h10"/><rect x="14" y="10" width="8" height="11" rx="1.8"/><path d="M17.5 18.5h1M4 6v10"/>`,
		"wifi":       `<path d="M5 12.55a11 11 0 0 1 14.08 0M1.42 9a16 16 0 0 1 21.16 0M8.53 16.11a6 6 0 0 1 6.95 0M12 20h.01"/>`,
		"log-out":    `<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4M16 17l5-5-5-5M21 12H9"/>`,
		"qrcode":     `<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><path d="M14 14h3v3h-3zM20 14v3M14 20h6M20 20h.1"/>`,
		"palette":  `<path d="M21 11c0 5-7 1-7 5 0 2 3 5-2 5a9 9 0 1 1 9-10zM7 12h.1M9 8h.1M14 7h.1M17 10h.1"/>`,

		"chev-down":    `<path d="M6 9l6 6 6-6"/>`,
		"book":         `<path d="M12 6Q7 3 2 5v15q5-2 10 1 5-3 10-1V5q-5-2-10 1zm0 0v15"/>`,
		"folder":       `<path d="M2 7V5h8l2 3h10v12H2z"/>`,
		"weather":      `<path d="M8 19h10a4 4 0 1 0-1-8 6 6 0 1 0-9 8M3 3l2 2M10 1v2M1 10h2"/>`,
		"branch":       `<path d="M6 3v12m12-6q0 7-9 8M9 18a3 3 0 1 1-6 0 3 3 0 1 1 6 0M21 6a3 3 0 1 1-6 0 3 3 0 1 1 6 0"/>`,
		"more":         `<path d="M4 12h.5m7.25 0h.5m7.25 0h.5M4 11a1 1 0 1 0 .1 0M12 11a1 1 0 1 0 .1 0M20 11a1 1 0 1 0 .1 0"/>`,
		"trash":        `<path d="M3 6h18M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7m4-7v7"/>`,
		"plus":         `<path d="M12 5v14M5 12h14"/>`,
		"compose":      `<path d="M12 4H6a3 3 0 0 0-3 3v11a3 3 0 0 0 3 3h11a3 3 0 0 0 3-3v-6M9 15l1-4L18 3a2 2 0 0 1 3 3l-8 8Z"/>`,
		"cloud":        `<path d="M6 19a4 4 0 0 1-1-8 7 7 0 0 1 14-1 4.5 4.5 0 0 1-1 9Z"/>`,
		"rain":         `<path d="M6 14a4 4 0 0 1 0-8 6 6 0 0 1 11 1 4 4 0 0 1 1 8M8 17l-2 4m7-5-2 4m7-3-2 4"/>`,
		"wind":         `<path d="M3 8h11a3 3 0 1 0-3-3M2 12h17a2 2 0 1 0-2-2M4 16h9a3 3 0 1 1-3 3"/>`,
		"snow":         `<path d="M12 2v20M3 7l18 10M3 17 21 7M9 4l3 3 3-3M9 20l3-3 3 3"/>`,
		"droplet":      `<path d="M12 2Q5 11 5 15a7 7 0 0 0 14 0Q19 11 12 2Z"/>`,
		"thermometer":  `<path d="M9 14V5a3 3 0 0 1 6 0v9a5 5 0 1 1-6 0M12 10v8"/>`,
		"trend-up":     `<path d="M2 18l7-7 4 4 9-10m-7 0h7v7"/>`,
		"trend-down":   `<path d="M2 6l7 7 4-4 9 10m-7 0h7v-7"/>`,
		"alert":        `<path d="M12 3 2 21h20ZM12 9v5m0 3v.2"/>`,
		"info":         `<path d="M12 3a9 9 0 1 1-.01 0M12 11v6m0-10v.3"/>`,
		"calendar":     `<path d="M3 6h18v15H3ZM7 3v5m10-5v5M3 11h18M7 15h3"/>`,
		"map-pin":      `<path d="M12 22Q4 14 4 10a8 8 0 1 1 16 0q0 4-8 12ZM12 7a3 3 0 1 1-.01 0"/>`,
		"plane":        `<path d="M2 14l8-5 1-6q1-2 2 0l1 6 8 5v2l-8-2-1 5 3 2H8l3-2-1-5-8 2Z"/>`,
		"hotel":        `<path d="M5 21V3h14v18M2 21h20M9 7h1m4 0h1M9 11h1m4 0h1m-5 10v-6h4v6"/>`,
		"shopping-bag": `<path d="M5 7h14l2 14H3ZM9 10V5a3 3 0 0 1 6 0v5"/>`,
		"star":         `<path d="M12 2l3 7 7 .5-5.5 5 1.5 7-6-4-6 4 1.5-7-5.5-5L9 9Z"/>`,
		"star-filled":  `<path d="M12 2l3 7 7 .5-5.5 5 1.5 7-6-4-6 4 1.5-7-5.5-5L9 9Z" fill="currentColor"/>`,
		"flame":        `<path d="M12 2Q23 13 18 19a8 8 0 0 1-13-9l3 2q4-4 4-10Z"/>`,
		"bolt":         `<path d="M14 2 4 14h7l-1 8 10-13h-7Z"/>`,
		"shield":       `<path d="M12 2 3 6q0 12 9 16 9-4 9-16ZM8 12l3 3 5-6"/>`,
		"shield-off":   `<path d="M12 2 3 6q0 12 9 16 9-4 9-16Z"/><path d="M4 4l16 16"/>`,
		"sparkle":      `<path d="M10 4Q11 12 19 13 11 14 10 22 9 14 1 13 9 12 10 4ZM19 2v6m-3-3h6"/>`,
		"chart":        `<path d="M3 3v18h18M7 16l4-6 4 3 6-8"/>`,
		"link":         `<path d="M9 15l6-6M7 11l-3 3a5 5 0 0 0 7 7l3-3M10 6l3-3a5 5 0 0 1 7 7l-3 3"/>`,
		"heart":        `<path d="M12 21 4 13C-2 6 7 0 12 7c5-7 14-1 8 6Z"/>`,
		"bookmark":     `<path d="M6 3h12v18l-6-4-6 4Z"/>`,
		"cart":         `<path d="M2 4h3l3 12h11l3-9H6M9 20h.5m8 0h.5"/>`,
		"wallet":       `<path d="M3 6l15-4v5M3 7h18v13H3ZM21 12h-6v4h6"/>`,
		"credit-card":  `<path d="M2 5h20v14H2ZM2 10h20M6 15h4"/>`,
		"tag":          `<path d="M3 3h9l10 10-9 9L3 12ZM8 8h.5"/>`,
		"package":      `<path d="M12 2 3 7v10l9 5 9-5V7ZM3 7l9 5 9-5m-9 5v10M8 5l9 5"/>`,
		"car":          `<path d="M3 17v-6l3-6h12l3 6v6ZM3 11h18M6 14h2m8 0h2M5 17v3m14-3v3"/>`,
		"train":        `<path d="M5 3h14v14H5ZM5 11h14M12 3v8M9 17l-4 5m10-5 4 5M8 14h.5m7 0h.5"/>`,
		"compass":      `<path d="M12 2a10 10 0 1 1-.01 0M16 8l-2 6-6 2 2-6Z"/>`,
		"navigation":   `<path d="M2 11 22 2 13 22l-2-9Z"/>`,
		"arrow-left":   `<path d="M21 12H3l7-7m-7 7 7 7"/>`,
		"arrow-right":  `<path d="M3 12h18l-7-7m7 7-7 7"/>`,
		"search":       `<path d="M10 3a7 7 0 1 1-.01 0M15 15l6 6"/>`,
		"filter":       `<path d="M3 4h18l-7 8v7l-4 2v-9Z"/>`,
		"activity":     `<path d="M2 12h5l3-9 4 18 3-9h5"/>`,
		"battery":      `<path d="M2 6h17v12H2ZM22 10v4M6 10v4m4-4v4"/>`,
		"target":       `<path d="M12 2a10 10 0 1 1-.01 0M12 7a5 5 0 1 1-.01 0M12 12h.1"/>`,
		"pie":          `<path d="M10 3a9 9 0 1 0 11 11H10ZM14 2v8h8a9 9 0 0 0-8-8Z"/>`,
		"lock":         `<path d="M5 10h14v11H5ZM8 10V6a4 4 0 0 1 8 0v4M12 14v3"/>`,
		"user":         `<path d="M12 3a4 4 0 1 1-.01 0M4 21a8 7 0 0 1 16 0"/>`,
		"bell":         `<path d="M4 17h16l-2-4V9a6 6 0 0 0-12 0v4ZM10 20q2 3 4 0"/>`,
		"flag":         `<path d="M5 22V3q4-2 8 0t7 0v10q-4 2-7 0t-8 0"/>`,
		"coffee":       `<path d="M3 8h14v7a6 5 0 0 1-6 5H9a6 5 0 0 1-6-5ZM17 9h2a3 3 0 0 1 0 6h-2M7 2v3m6-3v3"/>`,

		"mic":          `<rect x="9" y="2" width="6" height="13" rx="3"/><path d="M5 10v2a7 7 0 0 0 14 0v-2M12 19v3"/>`,
		"stop":         `<rect x="5" y="5" width="14" height="14" rx="2" fill="currentColor"/>`,
		"quote":        `<path d="M4 5h6v7a7 7 0 0 1-6 7v-2a5 5 0 0 0 4-5H4zM14 5h6v7a7 7 0 0 1-6 7v-2a5 5 0 0 0 4-5h-4z"/>`,
		"globe":        `<circle cx="12" cy="12" r="9.5"/><ellipse cx="12" cy="12" rx="4.5" ry="9.5"/><path d="M3 9h18M3 15h18"/>`,
		"external":     `<path d="M14 4h6v6m0-6L10 14m0-9H6a2 2 0 0 0-2 2v11a2 2 0 0 0 2 2h11a2 2 0 0 0 2-2v-4"/>`,
		"brain":        `<path d="M12 6a3.5 3.5 0 0 0-7 0v.5a4 4 0 0 0-1.7 6.8A4.2 4.2 0 0 0 6 19.5a3.3 3.3 0 0 0 6-2V6a3.5 3.5 0 0 1 7 0v.5a4 4 0 0 1 1.7 6.8 4.2 4.2 0 0 1-2.7 6.2 3.3 3.3 0 0 1-6-2M5 6.5l2 .8m12-.8-2 .8m-5 2a4 4 0 0 1-4 4m4-4a4 4 0 0 0 4 4M6 19.5l.5-2m11.5 2-.5-2"/>`,
		"terminal":     `<rect x="2" y="4" width="20" height="16" rx="3"/><path d="m6 9 3 3-3 3m6 0h5"/>`,
		"wrench":       `<path d="M14 4a5.5 5.5 0 0 0-2 6L3.7 18.3a2 2 0 0 0 3 3L15 13a5.5 5.5 0 0 0 6-7l-3.5 3.5-3-3L18 3a5.5 5.5 0 0 0-4 1Z"/>`,
		"warning":      `<circle cx="12" cy="12" r="9"/><path d="M12 7v6m0 4v-.2"/>`,
		"shield-clock": `<path d="M12 2 3.5 5.5V11c0 5.1 3.4 8.8 8.5 11 5.1-2.2 8.5-5.9 8.5-11V5.5L12 2Z"/><path d="M12 7.5v4l2.7 1.7"/>`,
		"collapse":     `<path d="m6 9 6 6 6-6"/>`,
		"copy":         `<rect x="8" y="8" width="13" height="13" rx="2.5"/><path d="M15 5V4a1 1 0 0 0-1-1H5a2 2 0 0 0-2 2v9a1 1 0 0 0 1 1h1"/>`,
		"expand":       `<path d="M14 4h6v6m0-6-7 7m-3 9H4v-6m0 6 7-7"/>`,
		"check":        `<path d="m5 12 4.5 4.5L19 7"/>`,
		"clock":        `<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>`,
		"chat":         `<path d="M7.9 20A9 9 0 1 0 4 16.1L2 22Z"/>`,
		"feed":         `<path d="M4 11a9 9 0 0 1 9 9"/><path d="M4 4a16 16 0 0 1 16 16"/><circle cx="5" cy="19" r="1"/>`,
		"grid":         `<rect x="3" y="3" width="7" height="7" rx="3"/><rect x="14" y="3" width="7" height="7" rx="3"/><rect x="3" y="14" width="7" height="7" rx="3"/><rect x="14" y="14" width="7" height="7" rx="3"/>`,
		"menu":         `<path d="M4 7h16"/><path d="M4 12h16"/><path d="M4 17h16"/>`,
		"panel":        `<rect x="3" y="4" width="18" height="16" rx="4"/><path d="M15 4v16"/>`,
		"sidebar-left": `<rect x="3" y="4" width="18" height="16" rx="3"/><path d="M9 4v16M5.75 8.5h.5M5.75 11.5h.5M5.75 14.5h.5"/>`,
		"chev-l":       `<path d="m15 18-6-6 6-6"/>`,
		"chev-r":       `<path d="m9 18 6-6-6-6"/>`,
		"sun":          `<circle cx="12" cy="12" r="4"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/>`,
		"moon":         `<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/>`,
		"x":            `<path d="M18 6 6 18"/><path d="m6 6 12 12"/>`,
		"paperclip":    `<path d="m20.2 12.1-8.1 8.1a5 5 0 0 1-7.1-7.1l9.2-9.2a3.5 3.5 0 0 1 5 5l-9 9a2 2 0 0 1-2.8-2.8l8.1-8.1"/>`,
		"arrow-down":   `<path d="M12 5v14m-6-6 6 6 6-6"/>`,
		"arrow-up":     `<path d="M12 19V5m-6 6 6-6 6 6"/>`,
		"file":         `<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><path d="M14 2v6h6M8 13h8m-8 4h6"/>`,
		"image":        `<rect x="3" y="3" width="18" height="18" rx="3"/><circle cx="8.5" cy="8.5" r="1.5"/><path d="m21 15-5-5L5 21"/>`,
		"video":        `<rect x="2.5" y="5" width="13.5" height="14" rx="2.5"/><path d="m16 10 5.5-3.2v10.4L16 14"/>`,
		"download":     `<path d="M12 3v12m-5-5 5 5 5-5M5 20h14"/>`,
		"play":         `<path d="M7 5.5v13l11-6.5Z" fill="currentColor"/>`,
		"pause":        `<rect x="6" y="5" width="4" height="14" rx="1" fill="currentColor"/><rect x="14" y="5" width="4" height="14" rx="1" fill="currentColor"/>`,
		"volume":       `<path d="M11 5 6 9H3v6h3l5 4V5Z"/><path d="M15.5 8.5a5 5 0 0 1 0 7M18.5 6a8.5 8.5 0 0 1 0 12"/>`,
		"volume-off":   `<path d="M11 5 6 9H3v6h3l5 4V5Z"/><path d="m22 9-6 6m0-6 6 6"/>`,
		"chart-bar":    `<path d="M4 20h16"/><rect x="5" y="12" width="3" height="8" rx="1"/><rect x="10.5" y="8" width="3" height="12" rx="1"/><rect x="16" y="4" width="3" height="16" rx="1"/>`,
		"code":         `<path d="m16 18 6-6-6-6M8 6l-6 6 6 6"/>`,
		"eye-off":      `<path d="M3 3l18 18M10 5a10 10 0 0 1 12 7 16 16 0 0 1-3 4M6 6a16 16 0 0 0-4 6s3.5 7 10 7a10 10 0 0 0 5-1M9 9a4 4 0 0 0 6 6"/>`,
		"eye":          `<path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7-10-7-10-7Z"/><circle cx="12" cy="12" r="3"/>`,
		"refresh":      `<path d="M21 12a9 9 0 1 1-2.64-6.36L21 8"/><path d="M21 3v5h-5"/>`,
		"undo":         `<path d="M9 14 4 9l5-5"/><path d="M4 9h10.5a5.5 5.5 0 0 1 0 11H11"/>`,
		"redo":         `<path d="m15 14 5-5-5-5"/><path d="M20 9H9.5a5.5 5.5 0 0 0 0 11H13"/>`,
		"settings":     `<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.01a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.01a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1Z"/>`,
	}
)

func lookup(name string) *ui.SVG {
	if _, ok := glyphBodies[name]; !ok {
		name = "grid"
	}
	glyphMu.RLock()
	svg := glyphCache[name]
	glyphMu.RUnlock()
	if svg != nil {
		return svg
	}
	glyphMu.Lock()
	defer glyphMu.Unlock()
	if svg = glyphCache[name]; svg != nil {
		return svg
	}
	svg = parse(glyphBodies[name])
	glyphCache[name] = svg
	return svg
}

func SVG(name string) *ui.SVG { return lookup(name) }

func Draw(c *ui.Context, name string, size float32, color ui.Color) ui.Element {
	return ui.Icon(c, lookup(name)).Size(size, size).TextColor(color)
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
