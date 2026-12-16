package store

import (
	"fmt"
	"slices"
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type toolUpdate struct {
	kind, rowID, wireID, callID, turnID string
	name, args, output, path, state     string
}

func (chat *conversation) applyToolFrame(kind, messageID string, p protocol.ChatPayload, created time.Time) {
	if kind == "tool_calls" {
		for i, call := range p.ToolCalls {
			card := chat.applyToolCard(toolUpdate{
				kind: kind, turnID: p.TurnID, wireID: messageID, callID: call.ID,
				rowID: protocol.ToolRowID(messageID, call.ID, i),
				name:  call.Function.Name, args: firstText(call.Input, call.Function.Arguments),
				output: call.Output, state: "run",
			}, created)
			card.Explanation = call.ExtraContent.Explanation
		}
		return
	}
	id := messageID
	if kind == "tool_result" {
		// Call IDs may be reused across batches, even within one turn.
		if p.ToolBatchID == "" || p.ToolCallID == "" {
			return
		}
		id = protocol.ToolRowID(p.ToolBatchID, p.ToolCallID, 0)
	}
	chat.applyToolCard(toolUpdate{
		kind: kind, rowID: id, turnID: p.TurnID, wireID: messageID, callID: p.ToolCallID,
		output: p.Text(), path: p.FilePath, state: p.ToolState(kind),
	}, created)
}

func (chat *conversation) applyToolCard(update toolUpdate, created time.Time) *ToolCard {
	m := chat.editOutput(chat.index(update.rowID), update.rowID, "tool", update.turnID, created)
	if m.ToolCard == nil {
		m.ToolCard = &ToolCard{}
	}
	card := m.ToolCard
	card.CallID = firstText(update.callID, card.CallID)
	card.Name = firstText(update.name, card.Name)
	card.setInput(update.args, update.path)
	// History, a late batch description or a progress update can race the
	// terminal result. Fill in missing inputs without reversing its outcome.
	if m.Tag == "tool_result" && m.Done && card.State != "recorded" &&
		(update.kind == "tool_calls" || update.state == "run") {
		return card
	}
	card.MessageID = firstText(update.wireID, card.MessageID)
	card.Output = firstText(update.output, card.Output)
	m.Tag, m.Text = update.kind, card.Output
	if update.state == "run" && chat.settled(m.TurnID) {
		update.state = activityEndState(chat.turns[m.TurnID].Status, m.Tag)
	}
	m.setToolState(update.state)
	chat.upsertActivity(ActivityStep{
		ID: m.ID, Kind: m.Kind, Title: card.Name, Time: created, State: update.state,
		Args: card.Args, Output: card.Output, FilePath: card.FilePath,
	})
	return card
}

func (m *ChatMessage) setToolState(state string) {
	m.ToolCard.State, m.Done, m.Stopped = state, state != "run", state == "stopped"
	if m.Tag == "tool_feedback" {
		if m.Done {
			m.delivery = deliveryLive
		} else {
			m.delivery = deliveryTemporary
		}
	}
}

func (chat *conversation) setToolState(i int, state string) {
	m := chat.edit(i)
	m.setToolState(state)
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
		i = chat.index(id)
	}
	m := chat.editOutput(i, id, "approval", "", created)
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
