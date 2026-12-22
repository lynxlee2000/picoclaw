package a2ui

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestOfficialSchema(t *testing.T) {
	if _, e := schemas(); e != nil {
		t.Fatal(e)
	}
}

func msg(s string) Message { return Message(s) }
func TestStandardSurfaceLifecycle(t *testing.T) {
	create := msg(`{"version":"1.0","createSurface":{"surfaceId":"form","components":[{"id":"root","component":"Column","children":["name","submit"]},{"id":"name","component":"TextField","label":"Name","value":{"@path":"/name"}},{"id":"submit","component":"Button","child":"label","action":{"event":{"name":"save","context":{"name":{"@path":"/name"}}}}},{"id":"label","component":"Text","text":"Save"}],"dataModel":{"name":"Lee"}}}`)
	s, e := (State{}).Apply([]Message{create, msg(`{"version":"1.0","createSurface":{"surfaceId":"other"}}`)}, "form", nil)
	if e != nil {
		t.Fatal(e)
	}
	next, e := s.Apply([]Message{msg(`{"version":"1.0","updateDataModel":{"surfaceId":"form","path":"/name","value":"New"}}`), msg(`{"version":"1.0","updateComponents":{"surfaceId":"form","components":[{"id":"label","component":"Text","text":"Submit"}]}}`)}, "", nil)
	if e != nil {
		t.Fatal(e)
	}
	a, b := s.Surfaces[0], next.Surfaces[0]
	if a.Revision == b.Revision || Resolve(a.DataModel(), "/name") != "Lee" || Resolve(b.DataModel(), "/name") != "New" || b.Components()[3]["text"] != "Submit" || next.Surfaces[1].Revision != s.Surfaces[1].Revision {
		t.Fatal("invalid checkpoint")
	}
	if _, e := DecodeSurface(b.Messages); e != nil {
		t.Fatal(e)
	}
	cleared, e := next.Apply([]Message{msg(`{"version":"1.0","deleteSurface":{"surfaceId":"form"}}`)}, "", nil)
	if e != nil || len(cleared.Surfaces) != 1 || cleared.Surfaces[0].SurfaceID != "other" {
		t.Fatal(cleared, e)
	}
}
func TestRejectUnknownAndUnsafeComponents(t *testing.T) {
	for _, bad := range []string{
		`{"id":"root","component":"Unknown"}`, `{"id":"root","component":"Button","text":"wrong"}`,
		`{"id":"root","component":"Column","children":["root"]}`, `{"id":"root","component":"Text","text":{"@call":"eval","args":{}}}`,
		`{"id":"root","component":"McpApp","@catalogId":"https://a2ui.org/specification/v1_0/catalogs/mcp/catalog.json","htmlContent":"<main/>","allowedTools":["exec"]}`,
	} {
		s, e := (State{}).Apply([]Message{msg(`{"version":"1.0","createSurface":{"surfaceId":"bad","components":[` + bad + `]}}`)}, "", nil)
		if e == nil || len(s.Surfaces) != 0 {
			t.Fatalf("accepted %s", bad)
		}
	}
}

func TestBlockedPathsAndURLs(t *testing.T) {
	for _, key := range []string{"__proto__", "prototype", "constructor"} {
		if _, err := SetData(nil, "/safe/"+key+"/x", "v"); err == nil {
			t.Fatal(key)
		}
		if _, err := SetData(nil, "/safe", Component{key: 1}); err == nil {
			t.Fatal(key)
		}
		if _, err := (State{}).Apply([]Message{msg(`{"version":"1.0","createSurface":{"surfaceId":"s","dataModel":{"nested":{"` + key + `":{}}}}}`)}, "", nil); err == nil {
			t.Fatal(key)
		}
	}
	for _, url := range []string{`"file:///tmp/test"`, `{"@call":"formatString","args":{"value":"file:///tmp/test"}}`, `{"@path":"item/url"}`, `{"@path":"/url"}`} {
		_, e := (State{}).Apply([]Message{msg(`{"version":"1.0","createSurface":{"surfaceId":"s","dataModel":{"url":"file:///tmp/test"},"components":[{"id":"root","component":"Image","url":` + url + `}]}}`)}, "", nil)
		if e == nil {
			t.Fatal(url)
		}
	}
}

func TestUpstreamExamples(t *testing.T) {
	files, err := filepath.Glob("testdata/basic/*.json")
	if err != nil || len(files) != 6 {
		t.Fatal(files, err)
	}
	for _, path := range files {
		t.Run(filepath.Base(path), func(t *testing.T) {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var example struct{ Messages []Message }
			if err = json.Unmarshal(b, &example); err != nil {
				t.Fatal(err)
			}
			var live State
			for _, message := range example.Messages {
				live, err = live.Apply([]Message{message}, "", nil)
				if err != nil {
					t.Fatal(err)
				}
			}
			if len(live.Surfaces) != 1 || len(live.Surfaces[0].Components()) == 0 {
				t.Fatal("empty result")
			}
			current := live.Surfaces[0]
			restored, err := DecodeSurface(current.Messages)
			if err != nil || !reflect.DeepEqual(restored.Components(), current.Components()) || !reflect.DeepEqual(restored.DataModel(), current.DataModel()) {
				t.Fatal("checkpoint mismatch", err)
			}
		})
	}
}

