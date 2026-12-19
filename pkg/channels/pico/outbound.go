package pico

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/utils"
)

func outboundMessageFinalizesTrackedToolFeedback(msg bus.OutboundMessage) bool {
	kind := msg.Kind()
	return !kind.UIOnly() || kind == MessageKindToolResult
}

// Send implements Channel — sends a message to the appropriate WebSocket connection.
func (c *PicoChannel) Send(ctx context.Context, msg bus.OutboundMessage) ([]string, error) {
	if !c.IsRunning() {
		return nil, channels.ErrNotRunning
	}
	kind := msg.Kind()
	isToolFeedback := kind == MessageKindToolFeedback
	if kind == bus.KindPresentation && msg.Presentation != nil &&
		msg.Presentation.PresentationType() != MessageKindGenUI {
		return nil, fmt.Errorf("%w: unsupported presentation format", channels.ErrSendFailed)
	}
	if kind == bus.KindPresentation || kind == MessageKindGenUI {
		return c.sendGenUI(ctx, msg)
	}
	if isToolFeedback {
		if msgID, handled, err := c.Progress.Update(ctx, msg.ChatID, msg.Content); handled {
			if err != nil {
				return nil, err
			}
			return []string{msgID}, nil
		}
	}
	trackedMsgID, hasTrackedMsg := c.CurrentToolFeedbackMessage(msg.ChatID)
	// A tool result belongs to its original call. Editing a progress message
	// instead would drop the call ID and turn tool output into ordinary text.
	if outboundMessageFinalizesTrackedToolFeedback(msg) && kind != MessageKindToolResult {
		if msgIDs, handled := c.FinalizeToolFeedbackMessage(ctx, msg); handled {
			return msgIDs, nil
		}
	}

	content := msg.Content
	if isToolFeedback {
		content = channels.InitialAnimatedToolFeedbackContent(msg.Content)
	}
	msgID := msg.HistoryID
	if msgID == "" {
		msgID = uuid.New().String()
	}

	raw := msg.Context.Raw
	turn, model := msg.Context.UserRecordID, strings.TrimSpace(raw["model_name"])
	var frames []protocol.StreamFrame
	add := func(kind string, p any) { frames = append(frames, protocol.MustStreamFrame(kind, "", turn, p)) }
	activity := func(event, name string, p any) error {
		f, err := protocol.NewActivityFrame(event, "", turn, msgID, name, p)
		if err == nil {
			frames = append(frames, f)
		}
		return err
	}
	callID, batch := raw["tool_call_id"], raw[bus.ToolBatchIDKey]
	switch kind {
	case MessageKindApproval, MessageKindApprovalNotice:
		a := protocol.ApprovalActivityContent{
			ToolCallID: callID,
			Token:      raw["approval_token"],
			Command:    raw["approval_command"],
			Reason:     raw["approval_reason"],
			Text:       content,
			Status:     "pending",
		}
		if ms, e := strconv.ParseInt(raw["approval_expires_at"], 10, 64); e == nil {
			a.ExpiresAt = protocol.EventTime{Time: time.UnixMilli(ms)}
		}
		event := protocol.EventActivitySnapshot
		if kind == MessageKindApprovalNotice {
			event = protocol.EventActivityDelta
			a.Notice = content
			a.Status = raw["approval_status"]
		}
		if err := activity(event, protocol.ActivityApproval, a); err != nil {
			return nil, err
		}
	case MessageKindToolFeedback:
		if err := activity(protocol.EventActivitySnapshot, protocol.ActivityToolFeedback, protocol.ToolFeedbackActivityContent{Text: content, State: "run"}); err != nil {
			return nil, err
		}
	case MessageKindToolCalls:
		var calls []utils.VisibleToolCall
		if err := json.Unmarshal([]byte(raw["tool_calls"]), &calls); err != nil {
			return nil, err
		}
		if batch == "" {
			batch = msgID
		}
		for i, call := range calls {
			v := protocol.ToolCallStartPayload{ToolCallID: call.ID, ParentMessageID: msgID, BatchID: batch, Position: i}
			args := call.Input
			if call.Function != nil {
				v.ToolCallName = call.Function.Name
				if args == "" {
					args = call.Function.Arguments
				}
			}
			if call.ExtraContent != nil {
				v.Explanation = call.ExtraContent.ToolFeedbackExplanation
			}
			add(protocol.EventToolCallStart, v)
			add(protocol.EventToolCallArgs, protocol.ToolCallArgsPayload{ToolCallID: call.ID, BatchID: batch, Position: i, Delta: args})
			add(protocol.EventToolCallEnd, protocol.ToolCallEndPayload{ToolCallID: call.ID, BatchID: batch, Position: i})
		}
	case MessageKindToolResult:
		state := raw[bus.ToolResultStateKey]
		if state == "run" {
			if err := activity(protocol.EventActivityDelta, protocol.ActivityToolOutput, protocol.ToolOutputActivityContent{
				ToolCallID: callID,
				BatchID:    batch,
				Content:    content,
				State:      state,
			}); err != nil {
				return nil, err
			}
		} else {
			add(protocol.EventToolCallResult, protocol.ToolCallResultPayload{
				MessageID:  msgID,
				ToolCallID: callID,
				BatchID:    batch,
				Content:    content,
				State:      state,
			})
		}
	case MessageKindModelFailover:
		var info protocol.FailoverInfo
		if err := json.Unmarshal([]byte(raw["model_failover"]), &info); err != nil {
			return nil, err
		}
		frames = append(frames, custom(turn, protocol.CustomModelFailover, protocol.ModelFailoverEventValue{MessageID: msgID, Summary: content, Failover: &info}))
	default:
		frames = messageFrames(turn, msgID, model, content, kind == MessageKindThought, true, true, true, protocol.TextMessageEndPayload{
			Final:        msg.IsFinal(),
			Usage:        protocol.NewUsageMeta(msg.Usage),
			ContextUsage: contextUsage(msg.ContextUsage),
		})
	}
	if err := c.sendFrames(msg.ChatID, frames); err != nil {
		return nil, err
	}
	if isToolFeedback {
		c.RecordToolFeedbackMessage(msg.ChatID, msgID, msg.Content)
	} else if hasTrackedMsg && outboundMessageFinalizesTrackedToolFeedback(msg) {
		c.dismissTrackedToolFeedbackMessage(ctx, msg.ChatID, trackedMsgID)
	}
	return []string{msgID}, nil
}

