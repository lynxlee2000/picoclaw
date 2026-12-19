package audit

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/genui/assets"
	"golang.org/x/net/html"
)

const jsStrings = `"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|\x60(?:[^\x60\\]|\\.)*\x60`

var (
	external = regexp.MustCompile(`(?i)^(?:(?:https?|wss?):)?//[^/\s"']`)
	// Consume comments and unrelated strings before looking for URL arguments.
	jsLoad = regexp.MustCompile(`(?is)//[^\n]*|/\*.*?\*/|(?:` +
		`\b(?:fetch|WebSocket|EventSource|import|importScripts|Worker|Request|sendBeacon)\s*\(\s*|` +
		`\b(?:import|from)\s+|\.open\s*\(\s*["'][a-z]+["']\s*,\s*|` +
		`\.(?:src|href|poster|action)\s*=\s*|\.setAttribute\s*\(\s*["'](?:src|href|poster|action)["']\s*,\s*` +
		`)["'\x60]([^"'\x60]*)["'\x60]|` + jsStrings)
	jsNonCode      = regexp.MustCompile(`(?s)//[^\r\n]*|/\*.*?(?:\*/|$)|` + jsStrings)
	sendAction     = regexp.MustCompile(`\bsendAction\s*(?:\?\.)?\s*\(`)
	themeChange    = regexp.MustCompile(`\bpicoclaw\s*\??\.\s*onThemeChange\s*(?:\?\.)?\s*\(`)
	hostTheme      = regexp.MustCompile(`\bpicoclaw\s*\??\.\s*theme\b`)
	themeUse       = regexp.MustCompile(`\b(?:if|switch)\s*\(|\.(?:dark|style|classList|dataset)\b|\?|[!=]==?`)
	cssLoad        = regexp.MustCompile(`(?is)/\*.*?\*/|(?:\burl\s*\(\s*|@import\s+(?:url\s*\(\s*)?)["']?([^\s"')]+)|"[^"]*"|'[^']*'`)
	cssComment     = regexp.MustCompile(`(?s)/\*.*?(?:\*/|$)`)
	viewportHeight = regexp.MustCompile(`(?i)(?:^|[;{])\s*(?:min-|max-)?height\s*:[^;{}]*[0-9.]+[dsl]?vh\b`)
	background     = regexp.MustCompile(`(?:^|;)\s*(?:(?i:background(?:-color)?)|--bg)\s*:\s*([^;{}]+)`)
	rootCustomVar  = regexp.MustCompile(`(?:^|;)\s*(--[a-zA-Z0-9_-]+)\s*:\s*([^;{}]+)`)
	varRef         = regexp.MustCompile(`var\(\s*(--[a-zA-Z0-9_-]+)(?:\s*,[^)]*)?\)`)
	darkOnlyScheme = regexp.MustCompile(`(?i)(?:^|;)\s*color-scheme\s*:\s*dark\s*(?:;|$)`)
	colorLiteral   = regexp.MustCompile(`#[a-f0-9]{3}(?:[a-f0-9]{3}(?:[a-f0-9]{2})?)?\b|\b(?:black|white)\b|\b(?:rgba?|hsla?)\([^()]*\)`)
	rootRule       = regexp.MustCompile(`(?i)(?:^|[{},])\s*(?:html|body|:root)\s*(?:,[^{}]*)?\{([^}]*)`)
	prefersDark    = regexp.MustCompile(`(?i)prefers-color-scheme\s*:\s*dark\b`)
	prefersLight   = regexp.MustCompile(`(?i)prefers-color-scheme\s*:\s*light\b`)
	lightSelector  = regexp.MustCompile(`(?i)(?:data-theme\s*=\s*["']?|\.)light\b`)
	darkSelector   = regexp.MustCompile(`(?i)(?:data-theme\s*=\s*["']?|\.)dark\b`)
	write          = regexp.MustCompile(`(?i)\bdocument\s*\.\s*write(?:ln)?\s*\(`)
)

var assetsByID = func() map[string][]string {
	out := map[string][]string{}
	for _, f := range assets.Manifest() {
		out[f.ID] = append(out[f.ID], f.Name)
	}
	return out
}()

var assetIDByFile = func() map[string]string {
	out := map[string]string{}
	for _, f := range assets.Manifest() {
		out[f.Name] = f.ID
	}
	return out
}()

