package audit

import (
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/genui"
)

func TestCanvasGate(t *testing.T) {
	for _, tc := range []struct {
		source, code, hint string
		severity           Severity
	}{
		{`<script src="https://cdn.jsdelivr.net/npm/chart.js"></script>`, "CANVAS_EXTERNAL_URL", "/_pico/lib/chart.min.js", SeverityError},
		{`<style>@import url(//fonts.googleapis.com/css)</style>`, "CANVAS_EXTERNAL_URL", "fonts", SeverityError},
		{`<script src="/_pico/lib/chart.min.js"></script>`, "CANVAS_UNDECLARED_LIB", "Add chart", SeverityError},
		{`<script src="/_pico/lib/d3-mini.min.js"></script>`, "CANVAS_UNDECLARED_LIB", "Remove", SeverityError},
		{`<style>html,body{background:#FFFFFF!important}</style>`, "CANVAS_HARDCODED_LIGHT_BG", "transparent", SeverityWarning},
		{`<body style="background-color:white">`, "CANVAS_HARDCODED_LIGHT_BG", "transparent", SeverityWarning},
		{`<script>document.write(1)</script>`, "CANVAS_BROKEN_SCRIPT", "DOM", SeverityError},
		{"<script>", "CANVAS_BROKEN_SCRIPT", "</script>", SeverityError},
		{"<style>", "CANVAS_BROKEN_SCRIPT", "</style>", SeverityError},
	} {
		got := AuditCanvas(&genui.CanvasDoc{Source: tc.source}, []string{"chart"})
		if len(got) == 0 || got[0].Severity != tc.severity || got[0].Code != tc.code || !strings.Contains(got[0].FixHint, tc.hint) {
			t.Errorf("%s: %+v", tc.source, got)
		}
	}
	for _, s := range []string{`<svg xmlns="http://www.w3.org/2000/svg"/>`, `<style>body{background:var(--bg,#fff)}</style>`, `<style>body{background:white}@media(prefers-color-scheme:dark){body{background:black}}</style>`, `<script src="/_pico/lib/chart.min.js"></script>`} {
		if got := AuditCanvas(&genui.CanvasDoc{Source: s, Libs: []string{"chart"}}, []string{"chart"}); len(got) > 0 {
			t.Error(got)
		}
	}
}

