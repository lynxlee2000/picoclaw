package store

import (
	"slices"
	"strconv"
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/genui"
)

// Key each visible row by its original session record. Restoring a card or
// expanding reasoning must not transfer widget state to another message.
func historyMessages(detail protocol.SessionDetail, channel string) ([]ChatMessage, map[string]Turn) {
	if channel == "" {
		channel = detail.ChatTransport()
	}
	history := make([]ChatMessage, 0, len(detail.Messages))
	rich := protocol.SupportsChatHistory(channel)
	turns := make(map[string]Turn)
	for i := range detail.Messages {
		item := &detail.Messages[i]
		if rich {
			item.NormalizeUploads()
		}
		if id := item.TurnID; id != "" {
			state := turns[id]
			state.readRecord(*item)
			turns[id] = state
		}
	}
	for _, part := range detail.HistoryParts(rich) {
		item := detail.Messages[part.Source]
		turnID := item.TurnID
		var created time.Time
		if item.CreatedAt != nil {
			created = *item.CreatedAt
		}
		switch part.Kind {
		case "tool_calls":
			for _, call := range part.Calls {
				card := &ToolCard{
					MessageID:       part.ID,
					ParentMessageID: part.ParentMessageID,
					CallID:          firstText(call.ProviderCallID, call.ID),
					Name:            call.Name,
					Explanation:     call.Explanation,
					State:           firstText(call.State, "recorded"),
					Output:          call.Output,
				}
				card.setInput(call.Arguments, "")
				history = append(history, ChatMessage{
					ID: call.ID, TurnID: turnID, Kind: "tool", Tag: "tool_calls", Done: true,
					CreatedAt: created, Text: call.Output, Stopped: call.State == "stopped", ToolCard: card,
				})
			}
		case "thought":
			history = append(history, ChatMessage{
				ID:        part.ID,
				TurnID:    turnID,
				Kind:      "thought",
				Text:      part.Content,
				Done:      true,
				Stopped:   item.State == "stopped",
				CreatedAt: created,
			})
		default:
			if item.CardID != "" {
				row := cardRow(item.CardID, part.Content, created)
				row.TurnID = turnID
				history = append(history, row)
				continue
			}
			message := ChatMessage{ID: part.ID, TurnID: turnID, Kind: item.Role, Tag: part.Kind, Text: part.Content, Done: true, CreatedAt: created}
			message.Stopped = item.TurnStatus == protocol.TurnStopped
			message.Steered = item.Steered
			if rich && part.Kind == "" {
				message.Media = item.Attachments
				message.UsageMeta = item.Usage
				if item.Role == "assistant" && len(message.Media) > 0 {
					classifyMediaMessage(&message, "", "")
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
	return history, turns
}

func cardRow(instance, text string, created time.Time) ChatMessage {
	return ChatMessage{ID: genui.CardMessageID(instance), Kind: "genui", cardInstance: instance, Text: text, Done: true, CreatedAt: created}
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
func (chat *conversation) mergeHistory(history []ChatMessage, saved map[string]Turn, mode historyMode) {
	live := chat.messageTimeline
	// Reconnect starts the HTTP read before the typing snapshot is read.
	// A paused turn can still have uncommitted text and tool output.
	active := chat.turnID
	if chat.settled(active) || saved[active].Status != "" {
		active = ""
	}
	n := len(history) + len(live.messages)
	rows := messageTimeline{messages: make([]*ChatMessage, 0, n), positions: make(map[string]int, n), localSeq: live.localSeq}
	for j := range history {
		stored := &history[j]
		if live.edits[stored.ID] == rowRemoved {
			continue
		}
		i := live.index(stored.ID)
		if i < 0 {
			rows.insert(stored)
			continue
		}
		current := live.messages[i]
		pendingResult := active != "" && current.TurnID == active && current.ToolCard != nil &&
			stored.ToolCard != nil && stored.ToolCard.State == "recorded"
		// A completed record supersedes an open stream even if more
		// deltas arrived after this request started. Keep explicit edits.
		completeText := !current.Done && (current.Kind == "assistant" || current.Kind == "thought") && stored.Done
		completeTool := current.ToolCard != nil && current.ToolCard.State == "run" && stored.Tag == "tool_result"
		if current.Kind == "user" || completeText || completeTool ||
			mode == historyRefresh && live.edits[stored.ID] != rowChanged && !pendingResult {
			stored.Sources = current.Sources
			if stored.UsageMeta == nil {
				stored.UsageMeta = current.UsageMeta
			}
			if stored.TurnID == "" {
				stored.Steered = current.Steered
				stored.TurnID = current.TurnID
			}
			rows.insert(stored)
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
		if current.UsageMeta == nil {
			current.UsageMeta = stored.UsageMeta
		}
		if !stored.CreatedAt.IsZero() {
			current.CreatedAt = stored.CreatedAt
		}
		if current.TurnID == "" {
			current.TurnID = stored.TurnID
		}
		if current.ToolCard != nil && stored.ToolCard != nil {
			current.ToolCard.ParentMessageID = firstText(
				current.ToolCard.ParentMessageID,
				stored.ToolCard.ParentMessageID,
			)
			current.ToolCard.Name = firstText(current.ToolCard.Name, stored.ToolCard.Name)
			if stored.ToolCard.Args != "" {
				current.ToolCard.argsOpen = false
			}
			current.ToolCard.setInput(stored.ToolCard.Args, stored.ToolCard.FilePath)
		}
		current.delivery = deliveryStored
		rows.insert(current)
	}
	for _, row := range live.messages {
		if rows.index(row.ID) >= 0 {
			continue
		}
		if mode == historyRefresh && live.edits[row.ID] != rowChanged && (active == "" || row.TurnID != active) {
			switch row.delivery {
			case deliveryPending, deliveryUnconfirmed, deliveryAccepted, deliveryTemporary, deliveryCancelled:
			default:
				continue
			}
		}
		rows.insert(row)
	}
	chat.messageTimeline = rows
	chat.mergeTurns(saved)
}

func (chat *conversation) timeline() []*ChatMessage {
	result := make([]*ChatMessage, 0, len(chat.messages))
	for _, row := range chat.messages {
		if previewID := row.cardPreviewID; previewID != "" {
			if pv, ok := chat.cardPreviews[previewID]; ok && pv.surface != nil {
				m := *row
				m.GenUIItem = pv.surface
				m.GenUIPending = true
				m.GenUIStreaming = true
				row = &m
			} else {
				continue
			}
		} else if id := row.cardInstance; id != "" {
			if card, ok := chat.activeCards[id]; ok {
				m := *row
				m.Text, m.GenUIItem, m.CreatedAt = card.Fallback, &card, card.CreatedAt
				_, m.GenUIPending = chat.cardRequests[id]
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
func (chat *conversation) retireCardRows(previous cardIndex, delta *genui.Delta) {
	for _, id := range delta.Deleted {
		chat.removeMessage(genui.CardMessageID(id))
	}
	for _, id := range delta.Evicted {
		key := genui.CardMessageID(id)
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
	for _, card := range chat.cards.Items {
		if chat.cards.Epoch != epoch || chat.cards.Sequence > sequence && chat.index(genui.CardMessageID(card.InstanceID)) < 0 {
			chat.addMessage(cardRow(card.InstanceID, card.Fallback, card.CreatedAt))
		}
	}
}
