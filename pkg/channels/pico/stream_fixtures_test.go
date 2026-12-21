package pico

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestStreamProjections(t *testing.T) {
	data, err := os.ReadFile("../../../testdata/protocol-fixtures/scenarios.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Fallback string
		Frames         []protocol.StreamFrame
		TextTypes      []string
		TextFrames     []protocol.StreamFrame
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			var projected []protocol.StreamFrame
			var types []string
			var fallback string
			for _, f := range tc.Frames {
				native := channels.ProjectFrame(f, protocol.NativeClientCapabilities())
				if len(native) != 1 || native[0].Type != f.Type {
					t.Fatal(f.Type)
				}
				for _, out := range channels.ProjectFrame(f, bus.TextOnlyCapabilities()) {
					projected = append(projected, out)
					types = append(types, out.Type)
					if out.Type == protocol.EventTextMessageContent {
						fallback = decode[protocol.TextMessageContentPayload](t, out).Delta
					}
				}
			}
			if len(tc.TextFrames) > 0 {
				got, _ := json.Marshal(projected)
				want, _ := json.Marshal(tc.TextFrames)
				if string(got) != string(want) {
					t.Fatalf("got %s, want %s", got, want)
				}
			}
			if !slices.Equal(types, tc.TextTypes) || tc.Fallback != "" && fallback != tc.Fallback {
				t.Fatal(types, fallback)
			}
		})
	}
}

func TestToolCallIDsAreOpaqueAndScoped(t *testing.T) {
	seen := map[string]bool{}
	for _, id := range []string{
		protocol.ToolCallID("a", "", 0), protocol.ToolCallID("a", "", 1),
		protocol.ToolCallID("a", "item:0", 0), protocol.ToolCallID("b", "item:0", 0),
	} {
		if id == "" || seen[id] {
			t.Fatalf("missing or duplicate call ID: %q", id)
		}
		seen[id] = true
	}
}
