package mcpapp

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"mime"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sipeed/picoclaw/pkg/a2ui"
)

const MaxResourceBytes = 512 << 10

type UI struct {
	ResourceURI string   `json:"resourceUri"`
	Visibility  []string `json:"visibility,omitempty"`
	CSP         struct {
		Connect   []string `json:"connectDomains,omitempty"`
		Resources []string `json:"resourceDomains,omitempty"`
	} `json:"csp"`
}

func Parse(meta mcp.Meta) (UI, bool) {
	var u UI
	b, e := json.Marshal(meta["ui"])
	if e != nil || len(b) > 65536 || json.Unmarshal(b, &u) != nil {
		return UI{}, false
	}
	for _, v := range u.Visibility {
		if v != "app" && v != "model" {
			return UI{}, false
		}
	}
	u.CSP.Connect = Domains(u.CSP.Connect, u.CSP.Connect)
	u.CSP.Resources = Domains(u.CSP.Resources, u.CSP.Resources)
	return u, (u.ResourceURI == "" && len(u.Visibility) > 0) || ValidURI(u.ResourceURI)
}
func Build(server, tool string, u UI, allowed []string, input map[string]any, result *mcp.CallToolResult, r *mcp.ReadResourceResult, allowedTools ...string) (a2ui.Surface, error) {
	bad := errors.New("invalid MCP App resource")
	if !ValidURI(u.ResourceURI) || r == nil || len(r.Contents) != 1 || r.Contents[0] == nil {
		return a2ui.Surface{}, bad
	}
	c := r.Contents[0]
	typ, p, e := mime.ParseMediaType(c.MIMEType)
	if e != nil || typ != "text/html" || p["profile"] != "" && p["profile"] != "mcp-app" || c.URI != u.ResourceURI || len(c.Text) > MaxResourceBytes || !utf8.ValidString(c.Text) || c.Blob != nil {
		return a2ui.Surface{}, bad
	}
	if c.Meta["ui"] != nil {
		b, _ := json.Marshal(c.Meta["ui"])
		var hints map[string]json.RawMessage
		if json.Unmarshal(b, &hints) != nil {
			return a2ui.Surface{}, bad
		}
		if raw, ok := hints["csp"]; ok {
			var resource UI
			if json.Unmarshal(raw, &resource.CSP) != nil {
				return a2ui.Surface{}, bad
			}
			u.CSP = resource.CSP
		}
	}
	info := &a2ui.MCPResource{Server: server, Tool: tool, URI: u.ResourceURI, AllowedTools: allowedTools}
	b, e := json.Marshal(result)
	if e != nil || len(b) > 256<<10 {
		return a2ui.Surface{}, bad
	}
	root := map[string]any{"id": "root", "component": "Column", "children": []string{"app"}}
	app := map[string]any{"id": "app", "component": "McpApp", "@catalogId": a2ui.MCPCatalog, "htmlContent": c.Text, "title": tool,
		"data": map[string]any{"paths": map[string]string{"toolInput": "/input", "toolResult": "/result", "modelContext": "/context", "shared": "/shared"}}}
	if len(allowedTools) > 0 {
		app["allowedTools"] = allowedTools
	}
	csp := map[string][]string{}
	if hosts := Domains(u.CSP.Connect, allowed); len(hosts) > 0 {
		csp["connectDomains"] = hosts
	}
	if hosts := Domains(u.CSP.Resources, allowed); len(hosts) > 0 {
		csp["resourceDomains"] = hosts
	}
	if len(csp) > 0 {
		app["csp"] = csp
	}
	id := "app-" + rand.Text()
	wire, e := json.Marshal(map[string]any{"version": "1.0", "createSurface": map[string]any{"surfaceId": id, "catalogId": a2ui.BasicCatalog, "components": []any{root, app}, "dataModel": map[string]any{"input": input, "result": json.RawMessage(b), "shared": map[string]any{}}}})
	if e != nil {
		return a2ui.Surface{}, bad
	}
	state, e := (a2ui.State{}).Apply([]a2ui.Message{wire}, tool, info)
	if e != nil {
		return a2ui.Surface{}, e
	}
	return state.Surfaces[0], nil
}
