package pico

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/utils"
)

func picoModelFailoverPayload(msg bus.OutboundMessage) (map[string]any, bool) {
	raw := ""
	if len(msg.Context.Raw) > 0 {
		raw = strings.TrimSpace(msg.Context.Raw[PayloadKeyModelFailover])
	}
	if raw == "" {
		return nil, false
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return nil, false
	}
	return payload, true
}

func picoApprovalPayload(msg bus.OutboundMessage) map[string]any {
	raw := msg.Context.Raw
	if len(raw) == 0 {
		return nil
	}

	approval := make(map[string]any, 5)
	if id := raw[PayloadKeyToolCallID]; id != "" {
		approval[PayloadKeyToolCallID] = id
	}
	if token := strings.TrimSpace(raw["approval_token"]); token != "" {
		approval[ApprovalKeyToken] = token
	}
	if command := raw["approval_command"]; command != "" {
		approval[ApprovalKeyCommand] = command
	}
	if reason := raw["approval_reason"]; reason != "" {
		approval[ApprovalKeyReason] = reason
	}
	if expires := strings.TrimSpace(raw["approval_expires_at"]); expires != "" {
		if expiresAt, err := strconv.ParseInt(expires, 10, 64); err == nil {
			approval[ApprovalKeyExpiresAt] = expiresAt
		}
	}
	if len(approval) == 0 {
		return nil
	}
	return approval
}

func outboundMessageFinalizesTrackedToolFeedback(msg bus.OutboundMessage) bool {
	kind := msg.Kind()
	return !kind.UIOnly() || kind == MessageKindToolResult
}

// outboundMessageIsFinal reports whether the agent marked this message as the
// final response for the turn.
func outboundMessageIsFinal(msg bus.OutboundMessage) bool {
	return msg.IsFinal()
}

// Send implements Channel — sends a message to the appropriate WebSocket connection.
func (c *PicoChannel) Send(ctx context.Context, msg bus.OutboundMessage) ([]string, error) {
	if !c.IsRunning() {
		return nil, channels.ErrNotRunning
	}
	kind := msg.Kind()
	isToolFeedback := kind == MessageKindToolFeedback
	if kind == bus.KindPresentation && msg.Presentation != nil &&
		msg.Presentation.PresentationType() != MessageKindA2UI {
		return nil, fmt.Errorf("%w: unsupported presentation format", channels.ErrSendFailed)
	}
	if kind == bus.KindPresentation || kind == MessageKindA2UI {
		return c.sendA2UI(ctx, msg)
	}
	if isToolFeedback {
		if msgID, handled, err := c.Progress.Update(ctx, msg.ChatID, msg.Content); handled {
			if err != nil {
				return nil, err
			}
			return []string{msgID}, nil
		}
	}
	trackedMsgID, hasTrackedMsg := c.currentToolFeedbackMessage(msg.ChatID)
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

	payload := map[string]any{
		PayloadKeyContent: content,
		"message_id":      msgID,
	}
	if modelName := strings.TrimSpace(msg.Context.Raw[PayloadKeyModelName]); modelName != "" {
		payload[PayloadKeyModelName] = modelName
	}
	switch kind {
	case MessageKindApproval:
		payload[PayloadKeyKind] = MessageKindApproval
		if approval := picoApprovalPayload(msg); approval != nil {
			payload[PayloadKeyApproval] = approval
		}

	case MessageKindApprovalNotice:
		payload[PayloadKeyKind] = MessageKindApprovalNotice

	case MessageKindToolFeedback:
		payload[PayloadKeyKind] = MessageKindToolFeedback

	case MessageKindThought:
		payload[PayloadKeyKind] = MessageKindThought

		// This field is kept solely for compatibility with legacy pico clients that
		// do not yet support the newer "kind" field.
		// DO NOT use it for any purpose other than legacy client compatibility.
		payload[PayloadKeyThought] = true

	case MessageKindToolCalls:
		payload[PayloadKeyKind] = MessageKindToolCalls
		if toolCalls, ok := picoToolCallsPayload(msg); ok {
			payload[PayloadKeyToolCalls] = toolCalls
		}

	case MessageKindToolResult:
		payload[PayloadKeyKind] = MessageKindToolResult
		if batchID := msg.Context.Raw[bus.ToolBatchIDKey]; batchID != "" {
			payload[bus.ToolBatchIDKey] = batchID
		}
		switch state := msg.Context.Raw[bus.ToolResultStateKey]; state {
		case "run":
			payload[PayloadKeyFinal] = false
		case "failed", "denied", "stopped", "done":
			payload["state"] = state
		}
		if toolCallID := strings.TrimSpace(msg.Context.Raw[PayloadKeyToolCallID]); toolCallID != "" {
			payload[PayloadKeyToolCallID] = toolCallID
		}

	case MessageKindModelFailover:
		payload[PayloadKeyKind] = MessageKindModelFailover
		if failover, ok := picoModelFailoverPayload(msg); ok {
			payload[PayloadKeyModelFailover] = failover
		}
	}
	if outboundMessageIsFinal(msg) {
		payload[PayloadKeyFinal] = true
	}
	setContextUsagePayload(payload, msg.ContextUsage)
	setTokenUsagePayload(payload, msg.Usage)
	outMsg := newMessage(TypeMessageCreate, payload)

	if err := c.broadcastToSession(msg.ChatID, outMsg); err != nil {
		return nil, err
	}
	if isToolFeedback {
		c.RecordToolFeedbackMessage(msg.ChatID, msgID, msg.Content)
	} else if hasTrackedMsg && outboundMessageFinalizesTrackedToolFeedback(msg) {
		c.dismissTrackedToolFeedbackMessage(ctx, msg.ChatID, trackedMsgID)
	}
	return []string{msgID}, nil
}

