// Package sessionview projects stored rows into public chat messages for the
// control API and the file-backed Web API. It does not select permissions.
package sessionview

import (
	"strings"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

type Options struct {
	Attachments      bool
	Thoughts         bool
	Tools            bool
	Usage            bool
	ToolExplanations bool
	// The Web UI can display previously persisted public URLs. Authenticated
	// native downloads are limited to Gateway-relative paths.
	PublicURLs bool
}

func (v Options) Messages(rows []transcript.Row) []protocol.Message {
	out := make([]protocol.Message, len(rows))
	for i, row := range rows {
		out[i] = v.Message(row)
	}
	return out
}

func (v Options) Message(row transcript.Row) protocol.Message {
	msg := protocol.Message{
		ID:        row.ID,
		Index:     row.Index,
		CardID:    row.CardID,
		Split:     row.Split,
		Role:      row.Role,
		Content:   row.Content,
		CreatedAt: row.CreatedAt,
	}
	if v.Thoughts || v.Tools || v.Usage {
		msg.TurnID = row.TurnID
		msg.TurnStatus = row.TurnStatus
		msg.Steered = row.Steered
		msg.CancelledInputIDs = row.CancelledInputIDs
		if row.Role == "assistant" && row.Usage != nil && row.Usage.ElapsedMS > 0 {
			msg.ElapsedMS = row.Usage.ElapsedMS
		}
	}
	if v.Attachments && (row.Role == "user" || row.Role == "assistant") {
		if v.PublicURLs {
			msg.Media = row.Media
		}
		if row.Role == "user" {
			if row.Attachments == nil {
				msg.NormalizeUploads()
			} else {
				msg.Attachments = []protocol.Attachment{}
			}
		}
		for _, file := range row.Attachments {
			route := v.attachmentURL(file)
			if route == "" {
				continue
			}
			kind := strings.TrimSpace(file.Type)
			if kind == "" {
				kind = protocol.AttachmentKind(file.Filename, file.ContentType)
				if strings.HasPrefix(route, "data:image/") {
					kind = "image"
				}
			}
			msg.Attachments = append(
				msg.Attachments,
				protocol.Attachment{
					Type:        kind,
					Filename:    strings.TrimSpace(file.Filename),
					URL:         route,
					ContentType: strings.TrimSpace(file.ContentType),
				},
			)
		}
	}
	switch row.Role {
	case "assistant":
		if v.Usage {
			// Keep provider-specific details and per-model breakdowns private.
			msg.Usage = protocol.NewUsageMeta(row.Usage.TokenUsage())
			if msg.Usage != nil {
				msg.Usage.Model = row.ModelName
			}
		}
		if v.Thoughts {
			msg.ReasoningContent = transcript.Reasoning(row.Content, row.ReasoningContent)
		}
		if v.Tools {
			msg.ToolCalls = row.VisibleCalls(v.ToolExplanations)
			if len(msg.ToolCalls) > 0 && transcript.ToolCallExplanationDuplicatesContent(row.Content, row.ToolCalls) {
				msg.Content = ""
			}
		}
	case "tool":
		if v.Tools {
			msg.ToolCallID, msg.ToolState = row.ToolCallID, row.ToolState
		} else {
			msg.Content = ""
		}
	}
	return msg
}

func (v Options) attachmentURL(file providers.Attachment) string {
	if route := protocol.PicoMediaURL(file.Ref); route != "" {
		return route
	}
	if route := protocol.PicoUploadURL(file.Ref); route != "" {
		return route
	}
	if v.PublicURLs {
		return transcript.PublicURL(file)
	}
	return ""
}
