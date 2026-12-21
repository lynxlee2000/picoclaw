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

// ChatTransport also handles locally created sessions, which have a
// channel name before the first Gateway session summary is available.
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
	ID, Kind, Content string
	ParentMessageID   string // Assistant record owning a tool call group.
	Calls             []HistoryCall
}

type HistoryCall struct {
	SessionToolCall
	Output, State string
}

// ToolCallID scopes provider IDs to the assistant that made the call. Providers
// can reuse an ID in later steps. Consumers treat the resulting ID as opaque.
func ToolCallID(parent, call string, position int) string {
	if parent == "" {
		return ""
	}
	if call == "" {
		return transcript.PartID(parent, "item:"+strconv.Itoa(position))
	}
	return transcript.PartID(parent, "call:"+call)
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
				call.Output, call.State = m.Content, m.State
				delete(pending, m.ToolCallID)
			}
			continue
		}
		if m.Role == "reasoning" {
			if rich && strings.TrimSpace(m.Content) != "" {
				parts = append(parts, HistoryPart{Source: i, ID: m.ID, Kind: "thought", Content: m.Content})
			}
			continue
		}
		if m.Role != "assistant" && m.Role != "user" {
			continue
		}
		if m.Role == "user" {
			clear(pending)
		}
		id := m.ID
		if m.CardID != "" || strings.TrimSpace(m.Content) != "" ||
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
			HistoryPart{
				Source:          i,
				ID:              transcript.PartID(id, "tools"),
				Kind:            "tool_calls",
				ParentMessageID: id,
				Calls:           calls,
			},
		)
		feedback := 0
		for j, c := range m.ToolCalls {
			calls[j].SessionToolCall = c
			if c.ID != "" {
				pending[c.ID] = &calls[j]
			}
			if text := (transcript.Call{Name: c.Name, Arguments: c.Arguments}).Feedback(); text != "" {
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
