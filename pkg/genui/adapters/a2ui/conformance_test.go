package a2ui

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/sipeed/picoclaw/pkg/genui"
)

func TestSurfaceRoundTrip(t *testing.T) {
	raw := []byte(`[{"createSurface":{"surfaceId":"s"}},{"updateComponents":{"surfaceId":"s","components":[
 {"id":"root","component":"Column","children":["list","btn","title"]},
 {"id":"title","component":"Text","usageHint":"h1","text":"Hello"},
 {"id":"list","component":"List","template":{"componentId":"name","dataBinding":"/rows"}},
 {"id":"name","component":"Text","text":{"path":"name"}},
 {"id":"btn","component":"Button","text":"Save","action":{"name":"save","context":{"x":true}}}
 ]}},{"updateDataModel":{"surfaceId":"s","path":"/","value":{"rows":[{"name":"x"}]}}}]`)
	ops, e := DecodeToOps(raw)
	if e != nil || len(ops) != 1 {
		t.Fatal(ops, e)
	}
	c := ops[0].Card
	ch := c.Root.Children
	if ch[0].Each != "/rows" || obj(ch[0].Children[0].Props["text"])["@"] != "@item/name" || ch[1].Action.Event != "save" || ch[2].Props["role"] != "display" {
		t.Fatal(ch)
	}
	a, e := EncodeFromCard("s", c)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(a)
	got, e := DecodeToOps(b)
	if e != nil || !reflect.DeepEqual(got, ops) {
		t.Fatal(string(b), got, e)
	}
}
func TestRejectGraphs(t *testing.T) {
	for _, components := range []string{
		`[]`, `[{"id":"x","component":"Column"}]`,
		`[{"id":"root","component":"Column","children":["root"]}]`,
		`[{"id":"root","component":"Column"},{"id":"x","component":"Divider"}]`,
		`[{"id":"root","component":"Column"},{"id":"root","component":"Divider"}]`,
		`[{"id":"root","component":"Column","children":["missing"]}]`,
	} {
		if _, e := DecodeToOps([]byte(`{"updateComponents":{"surfaceId":"s","components":` + components + `}}`)); e == nil {
			t.Error(components)
		}
	}
	for _, size := range []int{20, 21, 384, 385} {
		nodes := []any{}
		refs := []any{}
		for i := 0; i < size; i++ {
			id := fmt.Sprint(i)
			if i == 0 {
				id = "root"
			} else {
				refs = append(refs, id)
			}
			v := object{"id": id, "component": "Column"}
			if size <= 21 && i+1 < size {
				v["children"] = []any{fmt.Sprint(i + 1)}
			}
			nodes = append(nodes, v)
		}
		if size > 21 {
			obj(nodes[0])["children"] = refs
		}
		_, e := tree("root", nodes)
		if (e == nil) != (size == 20 || size == 384) {
			t.Fatal(size, e)
		}
	}
}
func TestPatchDeleteActionFallback(t *testing.T) {
	ops, e := DecodeToOps([]byte(`[{"updateDataModel":{"surfaceId":"a","path":"/x","value":3}},{"deleteSurface":{"surfaceId":"a"}}]`))
	if e != nil || ops[0].Patches[0].Path != "/x" || ops[1].Kind != genui.OpDelete {
		t.Fatal(ops, e)
	}
	ev := genui.ClientEvent{ID: "a", InstanceID: "i", Kind: genui.KindCard, Revision: 7, Name: "go", Payload: object{"ok": true}}
	b, _ := EncodeUserAction(ev)
	got, e := DecodeUserAction(b)
	if e != nil || !reflect.DeepEqual(ev, got) {
		t.Fatal(got, e)
	}
	a, e := EncodeFromItem(genui.Item{ID: "canvas", Canvas: &genui.CanvasDoc{Source: "secret", Summary: "preview"}})
	b, _ = json.Marshal(a)
	ops, e = DecodeToOps(b)
	if e != nil || ops[0].Card.Root.Props["text"] != "[Canvas] preview" {
		t.Fatal(e, string(b))
	}
}

func TestBasicControls(t *testing.T) {
	for _, tc := range []struct{ component, props, kind string }{
		{"TextField", `"text":{"path":"/value"}`, "TextField"},
		{"Slider", `"value":{"path":"/value"},"minValue":0,"maxValue":100`, "Slider"},
		{"CheckBox", `"value":{"path":"/value"}`, "CheckBox"},
		{"DateTimeInput", `"value":{"path":"/value"},"enableDate":true`, "DateTime"},
		{"MultipleChoice", `"selections":{"path":"/value"},"options":[{"label":"first","value":"a"}]`, "Choice"},
		{"Icon", `"name":"star"`, "Badge"},
		{"Image", `"url":"https://example.com/p.png"`, "Image"},
	} {
		t.Run(tc.component, func(t *testing.T) {
			raw := fmt.Sprintf(`{"updateComponents":{"surfaceId":"form","components":[{"id":"root","component":%q,%s}]}}`, tc.component, tc.props)
			ops, e := DecodeToOps([]byte(raw))
			if e != nil || ops[0].Card.Root.Type != tc.kind {
				t.Fatal(ops, e)
			}
			a, e := EncodeFromCard("form", ops[0].Card)
			if e != nil {
				t.Fatal(e)
			}
			b, _ := json.Marshal(a)
			round, e := DecodeToOps(b)
			if e != nil || round[0].Card.Root.Type != tc.kind {
				t.Fatal(string(b), e)
			}
		})
	}
}
