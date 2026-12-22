package api

import (
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/controlapi/sessionview"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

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

// The Web API and the control API return the same AG-UI messages. Search
// and fork use display positions, which are independent of message count.
type webHistory struct {
	messages []protocol.Message
	parts    []protocol.HistoryPart
}

func projectHistory(rows []transcript.Row, thoughts bool) webHistory {
	view := sessionview.Options{
		A2UI:             true,
		Thoughts:         thoughts,
		Tools:            true,
		ToolExplanations: true,
		Attachments:      true,
		Usage:            true,
		PublicURLs:       true,
	}
	messages := view.Messages(rows)
	parts := (protocol.SessionDetail{Messages: messages}).HistoryParts(true)
	for i := range parts {
		parts[i].Source = messages[parts[i].Source].Source
	}
	return webHistory{messages: messages, parts: parts}
}
