package a2ui

import (
	"strings"
	"testing"
)

func TestParsePartialObject_EdgeCases(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		wantOK bool
		check  func(t *testing.T, got map[string]any)
	}{
		{
			name:   "empty",
			input:  "",
			wantOK: false,
		},
		{
			name:   "unclosed string with Chinese",
			input:  `{"layout":[{"component":"Text","text":"## 今日报告\n北京晴`,
			wantOK: true,
			check: func(t *testing.T, got map[string]any) {
				layout := got["layout"].([]any)
				first := layout[0].(map[string]any)
				if first["text"] != "## 今日报告\n北京晴" {
					t.Fatalf("text = %q", first["text"])
				}
			},
		},
		{
			name:   "dangling backslash and partial unicode escape",
			input:  `{"text":"hello \u4e`,
			wantOK: true,
			check: func(t *testing.T, got map[string]any) {
				if got["text"] != "hello " {
					t.Fatalf("text = %q, want %q", got["text"], "hello ")
				}
			},
		},
		{
			name:   "trailing backslash at end of string",
			input:  `{"text":"line1\`,
			wantOK: true,
			check: func(t *testing.T, got map[string]any) {
				if got["text"] != "line1" {
					t.Fatalf("text = %q, want %q", got["text"], "line1")
				}
			},
		},
		{
			name:   "dangling key and colon",
			input:  `{"a":1,"b":`,
			wantOK: true,
			check: func(t *testing.T, got map[string]any) {
				if len(got) != 1 || got["a"] != float64(1) {
					t.Fatalf("got = %#v", got)
				}
			},
		},
		{
			name:   "incomplete key name",
			input:  `{"a":"ok","incomp`,
			wantOK: true,
			check: func(t *testing.T, got map[string]any) {
				if len(got) != 1 || got["a"] != "ok" {
					t.Fatalf("got = %#v", got)
				}
			},
		},
		{
			name:   "incomplete number and boolean",
			input:  `{"a":12,"b":12.`,
			wantOK: true,
			check: func(t *testing.T, got map[string]any) {
				if len(got) != 1 || got["a"] != float64(12) {
					t.Fatalf("got = %#v", got)
				}
			},
		},
		{
			name:   "incomplete literal in array",
			input:  `{"values":[1,2,tru`,
			wantOK: true,
			check: func(t *testing.T, got map[string]any) {
				vals := got["values"].([]any)
				if len(vals) != 2 {
					t.Fatalf("values = %#v", vals)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParsePartialObject(tc.input)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (got=%#v)", ok, tc.wantOK, got)
			}
			if ok && tc.check != nil {
				tc.check(t, got)
			}
		})
	}
}

func TestCompilePreview_LayoutByteByByteProgressive(t *testing.T) {
	full := `{
		"layout": [
			{"component": "Text", "text": "## Q4 Revenue\nStreaming summary for **desktop**."},
			{"component": "Row", "children": [
				{"component": "Metric", "label": "MRR", "value": "$120k"},
				{"component": "Metric", "label": "Growth", "value": "+18%"}
			]},
			{"component": "Chart", "title": "Monthly", "variant": "bar", "labels": ["Oct", "Nov", "Dec"], "values": [30, 42, 48]},
			{"component": "ChoicePicker", "label": "Region", "options": ["US", "EU", "APAC"], "value": "US"},
			{"component": "Button", "text": "Export CSV", "event": "export"}
		]
	}`

	var firstTextID string
	sawStreamingText := false
	sawChart := false
	sawButton := false
	var rev uint64

	for i := 1; i <= len(full); i++ {
		prefix := full[:i]
		// Ensure valid UTF-8 slice boundaries for multi-byte runes if any.
		rev++
		res, ok := CompilePreview(prefix, "rec1:0", "", rev)
		if !ok {
			continue
		}
		if res.Surface == nil || res.Surface.RootID() != "root" {
			t.Fatalf("prefix %d produced invalid root: %+v", i, res)
		}
		if res.Surface.InstanceID != "preview-rec1:0" {
			t.Fatalf("InstanceID = %q", res.Surface.InstanceID)
		}

		// Verify deterministic Text component ID stays stable across frames.
		for id, comp := range res.Surface.Components {
			if comp.Component == "Text" {
				txt, _ := comp.Props["text"].(string)
				if strings.HasPrefix(txt, "## Q4") {
					if firstTextID == "" {
						firstTextID = id
					} else if firstTextID != id {
						t.Fatalf("text component ID changed from %q to %q at byte %d", firstTextID, id, i)
					}
					if len(txt) < len("## Q4 Revenue\nStreaming summary for **desktop**.") {
						sawStreamingText = true
					}
				}
			}
			if comp.Component == "Chart" {
				sawChart = true
			}
			if comp.Component == "Button" {
				sawButton = true
			}
		}

		// While Chart is incomplete (title present, values not yet present),
		// the earlier Text component must still be rendered without failing the card.
		if strings.Contains(prefix, `"Monthly"`) && !strings.Contains(prefix, `[30, 42, 48]`) {
			if firstTextID == "" {
				t.Fatalf("expected earlier Text to remain visible while Chart is incomplete at byte %d", i)
			}
			if _, ok := res.Surface.Components[firstTextID]; !ok {
				t.Fatalf("earlier Text dropped while Chart was incomplete at byte %d", i)
			}
		}
	}

	if !sawStreamingText {
		t.Fatal("expected to observe partial text growing before string closed")
	}
	if !sawChart {
		t.Fatal("expected Chart to appear once its data became valid")
	}
	if !sawButton {
		t.Fatal("expected Button to appear by the end of the stream")
	}
}

func TestCompilePreview_MessagesProgressive(t *testing.T) {
	full := `{
		"messages": [
			{"version": "v1.0", "createSurface": {"surfaceId": "status-1", "catalogId": "https://picoclaw.dev/a2ui/catalog/v1"}},
			{"version": "v1.0", "updateComponents": {"surfaceId": "status-1", "components": [
				{"id": "root", "component": "Column", "children": ["h1", "p1"]},
				{"id": "h1", "component": "Text", "text": "Build Running"},
				{"id": "p1", "component": "Text", "text": "Compiling packages..."}
			]}}
		]
	}`

	sawPartialBeforeP1 := false
	sawBoth := false

	for i := 1; i <= len(full); i++ {
		prefix := full[:i]
		res, ok := CompilePreview(prefix, "msg1:0", "", uint64(i))
		if !ok {
			continue
		}
		_, hasH1 := res.Surface.Components["h1"]
		_, hasP1 := res.Surface.Components["p1"]
		if hasH1 && !hasP1 {
			sawPartialBeforeP1 = true
		}
		if hasH1 && hasP1 {
			sawBoth = true
		}
	}

	if !sawPartialBeforeP1 {
		t.Fatal("expected h1 to render before p1 completed in messages mode")
	}
	if !sawBoth {
		t.Fatal("expected both h1 and p1 to render by stream completion")
	}
}

func TestCompilePreview_TargetSurfaceResolution(t *testing.T) {
	raw := `{"surface_id":"card-42","layout":[{"component":"Text","text":"Updated"}]}`
	res, ok := CompilePreview(raw, "p1", "default-card", 1)
	if !ok {
		t.Fatal("expected preview to compile")
	}
	if res.TargetSurfaceID != "card-42" || res.Surface.ID != "card-42" {
		t.Fatalf("target = %q surface.ID = %q", res.TargetSurfaceID, res.Surface.ID)
	}

	rawImplicit := `{"layout":[{"component":"Text","text":"Implicit update"}]}`
	res, ok = CompilePreview(rawImplicit, "p2", "default-card", 1)
	if !ok {
		t.Fatal("expected implicit target preview to compile")
	}
	if res.TargetSurfaceID != "default-card" {
		t.Fatalf("TargetSurfaceID = %q, want default-card", res.TargetSurfaceID)
	}

	rawNew := `{"new_card":true,"layout":[{"component":"Text","text":"Brand new"}]}`
	res, ok = CompilePreview(rawNew, "p3", "default-card", 1)
	if !ok {
		t.Fatal("expected new_card preview to compile")
	}
	if res.TargetSurfaceID != "" {
		t.Fatalf("TargetSurfaceID = %q, want empty when new_card=true", res.TargetSurfaceID)
	}
}
