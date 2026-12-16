package protocol

import (
	"strconv"
	"strings"

	"github.com/sipeed/picoclaw/pkg/transcript"
)

const (
	StopChatRoute  = "/v1/sessions/stop"
	ChatIDQuery    = "pico_chat_id"
	TurnIDQuery    = "turn_id"
	ErrTurnChanged = "turn_changed"
)

// SupportsChatHistory identifies sessions whose transport implements the
// native chat contract, including attachments and opt-in recorded activity.
func SupportsChatHistory(channel string) bool { return channel == "pico" }

// ChatTransport falls back to the instance name for older Gateways.
func (s SessionSummary) ChatTransport() string {
	if s.Transport != "" {
		return s.Transport
	}
	return s.Channel
}

func (s SessionSummary) IsPico() bool { return SupportsChatHistory(s.ChatTransport()) }

// HistoryPart is a display unit shared by the native app and the Web API.
// Source addresses the input slice, while Message.Index is the journal cursor.
// Views may render a batch as a list or as individual tool cards.
type HistoryPart struct {
	Source            int
	MoreSegments      bool // Only the last body segment owns usage and media.
	ID, Kind, Content string
	Calls             []HistoryCall
}

type HistoryCall struct {
	SessionToolCall
	Output, State string
}

// ToolRowID is shared by replay and live batch expansion. Older providers
// can omit call IDs, in which case the position within the batch is stable.
func ToolRowID(batch, call string, position int) string {
	if call == "" {
		call = "item:" + strconv.Itoa(position)
	}
	return transcript.PartID(batch, call)
}

// HistoryParts expands a page once, after the transport's visibility policy.
// Call IDs belong to one batch. A delivery between a call and its result does
// not start a new batch, while a user message always closes the previous one.
func (d SessionDetail) HistoryParts(rich bool) []HistoryPart {
	messages := d.Messages
	parts := make([]HistoryPart, 0, len(messages))
	var pending map[string]*HistoryCall
	for i, m := range messages {
		if m.Role == "tool" {
			if call := pending[m.ToolCallID]; call != nil {
				call.Output, call.State = m.Content, m.ToolState
				delete(pending, m.ToolCallID)
			}
			continue
		}
		if m.Role != "assistant" && m.Role != "user" {
			continue
		}
		if m.Role == "user" || len(m.ToolCalls) > 0 {
			clear(pending)
		}
		id := m.ID
		if id == "" {
			// Older Gateways omitted both id and index. Their page cursor
			// counted messages, one position per row before expansion.
			position := m.Index
			if position == 0 {
				position = d.NextBefore + i
			}
			id = "hist-" + strconv.Itoa(position)
		}
		if rich && m.Role == "assistant" {
			if thought := transcript.Reasoning(m.Content, m.ReasoningContent); thought != "" {
				parts = append(
					parts,
					HistoryPart{Source: i, ID: transcript.PartID(id, "thought"), Kind: "thought", Content: thought},
				)
			}
		}
		if m.Split && m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
			segments := transcript.SplitByMarker(m.Content)
			for index, text := range segments {
				parts = append(
					parts,
					HistoryPart{
						Source:       i,
						ID:           transcript.SegmentID(id, index),
						Content:      text,
						MoreSegments: index+1 < len(segments),
					},
				)
			}
		} else if m.CardID != "" || strings.TrimSpace(m.Content) != "" ||
			rich && (len(m.Attachments) > 0 || len(m.Media) > 0) {
			parts = append(parts, HistoryPart{Source: i, ID: id, Content: m.Content})
		}
		if !rich || m.Role != "assistant" || len(m.ToolCalls) == 0 {
			continue
		}
		if pending == nil {
			pending = make(map[string]*HistoryCall)
		}
		calls := make([]HistoryCall, len(m.ToolCalls))
		parts = append(
			parts,
			HistoryPart{Source: i, ID: transcript.PartID(id, "tools"), Kind: "tool_calls", Calls: calls},
		)
		feedback := 0
		for j, c := range m.ToolCalls {
			calls[j].SessionToolCall = c
			if c.ID != "" {
				pending[c.ID] = &calls[j]
			}
			if text := c.Feedback(); text != "" {
				parts = append(
					parts,
					HistoryPart{
						Source:  i,
						ID:      transcript.PartID(id, "feedback:"+strconv.Itoa(feedback)),
						Kind:    "tool_feedback",
						Content: text,
					},
				)
				feedback++
			}
		}
	}
	return parts
}
