package stage

import (
	"testing"

	"github.com/egoist/mygo"
)

func TestInlineHeightAndModelIsolation(t *testing.T) {
	p := &Protocol{}
	var h float32
	var changed string
	d := p.put(document{page: new(mygo.Page), kind: "McpApp", paths: map[string]string{"count": "/count", "toolInput": "/input"}, write: func(k string, v any) { changed = k }, resize: func(n float32) { h = n }})
	request(t, p, d, "height", `{"height":0}`, 200)
	if h != 80 {
		t.Fatal(h)
	}
	request(t, p, d, "height", `{"height":99999}`, 200)
	if h != 1600 {
		t.Fatal(h)
	}
	request(t, p, d, "write", `{"key":"foo"}`, 403)
	request(t, p, d, "write", `{"key":"toolInput"}`, 403)
	request(t, p, d, "write", `{"key":"count","value":4}`, 200)
	if changed != "/count" {
		t.Fatal(changed)
	}
	p.remove(d.page)
	request(t, p, d, "height", `{"height":300}`, 403)
	if h != 1600 {
		t.Fatal("late write")
	}
}
