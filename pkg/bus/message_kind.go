package bus

import "strings"

// Kinds describe presentation events that share the ordinary message transport.
const (
	MessageKindKey     = "message_kind"
	OutboundKindKey    = "outbound_kind"
	OutboundKindFinal  = "final"
	ToolResultStateKey = "tool_result_state"
	ToolBatchIDKey     = "tool_batch_id"
	KindThought        = "thought"
	KindToolCalls      = "tool_calls"
	KindToolResult     = "tool_result"
	KindToolFeedback   = "tool_feedback"
	KindApproval       = "approval"
	KindApprovalNotice = "approval_notice"
	KindModelFailover  = "model_failover"
	KindPresentation   = "presentation"
)

type MessageKind string

func ParseMessageKind(value string) MessageKind {
	return MessageKind(strings.ToLower(strings.TrimSpace(value)))
}

func (m OutboundMessage) Kind() MessageKind {
	if m.Presentation != nil {
		return KindPresentation
	}
	return ParseMessageKind(m.Context.Raw[MessageKindKey])
}

// IsFinal reports whether the agent marked this message as the final response
// for the turn.
func (m OutboundMessage) IsFinal() bool {
	if len(m.Context.Raw) == 0 {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(m.Context.Raw[OutboundKindKey]), OutboundKindFinal)
}

func (k MessageKind) Interactive() bool {
	return k == KindApproval || k == KindPresentation
}

// UIOnly distinguishes channel presentation from conversational content.
// A bridge must never turn a peer's progress, controls or fallback label into user input.
func (k MessageKind) UIOnly() bool {
	switch k {
	case KindThought, KindToolCalls, KindToolResult, KindToolFeedback, KindApprovalNotice, KindModelFailover:
		return true
	default:
		return k.Interactive()
	}
}