func TestCanvasHTMLWarnings(t *testing.T) {
	const (
		dark   = "CANVAS_HARDCODED_DARK_BG"
		light  = "CANVAS_HARDCODED_LIGHT_BG"
		height = "CANVAS_VIEWPORT_HEIGHT"
		unused = "CANVAS_UNUSED_INTERACTIVE"
	)
	for _, tc := range []struct {
		source      string
		interactive bool
		code, hint  string
	}{
		{`<style>body { background: #091019 }</style>`, false, dark, "var(--bg)"},
		{`<style>:root { --bg: #0d101a } body { background: var(--bg) }</style>`, false, dark, ":root"},
		{`<style>:root { --base: #0b111b } body { background: var(--base) }</style>`, false, dark, ":root"},
		{`<style>:root { color-scheme: dark; --base: #0b111c } body { background: var(--base) }</style>`, false, dark, ":root"},
		{`<style>body { background: radial-gradient(circle at 20% 0%, rgba(56,189,248,0.14), transparent 45%), #091019 }</style>`, false, dark, "--bg"},
		{`<style>body{background:#091019}@media (prefers-color-scheme: dark){body{background:#000}}</style>`, false, dark, "--bg"},
		{`<style>:root { --bg: #fff } body { background: var(--bg) }</style>`, false, light, "transparent"},
		{`<html style="background-color:BLACK">`, false, dark, "var(--surface)"},
		{`<body style="--bg:#123">`, false, dark, "var(--text)"},
		{`<style>html,body{background:#0d101aff!important}</style>`, false, dark, "onThemeChange"},
		{`<style>html{background:rgb(9 16 25)}</style>`, false, dark, "--bg"},
		{`<style>body{background-color:rgba(9,16,25,.95)}</style>`, false, dark, "--bg"},
		{`<style>:root{--bg:hsl(220, 25%, 8%)}</style>`, false, dark, "--bg"},
		{`<style>body{background:linear-gradient(135deg,#091019 10%,rgb(13,16,26))}</style>`, false, dark, "--bg"},
		{`<style>body{background:var(--bg, #091019)}</style>`, false, "", ""},
		{`<style>body{background:linear-gradient(#091019, var(--surface,#123))}</style>`, false, "", ""},
		{`<style>body .card{background:black} html > main{--bg:#123} body{background:#00000000}</style>`, false, "", ""},
		{`<style>body{background:#123}@media (prefers-color-scheme: light){body{background:white}}</style>`, false, "", ""},
		{`<style>:root{--bg:#123}[data-theme="light"]{--bg:#fff}</style>`, false, "", ""},
		{`<style>body{background:#123}body.light{background:white}</style>`, false, "", ""},
		{`<body style="background:black"><script>picoclaw.onThemeChange(draw)</script>`, false, "", ""},
		{`<body style="background:black"><script>if (!window.picoclaw.theme.dark) document.body.style.background='white'</script>`, false, "", ""},
		{`<style>/* .light */body{background:#123}</style><script>// picoclaw.onThemeChange(draw)</script>`, false, dark, "--bg"},
		{`<html data-theme="dark"><style>:root{--bg:#091019}</style>`, false, dark, "--bg"},
		{`<body style="background:black"><script>console.log(window.picoclaw.theme)</script>`, false, dark, "--bg"},
		{`<style>body{background:linear-gradient(#123, white)}</style>`, false, "", ""},
		{`<style>.panel{max-height: 87vh}</style>`, false, height, "vh"},
		{`<div style="min-height: 100dvh"></div>`, false, height, "px"},
		{`<style>div{height:calc(90.5svh - 1rem)}</style><div style="height:75lvh"></div>`, false, height, "rem"},
		{`<style>p{/* max-height: 87vh */line-height:1vh}</style><p style="/*height:95dvh*/">100vh</p>`, false, "", ""},
		{`<p>height:100vh</p><script>const css = '<style>body{height:90vh}</style>'</script>`, false, "", ""},
		{`<button>Local</button>`, true, unused, "interactive"},
		{`<script>// window.picoclaw.sendAction('apply')</script>`, true, unused, "sendAction"},
		{`<p>sendAction()</p><script>/* sendAction() */ const s = 'sendAction()'</script>`, true, unused, "sendAction"},
		{`<script>window.picoclaw.sendAction("apply", {})</script>`, true, "", ""},
		{`<script>const url='https://example.org'; /* local */ picoclaw.sendAction("apply")</script>`, true, "", ""},
		{`<button onclick="picoclaw.sendAction ('apply', {})">Apply</button>`, true, "", ""},
		{`<button>Local</button>`, false, "", ""},
	} {
		got := AuditCanvas(&genui.CanvasDoc{Source: tc.source, Interactive: tc.interactive}, nil)
		if tc.code == "" {
			if len(got) != 0 {
				t.Errorf("%s: unexpected findings %v", tc.source, got)
			}
		} else if len(got) != 1 || got[0].Code != tc.code || got[0].Severity != SeverityWarning || !strings.Contains(got[0].FixHint, tc.hint) {
			t.Errorf("%s: want %s with hint %q, got %v", tc.source, tc.code, tc.hint, got)
		}
	}
}

