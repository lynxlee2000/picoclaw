// Package a2ui validates and checkpoints A2UI 1.0 wire messages for a session.
package a2ui

import "encoding/json"

const (
	BasicCatalog        = "https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"
	CustomCatalog       = "https://picoclaw.io/a2ui/v2/catalog.json"
	LegacyCustomCatalog = "https://picoclaw.io/a2ui/v1/catalog.json"
	MCPCatalog          = "https://a2ui.org/specification/v1_0/catalogs/mcp/catalog.json"
	MaxMessageBytes     = 1 << 20
	MaxSurfaces         = 32
	MaxComponents       = 512
)

type Message = json.RawMessage
type Component = map[string]any
type MCPResource struct {
	Server       string   `json:"server"`
	Tool         string   `json:"tool"`
	URI          string   `json:"uri"`
	AllowedTools []string `json:"allowedTools,omitempty"`
}
type Delivery struct {
	Messages []Message
	MCP      *MCPResource
}

func (*Delivery) PresentationType() string { return "a2ui" }

type Surface struct {
	Versions  []Version    `json:"-"`
	SurfaceID string       `json:"surfaceId"`
	CatalogID string       `json:"catalogId"`
	Revision  string       `json:"revision"`
	Fallback  string       `json:"fallback,omitempty"`
	Messages  []Message    `json:"messages"`
	MCP       *MCPResource `json:"mcp,omitempty"`
}
type State struct {
	Surfaces []Surface `json:"surfaces"`
	Epoch    string    `json:"-"`
	Sequence uint64    `json:"-"`
}

func MessageID(id string) string { return "surface:" + id }
func (s State) Find(id string) (Surface, bool) {
	for _, v := range s.Surfaces {
		if v.SurfaceID == id {
			return v, true
		}
	}
	return Surface{}, false
}

// Version is derived from journal checkpoints and never persisted a second
// time. Only the current revision can authorize an action.
type Version struct {
	Revision string    `json:"revision"`
	Messages []Message `json:"a2ui_operations"`
}

// Remember retains a bounded read-only history. Application resources may
// contain tool output and are never exposed as runnable historical versions.
func (s *Surface) Remember(prior Surface) {
	s.Versions = nil
	if s.SurfaceID != prior.SurfaceID || prior.Revision == "" || s.MCP != nil || prior.MCP != nil {
		return
	}
	budget := 256 << 10
	versions := append([]Version{{Revision: prior.Revision, Messages: prior.Messages}}, prior.Versions...)
	for _, v := range versions {
		if len(s.Versions) >= 4 {
			break
		}
		for _, m := range v.Messages {
			budget -= len(m)
		}
		if budget < 0 {
			break
		}
		s.Versions = append(s.Versions, v)
	}
}
