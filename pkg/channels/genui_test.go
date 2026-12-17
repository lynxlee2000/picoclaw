package channels

import (
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/genui"
)

func TestOutboundMessageGenUIControlFlags(t *testing.T) {
	msg := bus.OutboundMessage{
		Channel: "pico",
		ChatID:  "pico:main",
		Content: "[Interactive UI: card-1]",
		Presentation: &genui.Batch{Operations: []genui.Op{
			{Kind: genui.OpDelete, ID: "card-1"},
		}},
	}
	if chunks := splitOutboundMessageContent(msg, 5); len(chunks) != 1 || chunks[0] != msg.Content {
		t.Fatal("channel split one card into multiple deliveries")
	}
	if outboundMessageHasAuxiliaryKind(msg) {
		t.Fatal("genui messages must not be treated as suppressible auxiliary stream messages")
	}
	if !outboundMessageBypassesPlaceholderEdit(msg) {
		t.Fatal("genui messages must bypass plain-text placeholder editing")
	}
}
