package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/genui"
)

func (s *AppStore) ApplyStreamFrame(frame protocol.StreamFrame) {
	s.receiveStreamFrame(s.activeConversation(), nil, frame)
}

func (s *AppStore) receiveStreamFrame(chat *conversation, node *gatewayState, frame protocol.StreamFrame) {
	if chat == nil || chat.ctx.Err() != nil {
		return
	}
	var created time.Time
	if created.IsZero() && frame.Timestamp > 0 {
		created = time.UnixMilli(frame.Timestamp)
	}
	if created.IsZero() {
		created = time.Now()
	}

	// Socket readers project large cards outside the application lock. Only
	// this path writes chat.cards, holding both cardMu and the store lock.
	var change cardChange
	activity := streamActivity(frame).ActivityType
	card := activity == protocol.ActivityGenUISnapshot || activity == protocol.ActivityGenUIDelta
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
			s.applyStreamFrameLocked(chat, frame, created)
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

func (s *AppStore) applyStreamFrameLocked(chat *conversation, frame protocol.StreamFrame, created time.Time) {
	turn := frame.TurnID
	switch frame.Type {
	case protocol.EventRunStarted:
		p, err := protocol.DecodePayload[protocol.RunStartedPayload](frame)
		if err != nil {
			return
		}
		p.RunID = firstText(turn, p.RunID)
		chat.beginTurn(p, created)
	case protocol.EventRunFinished:
		p, err := protocol.DecodePayload[protocol.RunFinishedPayload](frame)
		if err != nil {
			return
		}
		p.RunID = firstText(turn, p.RunID)
		chat.endTurn(p, created)
	case protocol.EventRunError:
		p, err := protocol.DecodePayload[protocol.RunErrorPayload](frame)
		if err != nil {
			return
		}
		chat.err = errors.New(firstText(p.Message, p.Code, "Gateway chat error"))
		chat.completeRun(firstText(turn, chat.turnID), protocol.TurnFailed, p.RunMetadata, created)
	case protocol.FrameInputCancelled:
		p, _ := protocol.DecodePayload[protocol.InputCancelledPayload](frame)
		chat.cancelInputs(p.CancelledInputIDs)
	case protocol.FrameSessionCleared:
		p, _ := protocol.DecodePayload[protocol.SessionClearedPayload](frame)
		chat.clearHistory(p.RequestID)
	case protocol.FrameInputAck:
		p, _ := protocol.DecodePayload[protocol.InputAckPayload](frame)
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
				if !m.Steered && frame.Timestamp > 0 {
					m.CreatedAt = created
				}
			}
		}
	case protocol.FrameInteractionDone:
		p, _ := protocol.DecodePayload[protocol.InteractionDonePayload](frame)
		chat.finishCardRequest(p.RequestID)
	case protocol.FrameInputRejected:
		p, _ := protocol.DecodePayload[protocol.InputRejectedPayload](frame)
		chat.finishCardRequest(p.RequestID)
		switch p.Code {
		case protocol.ErrStaleAction:
			chat.cardError = genui.ErrStaleAction
			return
		case protocol.ErrCardsUnavailable, protocol.ErrInvalidCard:
			chat.cardError = errCardsUnavailable
			return
		}
		errText := firstText(p.Message, p.Code, "Gateway chat error")
		chat.err = errors.New(errText)
		requestID := p.RequestID
		receiptError := p.RejectedBeforeAdmission() || p.Code == "receipt_unavailable"
		if i := chat.index(requestID); i >= 0 && chat.messages[i].awaitingReceipt() {
			// An identified rejection before admission is safe to retry.
			// A provider error after execution has begun is not.
			switch {
			case p.RejectedBeforeAdmission() && requestID != chat.turnID:
				chat.cancelInputs([]string{requestID})
			case p.Code == "receipt_unavailable":
				m := chat.edit(i)
				m.Queued, m.Done, m.delivery = false, true, deliveryUnconfirmed
			default:
				m := chat.edit(i)
				m.Queued, m.Done, m.Stopped, m.delivery = false, true, true, deliveryTemporary
			}
		}
		if !receiptError && chat.running() && firstText(turn, requestID) == chat.turnID {
			chat.finishTurn(chat.turnID, protocol.TurnFailed, created, 0)
		}
	case protocol.EventTextMessageStart:
		p, e := protocol.DecodePayload[protocol.TextMessageStartPayload](frame)
		if e != nil || p.MessageID == "" {
			return
		}
		i := chat.index(p.MessageID)
		// A history read may complete at any point during replay. The
		// journal already has the entire body. Only explicit edits can
		// replace it, but the end event can still supply usage and sources.
		if i >= 0 && chat.messages[i].delivery == deliveryStored {
			return
		}
		if i >= 0 && chat.messages[i].Tag == "tool_feedback" {
			chat.setToolState(i, "done")
			chat.renameMessage(i, "feedback:"+p.MessageID)
			chat.renameActivity(p.MessageID, chat.messages[i].ID)
			i = -1
		}
		m := chat.editOutput(i, p.MessageID, firstText(p.Role, "assistant"), turn, created)
		// A new start on a rejoined socket replays this open message
		// from the beginning. Subsequent content frames are append-only.
		m.Text = ""
		m.contentSet = false
		if p.Tag != "" {
			m.Tag = p.Tag
		}
		m.Queued, m.Steered = p.Queued, p.Steered
		if m.Kind == "user" {
			m.Done = true
			if m.Steered {
				m.TurnID = firstText(turn, chat.turnID)
			} else {
				m.TurnID = firstText(turn, m.ID)
			}
		}
		chat.applyUsage(protocol.TextEndMetadata{ModelName: p.ModelName})
	case protocol.EventTextMessageContent:
		p, e := protocol.DecodePayload[protocol.TextMessageContentPayload](frame)
		if e != nil || p.MessageID == "" {
			return
		}
		i := chat.index(p.MessageID)
		if i >= 0 && chat.messages[i].delivery == deliveryStored {
			return
		}
		m := chat.editOutput(i, p.MessageID, "assistant", turn, created)
		m.Text += p.Delta
		m.contentSet = true
		m.Done = m.Done || chat.settled(m.TurnID)
		m.Stopped = m.Stopped || chat.turns[m.TurnID].Status == protocol.TurnStopped
	case protocol.EventTextMessageEnd:
		p, e := protocol.DecodePayload[protocol.TextMessageEndPayload](frame)
		if e != nil || p.MessageID == "" {
			return
		}
		chat.applyUsage(p.TextEndMetadata)
		if turn != "" && !chat.running() {
			chat.confirmInput(turn)
		}
		m := chat.editOutput(chat.index(p.MessageID), p.MessageID, "assistant", turn, created)
		m.Done = true
		if p.Sources != nil {
			m.Sources = *p.Sources
		}
		if p.Tag != nil {
			m.Tag = *p.Tag
		}
		if p.Usage != nil {
			m.UsageMeta = p.Usage
		}
		chat.noteUsage(m.TurnID, p.Usage)
	case protocol.EventReasoningMessageStart:
		p, _ := protocol.DecodePayload[protocol.ReasoningMessageStartPayload](frame)
		if i := chat.index(p.MessageID); i >= 0 && chat.messages[i].Kind == "thought" &&
			chat.messages[i].delivery != deliveryStored {
			chat.edit(i).Text = ""
		}
		chat.applyUsage(protocol.TextEndMetadata{ModelName: p.ModelName})
	case protocol.EventReasoningMessageContent, protocol.EventReasoningMessageEnd:
		p, e := protocol.DecodePayload[protocol.ReasoningMessageContentPayload](frame)
		if e != nil || p.MessageID == "" {
			return
		}
		id := p.MessageID
		i := chat.index(id)
		done := frame.Type == protocol.EventReasoningMessageEnd
		if i >= 0 && !done && chat.messages[i].delivery == deliveryStored {
			return
		}
		if i < 0 && (done || strings.TrimSpace(p.Delta) == "") {
			return
		}
		m := chat.editOutput(i, id, "thought", turn, created)
		m.Text += p.Delta
		if done {
			end, _ := protocol.DecodePayload[protocol.ReasoningMessageEndPayload](frame)
			m.Stopped = m.Stopped || end.State == "stopped"
		}
		m.Stopped = m.Stopped || !m.Done && chat.turns[m.TurnID].Status == protocol.TurnStopped
		m.Done = m.Done || done || chat.settled(m.TurnID)
		state := "run"
		if m.Stopped {
			state = "stopped"
		} else if m.Done {
			state = "done"
		}
		chat.upsertActivity(ActivityStep{ID: id, Kind: m.Kind, Time: created, State: state, Output: m.Text})
	case protocol.EventToolCallStart:
		p, e := protocol.DecodePayload[protocol.ToolCallStartPayload](frame)
		if e != nil {
			return
		}
		if p.ToolCallID == "" {
			return
		}
		if i := chat.index(p.ToolCallID); i >= 0 {
			if card := chat.messages[i].ToolCard; card != nil && !card.argsOpen && card.Args != "" {
				return
			}
		}
		card := chat.applyToolCard(toolUpdate{
			kind: "tool_calls", rowID: p.ToolCallID, turnID: turn, wireID: p.ParentMessageID,
			callID: firstText(p.ProviderCallID, p.ToolCallID), name: p.ToolCallName, state: "run",
		}, created)
		card.ParentMessageID = p.ParentMessageID
		card.Explanation = firstText(p.Explanation, card.Explanation)
		card.argsOpen = true
		card.Args = ""
	case protocol.EventToolCallArgs:
		p, e := protocol.DecodePayload[protocol.ToolCallArgsPayload](frame)
		if e != nil {
			return
		}
		if i := chat.index(p.ToolCallID); i >= 0 && chat.messages[i].ToolCard != nil {
			card := chat.messages[i].ToolCard
			if !card.argsOpen {
				return
			}
			chat.applyToolCard(toolUpdate{
				kind: "tool_calls", rowID: p.ToolCallID, turnID: turn,
				args: card.Args + p.Delta, state: "run",
			}, created)
		}
	case protocol.EventToolCallEnd:
		p, err := protocol.DecodePayload[protocol.ToolCallEndPayload](frame)
		if err != nil {
			return
		}
		if i := chat.index(p.ToolCallID); i >= 0 && chat.messages[i].ToolCard != nil && chat.messages[i].ToolCard.argsOpen {
			chat.edit(i).ToolCard.argsOpen = false
		}
	case protocol.EventToolCallResult:
		p, e := protocol.DecodePayload[protocol.ToolCallResultPayload](frame)
		if e == nil {
			chat.toolResult(p, turn, created)
		}
	case protocol.EventActivitySnapshot, protocol.EventActivityDelta:
		a := streamActivity(frame)
		switch a.ActivityType {
		case protocol.ActivityGenUIPreview:
			chat.applyCardPreview(frame, created)
		case protocol.ActivityToolOutput:
			var p protocol.ToolOutputActivityContent
			if json.Unmarshal(a.Content, &p) == nil {
				chat.toolResult(protocol.ToolCallResultPayload{
					MessageID: a.MessageID,

					ToolCallID: p.ToolCallID,
					Content:    p.Content, ToolResultMetadata: protocol.ToolResultMetadata{State: "run"},
				}, turn, created)
			}
		case protocol.ActivityToolFeedback:
			var p protocol.ToolFeedbackActivityContent
			if json.Unmarshal(a.Content, &p) == nil {
				chat.applyToolCard(toolUpdate{
					kind: "tool_feedback", rowID: a.MessageID, wireID: a.MessageID, turnID: turn, output: p.Text, state: p.State,
				}, created)
			}
		case protocol.ActivityApproval:
			var p protocol.ApprovalActivityContent
			if json.Unmarshal(a.Content, &p) != nil {
				return
			}
			if frame.Type == protocol.EventActivityDelta || p.Notice != "" || p.Status != "" && p.Status != "pending" {
				if p.Token != "" && p.Status != "" {
					s.resolveApprovalLocked(chat.gateway, p.Token, p.Status)
				}
				if p.Notice != "" && p.Token == "" {
					m := chat.editOutput(chat.index(a.MessageID), a.MessageID, "approval_notice", turn, created)
					m.Text, m.Done = p.Notice, true
				}
				return
			}
			approval := protocol.Approval{
				ToolCallID: p.ToolCallID,
				Token:      p.Token,
				Command:    p.Command,
				Reason:     p.Reason,
				ExpiresAt:  p.ExpiresAt.Time,
				SessionKey: chat.session.Key,
			}
			status := ""
			if p.Token != "" {
				status = chat.gateway.trackApproval(approval)
			}
			chat.applyApprovalCard(approvalUpdate{
				approval: approval, status: status, id: a.MessageID, turnID: turn, content: p.Text,
			}, created)
		}
	case protocol.EventCustom:
		a, e := protocol.DecodePayload[protocol.CustomEventPayload](frame)
		if e != nil {
			return
		}
		switch a.Name {
		case protocol.CustomMCPRPC:
			var res struct {
				InstanceID string
				Revision   uint64
				Response   json.RawMessage
			}
			if json.Unmarshal(a.Value, &res) == nil && s.appReply != nil {
				s.dispatchAppReply(res.InstanceID, res.Revision, res.Response)
			}
		case protocol.CustomContextUsage:
			var p protocol.ChatContextUsage
			if json.Unmarshal(a.Value, &p) == nil {
				chat.applyUsage(protocol.TextEndMetadata{ContextUsage: &p})
			}
		case protocol.CustomSessionCompaction:
			var p protocol.SessionCompactionEventValue
			if json.Unmarshal(a.Value, &p) == nil {
				chat.applyCompaction(p.Phase, firstText(p.ID, frame.ID), created)
			}
		case protocol.CustomModelFailover:
			var p protocol.ModelFailoverEventValue
			if json.Unmarshal(a.Value, &p) != nil {
				return
			}
			m := chat.editOutput(chat.index(p.MessageID), p.MessageID, "failover", turn, created)
			m.Text, m.Done, m.delivery, m.FailoverInfo = p.Summary, true, deliveryTemporary, p.Failover
		case protocol.CustomMedia:
			var p protocol.MediaEventValue
			if json.Unmarshal(a.Value, &p) != nil {
				return
			}
			m := chat.editOutput(chat.index(p.MessageID), p.MessageID, firstText(p.Role, "assistant"), turn, created)
			if p.Content != "" {
				m.Text = p.Content
				m.contentSet = true
			}
			m.Done = true
			chat.applyMedia(m, p)
		case protocol.CustomMessageReplace:
			var p protocol.MessageReplaceEventValue
			if json.Unmarshal(a.Value, &p) != nil || p.MessageID == "" {
				return
			}
			kind := "assistant"
			if p.Role == "reasoning" {
				kind = "thought"
				if strings.TrimSpace(p.Content) == "" {
					chat.deleteMessage(p.MessageID)
					return
				}
			}
			i := chat.index(p.MessageID)
			m := chat.editOutput(i, p.MessageID, kind, turn, created)
			m.Text, m.contentSet = p.Content, true
			if i < 0 {
				m.Done = true
			}
			if kind == "thought" {
				state := "run"
				if m.Done {
					state = "done"
				}
				chat.upsertActivity(ActivityStep{ID: m.ID, Kind: kind, Time: created, State: state, Output: m.Text})
			}
		case protocol.CustomMessageRetract:
			var p protocol.MessageRetractEventValue
			if json.Unmarshal(a.Value, &p) == nil {
				chat.deleteMessage(p.MessageID)
			}
		case protocol.CustomSteeringInjected:
			var p protocol.SteeringInjected
			if json.Unmarshal(a.Value, &p) == nil {
				chat.applySteering(p, created)
			}
		}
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

type appReplyItem struct {
	instanceID string
	revision   uint64
	response   json.RawMessage
}

func (s *AppStore) SetAppReply(f func(string, uint64, json.RawMessage)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appReply = f
	if f != nil && s.appReplyCh == nil {
		ch := make(chan appReplyItem, 64)
		s.appReplyCh = ch
		ctx := s.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case item := <-ch:
					s.mu.Lock()
					fn := s.appReply
					s.mu.Unlock()
					if fn != nil {
						fn(item.instanceID, item.revision, item.response)
					}
				}
			}
		}()
	}
}

func (s *AppStore) dispatchAppReply(instanceID string, revision uint64, response json.RawMessage) {
	ch := s.appReplyCh
	if ch == nil {
		return
	}
	select {
	case ch <- appReplyItem{instanceID: instanceID, revision: revision, response: response}:
	default:
	}
}
