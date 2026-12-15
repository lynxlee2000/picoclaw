package transcript

import (
	"strings"

	"github.com/sipeed/picoclaw/pkg/media/upload"
	"github.com/sipeed/picoclaw/pkg/providers/protocoltypes"
	"github.com/sipeed/picoclaw/pkg/textutil"
)

// Preview uses visible text only. Attachment paths and card actions are
// internal input and should never become a conversation title.
func Preview(msg protocoltypes.Message) string {
	if msg.Role != "user" {
		return ""
	}
	attachmentType := ""
	if len(msg.Attachments) > 0 {
		attachmentType = msg.Attachments[0].Type
	} else if msg.Attachments == nil {
		body, files := upload.Legacy(msg.Content)
		msg.Content = body
		if len(files) > 0 {
			attachmentType = files[0].Type
		}
	}
	if body := strings.Join(strings.Fields(msg.Content), " "); body != "" {
		return textutil.TruncateRunes(body, 60)
	}
	if attachmentType == "image" ||
		len(msg.Media) > 0 && strings.HasPrefix(msg.Media[0], "data:image/") {
		return "[image]"
	}
	if attachmentType != "" || len(msg.Attachments) > 0 || len(msg.Media) > 0 {
		return "[attachment]"
	}
	return ""
}
