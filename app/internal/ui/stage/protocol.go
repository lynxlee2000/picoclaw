// Package stage hosts untrusted canvas sandboxes (inline in chat and fullscreen)
// and expanded native cards.
package stage

import (
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"fmt"
	stdhtml "html"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/sipeed/picoclaw/pkg/genui/adapters/mcpapp"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"golang.org/x/net/html"

	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/genui/assets"
)

const csp = "default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; media-src data: blob:; frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none';"

//go:embed mcpapp_bridge.js
var appBridge string

//go:embed bridge.js
var bridge string

//go:embed stream.js
var streamScript string

//go:embed viewer.js
var viewer string

type palette struct {
	Fullscreen bool              `json:"fullscreen,omitempty"`
	Dark       bool              `json:"dark"`
	Vars       map[string]string `json:"vars"`
}

func colors(t *ui.Theme, p theme.Palette) palette {
	vars := map[string]string{"--font-sans": "system-ui,sans-serif", "--font-mono": "ui-monospace,monospace", "--radius": fmt.Sprintf("%gpx", t.Radius)}
	for k, v := range map[string]ui.Color{
		"surface-elevated": p.Surface, "text-subtle": theme.Tint(p.TextMuted, .8), "line-strong": p.LineStrong,
		"bg": p.Bg, "surface": p.Surface, "surface-2": p.Surface2,
		"text": p.Text, "text-muted": p.TextMuted, "line": p.Line,
		"accent": p.Brand, "accent-soft": theme.Tint(p.Brand, .14),
		"success": t.Success, "warning": t.Warning, "danger": t.Danger,
	} {
		vars["--"+k] = fmt.Sprintf("#%02x%02x%02x%02x", v.R, v.G, v.B, v.A)
	}
	vars["--accent-fg"] = "#fff"
	if t.Dark {
		vars["--accent-fg"] = "#10131a"
	}
	for i, k := range []string{"xs", "sm", "base", "lg", "xl", "2xl", "3xl"} {
		vars["--text-"+k] = fmt.Sprintf("%dpx", []int{12, 14, 16, 18, 20, 24, 30}[i])
	}
	vars["--radius-sm"] = "4px"
	vars["--radius-lg"] = "calc(var(--radius) + 6px)"
	vars["--shadow-sm"] = "0 1px 3px #0001"
	vars["--shadow-md"] = "0 6px 20px #0002"
	vars["--ease-snappy"] = "cubic-bezier(.2,.8,.2,1)"
	return palette{Dark: t.Dark, Vars: vars}
}

func surfaceHex(c ui.Color) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

type document struct {
	item      genui.Item
	page      *mygo.Page
	theme     palette
	token     string
	inline    bool
	streaming bool
}

func (d document) path() string {
	if d.streaming {
		return "/stream.html"
	}
	return fmt.Sprintf("/v%d/index.html", d.item.Revision)
}
func (d document) framePath() string {
	return fmt.Sprintf("/v%d/frame.html", d.item.Revision)
}
func (d document) scheme() string {
	if d.item.Canvas != nil && d.item.Canvas.Origin == genui.OriginMCPApp {
		return "mcpapp"
	}
	return "canvas"
}
func (d document) url() string { return d.scheme() + "://" + d.item.InstanceID + d.path() }

// Protocol publishes immutable document snapshots to concurrent scheme requests
// across both inline chat WebViews and the optional fullscreen Stage WebView.
type Protocol struct {
	mu       sync.RWMutex
	active   document
	docs     map[*mygo.Page]document
	send     func(genui.ClientEvent) error
	copyText func(string)
	onError  func(document, string)
	onExpand func(document)
	onResize func(document, float32)
}

// Snapshot reply targets before calling out to MyGo, which may reenter the protocol.
func (p *Protocol) appPages(id string, rev uint64) []*mygo.Page {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var pages []*mygo.Page
	for page, d := range p.docs {
		if d.scheme() == "mcpapp" && d.item.InstanceID == id && d.item.Revision == rev {
			pages = append(pages, page)
		}
	}
	return pages
}

