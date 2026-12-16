package protocol

// Protocol message types.
const (
	// TypeMessageSend is sent from client to server.
	TypeMessageSend    = "message.send"
	TypeMediaSend      = "media.send"
	TypeA2UIAction     = "a2ui.action"
	TypeA2UIActionDone = "a2ui.action.done"
	PicoPendingActions = "pending_actions"
	TypePing           = "ping"

	// TypeMessageAck acknowledges a client request.
	TypeMessageAck       = "message.ack"
	TypeMessageCancelled = "message.cancelled"
	TypeApprovalResolved = "approval.resolved"
	TypeMessageCreate    = "message.create"
	TypeMessageUpdate    = "message.update"
	TypeMessageDelete    = "message.delete"
	TypeMediaCreate      = "media.create"
	TypeTypingStart      = "typing.start"
	TypeTypingStop       = "typing.stop"
	TypeSessionActivity  = "session.activity"
	// TypeSessionCleared confirms that both history and context were reset.
	TypeSessionCleared = "session.cleared"
	// TypeSessionTitle is a session.activity event asking observers to reload
	// session titles. It carries no chat text.
	TypeSessionTitle = "session.title"
	// TypeSessionCompaction is an ephemeral per-session UI state update. The
	// payload carries PayloadKeyCompactionPhase as a channels.CompactionState
	// value ("running", "completed", or "idle").
	TypeSessionCompaction = "session.compaction"
	// TypeContextUsage is an ephemeral per-session UI state update carrying a
	// "context_usage" snapshot so clients can refresh the context ring while a
	// turn is still running.
	TypeContextUsage    = "context.usage"
	ErrInvalidCard      = "invalid_a2ui"
	ErrStaleAction      = "stale_action"
	ErrCardsUnavailable = "a2ui_unavailable"
	TypeError           = "error"
	TypePong            = "pong"

	PayloadKeyMessageID   = "message_id"
	PayloadKeyTimestamp   = "timestamp"
	PayloadKeyRequestID   = "request_id"
	PayloadKeyCode        = "code"
	PayloadKeyMessage     = "message"
	PayloadKeyClientMsgID = "client_msg_id"
	PayloadKeyContent     = "content"
	PayloadKeyStream      = "stream"
	PayloadKeyKind        = "kind"
	PayloadKeyPlaceholder = "placeholder"
	PayloadKeyToolCalls   = "tool_calls"
	PayloadKeyToolCallID  = "tool_call_id"
	PayloadKeyModelName   = "model_name"
	PayloadKeyUsage       = "usage"
	PayloadKeyEvent       = "event"
	PayloadKeyFinal       = "final"
	PayloadKeyApproval    = "approval"
	// PayloadKeyA2UI carries an array of A2UI server-to-client messages.
	PayloadKeyA2UI = "a2ui"
	// PayloadKeyModelFailover carries the structured model failover details
	// (failed candidates, reasons, and the fallback that answered).
	PayloadKeyModelFailover = "model_failover"
	// PayloadKeyStartedAt is the epoch-millisecond start time of an active
	// typing/turn, replayed to clients that connect mid-turn.
	PayloadKeyStartedAt = "started_at"
	// PayloadKeyCompactionPhase is the channels.CompactionState value on
	// TypeSessionCompaction.
	PayloadKeyCompactionPhase = "phase"

	ApprovalKeyToken     = "token"
	ApprovalKeyCommand   = "command"
	ApprovalKeyReason    = "reason"
	ApprovalKeyExpiresAt = "expires_at"
)
