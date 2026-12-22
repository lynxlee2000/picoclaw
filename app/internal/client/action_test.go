package client

import (
	"encoding/json"
	"testing"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestActionTransport(t *testing.T) {
	for _, mcp := range []bool{true, false} {
		req, e := PrepareAction(Action{SurfaceID: "screen", Revision: "opaque", Source: "submit", Name: "save", MCP: mcp})
		if e != nil {
			t.Fatal(e)
		}
		var frame protocol.StreamFrame
		var p protocol.InteractionSubmitPayload
		if json.Unmarshal(req.data, &frame) != nil || json.Unmarshal(frame.Payload, &p) != nil || p.Kind != "a2ui" || p.Revision != "opaque" {
			t.Fatal(string(req.data))
		}
		if _, e = a2ui.ValidateAction(p.Event); e != nil {
			t.Fatal(e)
		}
	}
}