// Estimate brightness on a 0–1 scale. Ignore transparent and unsupported colors.
func brightness(color string) float64 {
	switch color {
	case "black":
		return 0
	case "white":
		return 1
	}
	var rgb [3]float64
	if hex, ok := strings.CutPrefix(color, "#"); ok {
		if len(hex) == 8 {
			if a, err := strconv.ParseUint(hex[6:], 16, 8); err != nil || a < 0x40 {
				return -1
			}
		}
		width := len(hex) / 3
		for i := range rgb {
			v, _ := strconv.ParseUint(hex[i*width:(i+1)*width], 16, 8)
			if width == 1 {
				v *= 17
			}
			rgb[i] = float64(v) / 255
		}
	} else {
		_, args, _ := strings.Cut(color, "(")
		parts := strings.FieldsFunc(args, func(r rune) bool { return strings.ContainsRune(", /)\t\r\n", r) })
		if len(parts) != 3 && len(parts) != 4 {
			return -1
		}
		if len(parts) == 4 {
			raw, pct := strings.CutSuffix(parts[3], "%")
			alpha, err := strconv.ParseFloat(raw, 64)
			if err != nil {
				return -1
			}
			if pct {
				alpha /= 100
			}
			if alpha < 0.25 {
				return -1
			}
		}
		for i := range rgb {
			value, percent := strings.CutSuffix(parts[i], "%")
			v, err := strconv.ParseFloat(strings.TrimSuffix(value, "deg"), 64)
			if err != nil {
				return -1
			}
			rgb[i] = v / 255
			if percent {
				rgb[i] = v / 100
			}
		}
		if strings.HasPrefix(color, "hsl") {
			return rgb[2]
		}
	}
	return .299*rgb[0] + .587*rgb[1] + .114*rgb[2]
}

