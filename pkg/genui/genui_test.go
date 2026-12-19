package genui

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCanvasAtomicHistoryAndReplay(t *testing.T) {
	var r Replay
	var s Snapshot
	op := Op{Kind: OpUpsertCanvas, ID: "demo", Canvas: &CanvasDoc{Kind: CanvasHTML, Source: "v0", Interactive: true}}
	for j := 0; j < 9; j++ {
		if j > 0 {
			op = Op{Kind: OpPatchCanvas, ID: "demo", Edits: []Edit{{fmt.Sprint("v", j-1), fmt.Sprint("v", j)}}}
		}
		next, d, err := s.Apply([]Op{op}, "demo", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err = r.Append(d); err != nil {
			t.Fatal(err)
		}
		if j > 0 && s.Items[0].Canvas.Source == next.Items[0].Canvas.Source {
			t.Fatal("mutated prior snapshot")
		}
		s = next
	}
	i := s.Items[0]
	if len(i.History) != MaxCanvasHistory || i.History[0].Canvas.Source != "v3" {
		t.Fatal(i.History)
	}
	restored, e := r.Snapshot()
	if e != nil || !reflect.DeepEqual(s, restored) {
		t.Fatal(restored, e)
	}
	ev := ClientEvent{ID: i.ID, InstanceID: i.InstanceID, Kind: i.Kind, Name: "save", Revision: i.Revision}
	if s.CheckEvent(ev) != nil {
		t.Fatal("fresh event")
	}
	ev.Revision--
	if s.CheckEvent(ev) == nil {
		t.Fatal("stale event")
	}
	op.Edits = []Edit{{"v8", "hello"}, {"missing", "world"}}
	if next, d, e := s.Apply([]Op{op}, "", time.Now()); e == nil || d != nil || next.Items[0].Canvas.Source != "v8" {
		t.Fatal(next, d, e)
	}
	for _, c := range []CanvasDoc{{Kind: "js", Source: "x"}, {Kind: CanvasSVG, Source: strings.Repeat("x", MaxCanvasBytes+1)}, {Kind: CanvasHTML, Source: " ", AspectHint: "invalid"}} {
		if c.Validate() == nil {
			t.Fatal(c.Kind)
		}
	}
}

func TestCardPatchAndEvents(t *testing.T) {
	c := CardDoc{Root: Node{Type: "Stack", Children: []Node{{Type: "Button", ID: "b", Props: map[string]any{"text": "Save"}, Action: &Action{Type: "submit", Event: "save"}}}}}
	s, _, err := (Snapshot{}).Apply([]Op{{ID: "a", Kind: OpUpsertCard, Card: &c}}, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	i := s.Items[0]
	ev := ClientEvent{ID: "a", Kind: KindCard, InstanceID: i.InstanceID, Revision: i.Revision, Name: "save"}
	if s.CheckEvent(ev) != nil {
		t.Fatal("submit")
	}
	ev.Name = "forged"
	if s.CheckEvent(ev) == nil {
		t.Fatal("forged")
	}
	ev.Name = "save"
	ev.Payload = map[string]any{"x": strings.Repeat("x", MaxActionPayloadBytes)}
	if s.CheckEvent(ev) == nil {
		t.Fatal("oversized")
	}
	next, _, err := s.Apply([]Op{{ID: "a", Kind: OpPatchCard, Patches: []Patch{{Path: "/a~1b/~0", Value: "ok"}, {NodeID: "b", Node: &Node{Type: "Divider"}}}}}, "", time.Now())
	if err != nil || i.Card.Root.Children[0].Type != "Button" || next.Items[0].Card.Root.Children[0].Type != "Divider" {
		t.Fatal(err)
	}
	if v, ok := GetPointer(next.Items[0].Card.Data, "/a~1b/~0"); !ok || v != "ok" {
		t.Fatal(v)
	}
	if NewDataEditor(&c).SetData("/bad~2", 1) == nil || NewDataEditor(&c).SetData("/x", strings.Repeat("z", MaxCardDataBytes)) == nil {
		t.Fatal("invalid data")
	}
}

func TestCatalogAndPreview(t *testing.T) {
	for _, n := range []Node{{Type: "Script"}, {Type: "Grid", Props: map[string]any{"cols": 7}}, {Type: "Image", Props: map[string]any{"url": "javascript:alert()"}}, {Type: "Button", Action: &Action{Type: "openUrl", URL: "file:///tmp"}, Props: map[string]any{"text": "X"}}, {Type: "Graphic", Props: map[string]any{"viewBox": "0 0 10 10", "elements": []any{map[string]any{"tag": "rect", "onclick": "evil"}}}}} {
		if (CardDoc{Root: n}).Validate() == nil {
			t.Error(n.Type)
		}
	}
	n := Node{Type: "Divider"}
	for range MaxCardDepth {
		n = Node{Type: "Stack", Children: []Node{n}}
	}
	if (CardDoc{Root: n}).Validate() == nil {
		t.Fatal("too deep")
	}
	if c, ok := CompileCardPreview(`{"card":{"root":{"type":"Text","props":{"text":"Hi`); !ok || c.Root.Props["text"] != "Hi" {
		t.Fatal(c)
	}
	// Progressive streaming: keep completed siblings while pruning an incomplete trailing node.
	partial := `{"card":{"surface":"defa","root":{"type":"Stack","children":[{"type":"Text","props":{"text":"Done"}},{"type":"Button","props":{"text":"Submit"}},{"type":"Chart","props":{"kind":"ba`
	if c, ok := CompileCardPreview(partial); !ok || len(c.Root.Children) != 2 || c.Root.Children[0].Props["text"] != "Done" || c.Root.Children[1].Type != "Button" {
		t.Fatalf("progressive preview failed: ok=%v card=%+v", ok, c)
	}
	if title, k, chunk, ok := ExtractCanvasPreview(`{"kind":"svg","title":"D","source":"<svg`); !ok || title != "D" || k != CanvasSVG || chunk != "<svg" {
		t.Fatal(title, k, chunk)
	}
	if title, k, chunk, ok := ExtractCanvasPreview(`{"kind":"html","source":"<div>hi`); !ok || title != "Canvas" || k != CanvasHTML || chunk != "<div>hi" {
		t.Fatal(title, k, chunk)
	}
}

func TestEveryPrimitiveAndAction(t *testing.T) {
	props := map[string]map[string]any{
		"RangeSlider": {"path": "/range"}, "Combobox": {"path": "/choice", "options": []any{"A"}}, "TokenField": {"path": "/tags"}, "Calendar": {"path": "/day"},
		"NumberInput": {"path": "/n"}, "Rating": {"value": 3}, "ColorPicker": {"path": "/color"}, "ToggleGroup": {"path": "/mode", "options": []any{"A"}},
		"Split": {}, "Tree": {"items": []any{}}, "Accordion": {"items": []any{map[string]any{"title": "Help", "text": "Ready"}}}, "Breadcrumbs": {"items": []any{"Home"}}, "Popover": {"trigger": "Help"},
		"Hero": {"title": "Trip"}, "KeyValue": {"items": []any{map[string]any{"label": "Total", "value": 2}}}, "Comparison": {"columns": []any{"A"}, "rows": []any{}}, "Gauge": {"value": 80}, "MediaList": {"items": []any{}},
		"Stack": {"dir": "row", "gap": "sm"}, "Grid": {"cols": 2, "minWidth": 8}, "Overlay": {"scrim": "dark"}, "ScrollRow": {"width": 10, "arrows": true}, "Tabs": {"path": "/tab"}, "Collapsible": {"open": true}, "Modal": {"trigger": "Details"}, "Divider": {},
		"Text": {"text": "{{ /value }}"}, "Metric": {"label": "Cost", "value": map[string]any{"@": "/value"}, "sparkline": []any{1, 2, 3}}, "Badge": {"text": "New", "style": "soft"}, "Callout": {"title": "Heads up"}, "Timeline": {"items": []any{map[string]any{"title": "Arrive"}}},
		"Image": {"url": "https://example.org/a.jpg"}, "Graphic": {"viewBox": "0 0 10 10", "elements": []any{map[string]any{"tag": "circle", "cx": 2, "cy": 2, "r": 1, "fill": "#fff"}}}, "Progress": {"value": 0.2}, "Meter": {"value": 60}, "Chart": {"kind": "bar", "data": []any{1, 2}}, "Table": {"columns": []any{"x"}, "rows": []any{[]any{1}}}, "Code": {"code": "x"}, "Diff": {"before": "x", "after": "y"}, "Media": {"kind": "video", "url": "https://example.org/a.mp4"},
		"Button": {"text": "Go"}, "TextField": {"path": "/user"}, "Choice": {"path": "/tab", "options": []any{"a", "b"}}, "Switch": {"path": "/on"}, "CheckBox": {"path": "/done"}, "Slider": {"path": "/value"}, "Stepper": {"path": "/value"}, "DateTime": {"path": "/time"},
	}
	if len(props) != len(catalog) {
		t.Fatal("catalog coverage")
	}
	for typ, v := range props {
		t.Run(typ, func(t *testing.T) {
			n := Node{Type: typ, Props: v, Visible: map[string]any{"$": "/value > 0"}}
			if typ == "Split" {
				n.Children = []Node{{Type: "Divider"}, {Type: "Divider"}}
			}
			if typ == "Button" {
				n.Action = &Action{Type: "batch", Actions: []Action{{Type: "set", Path: "/tab", Value: 1}, {Type: "inc", Path: "/value", By: 1}, {Type: "reset", Path: "/filters"}, {Type: "toggle", Path: "/on"}, {Type: "openStage"}, {Type: "openUrl", URL: "https://example.org"}, {Type: "submit", Event: "ok"}}}
			}
			if e := (CardDoc{Root: n}).Validate(); e != nil {
				t.Fatal(e)
			}
			n.Props["arbitrary"] = true
			if (CardDoc{Root: n}).Validate() == nil {
				t.Fatal("unknown property")
			}
		})
	}
}

func TestGraphicAndLinkAllowlist(t *testing.T) {
	for _, v := range []map[string]any{
		{"tag": "script"}, {"tag": "image", "href": "https://example.org"}, {"tag": "path", "fill": "url(https://example.org)"}, {"tag": "g", "children": []any{map[string]any{"tag": "circle", "onload": "run"}}},
	} {
		if graphic([]any{v}, 0) {
			t.Error(v)
		}
	}
	for _, u := range []string{"javascript:alert(1)", "data:text/html,script", "file:///etc/passwd", "https://user:pw@example.org", "mailto:user@example.org%0d%0aBcc:other@example.org"} {
		if LinkURL(u) != "" {
			t.Error(u)
		}
	}
}

func TestCanvasExtensions(t *testing.T) {
	for _, invalid := range []CanvasDoc{{Placement: "panel"}, {Chrome: "plain"}, {MaxHeight: 159}, {MaxHeight: 681}, {Libs: []string{"../chart"}}, {Libs: []string{"chart", "chart"}}, {Origin: "unknown"}, {Origin: OriginMCPApp}, {MCPApp: &MCPAppMeta{}}} {
		invalid.Kind, invalid.Source = CanvasHTML, "<p>Hello</p>"
		if invalid.Validate() == nil {
			t.Errorf("accepted %+v", invalid)
		}
	}
	valid := CanvasDoc{Kind: CanvasHTML, Source: "Hello", Placement: PlacementInline, Chrome: ChromeFrameless, MaxHeight: 680, Libs: []string{"d3"}, Origin: OriginMCPApp, MCPApp: &MCPAppMeta{ServerName: "demo", ToolName: "show", ResourceURI: "ui://demo/app"}}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestGeneratedReference(t *testing.T) {
	ref := ComponentReference()
	if len(ref) > 3800 || len(catalog) != 48 {
		t.Fatal(len(ref), len(catalog))
	}
	for name := range catalog {
		if !strings.Contains(ref, "\n"+name) {
			t.Fatal(name)
		}
	}
	for _, scrim := range []string{"dark", "accent", "surface", "bottom", "top", "none", "invalid"} {
		c := CardDoc{Root: Node{Type: "Overlay", Props: map[string]any{"scrim": scrim}}}
		if (c.Validate() != nil) != (scrim == "invalid") {
			t.Fatal(scrim)
		}
	}
}

func TestCanvasV1WireShape(t *testing.T) {
	const raw = `{"kind":"html","source":"Hello","summary":"Intro","interactive":true,"aspectHint":"wide"}`
	var c CanvasDoc
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if b, err := json.Marshal(c); err != nil || string(b) != raw {
		t.Fatalf("v1 changed: %s %v", b, err)
	}
}

func TestRowActionAllowlist(t *testing.T) {
	for kind, key := range map[string]string{"Comparison": "columns", "MediaList": "items"} {
		action := map[string]any{"type": "submit", "event": "pick"}
		doc := CardDoc{Root: Node{Type: kind, Props: map[string]any{key: []any{map[string]any{"title": "One", "action": action}}}}}
		if kind == "Comparison" {
			doc.Root.Props["rows"] = []any{}
		}
		if err := doc.Validate(); err != nil || !doc.Root.accepts("pick", doc.Data) || doc.Root.accepts("other", doc.Data) {
			t.Fatal(kind, err)
		}
		action["event"] = ""
		if doc.Validate() == nil || doc.Root.accepts("", doc.Data) {
			t.Fatal("invalid row submit", kind)
		}
	}
}

func TestBindingObjectsAndBoundEvents(t *testing.T) {
	for range 100 {
		if bindings(map[string]any{"@": "/x", "default": "{{"}, 0) != nil {
			t.Fatal("scalar fallback is literal")
		}
		for _, v := range []map[string]any{{"@": "/x", "default": []any{}}, {"@": "/x", "extra": true}, {"$": "true", "@": "/x"}} {
			if bindings(v, 0) == nil {
				t.Fatal(v)
			}
		}
	}
	for typ, key := range map[string]string{"MediaList": "items", "Comparison": "columns"} {
		props := map[string]any{key: map[string]any{"@": "/items"}}
		if typ == "MediaList" {
			props["badge"] = "New"
			props["actionLabel"] = "Pick"
		} else {
			props["rows"] = []any{}
		}
		row := map[string]any{"action": map[string]any{"type": "submit", "event": "pick"}}
		doc := &CardDoc{Root: Node{Type: typ, Props: props}, Data: map[string]any{"items": []any{row}}}
		s := Snapshot{Items: []Item{{ID: "x", InstanceID: "y", Revision: 1, Kind: KindCard, Card: doc}}}
		ev := ClientEvent{ID: "x", InstanceID: "y", Revision: 1, Kind: KindCard, Name: "pick"}
		if doc.Validate() != nil || s.CheckEvent(ev) != nil {
			t.Fatal(typ)
		}
		row["action"] = "bad"
		if doc.Validate() == nil || s.CheckEvent(ev) == nil {
			t.Fatal("invalid action", typ)
		}
	}
}

func TestMCPAppCanvasBounds(t *testing.T) {
	m := &MCPAppMeta{ServerName: "s", ToolName: "t", ResourceURI: "ui://app", AllowConnect: []string{"wss://example.org:443"}, AllowResources: []string{"https://[::1]"}}
	c := CanvasDoc{Origin: OriginMCPApp, Kind: CanvasHTML, Source: "ok", MCPApp: m}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.Kind = CanvasSVG
	if c.Validate() == nil {
		t.Fatal("SVG app")
	}
	c.Kind = CanvasHTML
	for _, bad := range []string{"http://a", "https://a;script-src", "https://a b", "https://a'", "https://a:99999", "https://a..b", "https://a/path", "https://u@a", "https://a?", "https://a#"} {
		for _, field := range []*[]string{&m.AllowConnect, &m.AllowResources} {
			*field = []string{bad}
			if c.Validate() == nil {
				t.Fatal(bad)
			}
			*field = nil
		}
	}
	for _, field := range []*map[string]any{&m.ToolInput, &m.ToolResult} {
		*field = map[string]any{"x": strings.Repeat("x", MaxCardDataBytes)}
		if c.Validate() == nil {
			t.Fatal("oversize")
		}
		*field = nil
	}
}
func TestPreviewPrunesOnlyIncompleteBranch(t *testing.T) {
	c, ok := CompileCardPreview(`{"card":{"root":{"type":"Stack","children":[{"type":"Stack","children":[{"type":"Hero","props":{"title":"A"}},{"type":"Hero"}]},{"type":"Stack","children":[{"type":"Chart"}]}]}}}`)
	if !ok || len(c.Root.Children) != 1 || len(c.Root.Children[0].Children) != 1 || c.Validate() != nil {
		t.Fatal(c)
	}
}
