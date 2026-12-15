package store

import (
	"fmt"
	"slices"
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type toolUpdate struct {
	kind, wireID, batchID, callID   string
	name, args, output, path, state string
	position                        int
}

func (chat *conversation) applyToolFrame(kind, messageID string, p protocol.ChatPayload, created time.Time) {
	if kind == "tool_calls" && len(p.ToolCalls) > 0 {
		for i, call := range p.ToolCalls {
			name, args := call.FunctionInput()
			card := chat.applyToolCard(toolUpdate{
				kind: kind, wireID: messageID, batchID: messageID, callID: call.ID, position: i,
				name: name, args: args, output: firstText(call.Output, p.Text()), state: "run",
			}, created)
			card.Explanation = call.ExtraContent.Explanation
		}
		return
	}
	chat.applyToolCard(toolUpdate{
		kind: kind, wireID: messageID, batchID: p.ToolBatchID, callID: p.ToolCallID,
		name: p.ToolName, args: p.ToolInput(), output: p.Text(), path: p.FilePath, state: p.ToolState(kind),
	}, created)
}

func (chat *conversation) toolPosition(update toolUpdate) (int, string) {
	if update.batchID != "" {
		id := protocol.ToolRowID(update.batchID, update.callID, update.position)
		return chat.index(id), id
	}
	// Older peers only report a call ID. It is local to the latest batch
	// of the active turn and cannot identify a result in a previous turn.
	id := update.wireID
	if update.callID != "" {
		id = protocol.ToolRowID(id, update.callID, 0)
	}
	if i := chat.index(id); i >= 0 {
		return i, id
	}
	for j := len(chat.messages) - 1; j >= chat.turnStart; j-- {
		card := chat.messages[j].ToolCard
		if card == nil {
			continue
		}
		if update.callID != "" && card.CallID != "" {
			if update.callID == card.CallID && update.kind != "tool_calls" {
				return j, id
			}
		} else if update.wireID != "" && update.wireID == card.MessageID {
			return j, id
		}
	}
	return -1, id
}

func (chat *conversation) applyToolCard(update toolUpdate, created time.Time) *ToolCard {
	i, id := chat.toolPosition(update)
	i = chat.ensureMessage(i, id, "tool", created)
	m := chat.edit(i)
	if m.ToolCard == nil {
		m.ToolCard = &ToolCard{}
	}
	card := m.ToolCard
	card.CallID = firstText(update.callID, card.CallID)
	card.MessageID = firstText(update.wireID, card.MessageID)
	card.Name = firstText(update.name, card.Name)
	card.setInput(update.args, update.path)
	card.Output = firstText(update.output, card.Output)
	m.Tag, m.Text = update.kind, card.Output
	if update.kind == "tool_feedback" {
		m.delivery = deliveryTemporary
	}
	card.State, m.Done, m.Stopped = update.state, update.state != "run", update.state == "stopped"
	chat.upsertActivity(ActivityStep{
		ID: m.ID, Kind: m.Kind, Title: card.Name, Time: created, State: update.state,
		Args: card.Args, Output: card.Output, FilePath: card.FilePath,
	})
	return card
}

func (chat *conversation) setToolState(i int, state string) {
	m := chat.edit(i)
	m.ToolCard.State, m.Done, m.Stopped = state, state != "run", state == "stopped"
	chat.finishActivity(m.ID, state)
}

func (chat *conversation) upsertActivity(step ActivityStep) {
	i := slices.IndexFunc(chat.activity, func(item ActivityStep) bool { return item.ID == step.ID })
	if i < 0 {
		chat.activity = append(chat.activity, step)
		return
	}
	step.Time = chat.activity[i].Time
	chat.activity[i] = step
}

func (chat *conversation) renameActivity(id, next string) {
	if i := slices.IndexFunc(chat.activity, func(item ActivityStep) bool { return item.ID == id }); i >= 0 {
		chat.activity[i].ID = next
	}
}

func (chat *conversation) finishActivity(id, state string) {
	if i := slices.IndexFunc(chat.activity, func(item ActivityStep) bool { return item.ID == id }); i >= 0 {
		chat.activity[i].State = state
	}
}

func (chat *conversation) hasApproval(token string) bool {
	if token == "" {
		return false
	}
	matches := func(a protocol.Approval) bool {
		return a.Token == token && (a.SessionKey == "" || a.SessionKey == chat.session.Key) &&
			(a.ExpiresAt.IsZero() || time.Now().Before(a.ExpiresAt))
	}
	if !slices.ContainsFunc(chat.gateway.Approvals, matches) {
		return false
	}
	return slices.ContainsFunc(chat.messages, func(row *ChatMessage) bool {
		card := row.ApprovalCard
		return card != nil && card.Status == "pending" && matches(card.Approval)
	})
}

func (chat *conversation) showPendingApprovals() {
	for _, approval := range chat.gateway.Approvals {
		if approval.SessionKey != "" && approval.SessionKey == chat.session.Key {
			chat.applyApprovalCard(approval, "", "", "", time.Now())
		}
	}
}

func (chat *conversation) applyApprovalCard(approval protocol.Approval, status, id, content string, created time.Time) {
	i := slices.IndexFunc(chat.messages, func(m *ChatMessage) bool {
		return m.ApprovalCard != nil && approval.Token != "" && m.ApprovalCard.Token == approval.Token
	})
	if i < 0 {
		if id == "" && approval.Token != "" {
			id = "approval:" + approval.Token
		}
		i = chat.ensureMessage(chat.index(id), id, "approval", created)
	}
	m := chat.edit(i)
	card := m.ApprovalCard
	if card == nil {
		card = &ApprovalCard{}
		m.ApprovalCard = card
	}
	card.Approval.Token = firstText(approval.Token, card.Token)
	card.Approval.ToolCallID = firstText(approval.ToolCallID, card.ToolCallID)
	card.Approval.Command = firstText(approval.Command, card.Command)
	card.Approval.Reason = firstText(approval.Reason, card.Reason)
	card.Approval.SessionKey = firstText(approval.SessionKey, card.SessionKey)
	if !approval.ExpiresAt.IsZero() {
		card.Approval.ExpiresAt = approval.ExpiresAt
	}
	card.Status = firstText(status, card.Status, "pending")
	m.Text = firstText(content, m.Text, card.Command)
	m.Done = card.Status != "pending"
	if m.Done {
		m.delivery = deliveryLive
	} else {
		m.delivery = deliveryTemporary
	}
	m.Stopped = card.Status == "expired" || card.Status == "cancelled"
	chat.upsertActivity(ActivityStep{
		ID: m.ID, Kind: m.Kind, Time: created,
		State: approvalActivityState(card.Status), Args: card.Command, Output: card.Reason,
	})
}

func (chat *conversation) resolveApproval(token, status string) {
	for i, m := range chat.messages {
		if m.ApprovalCard != nil && m.ApprovalCard.Token == token {
			m = chat.edit(i)
			m.ApprovalCard.Status = status
			m.delivery = deliveryLive
			m.Done, m.Stopped = true, status == "expired" || status == "cancelled"
			chat.finishActivity(m.ID, approvalActivityState(status))
		}
	}
}

func approvalActivityState(status string) string {
	switch status {
	case "approved":
		return "done"
	case "denied":
		return "denied"
	case "expired", "cancelled":
		return "stopped"
	default:
		return "run"
	}
}

func (chat *conversation) applyCompaction(phase, id string, created time.Time) {
	const kind = "compaction"
	switch phase {
	case "running":
		if !chat.usage.Compacting {
			chat.compactionID = firstText(id, fmt.Sprintf("compaction:%d", created.UnixNano()))
		}
		chat.usage.Compacting = true
		chat.upsertActivity(ActivityStep{ID: chat.compactionID, Kind: kind, Time: created, State: "run"})
	case "completed":
		chat.usage.Compacting = false
		id = firstText(chat.compactionID, id, fmt.Sprintf("compaction:%d", created.UnixNano()))
		chat.upsertActivity(ActivityStep{ID: id, Kind: kind, Time: created, State: "done"})
		chat.compactionID = ""
	case "idle":
		chat.usage.Compacting = false
		chat.finishActivity(chat.compactionID, "done")
		chat.compactionID = ""
	}
}