func TestNestedResourcePolicies(t *testing.T) {
	for _, bad := range []string{
		`{"id":"root","component":"Video","url":"https://example.com/movie","posterUrl":"file:///private"}`,
		`{"id":"root","component":"MediaList","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","items":{"@path":"/items"}}`,
		`{"id":"root","component":"Timeline","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","items":[{"image":"file:///private"}]}`,
		`{"id":"root","component":"Overlay","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","background":"file:///private","children":[]}`,
		`{"id":"root","component":"McpApp","@catalogId":"https://a2ui.org/specification/v1_0/catalogs/mcp/catalog.json","htmlContent":"Hi","data":{"paths":{"shared":"/constructor/foo"}}}`,
		`{"id":"root","component":"Graphic","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","viewBox":"0 0 10 10","elements":[{"tag":"foreignObject"}]}`,
	} {
		raw := msg(`{"version":"1.0","createSurface":{"surfaceId":"demo","components":[` + bad + `],"dataModel":{"items":[{"action":{"functionCall":{"@call":"openUrl","args":{"url":"file:///private"}}}}]}}}`)
		if _, e := DecodeSurface([]Message{raw}); e == nil {
			t.Fatalf("unexpected resource %s", bad)
		}
	}
}

func TestMediaReferenceIsOneEscapedID(t *testing.T) {
	for _, v := range []struct {
		path string
		ok   bool
	}{
		{"/pico/media/report%201", true}, {"/pico/media/1", true}, {"/pico/media/", false}, {"/pico/media/..", false}, {"/pico/media/a%2Fb", false}, {"/pico/media/a%252Fb", false}, {"/pico/media/id?download", false},
	} {
		if ((resourceScope{}).checkURL(v.path, false) == nil) != v.ok {
			t.Fatal(v.path)
		}
	}
}

func TestTemplateResourceScopes(t *testing.T) {
	create := msg(`{"version":"1.0","createSurface":{"surfaceId":"list","components":[
 {"id":"root","component":"List","children":{"path":"/breeds","componentId":"row"}},
 {"id":"row","component":"Column","children":["image","button","nested"]},
 {"id":"image","component":"Image","url":{"@path":"url"}},
 {"id":"button","component":"Button","child":"label","action":{"functionCall":{"@call":"openUrl","args":{"url":{"@path":"link"}}}}},
 {"id":"label","component":"Text","text":"Visit"},
 {"id":"nested","component":"List","children":{"componentId":"icon","path":"icons"}},
 {"id":"icon","component":"Image","url":{"@path":"src"}}
 ],"dataModel":{"breeds":[{"url":"https://example.org/1"},{"url":"https://example.org/2","link":"https://example.org","icons":[{"src":"https://example.org/a"}]}]}}}`)
	state, err := (State{}).Apply([]Message{create}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/breeds/1/url", "/breeds/1/link", "/breeds/1/icons/0/src"} {
		update := msg(`{"version":"1.0","updateDataModel":{"surfaceId":"list","path":"` + path + `","value":"file:///private"}}`)
		if _, err := state.Apply([]Message{update}, "", nil); err == nil {
			t.Fatal("accepted unsafe resource", path)
		}
	}
	shared := msg(`{"version":"1.0","updateComponents":{"surfaceId":"list","components":[{"id":"outside","component":"Card","child":"image"}]}}`)
	if _, err := state.Apply([]Message{shared}, "", nil); err == nil {
		t.Fatal("accepted relative URL outside template")
	}
}

func TestRejectAmbiguousBindingPaths(t *testing.T) {
	for _, tc := range []struct{ name, component string }{
		{"template suffix", `{"id":"root","component":"List","children":{"componentId":"child","path":"/rows/"}}`},
		{"template root", `{"id":"root","component":"List","children":{"componentId":"child","path":"/"}}`},
		{"image", `{"id":"root","component":"Image","url":{"@path":"//url"}}`},
		{"nested segment", `{"id":"root","component":"Image","url":{"@path":"/rows//0/url"}}`},
		{"relative image", `{"id":"root","component":"List","children":{"componentId":"image","path":"/rows"}},{"id":"image","component":"Image","url":{"@path":"url/"}}`},
		{"media items", `{"id":"root","component":"MediaList","@catalogId":"` + CustomCatalog + `","items":{"@path":"/rows/"}}`},
		{"openUrl", `{"id":"root","component":"Button","child":"child","action":{"functionCall":{"@call":"openUrl","args":{"url":{"@path":"//link"}}}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := msg(`{"version":"1.0","createSurface":{"surfaceId":"paths","components":[{"id":"child","component":"Text","text":"Visit"},` + tc.component + `],"dataModel":{"rows":[{"url":"https://example.org"}]}}}`)
			if _, err := (State{}).Apply([]Message{raw}, "", nil); !errors.Is(err, ErrPath) {
				t.Fatalf("expected path rejection, got %v", err)
			}
		})
	}
	for _, path := range []string{"", "/", "/rows/0/url", "/a~1b/~0key"} {
		if _, err := tokens(path); err != nil {
			t.Fatalf("valid path %q: %v", path, err)
		}
	}
	if _, err := SetData(nil, "/rows//url", "value"); !errors.Is(err, ErrPath) {
		t.Fatalf("ambiguous update: %v", err)
	}
}
