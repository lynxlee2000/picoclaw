package a2ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

func parseGlyph(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

var catalogIcons = map[string]*ui.SVG{
	"flight":      parseGlyph(`<path d="M12 2c1 0 1.5 1.3 1.5 3v4l8 5v2l-8-2.5v5l2.5 2V22l-4-1-4 1v-1.5l2.5-2v-5L2.5 16v-2l8-5V5c0-1.7.5-3 1.5-3Z"/>`),
	"restaurant":  parseGlyph(`<path d="M4 3v5a3 3 0 0 0 6 0V3M7 3v18m12 0V3c-3 1-4 5-4 10h4"/>`),
	"hotel":       parseGlyph(`<circle cx="7" cy="10" r="2.5"/><path d="M2 5v15m20 0v-7c0-3-2-5-5-5h-5v6M2 14h20"/>`),
	"train":       parseGlyph(`<rect x="5" y="2" width="14" height="16" rx="4"/><path d="M5 11h14M5 6h14M12 6v5m-4 4h.5m7 0h.5M9 18l-4 4m10-4 4 4"/>`),
	"thumbUp":     parseGlyph(`<path d="M3 10h4v11H3zM7 11l5-6V2c3 0 4 2 3 5l-.5 2H20a2 2 0 0 1 2 2.5l-2 8A2 2 0 0 1 18 21H7"/>`),
	"lightbulb":   parseGlyph(`<path d="M9 17c0-3-4-4-4-8a7 7 0 0 1 14 0c0 4-4 5-4 8H9Zm0 3h6m-5 2h4"/>`),
	"schedule":    parseGlyph(`<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>`),
	"playCircle":  parseGlyph(`<circle cx="12" cy="12" r="9"/><path d="M10 8.5v7l6-3.5z"/>`),
	"personAdd":   parseGlyph(`<circle cx="9" cy="8" r="4"/><path d="M2 21v-2a5 5 0 0 1 5-5h4a5 5 0 0 1 5 5v2M19 6v6m-3-3h6"/>`),
	"checkCircle": parseGlyph(`<circle cx="12" cy="12" r="9"/><path d="m8 12 3 3 5-6"/>`),
	"podcasts":    parseGlyph(`<circle cx="12" cy="10" r="2"/><path d="M6 17a9 9 0 1 1 12 0M8.5 14a5.2 5.2 0 1 1 7 0M10 16q2-2 4 0l-1 6h-2z"/>`),
	"trendingUp":  parseGlyph(`<path d="m2 18 7-7 4 4 9-10M15 5h7v7"/>`),
	"mountain":    parseGlyph(`<path d="M2 20 9 5l4 8 3-5 6 12ZM6 12l3 1 2-2"/>`),
	"route":       parseGlyph(`<circle cx="5" cy="6" r="3"/><circle cx="19" cy="18" r="3"/><path d="M8 6h10a3 3 0 0 1 0 6H6a3 3 0 0 0 0 6h10"/>`),
	"headphones":  parseGlyph(`<path d="M3 15v-3a9 9 0 0 1 18 0v3M3 14h4v7H5a2 2 0 0 1-2-2zm18 0h-4v7h2a2 2 0 0 0 2-2z"/>`),

	"accountCircle":    parseGlyph(`<circle cx="12" cy="12" r="9"/><circle cx="12" cy="10" r="3"/><path d="M7 18.5a6 6 0 0 1 10 0"/>`),
	"add":              parseGlyph(`<path d="M12 5v14"/><path d="M5 12h14"/>`),
	"arrowBack":        parseGlyph(`<path d="m15 18-6-6 6-6"/>`),
	"arrowForward":     parseGlyph(`<path d="m9 18 6-6-6-6"/>`),
	"attachFile":       parseGlyph(`<path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48"/>`),
	"calendarToday":    parseGlyph(`<rect x="3" y="4" width="18" height="18" rx="2"/><path d="M16 2v4"/><path d="M8 2v4"/><path d="M3 10h18"/>`),
	"call":             parseGlyph(`<path d="M22 16.92v3a2 2 0 0 1-2.18 2 19.79 19.79 0 0 1-8.63-3.07 19.5 19.5 0 0 1-6-6A19.79 19.79 0 0 1 2.12 4.18 2 2 0 0 1 4.11 2h3a2 2 0 0 1 2 1.72c.13.96.36 1.9.7 2.81a2 2 0 0 1-.45 2.11L8.09 9.91a16 16 0 0 0 6 6l1.27-1.27a2 2 0 0 1 2.11-.45c.91.34 1.85.57 2.81.7A2 2 0 0 1 22 16.92z"/>`),
	"camera":           parseGlyph(`<path d="M14.5 4h-5L7 7H4a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V9a2 2 0 0 0-2-2h-3l-2.5-3z"/><circle cx="12" cy="13" r="3"/>`),
	"check":            parseGlyph(`<path d="M20 6 9 17l-5-5"/>`),
	"close":            parseGlyph(`<path d="M18 6 6 18"/><path d="m6 6 12 12"/>`),
	"delete":           parseGlyph(`<path d="M3 6h18"/><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6"/><path d="M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"/>`),
	"download":         parseGlyph(`<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 10 5 5 5-5"/><path d="M12 15V3"/>`),
	"edit":             parseGlyph(`<path d="M17 3a2.85 2.83 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5Z"/>`),
	"error":            parseGlyph(`<circle cx="12" cy="12" r="10"/><path d="M12 8v4"/><path d="M12 16h.01"/>`),
	"event":            parseGlyph(`<rect x="3" y="4" width="18" height="18" rx="2"/><path d="M16 2v4"/><path d="M8 2v4"/><path d="M3 10h18"/><path d="M8 14h.01"/><path d="M12 14h.01"/>`),
	"fastForward":      parseGlyph(`<path d="M3 5l9 7-9 7zM12 5l9 7-9 7z"/>`),
	"favorite":         parseGlyph(`<path d="M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.3 1.5 4.05 3 5.5l7 7Z"/>`),
	"favoriteOff":      parseGlyph(`<path d="M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.3 1.5 4.05 3 5.5l7 7Z"/><path d="m2 2 20 20"/>`),
	"folder":           parseGlyph(`<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>`),
	"help":             parseGlyph(`<circle cx="12" cy="12" r="10"/><path d="M9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3"/><path d="M12 17h.01"/>`),
	"home":             parseGlyph(`<path d="m3 9 9-7 9 7v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/><path d="M9 22V12h6v10"/>`),
	"info":             parseGlyph(`<circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/>`),
	"locationOn":       parseGlyph(`<path d="M20 10c0 6-8 12-8 12s-8-6-8-12a8 8 0 0 1 16 0Z"/><circle cx="12" cy="10" r="3"/>`),
	"lock":             parseGlyph(`<rect x="3" y="11" width="18" height="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/>`),
	"lockOpen":         parseGlyph(`<rect x="3" y="11" width="18" height="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 9.9-1"/>`),
	"mail":             parseGlyph(`<rect x="2" y="4" width="20" height="16" rx="2"/><path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7"/>`),
	"menu":             parseGlyph(`<path d="M4 6h16"/><path d="M4 12h16"/><path d="M4 18h16"/>`),
	"moreHoriz":        parseGlyph(`<circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/><circle cx="5" cy="12" r="1"/>`),
	"moreVert":         parseGlyph(`<circle cx="12" cy="12" r="1"/><circle cx="12" cy="5" r="1"/><circle cx="12" cy="19" r="1"/>`),
	"notifications":    parseGlyph(`<path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9"/><path d="M10.3 21a1.94 1.94 0 0 0 3.4 0"/>`),
	"notificationsOff": parseGlyph(`<path d="M8.7 3A6 6 0 0 1 18 8a21.3 21.3 0 0 0 .6 5"/><path d="M17 17H3s3-2 3-9a4.67 4.67 0 0 1 .3-1.7"/><path d="M10.3 21a1.94 1.94 0 0 0 3.4 0"/><path d="m2 2 20 20"/>`),
	"pause":            parseGlyph(`<rect x="6" y="4" width="4" height="16"/><rect x="14" y="4" width="4" height="16"/>`),
	"payment":          parseGlyph(`<rect x="2" y="5" width="20" height="14" rx="2"/><path d="M2 10h20"/>`),
	"person":           parseGlyph(`<path d="M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2"/><circle cx="12" cy="7" r="4"/>`),
	"phone":            parseGlyph(`<rect x="5" y="2" width="14" height="20" rx="2"/><path d="M12 18h.01"/>`),
	"photo":            parseGlyph(`<rect x="3" y="3" width="18" height="18" rx="2"/><circle cx="9" cy="9" r="2"/><path d="m21 15-3.086-3.086a2 2 0 0 0-2.828 0L6 21"/>`),
	"play":             parseGlyph(`<polygon points="6 3 20 12 6 21 6 3"/>`),
	"print":            parseGlyph(`<path d="M6 18H4a2 2 0 0 1-2-2v-5a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v5a2 2 0 0 1-2 2h-2"/><path d="M6 9V3h12v6"/><rect x="6" y="14" width="12" height="8"/>`),
	"refresh":          parseGlyph(`<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/>`),
	"rewind":           parseGlyph(`<path d="M21 5l-9 7 9 7zM12 5l-9 7 9 7z"/>`),
	"search":           parseGlyph(`<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>`),
	"send":             parseGlyph(`<path d="m22 2-7 20-4-9-9-4Z"/><path d="M22 2 11 13"/>`),
	"settings":         parseGlyph(`<circle cx="12" cy="12" r="3"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/>`),
	"share":            parseGlyph(`<circle cx="18" cy="5" r="3"/><circle cx="6" cy="12" r="3"/><circle cx="18" cy="19" r="3"/><path d="m8.59 13.51 6.83 3.98"/><path d="m15.41 6.51-6.82 3.98"/>`),
	"shoppingCart":     parseGlyph(`<circle cx="8" cy="21" r="1"/><circle cx="19" cy="21" r="1"/><path d="M2.05 2.05h2l2.66 12.42a2 2 0 0 0 2 1.58h9.78a2 2 0 0 0 1.95-1.57l1.65-7.43H5.12"/>`),
	"skipNext":         parseGlyph(`<path d="M5 5l11 7-11 7zM19 5v14"/>`),
	"skipPrevious":     parseGlyph(`<path d="M19 5L8 12l11 7zM5 5v14"/>`),
	"star":             parseGlyph(`<polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"/>`),
	"starHalf":         parseGlyph(`<path d="M12 2l3.1 6.3 6.9 1-5 4.9 1.2 6.8L12 17.8 5.8 21 7 14.2 2 9.3l6.9-1zM12 2v15.8"/>`),
	"starOff":          parseGlyph(`<path d="M10.5 5 12 2l3.1 6.3 6.9 1-4 3.9M6.8 8.6 2 9.3l5 4.9L5.8 21l6.2-3.2 6.2 3.2-.4-2.6M3 3l18 18"/>`),
	"stop":             parseGlyph(`<path d="M5 5h14v14H5z"/>`),
	"upload":           parseGlyph(`<path d="M3 16v3a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-3M12 16V3m-5 5 5-5 5 5"/>`),
	"visibility":       parseGlyph(`<path d="M2 12s3-7 10-7 10 7 10 7-3 7-10 7-10-7-10-7Z"/><circle cx="12" cy="12" r="3"/>`),
	"visibilityOff":    parseGlyph(`<path d="M9.88 9.88a3 3 0 1 0 4.24 4.24"/><path d="M10.73 5.08A10.43 10.43 0 0 1 12 5c7 0 10 7 10 7a13.16 13.16 0 0 1-1.67 2.68"/><path d="M6.61 6.61A13.526 13.526 0 0 0 2 12s3 7 10 7a9.74 9.74 0 0 0 5.39-1.61"/><path d="m2 2 20 20"/>`),
	"volumeDown":       parseGlyph(`<path d="M3 9h4l5-4v14l-5-4H3zM16 8a6 6 0 0 1 0 8"/>`),
	"volumeMute":       parseGlyph(`<path d="M4 9h4l6-5v16l-6-5H4z"/>`),
	"volumeOff":        parseGlyph(`<path d="M2 9h4l5-4v14l-5-4H2zM16 9l6 6m0-6-6 6"/>`),
	"volumeUp":         parseGlyph(`<path d="M2 9h4l5-4v14l-5-4H2zM15 8a6 6 0 0 1 0 8M18 4a10 10 0 0 1 0 16"/>`),
	"warning":          parseGlyph(`<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3Z"/><path d="M12 9v4"/><path d="M12 17h.01"/>`),
}

// Material icon names often arrive in snake_case even on camelCase
// surfaces. Normalize only known names, never user-provided SVG paths.
func iconKey(name string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '_', '-', ' ':
			return -1
		}
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, name)
}

var iconNames = func() map[string]string {
	names := map[string]string{
		"taskalt": "checkCircle", "accesstime": "schedule", "timer": "schedule",
		"clock": "schedule", "podcast": "podcasts", "playarrow": "play", "group": "person",
		"airplanemodeactive": "flight", "airplane": "flight", "directionsrailway": "train", "bed": "hotel", "dining": "restaurant",
		"landscape": "mountain", "terrain": "mountain", "directionsbike": "route",
		"sunny": "sun", "wbsunny": "sun", "partlycloudyday": "partlyCloudy",
		"cloudy": "cloud", "rainy": "rain", "thunderstorm": "storm", "snowy": "snow",
		"air": "wind", "windy": "wind", "darkmode": "night", "clearnight": "night",
	}
	for name := range catalogIcons {
		names[iconKey(name)] = name
	}
	for name := range weatherGlyphs {
		names[iconKey(name)] = name
	}
	return names
}()

func iconName(name string) string {
	if len(name) > 64 {
		return ""
	}
	return iconNames[iconKey(name)]
}

func lookupCatalogIcon(name string) *ui.SVG {
	if g := catalogIcons[name]; g != nil {
		return g
	}
	return catalogIcons[iconName(name)]
}