// The animator temporarily detaches its entry while updating it. Use a
// dedicated callback so a progress edit cannot be mistaken for an answer.
func (c *PicoChannel) updateToolFeedback(_ context.Context, chatID, messageID, content string) error {
	f, err := protocol.NewActivityFrame(protocol.EventActivityDelta, "", "", messageID, protocol.ActivityToolFeedback,
		protocol.ToolFeedbackActivityContent{Text: content, State: "run"})
	if err != nil {
		return err
	}
	return c.broadcast(chatID, f)
}

func (c *PicoChannel) EditMessage(ctx context.Context, chatID, messageID, content string) error {
	return c.EditMessageWithPayload(ctx, chatID, messageID, map[string]any{"content": content})
}

func (c *PicoChannel) EditMessageWithPayload(ctx context.Context, chatID, messageID string, p map[string]any) error {
	text, _ := p["content"].(string)
	model, _ := p["model_name"].(string)
	final, _ := p["final"].(bool)
	return c.sendFrames(chatID, messageFrames("", messageID, model, text, false, true, true, true, protocol.TextMessageEndPayload{Final: final}))
}

func (c *PicoChannel) DeleteMessage(ctx context.Context, chatID, messageID string) error {
	return c.broadcast(chatID, custom("", protocol.CustomMessageRetract, protocol.MessageRetractEventValue{MessageID: messageID}))
}

func (c *PicoChannel) DismissToolFeedbackMessage(ctx context.Context, chatID string) {
	msgID, ok := c.CurrentToolFeedbackMessage(chatID)
	if !ok {
		return
	}
	c.dismissTrackedToolFeedbackMessage(ctx, chatID, msgID)
}

func (c *PicoChannel) dismissTrackedToolFeedbackMessage(ctx context.Context, chatID, messageID string) {
	if strings.TrimSpace(chatID) == "" || strings.TrimSpace(messageID) == "" {
		return
	}
	c.ClearToolFeedbackMessage(chatID)
	deleteFn := c.deleteMessageFn
	if deleteFn == nil {
		deleteFn = c.DeleteMessage
	}
	_ = deleteFn(ctx, chatID, messageID)
}

func (c *PicoChannel) FinalizeToolFeedbackMessage(ctx context.Context, msg bus.OutboundMessage) ([]string, bool) {
	if msg.HistoryID != "" || !outboundMessageFinalizesTrackedToolFeedback(msg) {
		return nil, false
	}
	id, base, ok := c.TakeToolFeedbackMessage(msg.ChatID)
	if !ok {
		return nil, false
	}
	frames := messageFrames(msg.Context.UserRecordID, id, msg.Context.Raw["model_name"], msg.Content, false, true, true, true, protocol.TextMessageEndPayload{
		Final:        msg.IsFinal(),
		Usage:        protocol.NewUsageMeta(msg.Usage),
		ContextUsage: contextUsage(msg.ContextUsage),
	})
	if c.sendFrames(msg.ChatID, frames) != nil {
		c.RecordToolFeedbackMessage(msg.ChatID, id, base)
		return nil, false
	}
	return []string{id}, true
}
