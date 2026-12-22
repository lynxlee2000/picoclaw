// Package stage hosts A2UI WebView components in untrusted, per-page origins.
package stage

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/mcpapp"
)

//go:embed host/app.js.gz
var mcpHost []byte

//go:embed mermaid.min.js.gz
var mermaid []byte

type document struct {
	page                                               *mygo.Page
	dark                                               bool
	token, origin, revision, surface, id, kind, source string
	allowed                                            map[string]bool
	resources, connect                                 []string
	done                                               chan struct{}
	paths                                              map[string]string
	data                                               json.RawMessage
	resize                                             func(float32)
	write                                              func(string, any)
}

func (d document) url() string { return "mcpapp://" + d.origin + "/" }
func (d document) allows(raw string) bool {
	return d.page != nil && (raw == d.url() || raw == d.url()+"resource")
}

type Protocol struct {
	mu      sync.Mutex
	docs    map[*mygo.Page]document
	send    func(client.Action) (string, error)
	pending map[string]chan json.RawMessage
}

func (p *Protocol) put(d document) document {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.docs == nil {
		p.docs = map[*mygo.Page]document{}
	}
	if d.token == "" {
		if old := p.docs[d.page]; old.done != nil {
			close(old.done)
		}
		d.done = make(chan struct{})
		d.token = rand.Text()
		d.origin = strings.ToLower(rand.Text())
	}
	p.docs[d.page] = d
	return d
}
func (p *Protocol) docFor(page *mygo.Page) (document, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d, ok := p.docs[page]
	return d, ok
}
func (p *Protocol) remove(page *mygo.Page) {
	p.mu.Lock()
	if d := p.docs[page]; d.done != nil {
		close(d.done)
	}
	delete(p.docs, page)
	p.mu.Unlock()
}
func (p *Protocol) reply(id string, b json.RawMessage) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ch := p.pending[id]; ch != nil {
		delete(p.pending, id)
		ch <- b
	}
}
func (p *Protocol) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.serve(w, r, mygo.CallerPage(r.Context()))
}
func (p *Protocol) serve(w http.ResponseWriter, r *http.Request, page *mygo.Page) {
	d, ok := p.docFor(page)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-src 'self'; script-src 'self'; connect-src 'self'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'")
	if !ok || page == nil || r.URL.Scheme != "mcpapp" || r.URL.Host != d.origin || r.URL.User != nil || d.token == "" {
		w.WriteHeader(403)
		return
	}
	mcp := d.kind == "McpApp"
	if r.Method == "GET" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/":
			script := ""
			if mcp {
				script = `<script defer src="/host.js"></script>`
			}
			src := ""
			if !mcp {
				src = `src="/resource"`
			}
			fmt.Fprintf(w, `<!doctype html><html data-key="%s"><meta name="viewport" content="width=device-width"><style>*{margin:0;border:0}iframe{width:100vw;height:100vh}</style>%s<iframe title="Application" sandbox="allow-scripts" referrerpolicy="no-referrer" %s></iframe></html>`, d.token, script, src)
			return
		case "/resource":
			// Only the Gateway may delegate origins to an MCP resource.
			resources, connect := "", ""
			if mcp {
				resources = strings.Join(mcpapp.Domains(d.resources, d.resources), " ")
				connect = strings.Join(mcpapp.Domains(d.connect, d.connect), " ")
			}
			if connect == "" {
				connect = "'none'"
			}
			w.Header().Set("Content-Security-Policy", fmt.Sprintf("default-src 'none'; connect-src %s; script-src 'unsafe-inline' %s; style-src 'unsafe-inline' %s; img-src data: blob: %s; font-src data: %s; media-src data: blob: %s; base-uri 'none'; form-action 'none'; frame-src 'none'", connect, resources, resources, resources, resources, resources))
			prefix := strings.TrimSpace(d.source)
			prefix = strings.ToLower(prefix[:min(16, len(prefix))])
			if d.kind == "Mermaid" || d.kind == "Html" && !strings.HasPrefix(prefix, "<!doctype") && !strings.HasPrefix(prefix, "<html") {
				scheme, ink := "light", "#20232a"
				if d.dark {
					scheme, ink = "dark", "#f2f3f5"
				}
				// Keep the resource sandbox intact. Use low-specificity defaults
				// so author styles take priority, and complete documents remain unchanged.
				fmt.Fprintf(w, `<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><style>:where(html){color-scheme:%s;color:%s;font:15px/1.5 system-ui;overflow-wrap:anywhere}:where(body){margin:12px}</style>`, scheme, ink)
			}
			if d.kind == "Mermaid" {
				reader, e := gzip.NewReader(bytes.NewReader(mermaid))
				if e != nil {
					w.WriteHeader(500)
					return
				}
				defer reader.Close()
				fmt.Fprintf(w, `<style>.mermaid{margin:0;text-align:center;white-space:pre-wrap}.mermaid svg{max-width:100%%;height:auto}</style><pre class="mermaid">%s</pre><script>`, html.EscapeString(d.source))
				io.Copy(w, reader)
				theme := "neutral"
				if d.dark {
					theme = "dark"
				}
				fmt.Fprintf(w, "\nmermaid.initialize({startOnLoad:true,theme:%q,securityLevel:'strict'});</script>", theme)
			} else {
				io.WriteString(w, d.source)
			}
			return
		case "/host.js":
			if mcp {
				w.Header().Set("Content-Type", "application/javascript")
				reader, e := gzip.NewReader(bytes.NewReader(mcpHost))
				if e != nil {
					w.WriteHeader(500)
					return
				}
				defer reader.Close()
				io.Copy(w, reader)
				return
			}
		}
		w.WriteHeader(404)
		return
	}
	if !mcp || r.Method != "POST" || r.Header.Get("X-Surface") != d.token {
		w.WriteHeader(403)
		return
	}
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if e != nil {
		w.WriteHeader(413)
		return
	}
	var req struct {
		Name, Key string
		Arguments map[string]any
		Value     any
		Height    float64
	}
	if json.Unmarshal(body, &req) != nil {
		w.WriteHeader(400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	cur, ok := p.docFor(page)
	if !ok || cur.token != d.token {
		w.WriteHeader(403)
		return
	}
	switch r.URL.Path {
	case "/read":
		w.Write(cur.data)
		return
	case "/height":
		if d.resize != nil && !math.IsNaN(req.Height) {
			d.resize(float32(max(80, min(req.Height, 1600))))
		}
	case "/write":
		path := d.writable(req.Key)
		if d.write == nil || path == "" {
			w.WriteHeader(403)
			return
		}
		d.write(path, req.Value)
	case "/notify":
		if p.send == nil || (req.Name != "ui/message" && req.Name != "ui/update-model-context") {
			w.WriteHeader(403)
			return
		}
		if _, err := p.send(client.Action{SurfaceID: d.surface, Revision: d.revision, Source: d.id, CatalogID: a2ui.MCPCatalog, Name: req.Name, Context: req.Arguments, MCP: true}); err != nil {
			w.WriteHeader(409)
			return
		}
		if req.Name == "ui/update-model-context" && d.write != nil {
			if path := d.paths["modelContext"]; strings.HasPrefix(path, "/") {
				d.write(path, req.Arguments)
			}
			fields, _ := req.Arguments["structuredContent"].(map[string]any)
			for k, v := range fields {
				if path := d.writable(k); path != "" {
					d.write(path, v)
				}
			}
		}
	case "/tool":
		if !d.allowed[req.Name] || p.send == nil {
			w.WriteHeader(403)
			return
		}
		p.mu.Lock()
		if len(p.pending) >= 16 || p.docs[page].token != d.token {
			p.mu.Unlock()
			w.WriteHeader(429)
			return
		}
		id := rand.Text()
		if p.pending == nil {
			p.pending = map[string]chan json.RawMessage{}
		}
		ch := make(chan json.RawMessage, 1)
		p.pending[id] = ch
		p.mu.Unlock()
		defer func() { p.mu.Lock(); delete(p.pending, id); p.mu.Unlock() }()
		// Registration precedes dispatch so an immediate reply cannot be lost.
		// Sending notifies MyGo and can synchronously re-enter the protocol.
		if _, e := p.send(client.Action{RequestID: id, SurfaceID: d.surface, Revision: d.revision, Source: d.id, CatalogID: a2ui.MCPCatalog, Name: req.Name, Context: req.Arguments, MCP: true}); e != nil {
			w.WriteHeader(409)
			return
		}
		select {
		case reply := <-ch:
			if now, ok := p.docFor(page); !ok || now.token != d.token {
				w.WriteHeader(410)
				return
			}
			w.Write(reply)
		case <-d.done:
			w.WriteHeader(410)
		case <-r.Context().Done():
			w.WriteHeader(499)
		case <-time.After(360 * time.Second):
			w.WriteHeader(504)
		}
		return
	default:
		w.WriteHeader(404)
		return
	}
	io.WriteString(w, "{}")
}
func resourceText(c a2ui.Component) string {
	if c["component"] == "McpApp" {
		raw, _ := c["htmlContent"].(string)
		if value, ok := strings.CutPrefix(raw, "url_encoded:"); ok {
			if decoded, e := url.PathUnescape(value); e == nil {
				return decoded
			}
		}
		return raw
	}
	raw, _ := c["source"].(string)
	return raw
}

func (d document) writable(key string) string {
	path := d.paths[key]
	if !strings.HasPrefix(path, "/") || path == "/" {
		return ""
	}
	for _, reserved := range []string{"toolInput", "toolResult", "modelContext"} {
		if key == reserved {
			return ""
		}
		if target := d.paths[reserved]; target != "" && (path == target || strings.HasPrefix(path, target+"/") || strings.HasPrefix(target, path+"/")) {
			return ""
		}
	}
	return path
}
