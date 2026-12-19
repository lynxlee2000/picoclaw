package stage

import (
	"net/http/httptest"
	"os/exec"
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
		if w.Header().Get("Content-Security-Policy") != "default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; media-src data: blob:; frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none';" {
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
	const report = "one/_pico/error"
	var diagnostic string
	p.onError = func(_ document, msg string) { diagnostic = msg }
	failure := `{"token":"` + p.current().token + `","message":"bad plot"}`
	request("POST", report, failure, new(mygo.Page), 403)
	request("POST", report, `{"token":"stale","message":"bad plot"}`, page, 403)
	if diagnostic != "" {
		t.Fatal("untrusted error")
	}
	request("POST", report, failure, page, 204)
	if diagnostic != "bad plot" || !strings.Contains(body, "unhandledrejection") {
		t.Fatal(diagnostic)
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

func TestInlineScrollRouting(t *testing.T) {
	for kind, forward := range map[genui.CanvasKind]bool{genui.CanvasHTML: false, genui.CanvasSVG: true, genui.CanvasMermaid: true} {
		opt := inlineWebOptions(kind)
		if !opt.Transparent || opt.ScrollToContainer != forward || !opt.Page.Untrusted {
			t.Fatalf("%s inline options: %+v", kind, opt)
		}
	}
}

func TestInlineBridgeHeight(t *testing.T) {
	doc := &genui.CanvasDoc{Kind: genui.CanvasHTML, MaxHeight: 650}
	d := document{item: genui.Item{Canvas: doc}}
	const sizing = "html,body{height:auto!important;min-height:0!important}"
	if strings.Contains(d.wrap(), sizing) {
		t.Fatal("inline sizing applied to stage")
	}
	d.inline = true
	html := d.wrap()
	if !strings.Contains(html, sizing) || inlineHeight(doc, 900) != 650 {
		t.Fatal("inline HTML sizing or explicit limit missing")
	}
	doc.MaxHeight = 680
	if inlineHeight(doc, 900) != 680 {
		t.Fatal("maximum supported canvas height lost")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("bridge execution requires Node.js")
	}
	_, script, _ := strings.Cut(html, "<script>")
	script, _, _ = strings.Cut(script, "</script>")
	cmd := exec.Command(node, "testdata/resize.cjs")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestInlineStreamingResizeAndIsolation(t *testing.T) {
	h := New(nil)
	p := &h.Protocol
	p.onResize = h.resizeInline
	slot := &inlineSlot{key: "inst-b", height: defaultInlineH}
	h.inline[slot.key] = slot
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
		policy := w.Header().Get("Content-Security-Policy")
		if caller == pageA && want == 200 {
			if !strings.Contains(policy, "script-src 'nonce-"+docA.token+"'") || strings.Contains(policy, "script-src 'self'") || strings.Count(w.Body.String(), `nonce="`+docA.token+`"`) < 2 {
				t.Fatal(policy)
			}
		} else if policy != csp && want != 403 {
			t.Fatal(policy)
		}
		if w.Code != want {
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

	// Valid resize clamps to [120, 640] and rejects bad token / NaN.
	req("POST", "inst-b/_pico/resize", `{"token":"bad","height":420}`, pageB, 403)
	req("POST", "inst-b/_pico/resize", `{"token":"`+docB.token+`","height":420}`, pageB, 204)
	if slot.height != 420 {
		t.Fatalf("resize got height=%v", slot.height)
	}
	req("POST", "inst-b/_pico/resize", `{"token":"`+docB.token+`","height":9999}`, pageB, 204)
	if slot.height != 640 {
		t.Fatalf("expected clamped max height 640, got %v", slot.height)
	}
	req("POST", "inst-b/_pico/resize", `{"token":"`+docB.token+`","height":40}`, pageB, 204)
	if slot.height != 120 {
		t.Fatalf("expected clamped min height 120, got %v", slot.height)
	}
	next := docB
	next.token = ""
	next.item.Revision++
	p.put(next)
	p.onResize(docB, 640)
	if slot.height != 120 {
		t.Fatal("queued resize from previous revision changed height")
	}
}

func TestRuntime(t *testing.T) {
	page := new(mygo.Page)
	var p Protocol
	expanded := false
	p.onExpand = func(d document) { expanded = d.item.InstanceID == "demo" }
	for _, dark := range []bool{false, true} {
		th, pal := theme.Build(dark)
		d := p.put(document{inline: true, page: page, theme: colors(th, pal), item: genui.Item{InstanceID: "demo", Canvas: &genui.CanvasDoc{Kind: "html", Libs: []string{"chart", "katex"}, Source: "<script src='/_pico/lib/chart.min.js'></script>"}}})
		request := func(method, path, body string, status int) string {
			t.Helper()
			w := httptest.NewRecorder()
			p.serve(w, httptest.NewRequest(method, "canvas://demo/_pico/"+path, strings.NewReader(body)), page)
			if w.Code != status {
				t.Fatalf("%s: %d", path, w.Code)
			}
			return w.Body.String()
		}
		css := request("GET", "tokens.css", "", 200)
		if !strings.Contains(css, "--bg:"+d.theme.Vars["--bg"]) || !strings.Contains(css, "--text-3xl:") {
			t.Fatal(css)
		}
		request("GET", "ui.css", "", 200)
		request("GET", "lib/chart.min.js", "", 200)
		request("GET", "lib/mermaid.min.js", "", 404)
		request("GET", "lib/ui.css", "", 404)
		for _, file := range []string{"chart.min.js", "katex.min.js", "katex.min.css", "ui.css"} {
			if strings.Count(d.wrap(), file) != 1 {
				t.Error(file)
			}
		}
		request("POST", "expand", "{}", 403)
		request("POST", "expand", `{"token":"`+d.token+`"}`, 204)
		if !expanded {
			t.Error("not expanded")
		}
	}
}

func TestAppSandbox(t *testing.T) {
	var p Protocol
	page := new(mygo.Page)
	m := &genui.MCPAppMeta{ServerName: "local", ToolName: "demo", ResourceURI: "ui://local/view", AllowConnect: []string{"*", "https://good.test", "unsafe-eval", "https://bad.test; script-src *"}}
	d := p.put(document{page: page, item: genui.Item{ID: "app", InstanceID: "demo", Revision: 1, Kind: "canvas", Canvas: &genui.CanvasDoc{Origin: genui.OriginMCPApp, MCPApp: m, Interactive: true, Kind: "html", Source: "<main/>"}}})
	if d.url() != "mcpapp://demo/v1/index.html" || d.allows("canvas://demo/v1/index.html") {
		t.Fatal(d.url())
	}
	w := httptest.NewRecorder()
	p.serve(w, httptest.NewRequest("GET", d.url(), nil), page)
	policy := w.Header().Get("Content-Security-Policy")
	if w.Code != 200 || strings.ContainsAny(policy, "*") || strings.Contains(policy, "unsafe-eval") || !strings.Contains(policy, "https://good.test") || !strings.Contains(w.Body.String(), "ui/initialize") {
		t.Fatal(w.Code, policy)
	}
	calls := 0
	p.send = func(e genui.ClientEvent) error {
		calls++
		if e.Origin != genui.OriginMCPApp || e.Name != "tools/call" {
			t.Error(e)
		}
		return nil
	}
	for _, token := range []string{"", d.token, "stale"} {
		req := httptest.NewRequest("POST", "mcpapp://demo/_pico/mcp-rpc", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"x"}}`))
		req.Header.Set("X-Pico-Token", token)
		w = httptest.NewRecorder()
		p.serve(w, req, page)
		if (w.Code == 204) != (token == d.token) {
			t.Fatal(w.Code)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestReadOnlyAppLayout(t *testing.T) {
	h := New(nil)
	d := h.replaceInline(document{page: new(mygo.Page), inline: true, item: genui.Item{InstanceID: "demo", Canvas: &genui.CanvasDoc{Origin: genui.OriginMCPApp, MCPApp: &genui.MCPAppMeta{ServerName: "test"}}}})
	h.errors[d.token] = "error"
	d.token = ""
	d = h.replaceInline(d)
	if len(h.errors) != 0 {
		t.Fatal("stale token")
	}
	var resized, expanded int
	h.Protocol.onResize = func(_ document, height float32) {
		if height == 240 {
			resized++
		}
	}
	h.Protocol.onExpand = func(document) { expanded++ }
	for body, want := range map[string]int{
		`{"jsonrpc":"2.0","method":"ui/notifications/size-changed","params":{"height":240}}`:         204,
		`{"jsonrpc":"2.0","method":"ui/size-changed","params":{"height":240}}`:                       204,
		`{"jsonrpc":"2.0","id":1,"method":"ui/request-display-mode","params":{"mode":"fullscreen"}}`: 204,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"x"}}`:                       403,
	} {
		r := httptest.NewRequest("POST", "mcpapp://demo/_pico/mcp-rpc", strings.NewReader(body))
		r.Header.Set("X-Pico-Token", d.token)
		w := httptest.NewRecorder()
		h.Protocol.serve(w, r, d.page)
		if w.Code != want {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	if resized != 2 || expanded != 1 {
		t.Fatal(resized, expanded)
	}
}

func TestAppReplySnapshot(t *testing.T) {
	var p Protocol
	page := new(mygo.Page)
	d := p.put(document{page: page, item: genui.Item{InstanceID: "x", Revision: 2, Canvas: &genui.CanvasDoc{Origin: genui.OriginMCPApp}}})
	d.page = new(mygo.Page)
	d.item.Revision++
	p.put(d)
	pages := p.appPages("x", 2)
	if len(pages) != 1 || pages[0] != page || !p.mu.TryLock() {
		t.Fatal("reply targets must be filtered and unlocked")
	}
	p.mu.Unlock()
}
