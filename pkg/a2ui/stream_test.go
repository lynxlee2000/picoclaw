package a2ui

import (
	"encoding/json"
	"fmt"
	"testing"
)

func BenchmarkSurfaceStream(b *testing.B) {
	s, err := (State{}).Apply([]Message{msg(`{"version":"1.0","createSurface":{"surfaceId":"counter","components":[{"id":"root","component":"Text","text":{"@path":"/value"}}]}}`)}, "", nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		raw := msg(fmt.Sprintf(`{"version":"1.0","updateDataModel":{"surfaceId":"counter","path":"/value","value":"sample%d"}}`, i))
		s, err = s.Apply([]Message{raw}, "", nil)
		if err != nil || len(s.Surfaces) != 1 || len(s.Surfaces[0].Messages) != 1 {
			b.Fatal(err)
		}
	}
}
func TestCatalogAndBindingLimits(t *testing.T) {
	for _, test := range []string{
		`{"component":"Text","id":"root","text":"ok","bogus":true}`,
		`{"component":"Text","id":"root","text":{"@path":"/__proto__/x"}}`,
		`{"component":"Button","id":"root","child":"root","action":{"event":{"name":"bad"}}}`,
		`{"component":"Text","id":"root","text":{"@call":"formatString","args":{"unknown":0}}}`,
		`{"component":"Text","id":"root","text":"ok","@catalogId":"file:///tmp/example"}`,
	} {
		_, err := (State{}).Apply([]Message{msg(`{"version":"1.0","createSurface":{"surfaceId":"surface","components":[` + test + `]}}`)}, "", nil)
		if err == nil {
			t.Errorf("accepted invalid component %s", test)
		}
	}
}
func TestBoundedSurfaceGraph(t *testing.T) {
	for _, size := range []int{32, 33, MaxComponents, MaxComponents + 1} {
		chain := size < MaxComponents
		nodes := make([]Component, 0, size)
		for i := range size {
			id := fmt.Sprintf("n%d", i)
			if i == 0 {
				id = "root"
			}
			c := Component{"id": id, "component": "Divider"}
			if chain && i < size-1 {
				c["component"] = "Card"
				c["child"] = fmt.Sprintf("n%d", i+1)
			}
			nodes = append(nodes, c)
		}
		raw, _ := json.Marshal(Component{"version": "1.0", "createSurface": Component{"surfaceId": "tree", "components": nodes}})
		_, err := (State{}).Apply([]Message{raw}, "", nil)
		if (err == nil) != (size == 32 || size == MaxComponents) {
			t.Errorf("size %d: %v", size, err)
		}
	}
}
