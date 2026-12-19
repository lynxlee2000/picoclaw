package mcpapp

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/sipeed/picoclaw/pkg/genui"
)

type Request struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      any            `json:"id,omitempty"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params"`
}

func Validate(raw []byte, m *genui.MCPAppMeta) (Request, error) {
	var r Request
	bad := errors.New("invalid MCP App callback")
	if m == nil || m.ServerName == "" || len(raw) > genui.MaxActionPayloadBytes || json.Unmarshal(raw, &r) != nil || r.JSONRPC != "2.0" || r.Params == nil {
		return Request{}, bad
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return Request{}, bad
	}
	for k := range fields {
		switch k {
		case "jsonrpc", "method", "params", "id":
		default:
			return Request{}, bad
		}
	}
	size := r.Method == "ui/size-changed" || r.Method == "ui/notifications/size-changed"
	switch r.ID.(type) {
	case nil:
		if !size || fields["id"] != nil {
			return Request{}, bad
		}
	case string, float64:
	default:
		return Request{}, bad
	}
	switch r.Method {
	case "tools/call":
		for k, v := range r.Params {
			switch k {
			case "serverName", "server":
				if v != m.ServerName {
					return Request{}, bad
				}
			case "name":
			case "arguments":
				if _, ok := v.(map[string]any); !ok {
					return Request{}, bad
				}
			default:
				return Request{}, bad
			}
		}
		name, _ := r.Params["name"].(string)
		if strings.TrimSpace(name) == "" || len(name) > 256 {
			return Request{}, bad
		}
	case "ui/update-model-context":
		if len(raw) > 8192 {
			return Request{}, bad
		}
	case "ui/message":
		if r.Text() == "" {
			return Request{}, bad
		}
	case "ui/size-changed", "ui/notifications/size-changed":
		if r.Params["width"] == nil && r.Params["height"] == nil {
			return Request{}, bad
		}
		for _, key := range []string{"width", "height"} {
			if val, present := r.Params[key]; present {
				if n, ok := val.(float64); !ok || n < 0 || n > 1e6 {
					return Request{}, bad
				}
			}
		}
	case "ui/request-display-mode":
		switch r.Params["mode"] {
		case "inline", "fullscreen", "pip":
		default:
			return Request{}, bad
		}
	default:
		return Request{}, bad
	}
	return r, nil
}
func (r Request) Text() string {
	var lines []string
	a, _ := r.Params["content"].([]any)
	for _, x := range a {
		v, _ := x.(map[string]any)
		if s, ok := v["text"].(string); ok && v["type"] == "text" {
			lines = append(lines, s)
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
