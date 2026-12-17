// Package stage hosts untrusted canvas sandboxes (inline in chat and fullscreen)
// and expanded native cards.
package stage

import (
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/genui"
)

const csp = "default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; media-src data: blob:; frame-src 'none'; object-src 'none'; base-uri 'none';"

//go:embed mermaid.min.js
var mermaid []byte

//go:embed bridge.js
var bridge string

//go:embed stream.js
var streamScript string

//go:embed viewer.js
var viewer string

type palette struct {
	Dark bool              `json:"dark"`
	Vars map[string]string `json:"vars"`
}

func colors(t *ui.Theme, p theme.Palette) palette {
	vars := map[string]string{"--font-sans": "system-ui,sans-serif", "--font-mono": "ui-monospace,monospace", "--radius": fmt.Sprintf("%gpx", t.Radius)}
	for k, v := range map[string]ui.Color{"bg": p.Bg, "surface": p.Surface, "surface-2": p.Surface2, "text": p.Text, "text-muted": p.TextMuted, "line": p.Line, "accent": p.Brand, "accent-soft": theme.Tint(p.Brand, .14), "success": t.Success, "warning": t.Warning, "danger": t.Danger} {
		vars["--"+k] = fmt.Sprintf("#%02x%02x%02x%02x", v.R, v.G, v.B, v.A)
	}
	return palette{t.Dark, vars}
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
func (d document) url() string { return "canvas://" + d.item.InstanceID + d.path() }

// Protocol publishes immutable document snapshots to concurrent scheme requests
// across both inline chat WebViews and the optional fullscreen Stage WebView.
type Protocol struct {
	mu       sync.RWMutex
	active   document
	docs     map[*mygo.Page]document
	send     func(genui.ClientEvent) error
	copyText func(string)
	onResize func(*mygo.Page, float32)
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
	if !ok || page == nil || page != d.page || d.item.Canvas == nil || r.URL.Host != d.item.InstanceID || r.URL.User != nil || r.URL.Scheme != "canvas" {
		w.WriteHeader(403)
		return
	}
	if r.URL.Path == "/_pico/resize" {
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
		h := float32(max(160.0, min(680.0, req.Height)))
		if p.onResize != nil {
			p.onResize(page, h)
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
			if p.copyText == nil {
				w.WriteHeader(403)
				return
			}
			p.copyText(*a.Copy)
		} else {
			if !d.item.Canvas.Interactive || strings.TrimSpace(a.Name) == "" || p.send == nil {
				w.WriteHeader(403)
				return
			}
			if p.send(genui.ClientEvent{ID: d.item.ID, InstanceID: d.item.InstanceID, Revision: d.item.Revision, Kind: genui.KindCanvas, Name: a.Name, Payload: a.Payload, UserMessage: a.UserMessage}) != nil {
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
	case "/_pico/base.css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		io.WriteString(w, ":root{")
		for k, v := range d.theme.Vars {
			fmt.Fprintf(w, "%s:%s;", k, v)
		}
		io.WriteString(w, "}*{box-sizing:border-box}html,body{margin:0;padding:0;background:transparent;color:var(--text);font:14px/1.5 var(--font-sans)}pre,code{font-family:var(--font-mono)}button{background:var(--surface-2);border:1px solid var(--line);color:inherit;border-radius:var(--radius);padding:.5em}")
	case "/_pico/lib/mermaid.min.js":
		if d.item.Canvas.Kind != genui.CanvasMermaid {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/javascript")
		w.Write(mermaid)
	default:
		w.WriteHeader(404)
	}
}
func (d document) wrap() string {
	data, _ := json.Marshal(d.theme)
	inlineFlag := "false"
	if d.inline {
		inlineFlag = "true"
	}
	head := `<!doctype html><meta charset=utf-8><meta name=viewport content="width=device-width,initial-scale=1">
<link rel=stylesheet href="/_pico/base.css"><script>` + bridge + "(" + string(data) + ",'" + d.token + "'," + inlineFlag + ")</script>"
	doc := d.item.Canvas
	if d.streaming {
		if doc.Kind == genui.CanvasMermaid {
			head += `<script src="/_pico/lib/mermaid.min.js"></script>`
		}
		initJSON, _ := json.Marshal(streamPayload{Kind: string(doc.Kind), Source: doc.Source})
		safeInit := strings.ReplaceAll(string(initJSON), "</", `<\/`)
		return head + `<style id="__pico_stream_style"></style><div id="__pico_stream_root"></div><script id="__pico_stream_init" type="application/json">` + safeInit + `</script><script>` + streamScript + `</script>`
	}
	if doc.Kind == genui.CanvasHTML {
		return head + doc.Source
	}
	if doc.Kind == genui.CanvasMermaid {
		head += `<script src="/_pico/lib/mermaid.min.js"></script>`
	}
	if d.inline {
		return head + `<style>body{overflow:hidden;touch-action:none}nav{position:fixed;z-index:1;top:8px;left:8px;display:flex;gap:4px}main{display:grid;place-items:center;min-height:280px;padding:12px}svg{max-width:100%;height:auto}.grid{background:radial-gradient(var(--line) 1px,transparent 1px) 0 0/16px 16px}</style><nav><button>−</button><button>+</button><button>⊞</button><button>1:1</button></nav><main></main><textarea hidden>` + html.EscapeString(doc.Source) + `</textarea><script>` + viewer + `</script>`
	}
	return head + `<style>body{overflow:hidden;touch-action:none}nav{position:fixed;z-index:1;top:8px;left:8px}main{display:grid;place-items:center;height:100vh}svg{max-width:100%;max-height:100vh}.grid{background:radial-gradient(var(--line) 1px,transparent 1px) 0 0/16px 16px}</style><nav><button>−</button><button>+</button><button>⊞</button><button>1:1</button></nav><main></main><textarea hidden>` + html.EscapeString(doc.Source) + `</textarea><script>` + viewer + `</script>`
}
