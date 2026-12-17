package genui

import (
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
		"Stack": {"dir": "row", "gap": "sm"}, "Grid": {"cols": 2, "minWidth": 8}, "Overlay": {"scrim": true}, "ScrollRow": {"width": 10}, "Tabs": {"path": "/tab"}, "Collapsible": {"open": true}, "Modal": {"trigger": "Details"}, "Divider": {},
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
