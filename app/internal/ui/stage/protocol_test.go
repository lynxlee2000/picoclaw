package stage

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/sipeed/picoclaw/app/internal/client"
)

func request(t *testing.T, p *Protocol, d document, path, body string, status int) string {
	t.Helper()
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, d.url()+path, strings.NewReader(body))
	r.Header.Set("X-Surface", d.token)
	w := httptest.NewRecorder()
	p.serve(w, r, d.page)
	if w.Code != status || w.Header().Get("Content-Security-Policy") == "" {
		t.Fatal(path, w.Code, w.Body.String())
	}
	return w.Body.String()
}
func TestSandbox(t *testing.T) {
	for _, kind := range []string{"McpApp", "Html", "Mermaid"} {
		p := &Protocol{}
		d := p.put(document{kind: kind, page: new(mygo.Page), source: "<script>alert('unsafe')</script>"})
		if !webOptions().Page.Untrusted || d.allows("https://example.org") || d.allows(d.url()+"other") {
			t.Fatal(kind)
		}
		host := request(t, p, d, "", "", 200)
		if !strings.Contains(host, `sandbox="allow-scripts"`) || strings.Contains(host, "allow-same-origin") || strings.Contains(host, "unsafe") {
			t.Fatal(host)
		}
		inner := request(t, p, d, "resource", "", 200)
		if strings.Contains(inner, d.token) || kind == "Mermaid" && strings.Contains(inner, d.source) {
			t.Fatal(kind)
		}
		if kind != "McpApp" {
			request(t, p, d, "tool", "{}", 403)
			request(t, p, d, "host.js", "", 404)
		} else if !strings.Contains(request(t, p, d, "host.js", "", 200), "ui/initialize") {
			t.Fatal("missing official MCP Apps SDK")
		}
		other := d
		other.page = new(mygo.Page)
		request(t, p, other, "", "", 403)
		p.remove(d.page)
		request(t, p, d, "", "", 403)
	}
}
func TestAppSandbox(t *testing.T) {
	p := &Protocol{}
	var sent client.Action
	p.send = func(a client.Action) (string, error) {
		sent = a
		p.reply(a.RequestID, json.RawMessage(`{"result":{"content":[]}}`))
		return a.RequestID, nil
	}
	d := p.put(document{kind: "McpApp", surface: "s", id: "app", revision: "v", page: new(mygo.Page), allowed: map[string]bool{"search": true}})
	request(t, p, d, "tool", `{"name":"delete"}`, 403)
	request(t, p, d, "tool", strings.Repeat("X", 65537), 413)
	fake := d
	fake.token = "wrong"
	request(t, p, fake, "tool", `{"name":"search"}`, 403)
	result := request(t, p, d, "tool", `{"name":"search","arguments":{"q":"query"}}`, 200)
	if !strings.Contains(result, "content") || sent.Context["q"] != "query" || sent.Source != "app" || !sent.MCP || sent.Revision != "v" || sent.SurfaceID != "s" {
		t.Fatal(sent, result)
	}
	p.put(document{kind: "McpApp", page: d.page})
	request(t, p, d, "tool", `{"name":"search"}`, 403)
}

func TestToolDispatchDoesNotBlockPageRetirement(t *testing.T) {
	p := &Protocol{}
	entered, release := make(chan struct{}), make(chan struct{})
	p.send = func(a client.Action) (string, error) { close(entered); <-release; return a.RequestID, nil }
	d := p.put(document{page: new(mygo.Page), kind: "McpApp", id: "app", revision: "v", allowed: map[string]bool{"search": true}})
	done := make(chan int, 1)
	go func() {
		req := httptest.NewRequest("POST", d.url()+"tool", strings.NewReader(`{"name":"search"}`))
		req.Header.Set("X-Surface", d.token)
		w := httptest.NewRecorder()
		p.serve(w, req, d.page)
		done <- w.Code
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("send was not called")
	}
	retired := make(chan struct{})
	go func() { p.remove(d.page); close(retired) }()
	select {
	case <-retired:
		close(release)
	case <-time.After(time.Second):
		close(release)
		t.Fatal("page retirement blocked on MCP tool dispatch")
	}
	select {
	case status := <-done:
		if status != 410 {
			t.Fatal(status)
		}
	case <-time.After(time.Second):
		t.Fatal("leaked request")
	}
}
func TestStructuredModelContext(t *testing.T) {
	values := map[string]any{}
	p := &Protocol{send: func(a client.Action) (string, error) { return "ok", nil }}
	d := p.put(document{page: new(mygo.Page), kind: "McpApp", paths: map[string]string{"count": "/count", "toolInput": "/input", "toolResult": "/result", "modelContext": "/context", "alias": "/input/key"}, write: func(k string, v any) { values[k] = v }})
	request(t, p, d, "notify", `{"name":"ui/update-model-context","arguments":{"structuredContent":{"count":5,"toolInput":1,"toolResult":2,"unknown":3,"alias":4}}}`, 200)
	if len(values) != 2 || values["/count"] != float64(5) || values["/context"] == nil {
		t.Fatal(values)
	}
	request(t, p, d, "write", `{"key":"alias","value":1}`, 403)
}

func TestReadTakesLatestBoundDataAfterBody(t *testing.T) {
	p := &Protocol{}
	d := p.put(document{page: new(mygo.Page), kind: "McpApp", data: json.RawMessage(`{"count":1}`)})
	reader, writer := io.Pipe()
	defer reader.Close()
	req := httptest.NewRequest("POST", d.url()+"read", reader)
	req.Header.Set("X-Surface", d.token)
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { p.serve(w, req, d.page); close(done) }()
	if _, e := writer.Write([]byte("{")); e != nil {
		t.Fatal(e)
	}
	updated := d
	updated.data = json.RawMessage(`{"count":2}`)
	p.put(updated)
	if _, e := writer.Write([]byte("}")); e != nil {
		t.Fatal(e)
	}
	writer.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("blocked /read")
	}
	if w.Code != 200 || w.Body.String() != string(updated.data) {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestWebResourceAppearance(t *testing.T) {
	p := &Protocol{}
	for _, tc := range []struct{ kind, source, marker string }{
		{"Mermaid", "graph LR; A-->B", `theme:"dark"`},
		{"Html", "<strong>Preview</strong>", "color-scheme:dark"},
	} {
		d := p.put(document{kind: tc.kind, dark: true, page: new(mygo.Page), source: tc.source})
		body := request(t, p, d, "resource", "", 200)
		if !strings.Contains(body, tc.marker) || !strings.Contains(body, "width=device-width") {
			t.Fatalf("missing theme or viewport for %s", tc.kind)
		}
	}
	for _, kind := range []string{"Html", "McpApp"} {
		d := p.put(document{kind: kind, dark: true, page: new(mygo.Page), source: "<!DOCTYPE html><html><body>Test</body></html>"})
		if request(t, p, d, "resource", "", 200) != d.source {
			t.Fatalf("rewrote %s document", kind)
		}
	}
}
