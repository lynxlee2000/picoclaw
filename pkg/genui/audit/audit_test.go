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
