package audit

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/genui/assets"
	"golang.org/x/net/html"
)

var (
	external = regexp.MustCompile(`(?i)^(?:(?:https?|wss?):)?//[^/\s"']`)
	// Consume comments and unrelated strings before looking for URL arguments.
	jsLoad = regexp.MustCompile(`(?is)//[^\n]*|/\*.*?\*/|(?:` +
		`\b(?:fetch|WebSocket|EventSource|import|importScripts|Worker|Request|sendBeacon)\s*\(\s*|` +
		`\b(?:import|from)\s+|\.open\s*\(\s*["'][a-z]+["']\s*,\s*|` +
		`\.(?:src|href|poster|action)\s*=\s*|\.setAttribute\s*\(\s*["'](?:src|href|poster|action)["']\s*,\s*` +
		`)["'\x60]([^"'\x60]*)["'\x60]|"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|\x60(?:[^\x60\\]|\\.)*\x60`)
	cssLoad  = regexp.MustCompile(`(?is)/\*.*?\*/|(?:\burl\s*\(\s*|@import\s+(?:url\s*\(\s*)?)["']?([^\s"')]+)|"[^"]*"|'[^']*'`)
	light    = regexp.MustCompile(`(?i)\bbackground(?:-color)?\s*:\s*(?:#fff(?:fff)?|white)\b`)
	rootRule = regexp.MustCompile(`(?i)(?:^|[{},])\s*(?:html|body|:root)\s*(?:,[^{}]*)?\{([^}]*)`)
	theme    = regexp.MustCompile(`(?i)prefers-color-scheme\s*:\s*dark|data-theme\s*=\s*["']?dark|\.dark\b`)
	write    = regexp.MustCompile(`(?i)\bdocument\s*\.\s*write(?:ln)?\s*\(`)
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
	var open string
	white := false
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
				case "style", "fill", "stroke", "filter":
					scan(cssLoad, a.Val)
				case "data":
					if tok.Data == "object" {
						checkURL(a.Val)
					}
				default:
					if strings.HasPrefix(a.Key, "on") {
						scan(jsLoad, a.Val)
					}
				}
			}
			if kind == html.SelfClosingTagToken {
				continue
			}
			switch tok.Data {
			case "style", "script":
				open = tok.Data
			case "html", "body":
				for _, a := range tok.Attr {
					if a.Key == "style" && light.MatchString(a.Val) {
						white = true
					}
				}
			}
		case html.TextToken:
			if open == "script" {
				scan(jsLoad, tok.Data)
				if write.MatchString(tok.Data) {
					fail("CANVAS_BROKEN_SCRIPT", "document.write is unavailable", "Use DOM creation and append instead.")
				}
			}
			if open == "style" {
				scan(cssLoad, tok.Data)
				for _, m := range rootRule.FindAllStringSubmatch(tok.Data, -1) {
					white = white || light.MatchString(m[1])
				}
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
	if white && !theme.MatchString(source) {
		out = append(out, Finding{"CANVAS_HARDCODED_LIGHT_BG", SeverityWarning, "Opaque white root background", "Use background: transparent or var(--surface) for both themes."})
	}
	if unfinished {
		out = append(out, placeholder())
	}
	return out
}
