package client

import (
	"encoding/json"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/genui"
	"testing"
)

func TestCanvasTransportOrigin(t *testing.T) {
	for origin, want := range map[genui.CanvasOrigin]string{genui.OriginModel: "genui", genui.OriginMCPApp: "mcp_app"} {
		req, err := PrepareGenUIEvent(genui.ClientEvent{Origin: origin, Kind: genui.KindCanvas, Name: "tools/call", Payload: map[string]any{"jsonrpc": "2.0", "method": "tools/call"}})
		if err != nil {
			t.Fatal(err)
		}
		var frame protocol.StreamFrame
		var payload protocol.InteractionSubmitPayload
		if json.Unmarshal(req.data, &frame) != nil || json.Unmarshal(frame.Payload, &payload) != nil || payload.Kind != want {
			t.Fatal(string(req.data))
		}
	}
}
