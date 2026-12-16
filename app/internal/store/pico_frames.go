package store

import (
	"errors"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (s *AppStore) ApplyPicoFrame(frame protocol.PicoFrame) {
	if event, err := frame.Event(); err == nil {
		s.receivePicoFrame(s.activeConversation(), nil, event)
	}
}

func (s *AppStore) receivePicoFrame(chat *conversation, node *gatewayState, frame protocol.PicoEvent) {
	if chat == nil || chat.ctx.Err() != nil {
		return
	}
	created := frame.Payload.Timestamp.Time
	if created.IsZero() && frame.Timestamp > 0 {
		created = time.UnixMilli(frame.Timestamp)
	}
	if created.IsZero() {
		created = time.Now()
	}

	// Socket readers project large cards outside the application lock. Only
	// this path writes chat.cards, holding both cardMu and the store lock.
	var change cardChange
	card := isCardFrame(frame)
	if card {
		chat.cardMu.Lock()
		change = projectCardFrame(chat.cards, frame, created)
	}
	s.mu.Lock()
	background := node != nil && node.sending[chat.session.ChatID] == chat
	active := (s.chat == chat || background) && (node == nil || chat.gateway == node) && chat.ctx.Err() == nil &&
		(frame.SessionID == "" || picoChatID(frame.SessionID) == chat.session.ChatID)
	if active {
		if card {
			// A rollback can restore a card that a tentative deletion removed
			// from the timeline. Only the journal knows its original position.
			restore := change.restoresRetiredCard(chat.cards, chat.activeCards)
			active = chat.commitCard(change)
			if restore && active && !background && chat.gateway != nil && chat.gateway.client != nil {
				s.requestHistoryLocked(chat, historyRefresh)
			}
		} else {
			s.applyPicoFrameLocked(chat, frame, created)
		}
		if background {
			active = chat.releaseBackground()
		}
	}
	s.mu.Unlock()
	if card {
		chat.cardMu.Unlock()
	}
	if active {
		s.notify()
	}
}

func (s *AppStore) applyPicoFrameLocked(chat *conversation, frame protocol.PicoEvent, created time.Time) {
	p := frame.Payload
	chat.applyUsage(p)
	switch frame.Type {
	case protocol.TypeTypingStart:
		chat.beginTurn(p, created)
	case protocol.TypeTypingStop:
		chat.endTurn(p, created)
	case protocol.TypeMessageCancelled:
		chat.cancelInputs(p.CancelledInputIDs)
	case protocol.TypeContextUsage:
	case protocol.TypeSessionCleared:
		chat.clearHistory(p.RequestID)
	case protocol.TypeSessionCompaction:
		chat.applyCompaction(p.Phase, frame.ID, created)
	case protocol.TypeApprovalResolved:
		s.resolveApprovalLocked(chat.gateway, p.Token, p.Status)
	case protocol.TypeMessageAck:
		id := firstText(p.ClientMessageID, frame.ID)
		chat.ackCardRequest(id)
		if i := chat.index(id); i >= 0 {
			m := chat.edit(i)
			// Receipt does not change execution ownership. A subsequent
			// steering event can bind this input to the running turn.
			m.Queued, m.Done = false, true
			if m.awaitingReceipt() {
				m.delivery = deliveryAccepted
				// Immediate controls have no turn or journal row to wait for.
				if p.Control != "" || chat.settled(m.TurnID) {
					m.delivery = deliveryLive
				}
				if !m.Steered && (frame.Timestamp > 0 || !p.Timestamp.IsZero()) {
					m.CreatedAt = created
				}
			}
		}
	case protocol.TypeA2UIActionDone:
		chat.finishCardRequest(p.RequestID)
	case protocol.TypeError:
		chat.finishCardRequest(p.RequestID)
		switch p.Code {
		case protocol.ErrStaleAction:
			chat.cardError = a2ui.ErrStaleAction
			return
		case protocol.ErrCardsUnavailable, protocol.ErrInvalidCard:
			chat.cardError = errCardsUnavailable
			return
		}
		errText := firstText(p.Message, p.Code, "Gateway chat error")
		chat.err = errors.New(errText)
		requestID := p.RequestID
		receiptError := p.RejectedInput() || p.Code == "receipt_unavailable"
		if i := chat.index(requestID); i >= 0 && chat.messages[i].awaitingReceipt() {
			// An identified rejection before admission is safe to retry.
			// A provider error after execution has begun is not.
			switch {
			case p.RejectedInput() && requestID != chat.turnID:
				chat.cancelInputs([]string{requestID})
			case p.Code == "receipt_unavailable":
				m := chat.edit(i)
				m.Queued, m.Done, m.delivery = false, true, deliveryUnconfirmed
			default:
				m := chat.edit(i)
				m.Queued, m.Done, m.Stopped, m.delivery = false, true, true, deliveryTemporary
			}
		}
		if !receiptError && chat.running() && firstText(p.TurnID, requestID) == chat.turnID {
			chat.finishTurn(chat.turnID, protocol.TurnFailed, created, 0)
		}
	case protocol.TypeMessageDelete:
		chat.deleteMessage(firstText(p.MessageID, frame.ID))
	case protocol.TypeMessageCreate, protocol.TypeMessageUpdate, protocol.TypeMediaCreate:
		if p.Complete() && p.TurnID != "" {
			chat.confirmInput(p.TurnID)
		}
		s.applyPicoMessageLocked(chat, frame, created)
	}
}

func (s *AppStore) applyPicoMessageLocked(chat *conversation, frame protocol.PicoEvent, created time.Time) {
	p := frame.Payload
	id := firstText(p.MessageID, frame.ID)
	kind := p.Kind
	i := chat.index(id)
	if kind == "" && i >= 0 {
		previous := chat.messages[i]
		kind = previous.Kind
		if previous.ToolCard != nil {
			switch {
			case p.Complete() && previous.Tag == "tool_feedback":
				chat.setToolState(i, "done")
				chat.renameMessage(i, "feedback:"+id)
				chat.renameActivity(id, chat.messages[i].ID)
				kind, i = "assistant", -1
			default:
				kind = previous.Tag
			}
		}
	}
	if kind == "" {
		kind = firstText(p.Role, "assistant")
	}
	switch kind {
	case "tool_calls", "tool_result", "tool_feedback":
		chat.applyToolFrame(kind, id, p, created)
	case "approval":
		approval := protocol.Approval{
			ToolCallID: p.Approval.ToolCallID, Token: p.Approval.Token, Command: p.Approval.Command, Reason: p.Approval.Reason,
			SessionKey: chat.session.Key, ExpiresAt: p.Approval.ExpiresAt.Time,
		}
		if approval.Token != "" {
			chat.applyApprovalCard(approval, chat.gateway.trackApproval(approval), id, p.Text(), created)
		} else {
			chat.applyApprovalCard(approval, "", id, p.Text(), created)
		}
	case "model_failover":
		m := chat.editOutput(i, id, "failover", p.TurnID, created)
		m.Text, m.Done, m.delivery = p.Text(), true, deliveryTemporary
		m.FailoverInfo = p.ModelFailover
	case "thought":
		content, present := p.Text(), p.Content != nil
		if strings.TrimSpace(content) == "" {
			if i < 0 && !present {
				return
			}
			// An explicit empty replacement retracts the text. A status-only
			// update leaves the last streamed content intact.
			if present {
				chat.deleteMessage(id)
				return
			}
		}
		m := chat.editOutput(i, id, kind, p.TurnID, created)
		if present {
			m.Text = content
		}
		m.Done = m.Done || p.State == "done" || p.Complete()
		m.Stopped = m.Stopped || !m.Done && chat.turns[m.TurnID].Status == protocol.TurnStopped
		m.Done = m.Done || chat.settled(m.TurnID)
		state := "run"
		if m.Stopped {
			state = "stopped"
		} else if m.Done {
			state = "done"
		}
		chat.upsertActivity(ActivityStep{ID: m.ID, Kind: kind, Time: created, State: state, Output: m.Text})
	default:
		m := chat.editOutput(i, id, kind, p.TurnID, created)
		if p.Content != nil {
			m.Text, m.contentSet = *p.Content, true
		}
		if p.Sources != nil {
			m.Sources = p.Sources
		}
		if p.Tag != nil {
			m.Tag = *p.Tag
		}
		m.Done = m.Done || p.Complete() || frame.Type == protocol.TypeMediaCreate ||
			kind == "artifact" || kind == "voice" || kind == "user" || kind == "approval_notice"
		m.Queued = m.Queued || p.Queued
		m.Steered = m.Steered || p.Steered
		if p.Usage != nil {
			m.UsageMeta = p.Usage
		}
		if kind == "user" {
			if m.Steered {
				m.TurnID = firstText(p.TurnID, chat.turnID)
			} else {
				m.TurnID = firstText(p.TurnID, m.ID)
			}
		} else if kind == "assistant" || kind == "normal" || kind == "voice" || kind == "artifact" {
			// A split response can arrive entirely after typing.stop. Its
			// final fragment supplies usage for the turn, not for its neighbor.
			m.Done = m.Done || chat.settled(m.TurnID)
			m.Stopped = m.Stopped || chat.turns[m.TurnID].Status == protocol.TurnStopped
			chat.noteUsage(m.TurnID, p.Usage)
		}
		chat.applyMedia(m, p, frame.Type == protocol.TypeMediaCreate)
	}
}

func (chat *conversation) deleteMessage(id string) {
	i := chat.index(id)
	if i < 0 {
		for j, m := range chat.messages {
			if m.ToolCard != nil && m.ToolCard.MessageID == id && m.ToolCard.State == "run" {
				chat.setToolState(j, "recorded")
			}
		}
	} else {
		m := chat.messages[i]
		if m.ToolCard != nil {
			if m.Tag != "tool_feedback" {
				if m.ToolCard.State == "run" {
					chat.setToolState(i, "recorded")
				}
				return
			}
			chat.finishActivity(id, "done")
		}
		if m.Kind == "thought" {
			chat.finishActivity(id, "stopped")
		}
	}
	chat.removeMessage(id)
}
