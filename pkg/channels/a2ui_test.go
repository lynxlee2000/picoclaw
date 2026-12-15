package channels

import (
	"testing"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"
)

func TestOutboundMessageA2UIControlFlags(t *testing.T) {
	msg := bus.OutboundMessage{
		Channel: "pico",
		ChatID:  "pico:main",
		Content: "[Interactive UI: card-1]",
		Presentation: &a2ui.Batch{Operations: []a2ui.ServerMessage{
			{Version: a2ui.Version, DeleteSurface: &a2ui.DeleteSurface{SurfaceID: "card-1"}},
		}},
	}
	if chunks := splitOutboundMessageContent(msg, 5); len(chunks) != 1 || chunks[0] != msg.Content {
		t.Fatal("channel split one card into multiple deliveries")
	}
	if outboundMessageHasAuxiliaryKind(msg) {
		t.Fatal("a2ui messages must not be treated as suppressible auxiliary stream messages")
	}
	if !outboundMessageBypassesPlaceholderEdit(msg) {
		t.Fatal("a2ui messages must bypass plain-text placeholder editing")
	}
}
