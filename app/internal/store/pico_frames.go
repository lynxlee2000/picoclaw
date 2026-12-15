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
			active = chat.commitCard(change)
		} else {
			s.applyPicoFrameLocked(chat, frame, created)
		}
		if background {
			active = !chat.hasPending()
			if active {
				delete(node.sending, chat.session.ChatID)
				chat.close()
			}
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
		// A reconnect replays the original start time. Resume that turn so its
		// existing thought and reply don't get a second waiting indicator.
		started := p.StartedAt.Time
		if !chat.typing && (started.IsZero() || !started.Equal(chat.typingSince)) {
			chat.turnStart = len(chat.messages)
			chat.turnCardSeq = chat.cards.Sequence
			chat.turn++
		}
		chat.typing, chat.typingSince = true, started
	case protocol.TypeTypingStop:
		chat.finishTurn(false)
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
			m.Queued, m.Done = false, true
			if m.delivery == deliveryPending {
				m.delivery = deliveryAccepted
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
		i := chat.index(requestID)
		if i >= 0 {
			m := chat.edit(i)
			m.Queued, m.Done, m.Stopped, m.delivery = false, true, true, deliveryTemporary
		}
		if chat.typing && (requestID == "" || i >= 0 && i == chat.turnStart-1) {
			chat.finishTurn(true)
		}
	case protocol.TypeMessageDelete:
		chat.deleteMessage(firstText(p.MessageID, frame.ID))
	case protocol.TypeMessageCreate, protocol.TypeMessageUpdate, protocol.TypeMediaCreate,
		"tool_calls", "tool_result", "tool_feedback", "thought", "model_failover", "approval", "artifact", "voice":
		s.applyPicoMessageLocked(chat, frame, created)
	}
}

func (s *AppStore) applyPicoMessageLocked(chat *conversation, frame protocol.PicoEvent, created time.Time) {
	p := frame.Payload
	id := firstText(p.MessageID, frame.ID)
	kind := p.Kind
	if kind == "" {
		switch frame.Type {
		case protocol.TypeMessageCreate, protocol.TypeMessageUpdate, protocol.TypeMediaCreate:
			if p.Thought {
				kind = "thought"
			}
		default:
			kind = frame.Type
		}
	}
	i := chat.index(id)
	if i < 0 && kind == "" && frame.Type == protocol.TypeMessageUpdate && id != "" {
		// Status-only feedback updates still use the transport message ID.
		for j := len(chat.messages) - 1; j >= chat.turnStart; j-- {
			if card := chat.messages[j].ToolCard; card != nil && card.MessageID == id {
				i = j
				break
			}
		}
	}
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
	case "model_failover", "failover":
		i = chat.ensureMessage(i, id, "failover", created)
		m := chat.edit(i)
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
		i = chat.ensureMessage(i, id, kind, created)
		m := chat.edit(i)
		if present {
			m.Text = content
		}
		m.Stopped = m.Stopped || p.Stopped
		m.Done = m.Done || m.Stopped || p.Complete()
		state := "run"
		if m.Stopped {
			state = "stopped"
		} else if m.Done {
			state = "done"
		}
		chat.upsertActivity(ActivityStep{ID: m.ID, Kind: kind, Time: created, State: state, Output: m.Text})
	default:
		i = chat.ensureMessage(i, id, kind, created)
		m := chat.edit(i)
		if p.Content != nil {
			m.Text, m.contentSet = *p.Content, true
		}
		if p.Sources != nil {
			m.Sources = p.Sources
		}
		if p.Tag != nil {
			m.Tag = *p.Tag
		}
		m.Done = m.Done || p.Complete() || p.Stopped || frame.Type == protocol.TypeMediaCreate ||
			kind == "artifact" || kind == "voice" || kind == "user" || kind == "approval_notice"
		m.Stopped = m.Stopped || p.Stopped
		m.Queued = m.Queued || p.Queued
		m.Steered = m.Steered || p.Steered
		if p.Usage != nil {
			m.UsageMeta = p.Usage
		}
		chat.applyMedia(m, p, frame.Type == protocol.TypeMediaCreate)
	}
}

func (chat *conversation) deleteMessage(id string) {
	i := chat.index(id)
	if i < 0 {
		for j, m := range chat.messages {
			if m.ToolCard != nil && m.ToolCard.MessageID == id {
				chat.setToolState(j, "done")
			}
		}
	} else {
		m := chat.messages[i]
		if m.ToolCard != nil {
			chat.setToolState(i, "done")
			if m.Tag != "tool_feedback" {
				return
			}
		}
		if m.Kind == "thought" {
			chat.finishActivity(id, "stopped")
		}
	}
	chat.removeMessage(id)
}

func (chat *conversation) finishTurn(stopped bool) {
	chat.typing, chat.usage.Compacting = false, false
	chat.typingSince = time.Time{}
	state := "done"
	if stopped {
		state = "stopped"
	}
	for i, m := range chat.messages {
		if m.delivery == deliveryAccepted || m.delivery == deliveryTemporary && m.Kind != "approval" {
			chat.edit(i).delivery = deliveryLive
		}
	}
	for i := chat.turnStart; i < len(chat.messages); i++ {
		m := chat.messages[i]
		switch m.Kind {
		case "thought", "assistant", "normal":
			if !m.Done || stopped && !m.Stopped {
				m = chat.edit(i)
				m.Done, m.Stopped = true, m.Stopped || stopped
			}
		case "tool":
			if m.ToolCard != nil && m.ToolCard.State == "run" {
				chat.setToolState(i, state)
			}
		}
	}
	for i, step := range chat.activity {
		if step.State == "run" && step.Kind != "approval" {
			chat.activity[i].State = state
		}
	}
}
