package stage

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/genui"
)

func TestSandbox(t *testing.T) {
	opt := webOptions()
	if !opt.Transparent || !opt.Page.Untrusted {
		t.Fatal("unsafe view")
	}
	var p Protocol
	page := new(mygo.Page)
	th, pal := theme.Build(true)
	d := document{page: page, theme: colors(th, pal), item: genui.Item{ID: "demo", InstanceID: "one", Revision: 2, Kind: genui.KindCanvas, Canvas: &genui.CanvasDoc{Kind: "html", Source: "<h1>Hello</h1>", Interactive: true}}}
	p.set(d)
	if !d.allows(d.url() + "#section") {
		t.Fatal("same document")
	}
	for _, raw := range []string{"https://one/v2/index.html", "canvas://two/v2/index.html", "canvas://one/v1/index.html", "canvas://fake@one/v2/index.html", "javascript:alert(1)"} {
		if d.allows(raw) {
			t.Fatal(raw)
		}
	}
	request := func(method, path, body string, caller *mygo.Page, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "canvas://"+path, strings.NewReader(body))
		if caller == nil {
			p.ServeHTTP(w, r)
		} else {
			p.serve(w, r, caller)
		}
		if w.Code != status {
			t.Fatalf("%s got %d want %d", path, w.Code, status)
		}
		if w.Header().Get("Content-Security-Policy") != "default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; media-src data: blob:; frame-src 'none'; object-src 'none'; base-uri 'none';" {
			t.Fatal("CSP")
		}
		return w.Body.String()
	}
	const index = "one/v2/index.html"
	request("GET", index, "", nil, 403)
	request("GET", index, "", new(mygo.Page), 403)
	request("GET", "two/v2/index.html", "", page, 403)
	request("GET", "one/v1/index.html", "", page, 404)
	body := request("GET", index, "", page, 200)
	for _, k := range []string{"Hello", "window.picoclaw", "onThemeChange", "copyText", "sendAction", "/_pico/base.css", `"dark":true`} {
		if !strings.Contains(body, k) {
			t.Error(k)
		}
	}
	css := request("GET", "one/_pico/base.css", "", page, 200)
	for _, k := range []string{"bg", "surface", "surface-2", "text", "text-muted", "line", "accent", "accent-soft", "success", "warning", "danger", "radius", "font-sans", "font-mono"} {
		if !strings.Contains(css, "--"+k+":") {
			t.Error(k)
		}
	}
	const action = "one/_pico/action"
	var got genui.ClientEvent
	p.send = func(e genui.ClientEvent) error { got = e; return nil }
	event := `{"token":"` + p.current().token + `","name":"save","instanceId":"bad","payload":{"ok":true},"userMessage":"hello"}`
	request("POST", action, event, new(mygo.Page), 403)
	request("POST", action, event+strings.Repeat(" ", 65537-len(event)), page, 413)
	request("POST", action, "{", page, 400)
	if got.Name != "" {
		t.Fatal("unauthorized")
	}
	request("POST", action, event+strings.Repeat(" ", 65536-len(event)), page, 204)
	if got.Name != "save" || got.Payload["ok"] != true || got.InstanceID != "one" || got.ID != "demo" || got.UserMessage != "hello" || got.Revision != 2 {
		t.Fatal(got)
	}
	var copied string
	p.copyText = func(s string) { copied = s }
	request("POST", action, `{"token":"`+p.current().token+`","copy":"text"}`, page, 204)
	if copied != "text" {
		t.Fatal(copied)
	}
	for _, kind := range []genui.CanvasKind{"svg", "mermaid"} {
		d.item.Canvas = &genui.CanvasDoc{Kind: kind, Source: "</textarea><svg>"}
		p.set(d)
		request("POST", action, event, page, 403)
		body = request("GET", index, "", page, 200)
		if !strings.Contains(body, "setPointerCapture") || !strings.Contains(body, "&lt;svg&gt;") || strings.Contains(body, "https://") {
			t.Fatal(kind)
		}
		if kind == "mermaid" && (!strings.Contains(body, "/_pico/lib/mermaid.min.js") || len(request("GET", "one/_pico/lib/mermaid.min.js", "", page, 200)) < 1000) {
			t.Fatal("offline renderer")
		}
	}
	for _, raw := range []string{"javascript:alert(1)", "file:///tmp", "https://", "https://x@y.test", "canvas://one"} {
		if external(raw) {
			t.Error(raw)
		}
	}
	if !external("https://example.com") {
		t.Fatal("web link")
	}
}