// EditMessage implements channels.MessageEditor.
func (c *PicoChannel) EditMessage(ctx context.Context, chatID string, messageID string, content string) error {
	return c.editMessage(ctx, chatID, messageID, content, nil)
}

func (c *PicoChannel) EditMessageWithPayload(
	ctx context.Context,
	chatID string,
	messageID string,
	payload map[string]any,
) error {
	return c.editMessagePayload(ctx, chatID, messageID, payload, nil)
}

// DeleteMessage implements channels.MessageDeleter.
func (c *PicoChannel) DeleteMessage(ctx context.Context, chatID string, messageID string) error {
	outMsg := newMessage(TypeMessageDelete, map[string]any{
		"message_id": messageID,
	})
	return c.broadcastToSession(chatID, outMsg)
}

func (c *PicoChannel) currentToolFeedbackMessage(chatID string) (string, bool) {
	return c.CurrentToolFeedbackMessage(chatID)
}

// DismissToolFeedbackMessage overrides the promoted ToolFeedbackTracker method
// to use the pico-specific deleteMessageFn which supports test injection.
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

func (c *PicoChannel) finalizeTrackedToolFeedbackMessage(
	ctx context.Context,
	chatID string,
	content string,
	editFn func(context.Context, string, string, map[string]any, *bus.ContextUsage) error,
	payload map[string]any,
	contextUsage *bus.ContextUsage,
) ([]string, bool) {
	msgID, baseContent, ok := c.TakeToolFeedbackMessage(chatID)
	if !ok || editFn == nil {
		return nil, false
	}
	if payload == nil {
		payload = map[string]any{
			PayloadKeyContent: content,
		}
	}
	if _, ok := payload[PayloadKeyContent]; !ok {
		payload[PayloadKeyContent] = content
	}
	if err := editFn(ctx, chatID, msgID, payload, contextUsage); err != nil {
		c.RecordToolFeedbackMessage(chatID, msgID, baseContent)
		return nil, false
	}
	return []string{msgID}, true
}

func (c *PicoChannel) FinalizeToolFeedbackMessage(ctx context.Context, msg bus.OutboundMessage) ([]string, bool) {
	if msg.HistoryID != "" || !outboundMessageFinalizesTrackedToolFeedback(msg) {
		return nil, false
	}
	payload := map[string]any{
		PayloadKeyContent: msg.Content,
	}
	if modelName := strings.TrimSpace(msg.Context.Raw[PayloadKeyModelName]); modelName != "" {
		payload[PayloadKeyModelName] = modelName
	}
	if outboundMessageIsFinal(msg) {
		payload[PayloadKeyFinal] = true
	}
	setTokenUsagePayload(payload, msg.Usage)
	return c.finalizeTrackedToolFeedbackMessage(
		ctx,
		msg.ChatID,
		msg.Content,
		c.editMessagePayload,
		payload,
		msg.ContextUsage,
	)
}