func TestCanvasWarningKinds(t *testing.T) {
	for _, kind := range []genui.CanvasKind{"", genui.CanvasHTML, genui.CanvasSVG, genui.CanvasMermaid} {
		doc := genui.CanvasDoc{Kind: kind, Interactive: true, Source: `<style>:root{--bg:#091019;height:100vh}</style>`}
		want := 0
		if kind == "" || kind == genui.CanvasHTML {
			want = 3
		}
		if got := AuditCanvas(&doc, nil); len(got) != want {
			t.Errorf("kind %q: want %d warnings, got %v", kind, want, got)
		}
	}
}

func TestChartNestedBindings(t *testing.T) {
	c := &genui.CardDoc{Root: genui.Node{Type: "Chart", Props: map[string]any{"kind": "line", "path": "/selected", "series": []any{map[string]any{"data": map[string]any{"$": "slice(/samples,0)"}}}, "annotations": []any{map[string]any{"index": 0, "label": "{{at(/rows, /selected, 'name')}}"}}}}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	f := AuditCard(c)
	if len(f) != 1 || !strings.Contains(f[0].Error(), "/rows, /samples, /selected") {
		t.Fatal(f)
	}
	c.Data = map[string]any{"samples": []any{1}, "rows": []any{map[string]any{"name": "Test"}}, "selected": 0}
	if f := AuditCard(c); len(f) > 0 {
		t.Fatal(f)
	}
	c.Data["selected"] = "bad"
	if f := AuditCard(c); len(f) != 1 || f[0].Code != "CARD_CHART_SELECTION" {
		t.Fatal(f)
	}
}
func TestWorkspaceActionScope(t *testing.T) {
	for _, kind := range []string{"Table", "Tree", "Breadcrumbs"} {
		doc := genui.CardDoc{Data: map[string]any{"selected": nil}, Root: genui.Node{Type: kind, Props: map[string]any{"path": "/selected"}, Action: &genui.Action{Type: "submit", Event: "pick", Payload: map[string]any{"label": map[string]any{"@": "@item/label"}, "index": map[string]any{"@": "@index"}}}}}
		if f := AuditCard(&doc); len(f) != 0 {
			t.Error(kind, f)
		}
		delete(doc.Data, "selected")
		if f := AuditCard(&doc); len(f) != 1 || f[0].Message != "Missing bindings: /selected" {
			t.Error(kind, f)
		}
	}
}

func TestCardPaths(t *testing.T) {
	doc := genui.CardDoc{Data: map[string]any{"rows": []any{}, "n": 1}, Root: genui.Node{Type: "Stack", Each: "/rows", Children: []genui.Node{{Type: "Text", Props: map[string]any{"text": "{{ @item/name }} {{ @index }} {{ /n / 2 }} {{ '/literal' }}"}}}}}
	if got := AuditCard(&doc); len(got) > 0 {
		t.Fatal(got)
	}
	doc.Root.Props = map[string]any{"gap": map[string]any{"@": "/optional", "default": "sm"}}
	if err := doc.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := AuditCard(&doc); len(got) > 0 {
		t.Fatal(got)
	}
	doc.Root.Visible = map[string]any{"$": "/absent > 2"}
	doc.Root.Action = &genui.Action{Type: "submit", Event: "save", Payload: map[string]any{"name": map[string]any{"@": "/name"}}}
	got := AuditCard(&doc)
	if len(got) != 1 || got[0].Severity != SeverityError || !strings.Contains(got[0].Message, "/absent, /name") {
		t.Fatal(got)
	}
}
func TestSoftWarnings(t *testing.T) {
	n := genui.Node{Type: "Stack", Props: map[string]any{"surface": "outlined"}}
	n.Children = []genui.Node{n}
	got := append(AuditCard(&genui.CardDoc{Root: n}), AuditCanvas(&genui.CanvasDoc{Source: "// TODO"}, nil)...)
	got = append(got, AuditFallback("A", "A")...)
	if len(got) != 3 {
		t.Fatal(got)
	}
	for _, f := range got {
		if f.Severity != SeverityWarning || f.FixHint == "" {
			t.Fatal(f)
		}
	}
}

func TestRangeSliderPointers(t *testing.T) {
	doc := genui.CardDoc{Root: genui.Node{Type: "RangeSlider", Props: map[string]any{"minPath": "/lo", "maxPath": "/hi"}}}
	if got := AuditCard(&doc); len(got) != 1 || got[0].Code != "CARD_BROKEN_POINTER" || !strings.Contains(got[0].Message, "/hi, /lo") {
		t.Fatal(got)
	}
	doc.Data = map[string]any{"lo": 0, "hi": 1}
	if got := AuditCard(&doc); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestCardInputBindingRequiresInitialState(t *testing.T) {
	doc := genui.CardDoc{Root: genui.Node{Type: "Stepper", Props: map[string]any{"path": "/qty"}}}
	if got := AuditCard(&doc); len(got) != 1 || got[0].Code != "CARD_BROKEN_POINTER" {
		t.Fatal(got)
	}
	doc.Data = map[string]any{"qty": 0}
	if got := AuditCard(&doc); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestLoadContexts(t *testing.T) {
	for _, source := range []string{`<p>Todo List https://example.org</p>`, `<script>foo( // comment
 const x = // comment
 s.startsWith("//"); /* fetch("https://example.org") */ const text='fetch("https://example.org")'</script>`, `<style>body .card, html > main{background:white}</style>`, `<script src="/_pico/lib/custom.min.js"></script>`} {
		if got := AuditCanvas(&genui.CanvasDoc{Source: source, Libs: []string{"custom"}}, []string{"custom"}); len(got) > 0 {
			t.Error(source, got)
		}
	}
	if got := AuditCanvas(&genui.CanvasDoc{Kind: genui.CanvasMermaid, Source: `graph TD; A["https://example.org <script>"]`}, nil); len(got) > 0 {
		t.Error(got)
	}
	if got := AuditCanvas(&genui.CanvasDoc{Source: `<a href="https://host">docs</a>`}, nil); len(got) > 0 {
		t.Error("normal hyperlink should be allowed:", got)
	}
	for _, source := range []string{`<img srcset="local 1x, //example.org 2x">`, `<style>@import "https://example.org";</style>`, `<div style="background:url(//example.org)">`, `<form action="//host">`, `<video poster="//host">`, `<link rel="stylesheet" href="https://host/a.css">`} {
		assertBlocked(t, source)
	}
	for _, js := range []string{`fetch("/local");fetch("//host")`, `new WebSocket("wss://host")`, `new EventSource("https://host")`, `import("//host")`, `new Image().src="//host"`, `new XMLHttpRequest().open("GET","https://host")`} {
		assertBlocked(t, "<script>"+js+"</script>")
	}
	for _, s := range []string{"<style>:root{background:white}</style>", "TODO: finish", "<!-- FIXME -->"} {
		if len(AuditCanvas(&genui.CanvasDoc{Source: s}, nil)) == 0 {
			t.Error(s)
		}
	}
}
func assertBlocked(t *testing.T, s string) {
	t.Helper()
	if got := AuditCanvas(&genui.CanvasDoc{Source: s}, nil); len(got) == 0 || got[0].Code != "CANVAS_EXTERNAL_URL" {
		t.Error(s, got)
	}
}
func TestScopedPathsAndMetadata(t *testing.T) {
	doc := genui.CardDoc{Data: map[string]any{"rows": []any{}}, Root: genui.Node{Each: "/rows", Props: map[string]any{"path": "@item/name", "title": "Todo List"}, Checks: []any{map[string]any{"condition": map[string]any{"$": "/enabled"}}}, Accessibility: map[string]any{"label": "{{ /label }}"}, Action: &genui.Action{Actions: []genui.Action{{Path: "@item/name"}, {Path: "/missing"}}}}}
	if got := AuditCard(&doc); len(got) != 1 || got[0].Message != "Missing bindings: /enabled, /label, /missing" {
		t.Fatal(got)
	}
}