func (p *Protocol) current() document { p.mu.RLock(); defer p.mu.RUnlock(); return p.active }
func (p *Protocol) set(d document) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active.page != nil && p.active.page != d.page {
		delete(p.docs, p.active.page)
	}
	if d.page != nil {
		if d.token == "" {
			d.token = rand.Text()
		}
		if p.docs == nil {
			p.docs = make(map[*mygo.Page]document)
		}
		p.docs[d.page] = d
	}
	p.active = d
}
func (p *Protocol) put(d document) document {
	p.mu.Lock()
	defer p.mu.Unlock()
	if d.page == nil {
		return d
	}
	if d.token == "" {
		d.token = rand.Text()
	}
	if p.docs == nil {
		p.docs = make(map[*mygo.Page]document)
	}
	p.docs[d.page] = d
	return d
}
func (p *Protocol) remove(page *mygo.Page) {
	if page == nil {
		return
	}
	p.mu.Lock()
	delete(p.docs, page)
	if p.active.page == page {
		p.active = document{}
	}
	p.mu.Unlock()
}
func (p *Protocol) docFor(page *mygo.Page) (document, bool) {
	if page == nil {
		return document{}, false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if d, ok := p.docs[page]; ok {
		return d, true
	}
	if p.active.page == page {
		return p.active, true
	}
	return document{}, false
}
func (p *Protocol) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.serve(w, r, mygo.CallerPage(r.Context()))
}
func (p *Protocol) serve(w http.ResponseWriter, r *http.Request, page *mygo.Page) {
	d, ok := p.docFor(page)
	w.Header().Set("Content-Security-Policy", csp)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !ok || page == nil || page != d.page || d.item.Canvas == nil || r.URL.Host != d.item.InstanceID || r.URL.User != nil || r.URL.Scheme != d.scheme() {
		w.WriteHeader(403)
		return
	}
	if d.streaming {
		w.Header().Set("Content-Security-Policy", strings.Replace(csp, "script-src 'self' 'unsafe-inline'", "script-src 'nonce-"+d.token+"'", 1))
	}
	if d.scheme() == "mcpapp" {
		m := d.item.Canvas.MCPApp
		if m == nil || d.streaming {
			w.WriteHeader(403)
			return
		}
		resources := strings.Join(mcpapp.Domains(m.AllowResources, m.AllowResources), " ")
		connects := strings.Join(mcpapp.Domains(m.AllowConnect, m.AllowConnect), " ")
		if r.URL.Path == "/_pico/mcp-rpc" {
			p.appRPC(w, r, d)
			return
		}
		if r.Method != "GET" {
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == d.path() {
			// Outer shell hosts only the trusted bridge and embeds the untrusted app in a
			// sandboxed iframe so the app cannot access d.token, window.mygo, or /_pico/mcp-rpc.
			shellPolicy := strings.NewReplacer(
				"connect-src 'self'", "connect-src 'self' "+connects,
				"script-src 'self'", "script-src 'self' "+resources,
				"img-src 'self'", "img-src 'self' "+resources,
				"frame-src 'none'", "frame-src 'self'",
			).Replace(csp)
			w.Header().Set("Content-Security-Policy", shellPolicy)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, d.wrap())
			return
		}
		if r.URL.Path == d.framePath() {
			connectDirective := "connect-src 'none'"
			if connects != "" {
				connectDirective = "connect-src " + connects
			}
			framePolicy := strings.NewReplacer(
				"connect-src 'self'", connectDirective,
				"script-src 'self'", "script-src 'self' "+resources,
				"img-src 'self'", "img-src 'self' "+resources,
			).Replace(csp)
			w.Header().Set("Content-Security-Policy", framePolicy)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, d.item.Canvas.Source)
			return
		}
		w.WriteHeader(403)
		return
	}
	if r.URL.Path == "/_pico/error" {
		if r.Method != "POST" {
			w.WriteHeader(405)
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
		if err != nil {
			w.WriteHeader(413)
			return
		}
		var req struct{ Token, Message string }
		if json.Unmarshal(data, &req) != nil || strings.TrimSpace(req.Message) == "" || len(req.Message) > 4096 {
			w.WriteHeader(400)
			return
		}
		cur, valid := p.docFor(page)
		if !valid || d.streaming || req.Token == "" || req.Token != d.token || cur.token != d.token {
			w.WriteHeader(403)
			return
		}
		if p.onError != nil {
			p.onError(d, req.Message)
		}
		w.WriteHeader(204)
		return
	}
	if r.URL.Path == "/_pico/resize" || r.URL.Path == "/_pico/expand" {
		if r.Method != "POST" {
			w.WriteHeader(405)
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
		if err != nil {
			w.WriteHeader(413)
			return
		}
		var req struct {
			Token  string  `json:"token"`
			Height float64 `json:"height"`
		}
		if json.Unmarshal(data, &req) != nil || math.IsNaN(req.Height) || math.IsInf(req.Height, 0) {
			w.WriteHeader(400)
			return
		}
		cur, curOK := p.docFor(page)
		if !curOK || req.Token != d.token || cur.token != d.token {
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == "/_pico/expand" {
			if !d.inline || d.streaming || d.token == "" || p.onExpand == nil {
				w.WriteHeader(403)
				return
			}
			p.onExpand(d)
			w.WriteHeader(204)
			return
		}
		h := inlineHeight(d.item.Canvas, float32(req.Height))
		if p.onResize != nil {
			p.onResize(d, h)
		}
		w.WriteHeader(204)
		return
	}
	if r.URL.Path == "/_pico/action" {
		if r.Method != "POST" {
			w.WriteHeader(405)
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		if err != nil {
			w.WriteHeader(413)
			return
		}
		var a struct {
			Token, Name, UserMessage string
			Payload                  map[string]any
			Copy                     *string
		}
		if json.Unmarshal(data, &a) != nil {
			w.WriteHeader(400)
			return
		}
		// A reused Page may still have outstanding requests from its previous revision.
		cur, curOK := p.docFor(page)
		if !curOK || a.Token != d.token || cur.token != d.token || d.streaming {
			w.WriteHeader(403)
			return
		}
		if a.Copy != nil {
			if !d.item.Canvas.Interactive || p.copyText == nil {
				w.WriteHeader(403)
				return
			}
			p.copyText(*a.Copy)
		} else {
			if !d.item.Canvas.Interactive || strings.TrimSpace(a.Name) == "" || p.send == nil {
				w.WriteHeader(403)
				return
			}
			if p.send(genui.ClientEvent{Origin: d.item.Canvas.Origin, ID: d.item.ID, InstanceID: d.item.InstanceID, Revision: d.item.Revision, Kind: genui.KindCanvas, Name: a.Name, Payload: a.Payload, UserMessage: a.UserMessage}) != nil {
				w.WriteHeader(409)
				return
			}
		}
		w.WriteHeader(204)
		return
	}
	if r.Method != "GET" {
		w.WriteHeader(405)
		return
	}
	switch r.URL.Path {
	case d.path():
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, d.wrap())
	case "/_pico/base.css", "/_pico/tokens.css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		fmt.Fprintf(w, ":root{color-scheme:%s;", map[bool]string{true: "dark", false: "light"}[d.theme.Dark])
		for k, v := range d.theme.Vars {
			fmt.Fprintf(w, "%s:%s;", k, v)
		}
		if r.URL.Path == "/_pico/tokens.css" {
			io.WriteString(w, "}")
			return
		}
		io.WriteString(w, "}*{box-sizing:border-box}html,body{margin:0;padding:0;background:transparent;color:var(--text);font:14px/1.5 var(--font-sans)}pre,code{font-family:var(--font-mono)}button{background:var(--surface-2);border:1px solid var(--line);color:inherit;border-radius:var(--radius);padding:.5em}")
	default:
		for _, f := range assets.Manifest() {
			uiRoute := r.URL.Path == "/_pico/ui.css" && f.ID == "ui"
			if !uiRoute && r.URL.Path != "/_pico/lib/"+f.Name {
				continue
			}
			if d.allowed(f.ID) || uiRoute && d.item.Canvas.Kind == genui.CanvasHTML {
				if data, ok := assets.Lookup(f.Name); ok {
					w.Header().Set("Content-Type", f.MIME)
					w.Write(data)
					return
				}
			}
		}
		w.WriteHeader(404)
	}
}
func (d document) allowed(id string) bool {
	return slices.Contains(d.item.Canvas.Libs, id) || id == "mermaid" && d.item.Canvas.Kind == genui.CanvasMermaid
}
func (d document) imports() string {
	seen := map[string]bool{}
	if !d.streaming && d.item.Canvas.Kind == genui.CanvasHTML {
		z := html.NewTokenizer(strings.NewReader(d.item.Canvas.Source))
		for {
			k := z.Next()
			if k == html.ErrorToken {
				break
			}
			if k != html.StartTagToken && k != html.SelfClosingTagToken {
				continue
			}
			t := z.Token()
			for _, a := range t.Attr {
				if t.Data == "link" && a.Key == "href" || t.Data == "script" && a.Key == "src" {
					seen[a.Val] = true
				}
			}
		}
	}
	var b strings.Builder
	for _, f := range assets.Manifest() {
		path := "/_pico/lib/" + f.Name
		if seen[path] && d.allowed(f.ID) {
			continue
		}
		if f.ID == "ui" && (d.item.Canvas.Kind == genui.CanvasHTML || d.allowed("ui")) {
			path = "/_pico/ui.css"
		} else if !d.allowed(f.ID) {
			continue
		}
		if seen[path] {
			continue
		}
		if strings.HasSuffix(path, ".css") {
			fmt.Fprintf(&b, `<link rel="stylesheet" href="%s">`, path)
		} else {
			fmt.Fprintf(&b, `<script src="%s"></script>`, path)
		}
	}
	return b.String()
}
func (d document) wrap() string {
	data, _ := json.Marshal(d.theme)
	if d.scheme() == "mcpapp" {
		meta, _ := json.Marshal(d.item.Canvas.MCPApp)
		return fmt.Sprintf(
			`<!doctype html><meta charset=utf-8><style>html,body{margin:0;padding:0;height:100%%;overflow:hidden;background:transparent}iframe{border:0;width:100%%;height:100%%;display:block}</style><iframe id="__pico_app" sandbox="allow-scripts" src="%s"></iframe><script>%s(%s,%q,%s,%t)</script>`,
			d.framePath(), appBridge, meta, d.token, data, d.inline,
		)
	}
	doc := d.item.Canvas
	limit := 0
	if d.inline {
		limit = inlineLimit(doc)
	}
	scriptOpen := "<script>"
	if d.streaming {
		scriptOpen = `<script nonce="` + d.token + `">`
	}
	head := `<!doctype html><head><meta charset=utf-8><meta name=viewport content="width=device-width,initial-scale=1">
<link rel=stylesheet href="/_pico/tokens.css"><link rel=stylesheet href="/_pico/base.css">` + scriptOpen + bridge + fmt.Sprintf("(%s,%q,%d)</script>", data, d.token, limit)
	if d.inline && doc.Kind == genui.CanvasHTML {
		head += `<style>html,body{height:auto!important;min-height:0!important}</style>`
	}
	imports := d.imports()
	if d.streaming {
		imports = strings.ReplaceAll(imports, "<script ", `<script nonce="`+d.token+`" `)
	}
	head += imports + "</head>"
	if d.streaming {
		initJSON, _ := json.Marshal(streamPayload{Kind: string(doc.Kind), Source: doc.Source})
		safeInit := strings.ReplaceAll(string(initJSON), "</", `<\/`)
		return head + `<style id="__pico_stream_style"></style><div id="__pico_stream_root"></div><script id="__pico_stream_init" type="application/json">` + safeInit + `</script><script nonce="` + d.token + `">` + streamScript + `</script>`
	}
	if doc.Kind == genui.CanvasHTML {
		return head + doc.Source
	}
	if d.inline {
		return head + `<style>body{overflow:hidden;touch-action:none}nav{position:fixed;z-index:1;top:8px;left:8px;display:flex;gap:4px}main{display:grid;place-items:center;min-height:280px;padding:12px}svg{max-width:100%;height:auto}.grid{background:radial-gradient(var(--line) 1px,transparent 1px) 0 0/16px 16px}</style><nav><button>−</button><button>+</button><button>⊞</button><button>1:1</button></nav><main></main><textarea hidden>` + stdhtml.EscapeString(doc.Source) + `</textarea><script>` + viewer + `</script>`
	}
	return head + `<style>body{overflow:hidden;touch-action:none}nav{position:fixed;z-index:1;top:8px;left:8px}main{display:grid;place-items:center;height:100vh}svg{max-width:100%;max-height:100vh}.grid{background:radial-gradient(var(--line) 1px,transparent 1px) 0 0/16px 16px}</style><nav><button>−</button><button>+</button><button>⊞</button><button>1:1</button></nav><main></main><textarea hidden>` + stdhtml.EscapeString(doc.Source) + `</textarea><script>` + viewer + `</script>`
}

func (p *Protocol) appRPC(w http.ResponseWriter, r *http.Request, d document) {
	if r.Method != "POST" || d.token == "" || r.Header.Get("X-Pico-Token") != d.token {
		w.WriteHeader(403)
		return
	}
	b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, genui.MaxActionPayloadBytes))
	if e != nil {
		w.WriteHeader(413)
		return
	}
	req, e := mcpapp.Validate(b, d.item.Canvas.MCPApp)
	if e != nil {
		w.WriteHeader(400)
		return
	}
	cur, ok := p.docFor(d.page)
	if !ok || cur.token != d.token {
		w.WriteHeader(403)
		return
	}
	switch req.Method {
	case "ui/size-changed", "ui/notifications/size-changed":
		if h, ok := req.Params["height"].(float64); ok && d.inline && p.onResize != nil {
			p.onResize(d, inlineHeight(d.item.Canvas, float32(h)))
		}
	case "ui/request-display-mode":
		if d.inline && p.onExpand != nil && req.Params["mode"] == "fullscreen" {
			p.onExpand(d)
		}
	default:
		if !d.item.Canvas.Interactive {
			w.WriteHeader(403)
			return
		}
		var payload map[string]any
		if json.Unmarshal(b, &payload) != nil || p.send == nil || p.send(genui.ClientEvent{Origin: d.item.Canvas.Origin, ID: d.item.ID, InstanceID: d.item.InstanceID, Revision: d.item.Revision, Kind: genui.KindCanvas, Name: req.Method, Payload: payload}) != nil {
			w.WriteHeader(409)
			return
		}
	}
	w.WriteHeader(204)
}