// setContextUsagePayload adds context window usage stats to a pico payload.
func setContextUsagePayload(payload map[string]any, u *bus.ContextUsage) {
	if u == nil {
		return
	}
	payload["context_usage"] = map[string]any{
		"used_tokens":         u.UsedTokens,
		"total_tokens":        u.TotalTokens,
		"history_tokens":      u.HistoryTokens,
		"compress_at_tokens":  u.CompressAtTokens,
		"summarize_at_tokens": u.SummarizeAtTokens,
		"used_percent":        u.UsedPercent,
	}
}

// setTokenUsagePayload attaches provider-reported usage carried on an outbound
// message, so non-streaming replies get the same badge as streamed ones.
func setTokenUsagePayload(payload map[string]any, usage *bus.TokenUsage) {
	if usage == nil {
		return
	}
	total := usage.TotalTokens
	if total <= 0 {
		total = usage.InputTokens + usage.OutputTokens
	}
	if usage.InputTokens <= 0 && usage.OutputTokens <= 0 && total <= 0 && usage.CostUSD <= 0 {
		return
	}
	block := map[string]any{
		"input_tokens":  usage.InputTokens,
		"output_tokens": usage.OutputTokens,
		"total_tokens":  total,
	}
	if usage.CacheReadTokens > 0 {
		block["cache_read_tokens"] = usage.CacheReadTokens
	}
	if usage.CacheCreationTokens > 0 {
		block["cache_creation_tokens"] = usage.CacheCreationTokens
	}
	if usage.CostUSD > 0 {
		block["cost_usd"] = usage.CostUSD
	}
	if usage.Requests > 0 {
		block["requests"] = usage.Requests
	}
	if usage.ContextTokens > 0 {
		block["context_tokens"] = usage.ContextTokens
	}
	if usage.DurationMS > 0 {
		block["duration_ms"] = usage.DurationMS
	}
	if usage.ElapsedMS > 0 {
		block["elapsed_ms"] = usage.ElapsedMS
	}
	if usage.ToolDurationMS > 0 {
		block["tool_duration_ms"] = usage.ToolDurationMS
	}
	if usage.ToolCalls > 0 {
		block["tool_calls"] = usage.ToolCalls
	}
	if usage.AverageTTFTMS > 0 {
		block["average_ttft_ms"] = usage.AverageTTFTMS
	}
	payload[PayloadKeyUsage] = block
}

func picoToolCallsPayload(msg bus.OutboundMessage) ([]utils.VisibleToolCall, bool) {
	raw := strings.TrimSpace(msg.Context.Raw[PayloadKeyToolCalls])
	if raw == "" {
		return nil, false
	}

	var toolCalls []utils.VisibleToolCall
	if err := json.Unmarshal([]byte(raw), &toolCalls); err != nil || len(toolCalls) == 0 {
		return nil, false
	}
	return toolCalls, true
}

func (c *PicoChannel) editMessage(
	ctx context.Context,
	chatID string,
	messageID string,
	content string,
	contextUsage *bus.ContextUsage,
) error {
	return c.editMessagePayload(ctx, chatID, messageID, map[string]any{
		PayloadKeyContent: content,
	}, contextUsage)
}

func (c *PicoChannel) editMessagePayload(
	ctx context.Context,
	chatID string,
	messageID string,
	payload map[string]any,
	contextUsage *bus.ContextUsage,
) error {
	if payload == nil {
		payload = map[string]any{}
	}
	normalized := make(map[string]any, len(payload)+1)
	for key, value := range payload {
		normalized[key] = value
	}
	if _, ok := normalized[PayloadKeyContent]; !ok {
		normalized[PayloadKeyContent] = ""
	}
	normalized["message_id"] = messageID
	setContextUsagePayload(normalized, contextUsage)
	outMsg := newMessage(TypeMessageUpdate, normalized)
	return c.broadcast(chatID, outMsg)
}
