package mcpapp

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"mime"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sipeed/picoclaw/pkg/genui"
)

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
func Build(server, tool string, u UI, allowed []string, input map[string]any, result *mcp.CallToolResult, r *mcp.ReadResourceResult) (genui.Op, error) {
	bad := errors.New("invalid MCP App resource")
	if !ValidURI(u.ResourceURI) || r == nil || len(r.Contents) != 1 || r.Contents[0] == nil {
		return genui.Op{}, bad
	}
	c := r.Contents[0]
	typ, p, e := mime.ParseMediaType(c.MIMEType)
	if e != nil || typ != "text/html" || p["profile"] != "" && p["profile"] != "mcp-app" || c.URI != u.ResourceURI || len(c.Text) > genui.MaxCanvasBytes || !utf8.ValidString(c.Text) || c.Blob != nil {
		return genui.Op{}, bad
	}
	if c.Meta["ui"] != nil {
		b, _ := json.Marshal(c.Meta["ui"])
		var hints map[string]json.RawMessage
		if json.Unmarshal(b, &hints) != nil {
			return genui.Op{}, bad
		}
		if raw, ok := hints["csp"]; ok {
			var resource UI
			if json.Unmarshal(raw, &resource.CSP) != nil {
				return genui.Op{}, bad
			}
			u.CSP = resource.CSP
		}
	}
	m := &genui.MCPAppMeta{ServerName: server, ToolName: tool, ResourceURI: u.ResourceURI, ToolInput: input, AllowConnect: Domains(u.CSP.Connect, allowed), AllowResources: Domains(u.CSP.Resources, allowed)}
	b, e := json.Marshal(result)
	if e != nil || len(b) > genui.MaxCardDataBytes || json.Unmarshal(b, &m.ToolResult) != nil {
		return genui.Op{}, bad
	}
	op := genui.Op{ID: "app-" + rand.Text(), Title: tool, Kind: genui.OpUpsertCanvas, Canvas: &genui.CanvasDoc{Kind: genui.CanvasHTML, Source: c.Text, Interactive: true, Origin: genui.OriginMCPApp, MCPApp: m, Placement: genui.PlacementStage}}
	if b, e = json.Marshal(op); e != nil || len(b) > genui.MaxBatchBytes {
		return genui.Op{}, bad
	}
	return op, op.Validate()
}
