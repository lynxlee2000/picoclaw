// Package sessionview projects stored rows into public chat messages for the
// control API and the file-backed Web API. It does not select permissions.
package sessionview

import (
	"strconv"
	"strings"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

type Options struct {
	A2UI             bool
	Attachments      bool
	Thoughts         bool
	Tools            bool
	Usage            bool
	ToolExplanations bool
	// The Web UI can display previously persisted public URLs. Authenticated
	// native downloads are limited to Gateway-relative paths.
	PublicURLs bool
}

// Messages projects each source record once. Reasoning is a separate AG-UI
// role. Tool results refer to their owner's scoped call ID, even when a
// provider reuses its native ID on the next model step.
func (v Options) Messages(rows []transcript.Row) []protocol.Message {
	out := make([]protocol.Message, 0, len(rows))
	type target struct {
		id      string
		details bool
	}
	pending := make(map[string]target)
	for i, row := range rows {
		if row.ID == "" {
			row.ID = "record:" + strconv.Itoa(row.Index)
		}
		m := v.message(row)
		m.Source = i
		switch row.Role {
		case "tool":
			call, ok := pending[row.ToolCallID]
			if !v.Tools || !ok {
				continue
			}
			m.ToolCallID = call.id
			if !call.details {
				m.Content = ""
			}
			delete(pending, row.ToolCallID)
		case "user":
			clear(pending)
		case "assistant":
			if v.Thoughts {
				if thought := transcript.Reasoning(row.Content, row.ReasoningContent); thought != "" {
					state := "done"
					if row.TurnStatus == protocol.TurnStopped {
						state = "stopped"
					}
					out = append(out, protocol.Message{
						ID: transcript.PartID(row.ID, "thought"), Role: "reasoning", Content: thought, Source: i,
						MessageMetadata: protocol.MessageMetadata{
							Index:     m.Index,
							TurnID:    m.TurnID,
							CreatedAt: m.CreatedAt,
							ModelName: m.ModelName,
							State:     state,
						},
					})
				}
			}
			if row.Split {
				segments := transcript.SplitByMarker(m.Content)
				for j, text := range segments {
					id := transcript.SegmentID(row.ID, j)
					if j == len(segments)-1 {
						m.ID, m.Content = id, text
						break
					}
					out = append(out, protocol.Message{
						ID: id, Role: m.Role, Content: text, Source: i,
						MessageMetadata: protocol.MessageMetadata{
							Index: m.Index, TurnID: m.TurnID, CreatedAt: m.CreatedAt, ModelName: m.ModelName,
						},
					})
				}
			}
			if v.Tools && len(row.ToolCalls) > 0 {
				clear(pending)
				for pos, call := range row.VisibleCalls(v.ToolExplanations) {
					id := protocol.ToolCallID(m.ID, call.ID, pos)
					if call.ID != "" {
						pending[call.ID] = target{id: id, details: transcript.ToolDetailsVisible(call.Name)}
					}
					m.ToolCalls = append(m.ToolCalls, protocol.SessionToolCall{
						ID: id, Type: "function",
						ToolFunction: protocol.ToolFunction{Name: call.Name, Arguments: call.Arguments},
						ToolCallMetadata: protocol.ToolCallMetadata{
							ProviderCallID: call.ID,
							Explanation:    transcript.DistinctToolExplanation(row.Content, call.Explanation),
						},
					})
				}
			}
		default:
			continue
		}
		if m.Role == "assistant" && m.Content == "" && len(m.ToolCalls) == 0 && len(m.Attachments) == 0 &&

			m.SurfaceID == "" &&
			m.TurnStatus == "" &&
			m.Usage == nil &&
			m.ElapsedMS == 0 {
			continue
		}
		out = append(out, m)
	}
	return out
}

func (v Options) message(row transcript.Row) protocol.Message {
	msg := protocol.Message{
		ID: row.ID, Role: row.Role, Content: row.Content,
		MessageMetadata: protocol.MessageMetadata{Index: row.Index, SurfaceID: row.SurfaceID, CreatedAt: row.CreatedAt},
	}
	if row.Surface != nil && v.A2UI {
		msg.A2UI = &protocol.A2UISurfaceContent{Versions: row.Surface.Versions, Operations: row.Surface.Messages, Revision: row.Surface.Revision, Fallback: row.Surface.Fallback}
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
		if row.Role == "user" {
			if row.Attachments == nil {
				msg.NormalizeUploads()
			} else {
				msg.Attachments = []protocol.Attachment{}
			}
		}
		if v.PublicURLs {
			for _, src := range row.Media {
				switch {
				case strings.HasPrefix(src, "data:image/"):
					msg.Attachments = append(msg.Attachments, protocol.Attachment{Type: "image", URL: src})
				case strings.HasPrefix(src, "data:application/pdf;"):
					msg.Attachments = append(msg.Attachments, protocol.Attachment{Type: "file", URL: src, Filename: "attachment.pdf", ContentType: "application/pdf"})
				}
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
			msg.ModelName = row.ModelName
			// Keep provider-specific details and per-model breakdowns private.
			msg.Usage = protocol.NewUsageMeta(row.Usage.TokenUsage())
			if msg.Usage != nil {
				msg.Usage.Model = row.ModelName
			}
		}
	case "tool":
		if v.Tools {
			msg.State = row.ToolState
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
