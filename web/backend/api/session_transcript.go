package api

import (
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/controlapi/sessionview"
	"github.com/sipeed/picoclaw/pkg/transcript"
	"github.com/sipeed/picoclaw/pkg/utils"
)

type sessionChatMessage struct {
	Index       int                     `json:"index"`
	ID          string                  `json:"id"`
	TurnID      string                  `json:"turn_id,omitempty"`
	Role        string                  `json:"role"`
	Content     string                  `json:"content"`
	Kind        string                  `json:"kind,omitempty"`
	ModelName   string                  `json:"model_name,omitempty"`
	CreatedAt   *time.Time              `json:"created_at,omitempty"`
	Media       []string                `json:"media,omitempty"`
	Attachments []protocol.Attachment   `json:"attachments,omitempty"`
	ToolCalls   []utils.VisibleToolCall `json:"tool_calls,omitempty"`
	Usage       *sessionUsage           `json:"usage,omitempty"`
}

// Terminal metadata belongs to the journal window even when the model
// acknowledgement has no public body or the tool delivered a separate file.
type sessionTurn struct {
	ID                string              `json:"turn_id"`
	Status            protocol.TurnStatus `json:"turn_status"`
	ElapsedMS         int64               `json:"elapsed_ms,omitempty"`
	CancelledInputIDs []string            `json:"cancelled_input_ids,omitempty"`
}

func (h webHistory) turns() []sessionTurn {
	var result []sessionTurn
	for _, m := range h.messages {
		if m.TurnID != "" && m.TurnStatus != "" {
			result = append(result, sessionTurn{
				ID: m.TurnID, Status: m.TurnStatus, ElapsedMS: m.ElapsedMS, CancelledInputIDs: m.CancelledInputIDs,
			})
		}
	}
	return result
}

// Expansion, identity and result matching are shared with PicoBot. Only
// Web-specific wire formatting (usage and argument previews) belongs here.
type webHistory struct {
	rows     []transcript.Row
	messages []protocol.Message
	parts    []protocol.HistoryPart
}

func projectHistory(rows []transcript.Row, thoughts bool) webHistory {
	view := sessionview.Options{
		Thoughts:         thoughts,
		Tools:            true,
		ToolExplanations: true,
		Attachments:      true,
		PublicURLs:       true,
	}
	messages := view.Messages(rows)
	return webHistory{
		rows:     rows,
		messages: messages,
		parts:    (protocol.SessionDetail{Messages: messages}).HistoryParts(true),
	}
}

func (h webHistory) render(maxArgs int) []sessionChatMessage {
	if maxArgs <= 0 {
		maxArgs = defaultToolFeedbackMaxArgsLength()
	}
	out := make([]sessionChatMessage, 0, len(h.parts))
	for _, p := range h.parts {
		m, row := h.messages[p.Source], h.rows[p.Source]
		entry := sessionChatMessage{
			Index: m.Index, ID: p.ID, TurnID: m.TurnID, Role: m.Role, Content: p.Content, Kind: p.Kind,
			ModelName: row.ModelName, CreatedAt: m.CreatedAt,
		}
		// A single record can expand into multiple text rows. Account for
		// usage and attachments once, on its final segment.
		if p.Kind == "" && !p.MoreSegments {
			entry.Media, entry.Attachments = m.Media, m.Attachments
			entry.Usage = sessionMessageUsage(row.Usage)
		}
		for _, c := range p.Calls {
			call := utils.FormatToolCall(c.ID, c.Type, c.Name, c.Arguments, c.Explanation, maxArgs)
			call.Output, call.State = c.Output, c.State
			entry.ToolCalls = append(entry.ToolCalls, call)
		}
		out = append(out, entry)
	}
	return out
}