func AuditCanvas(doc *genui.CanvasDoc, availableLibs []string) []Finding {
	if doc == nil {
		return nil
	}
	var out []Finding
	seen := map[string]bool{}
	fail := func(code, msg, hint string) {
		if !seen[msg] {
			out = append(out, Finding{code, SeverityError, msg, hint})
			seen[msg] = true
		}
	}
	checkLib := func(name string) {
		if !slices.Contains(availableLibs, name) {
			fail("CANVAS_UNDECLARED_LIB", "Unsupported library "+name, "Remove the library and use self-contained HTML or SVG.")
		} else if !slices.Contains(doc.Libs, name) {
			fail("CANVAS_UNDECLARED_LIB", "Undeclared library "+name, "Add "+name+" to libs.")
		}
	}
	for _, name := range doc.Libs {
		checkLib(name)
	}
	source := doc.Source
	unfinished := todo.MatchString(source)
	if doc.Kind == genui.CanvasMermaid {
		if unfinished {
			out = append(out, placeholder())
		}
		return out
	}
	checkURL := func(url string) {
		url = strings.TrimSpace(url)
		if url == "/_pico/ui.css" {
			checkLib("ui")
		}
		if file, ok := strings.CutPrefix(url, "/_pico/lib/"); ok {
			file, _, _ = strings.Cut(file, "?")
			file, _, _ = strings.Cut(file, "#")
			name, _, _ := strings.Cut(file, ".")
			if id, ok := assetIDByFile[file]; ok {
				name = id
			}
			if files, builtin := assetsByID[name]; builtin && !slices.Contains(files, file) {
				fail("CANVAS_UNDECLARED_LIB", "Invalid library path", "Declare the library in libs and let the runtime inject it.")
			} else {
				checkLib(name)
			}
		}
		if !external.MatchString(url) {
			return
		}
		hint := "Use inline assets and system fonts. Network and CDN requests are blocked."
		for _, name := range []string{"chart", "lucide", "d3", "katex", "mermaid"} {
			if strings.Contains(strings.ToLower(url), name) {
				files := assetsByID[name]
				file := ""
				if len(files) > 0 {
					file = files[len(files)-1]
				}
				if strings.Contains(url, ".css") {
					for _, candidate := range files {
						if strings.HasSuffix(candidate, ".css") {
							file = candidate
							break
						}
					}
				}
				hint = fmt.Sprintf("If available, add %q to libs and use /_pico/lib/%s. Otherwise use inline SVG.", name, file)
				break
			}
		}
		fail("CANVAS_EXTERNAL_URL", "External URL blocked offline", hint)
	}
	scan := func(re *regexp.Regexp, body string) {
		for _, m := range re.FindAllStringSubmatch(body, -1) {
			if m[1] != "" {
				checkURL(m[1])
			}
		}
	}
	isHTML := doc.Kind == "" || doc.Kind == genui.CanvasHTML
	var white, dark, adapts, supportsDark, supportsLight, viewport, sends bool
	rootVars := map[string]string{}
	scanJS := func(js string) {
		scan(jsLoad, js)
		if isHTML {
			code := jsNonCode.ReplaceAllString(js, " ")
			sends = sends || sendAction.MatchString(code)
			adapts = adapts || themeChange.MatchString(code) || (hostTheme.MatchString(code) && themeUse.MatchString(code))
		}
	}
	collectRootVars := func(css string) {
		for _, m := range rootCustomVar.FindAllStringSubmatch(css, -1) {
			rootVars[strings.ToLower(m[1])] = strings.TrimSpace(m[2])
		}
	}
	checkRoot := func(css string) {
		if darkOnlyScheme.MatchString(css) {
			dark = true
		}
		for _, m := range background.FindAllStringSubmatch(css, -1) {
			value := strings.ToLower(m[1])
			if strings.Contains(value, "light-dark(") {
				continue
			}
			if strings.Contains(value, "var(") {
				unresolved := false
				value = varRef.ReplaceAllStringFunc(value, func(ref string) string {
					sub := varRef.FindStringSubmatch(ref)
					if len(sub) > 1 {
						if resolved, ok := rootVars[sub[1]]; ok && !strings.Contains(strings.ToLower(resolved), "var(") {
							return strings.ToLower(resolved)
						}
					}
					unresolved = true
					return ref
				})
				if unresolved {
					continue
				}
			}
			// A gradient is hardcoded dark/light only if all its visible stops agree.
			low, high := 1.0, 0.0
			for _, color := range colorLiteral.FindAllString(value, -1) {
				if b := brightness(color); b >= 0 {
					low, high = min(low, b), max(high, b)
				}
			}
			if low <= high {
				dark = dark || high <= .35
				white = white || low >= .85
			}
		}
	}
	scanCSS := func(css, inlineTag string) {
		scan(cssLoad, css)
		if !isHTML {
			return
		}
		css = cssComment.ReplaceAllString(css, " ")
		supportsDark = supportsDark || prefersDark.MatchString(css) || darkSelector.MatchString(css)
		supportsLight = supportsLight || prefersLight.MatchString(css) || lightSelector.MatchString(css)
		css = cssLoad.ReplaceAllString(css, " ")
		viewport = viewport || viewportHeight.MatchString(css)
		switch inlineTag {
		case "html", "body":
			collectRootVars(css)
			checkRoot(css)
		case "":
			matches := rootRule.FindAllStringSubmatch(css, -1)
			for _, m := range matches {
				collectRootVars(m[1])
			}
			for _, m := range matches {
				checkRoot(m[1])
			}
		}
	}
	var open string
	z := html.NewTokenizer(strings.NewReader(source))
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			break
		}
		tok := z.Token()
		switch kind {
		case html.StartTagToken, html.SelfClosingTagToken:
			for _, a := range tok.Attr {
				switch a.Key {
				case "src", "action", "formaction", "poster", "background":
					checkURL(a.Val)
				case "href", "xlink:href":
					if tok.Data != "a" && tok.Data != "area" {
						checkURL(a.Val)
					}
				case "srcset", "imagesrcset":
					for _, candidate := range strings.Split(a.Val, ",") {
						if parts := strings.Fields(candidate); len(parts) > 0 {
							checkURL(parts[0])
						}
					}
				case "style":
					scanCSS(a.Val, tok.Data)
				case "data-theme":
					supportsLight = supportsLight || a.Val == "light"
					supportsDark = supportsDark || a.Val == "dark"
				case "fill", "stroke", "filter":
					scan(cssLoad, a.Val)
				case "data":
					if tok.Data == "object" {
						checkURL(a.Val)
					}
				default:
					if strings.HasPrefix(a.Key, "on") {
						scanJS(a.Val)
					}
				}
			}
			if kind == html.SelfClosingTagToken {
				continue
			}
			if tok.Data == "style" || tok.Data == "script" {
				open = tok.Data
			}
		case html.TextToken:
			if open == "script" {
				scanJS(tok.Data)
				if write.MatchString(tok.Data) {
					fail("CANVAS_BROKEN_SCRIPT", "document.write is unavailable", "Use DOM creation and append instead.")
				}
			}
			if open == "style" {
				scanCSS(tok.Data, "")
			}
		case html.EndTagToken:
			if tok.Data == open {
				open = ""
			}
		}
	}
	if open != "" {
		fail("CANVAS_BROKEN_SCRIPT", "Unclosed <"+open+">", "Add </"+open+">.")
	}
	if white && !adapts && !supportsDark && !(dark && supportsLight) {
		out = append(out, Finding{"CANVAS_HARDCODED_LIGHT_BG", SeverityWarning, "Hardcoded light root background", "Keep the root transparent or use var(--bg) without overriding --bg on :root."})
	}
	if dark && !adapts && !supportsLight && !(white && supportsDark) {
		out = append(out, Finding{"CANVAS_HARDCODED_DARK_BG", SeverityWarning, "Hardcoded dark root background", "Use var(--bg), var(--surface) and var(--text) without overriding --bg on :root, or adapt via prefers-color-scheme or window.picoclaw.onThemeChange."})
	}
	if viewport {
		out = append(out, Finding{"CANVAS_VIEWPORT_HEIGHT", SeverityWarning, "Viewport heights can clip or loop during auto-sizing", "Avoid vh units in embedded canvases. Size to content or use bounded px/rem heights."})
	}
	if isHTML && doc.Interactive && !sends {
		out = append(out, Finding{"CANVAS_UNUSED_INTERACTIVE", SeverityWarning, "interactive:true without a sendAction call", "Remove interactive:true for local-only controls or call window.picoclaw.sendAction(...) from a click handler to submit to the assistant."})
	}
	if unfinished {
		out = append(out, placeholder())
	}
	return out
}
