package store

import (
	"slices"
	"strconv"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// Key each visible row by its original session record. Restoring a card or
// expanding reasoning must not transfer widget state to another message.
func historyMessages(detail protocol.SessionDetail, channel string) []ChatMessage {
	if channel == "" {
		channel = detail.ChatTransport()
	}
	history := make([]ChatMessage, 0, len(detail.Messages))
	rich := protocol.SupportsChatHistory(channel)
	if rich {
		for i := range detail.Messages {
			detail.Messages[i].NormalizeUploads()
		}
	}
	for _, part := range detail.HistoryParts(rich) {
		item := detail.Messages[part.Source]
		var created time.Time
		if item.CreatedAt != nil {
			created = *item.CreatedAt
		}
		switch part.Kind {
		case "tool_calls":
			for i, call := range part.Calls {
				card := &ToolCard{
					MessageID: part.ID, CallID: call.ID, Name: call.Name, Explanation: call.Explanation,
					State: firstText(call.State, "recorded"), Output: call.Output,
				}
				card.setInput(call.Arguments, "")
				history = append(history, ChatMessage{
					ID: protocol.ToolRowID(part.ID, call.ID, i), Kind: "tool", Tag: "tool_calls", Done: true,
					CreatedAt: created, Text: call.Output, Stopped: call.State == "stopped", ToolCard: card,
				})
			}
		case "thought":
			history = append(history, ChatMessage{ID: part.ID, Kind: "thought", Text: part.Content, Done: true, CreatedAt: created})
		default:
			if item.CardID != "" {
				history = append(history, cardRow(item.CardID, part.Content, created))
				continue
			}
			message := ChatMessage{ID: part.ID, Kind: item.Role, Text: part.Content, Done: true, CreatedAt: created}
			if rich && part.Kind == "" && !part.MoreSegments {
				message.Media = item.Attachments
				if item.Role == "assistant" && len(message.Media) > 0 {
					classifyMediaMessage(&message, "", "", "", "")
				}
			}
			history = append(history, message)
		}
	}
	for i := range history {
		history[i].delivery = deliveryStored
		if card := history[i].ToolCard; card != nil && card.State != "recorded" {
			history[i].Tag = "tool_result"
		}
	}
	return history
}

func cardRow(instance, text string, created time.Time) ChatMessage {
	return ChatMessage{ID: a2ui.CardMessageID(instance), Kind: "a2ui", cardInstance: instance, Text: text, Done: true, CreatedAt: created}
}

// messageTimeline owns message order and identity. The store already serializes
// mutations, so snapshots need no second lock or per-frame deduplication.
type rowEdit uint8

const (
	rowChanged rowEdit = iota + 1
	rowRemoved
)

type messageTimeline struct {
	edits     map[string]rowEdit
	messages  []*ChatMessage
	positions map[string]int
	turnStart int
	localSeq  uint64
}

func (t *messageTimeline) changed(id string) {
	if t.edits != nil && id != "" {
		t.edits[id] = rowChanged
	}
}

func (t *messageTimeline) index(id string) int {
	if i, ok := t.positions[id]; ok {
		return i
	}
	return -1
}

// Rows are shared with previous UI snapshots. A mutation replaces only
// the affected row and its mutable payload, never the complete transcript.
func (t *messageTimeline) edit(i int) *ChatMessage {
	m := cloneMessage(*t.messages[i])
	t.messages[i] = &m
	t.changed(m.ID)
	return &m
}

func (t *messageTimeline) addMessage(row ChatMessage) int {
	return t.insert(&row)
}

func (t *messageTimeline) insert(row *ChatMessage) int {
	if t.positions == nil {
		t.positions = make(map[string]int)
	}
	if row.ID == "" {
		t.localSeq++
		row.ID = "local:" + strconv.FormatUint(t.localSeq, 10)
	}
	if i := t.index(row.ID); i >= 0 {
		return i
	}
	t.changed(row.ID)
	i := len(t.messages)
	t.positions[row.ID] = i
	t.messages = append(t.messages, row)
	return i
}

func (t *messageTimeline) ensureMessage(i int, id, kind string, created time.Time) int {
	if i >= 0 {
		return i
	}
	return t.addMessage(ChatMessage{ID: id, Kind: kind, CreatedAt: created})
}

func (t *messageTimeline) renameMessage(i int, id string) {
	t.changed(id)
	row := t.edit(i)
	if t.edits != nil {
		t.edits[row.ID] = rowRemoved
	}
	delete(t.positions, row.ID)
	row.ID = id
	t.positions[id] = i
}

// A deletion during a GET also applies to rows that have not arrived yet.
func (chat *conversation) removeMessage(id string) {
	if id == "" {
		return
	}
	if i := chat.index(id); i >= 0 {
		chat.messages = slices.Delete(chat.messages, i, i+1)
		if i < chat.turnStart {
			chat.turnStart--
		}
		for j := i; j < len(chat.messages); j++ {
			chat.positions[chat.messages[j].ID] = j
		}
	}
	delete(chat.positions, id)
	if chat.edits != nil {
		chat.edits[id] = rowRemoved
	}
}

// HTTP orders its window. An edit or delete received during the request
// wins. On refresh, stale rows outside that window leave the timeline and
// can be loaded via the preceding cursor. Earlier pages extend it instead.
func (chat *conversation) mergeHistory(history []ChatMessage, mode historyMode) {
	live := chat.messageTimeline
	n := len(history) + len(live.messages)
	rows := messageTimeline{messages: make([]*ChatMessage, 0, n), positions: make(map[string]int, n), localSeq: live.localSeq, turnStart: n}
	add := func(row *ChatMessage, liveIndex int) {
		i := rows.insert(row)
		if liveIndex >= live.turnStart {
			rows.turnStart = min(rows.turnStart, i)
		}
	}
	for j := range history {
		stored := &history[j]
		if live.edits[stored.ID] == rowRemoved {
			continue
		}
		i := live.index(stored.ID)
		if i < 0 {
			add(stored, -1)
			continue
		}
		current := live.messages[i]
		if current.Kind == "user" || mode == historyRefresh && live.edits[stored.ID] != rowChanged {
			stored.Sources, stored.UsageMeta = current.Sources, current.UsageMeta
			stored.Steered = current.Steered
			add(stored, i)
			continue
		}
		updated := cloneMessage(*current)
		current = &updated
		if current.Text == "" && !current.contentSet {
			current.Text = stored.Text
		}
		if len(current.Media) == 0 {
			current.Media = stored.Media
		}
		if !stored.CreatedAt.IsZero() {
			current.CreatedAt = stored.CreatedAt
		}
		if current.ToolCard != nil && stored.ToolCard != nil {
			current.ToolCard.Name = firstText(current.ToolCard.Name, stored.ToolCard.Name)
			current.ToolCard.setInput(firstText(current.ToolCard.Args, stored.ToolCard.Args), stored.ToolCard.FilePath)
		}
		current.delivery = deliveryStored
		add(current, i)
	}
	for i, row := range live.messages {
		if rows.index(row.ID) >= 0 {
			continue
		}
		if mode == historyRefresh && live.edits[row.ID] != rowChanged {
			switch row.delivery {
			case deliveryPending, deliveryAccepted, deliveryTemporary:
			default:
				continue
			}
		}
		add(row, i)
	}
	rows.turnStart = min(rows.turnStart, len(rows.messages))
	chat.messageTimeline = rows
}

func (chat *conversation) timeline() []*ChatMessage {
	result := make([]*ChatMessage, 0, len(chat.messages))
	for _, row := range chat.messages {
		if id := row.cardInstance; id != "" {
			if card, ok := chat.activeCards[id]; ok {
				m := *row
				m.Text, m.A2UISurface, m.CreatedAt = card.Fallback, card.Surface, card.CreatedAt
				_, m.A2UIPending = chat.cardRequests[id]
				row = &m
			} else if chat.activeCards != nil || chat.cardError == nil {
				continue
			}
		}
		// Source and attachment slices can also be passed on to user
		// callbacks. Their elements stay private to the published snapshot.
		if row.Sources != nil || row.Media != nil || row.FailoverInfo != nil {
			isolated := cloneMessage(*row)
			row = &isolated
		}
		result = append(result, row)
	}
	return result
}

// Evicted cards keep their last caption in the same row. Explicit deletion
// removes the row, including any pending copy in the initial HTTP page.
func (chat *conversation) retireCardRows(previous cardIndex, delta *a2ui.Delta) {
	for _, id := range delta.Deleted {
		chat.removeMessage(a2ui.CardMessageID(id))
	}
	for _, id := range delta.Evicted {
		key := a2ui.CardMessageID(id)
		text := previous[id].Fallback
		if text == "" {
			chat.removeMessage(key)
			continue
		}
		if i := chat.index(key); i >= 0 {
			row := chat.edit(i)
			row.Kind, row.Text, row.cardInstance = "assistant", text, ""
		}
	}
}

// Cards created after the HTTP page was read may arrive only in a reconnect
// snapshot. Cards older than that page must not be prepended to the chat.
func (chat *conversation) appendNewCards(epoch string, sequence uint64) {
	for _, card := range chat.cards.Cards {
		if chat.cards.Epoch != epoch || card.CreatedSeq > sequence {
			chat.addMessage(cardRow(card.Surface.InstanceID, card.Fallback, card.CreatedAt))
		}
	}
}