func TestInlineStreamingResizeAndIsolation(t *testing.T) {
	opt := inlineWebOptions("#17171a")
	if !opt.Transparent || !opt.ScrollToContainer || !opt.Page.Untrusted {
		t.Fatalf("unsafe inline options: %+v", opt)
	}
	var p Protocol
	var resizedPage *mygo.Page
	var resizedHeight float32
	p.onResize = func(pg *mygo.Page, h float32) {
		resizedPage = pg
		resizedHeight = h
	}
	th, pal := theme.Build(true)
	pageA, pageB := new(mygo.Page), new(mygo.Page)
	docA := p.put(document{
		page:      pageA,
		theme:     colors(th, pal),
		inline:    true,
		streaming: true,
		item:      genui.Item{ID: "a", InstanceID: "inst-a", Revision: 1, Kind: genui.KindCanvas, Canvas: &genui.CanvasDoc{Kind: genui.CanvasHTML, Source: "<style>body{color:red}</style><div>Sun", Interactive: true}},
	})
	docB := p.put(document{
		page:   pageB,
		theme:  colors(th, pal),
		inline: true,
		item:   genui.Item{ID: "b", InstanceID: "inst-b", Revision: 1, Kind: genui.KindCanvas, Canvas: &genui.CanvasDoc{Kind: genui.CanvasHTML, Source: "<p>B</p>", Interactive: true}},
	})

	req := func(method, target, body string, caller *mygo.Page, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		p.serve(w, httptest.NewRequest(method, "canvas://"+target, strings.NewReader(body)), caller)
		if w.Code != want || w.Header().Get("Content-Security-Policy") != csp {
			t.Fatalf("%s %s got %d want %d", method, target, w.Code, want)
		}
		return w.Body.String()
	}

	// Streaming page serves progressive shell and rejects actions until committed.
	streamHTML := req("GET", "inst-a/stream.html", "", pageA, 200)
	if !strings.Contains(streamHTML, "__pico_stream_root") || !strings.Contains(streamHTML, "canvas-stream") {
		t.Fatalf("missing progressive stream shell: %s", streamHTML)
	}
	req("POST", "inst-a/_pico/action", `{"token":"`+docA.token+`","name":"go"}`, pageA, 403)

	// Cross-page isolation: pageA cannot read pageB and vice versa.
	req("GET", "inst-b/v1/index.html", "", pageA, 403)
	req("GET", "inst-a/stream.html", "", pageB, 403)
	req("POST", "inst-b/_pico/resize", `{"token":"`+docB.token+`","height":420}`, pageA, 403)

	// Valid resize clamps to [160, 680] and rejects bad token / NaN.
	req("POST", "inst-b/_pico/resize", `{"token":"bad","height":420}`, pageB, 403)
	req("POST", "inst-b/_pico/resize", `{"token":"`+docB.token+`","height":420}`, pageB, 204)
	if resizedPage != pageB || resizedHeight != 420 {
		t.Fatalf("resize got page=%v height=%v", resizedPage, resizedHeight)
	}
	req("POST", "inst-b/_pico/resize", `{"token":"`+docB.token+`","height":9999}`, pageB, 204)
	if resizedHeight != 680 {
		t.Fatalf("expected clamped max height 680, got %v", resizedHeight)
	}
	req("POST", "inst-b/_pico/resize", `{"token":"`+docB.token+`","height":40}`, pageB, 204)
	if resizedHeight != 160 {
		t.Fatalf("expected clamped min height 160, got %v", resizedHeight)
	}
}
