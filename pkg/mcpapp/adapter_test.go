package mcpapp

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sipeed/picoclaw/pkg/a2ui"
)

func TestAppResource(t *testing.T) {
	u, ok := Parse(mcp.Meta{"ui": map[string]any{"resourceUri": "ui://app/view", "csp": map[string]any{"connectDomains": []string{"*", "https://good.test", "https://other.test", "unsafe-eval", "https://good.test; script-src *"}}}})
	if !ok {
		t.Fatal(u)
	}
	c := &mcp.ResourceContents{URI: u.ResourceURI, MIMEType: "text/html;profile=mcp-app", Text: "<html>"}
	build := func(allowed ...string) (a2ui.Surface, error) {
		return Build("server", "view", u, allowed, nil, &mcp.CallToolResult{}, &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{c}})
	}
	op, e := build()
	if e != nil || connections(op) != 0 {
		t.Fatal(e)
	}
	components := op.Components()
	if len(components) != 2 || components[0]["id"] != "root" || components[0]["component"] != "Column" || components[1]["id"] != "app" || components[1]["component"] != "McpApp" || a2ui.Resolve(components[1], "/data/paths/shared") != "/shared" {
		t.Fatal(components)
	}
	mixed, err := (a2ui.State{Surfaces: []a2ui.Surface{op}}).Apply([]a2ui.Message{
		[]byte(`{"version":"1.0","updateComponents":{"surfaceId":"` + op.SurfaceID + `","components":[{"id":"root","component":"Column","children":["title","app"]},{"id":"title","component":"Text","text":{"@path":"/shared/title"}}]}}`),
		[]byte(`{"version":"1.0","updateDataModel":{"surfaceId":"` + op.SurfaceID + `","path":"/shared/title","value":"Trip"}}`),
	}, "Trip", nil)
	if err != nil || a2ui.Resolve(mixed.Surfaces[0].DataModel(), "/shared/title") != "Trip" || len(mixed.Surfaces[0].Components()) != 3 {
		t.Fatalf("mixed surface: %v %v", mixed, err)
	}
	op, e = build("*", "https://good.test", "unsafe-eval")
	if e != nil || connections(op) != 1 || op.Components()[1]["csp"].(map[string]any)["connectDomains"].([]any)[0] != "https://good.test" {
		t.Fatal(e, op)
	}
	for _, mime := range []string{"text/plain", "text/html;profile=other", "application/javascript"} {
		c.MIMEType = mime
		if _, e := build(); e == nil {
			t.Fatal(mime)
		}
	}
	c.MIMEType = "text/html"
	c.Text = strings.Repeat("x", MaxResourceBytes+1)
	if _, e := build(); e == nil {
		t.Fatal("oversize")
	}
	for _, uri := range []string{"ui://", "ui:///path", "ui://user@host", "https://host", "ui://bad host"} {
		if ValidURI(uri) {
			t.Fatal(uri)
		}
	}
}
func TestRPC(t *testing.T) {
	m := &a2ui.MCPResource{Server: "local"}
	for _, tc := range []struct {
		method, params string
		valid          bool
	}{
		{"tools/call", `{"name":"lookup","arguments":{}}`, true},
		{"tools/call", `{"name":"lookup","serverName":"other"}`, false},
		{"tools/call", `{"name":"lookup","server":"other"}`, false},
		{"tools/call", `{"name":"lookup","arguments":[]}`, false},
		{"ui/message", `{"content":[{"type":"text","text":"hi"}]}`, true},
		{"ui/update-model-context", `{"data":"` + strings.Repeat("a", 8192) + `"}`, false},
		{"ui/message", `{"content":[{"type":"text","text":"` + strings.Repeat("a", 65536) + `"}]}`, false},
		{"resources/read", "{}", false},
	} {
		_, e := Validate([]byte(`{"jsonrpc":"2.0","id":1,"method":"`+tc.method+`","params":`+tc.params+`}`), m)
		if (e == nil) != tc.valid {
			t.Error(tc.method, e)
		}
	}
}

func TestResourceHintsAndNotifications(t *testing.T) {
	u := UI{ResourceURI: "ui://app/view"}
	u.CSP.Connect = []string{"https://good.test"}
	c := &mcp.ResourceContents{URI: u.ResourceURI, Text: "ok", Meta: mcp.Meta{"ui": map[string]any{"prefersBorder": true}}}
	for _, typ := range []string{"text/html; charset=utf-8", "text/html;profile=mcp-app;charset=UTF-8"} {
		c.MIMEType = typ
		op, err := Build("s", "t", u, u.CSP.Connect, nil, nil, &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{c}})
		if err != nil || connections(op) != 1 {
			t.Fatal(err)
		}
	}
	for _, method := range []string{"ui/notifications/size-changed", "ui/size-changed", "tools/call", "ui/request-display-mode", "ui/message", "ui/update-model-context"} {
		_, err := Validate([]byte(`{"jsonrpc":"2.0","method":"`+method+`","params":{"height":42}}`), &a2ui.MCPResource{Server: "s"})
		if (err == nil) != strings.HasSuffix(method, "size-changed") {
			t.Fatal(method, err)
		}
	}
}

func connections(s a2ui.Surface) int {
	csp, _ := s.Components()[1]["csp"].(map[string]any)
	a, _ := csp["connectDomains"].([]any)
	return len(a)
}
