package protocol

import (
	"encoding/json"
	"time"
)

const (
	// StreamProtocolVersion is the wire version of the unified AG-UI-aligned
	// Gateway chat stream protocol.
	StreamProtocolVersion = "2.0"
	// MaxStreamFrameBytes bounds any inbound or outbound WebSocket frame.
	MaxStreamFrameBytes = 24 << 20
)

// Client-to-server transport control frame types.
const (
	FrameClientHello       = "client.hello"
	FrameInputSend         = "input.send"
	FrameInteractionSubmit = "interaction.submit"
	FramePing              = "ping"
)

// Server-to-client transport & session control frame types.
const (
	FrameServerHello     = "server.hello"
	FrameInputAck        = "input.ack"
	FrameInputRejected   = "input.rejected"
	FrameInputCancelled  = "input.cancelled"
	FrameInteractionDone = "interaction.done"
	FrameSessionCleared  = "session.cleared"
	FrameSessionActivity = "session.activity"
	FramePong            = "pong"
)

// AG-UI aligned server-to-client agent execution event types.
const (
	EventRunStarted              = "RUN_STARTED"
	EventRunFinished             = "RUN_FINISHED"
	EventRunError                = "RUN_ERROR"
	EventStepStarted             = "STEP_STARTED"
	EventStepFinished            = "STEP_FINISHED"
	EventTextMessageStart        = "TEXT_MESSAGE_START"
	EventTextMessageContent      = "TEXT_MESSAGE_CONTENT"
	EventTextMessageEnd          = "TEXT_MESSAGE_END"
	EventReasoningStart          = "REASONING_START"
	EventReasoningMessageStart   = "REASONING_MESSAGE_START"
	EventReasoningMessageContent = "REASONING_MESSAGE_CONTENT"
	EventReasoningMessageEnd     = "REASONING_MESSAGE_END"
	EventReasoningEnd            = "REASONING_END"
	EventToolCallStart           = "TOOL_CALL_START"
	EventToolCallArgs            = "TOOL_CALL_ARGS"
	EventToolCallEnd             = "TOOL_CALL_END"
	EventToolCallResult          = "TOOL_CALL_RESULT"
	EventActivitySnapshot        = "ACTIVITY_SNAPSHOT"
	EventActivityDelta           = "ACTIVITY_DELTA"
	EventCustom                  = "CUSTOM"
)

// Standard activityType discriminators for ACTIVITY_SNAPSHOT / ACTIVITY_DELTA.
const (
	ActivityGenUISnapshot = "genui-snapshot"
	ActivityGenUIDelta    = "genui-delta"
	ActivityGenUIPreview  = "genui-preview"
	ActivityApproval      = "approval"
	ActivityToolOutput    = "tool_output"
	ActivityToolFeedback  = "tool_feedback"
)

// Standard CUSTOM event names for PicoClaw extensions not covered by core AG-UI.
const (
	CustomMedia             = "picoclaw.media"
	CustomModelFailover     = "picoclaw.model_failover"
	CustomContextUsage      = "picoclaw.context_usage"
	CustomSessionCompaction = "picoclaw.session_compaction"
	CustomSteeringInjected  = "picoclaw.steering_injected"
	CustomMessageRetract    = "picoclaw.message.retract"
	CustomMCPRPC            = "picoclaw.mcp_rpc"
)

// Standard rejection and interaction error codes.
const (
	ErrInvalidCard      = "invalid_genui"
	ErrStaleAction      = "stale_action"
	ErrCardsUnavailable = "genui_unavailable"
)

// Session activity event names carried inside session.activity.
const (
	ActivityEventSessionTitle = "session.title"
)

// StreamFrame is the single typed wire envelope on /pico/ws.
// Control frames use lowercase dotted types; AG-UI execution events use
// uppercase underscore types.
type StreamFrame struct {
	Type      string          `json:"type"`
	ID        string          `json:"id,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	TurnID    string          `json:"turn_id,omitempty"`
	Timestamp int64           `json:"timestamp,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// NewStreamFrame encodes payload into a timestamped StreamFrame.
func NewStreamFrame(frameType, sessionID, turnID string, payload any) (StreamFrame, error) {
	frame := StreamFrame{
		Type:      frameType,
		SessionID: sessionID,
		TurnID:    turnID,
		Timestamp: time.Now().UnixMilli(),
	}
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return StreamFrame{}, err
		}
		frame.Payload = raw
	}
	return frame, nil
}

// MustStreamFrame panics only on programmer marshaling error; useful for
// static strongly typed payloads.
func MustStreamFrame(frameType, sessionID, turnID string, payload any) StreamFrame {
	frame, err := NewStreamFrame(frameType, sessionID, turnID, payload)
	if err != nil {
		panic(err)
	}
	return frame
}

// DecodePayload unmarshals the frame's raw payload into T.
func DecodePayload[T any](frame StreamFrame) (T, error) {
	var out T
	if len(frame.Payload) == 0 {
		return out, nil
	}
	err := json.Unmarshal(frame.Payload, &out)
	return out, err
}

// --- Client-to-server payloads ---

type ClientHelloPayload struct {
	ProtocolVersion string             `json:"protocol_version"`
	Capabilities    ClientCapabilities `json:"capabilities"`
}

type InputSendPayload struct {
	ClientMessageID string       `json:"client_msg_id,omitempty"`
	Content         string       `json:"content,omitempty"`
	Attachments     []Attachment `json:"attachments,omitempty"`
	Stream          *bool        `json:"stream,omitempty"`
}

type InteractionSubmitPayload struct {
	ClientMessageID string          `json:"client_msg_id"`
	Kind            string          `json:"kind"` // "genui"
	Event           json.RawMessage `json:"event"`
	Stream          *bool           `json:"stream,omitempty"`
}

// --- Server-to-client control payloads ---

type ServerHelloPayload struct {
	ProtocolVersion        string             `json:"protocol_version"`
	AgentCapabilities      AgentCapabilities  `json:"agent_capabilities"`
	NegotiatedCapabilities ClientCapabilities `json:"negotiated_capabilities"`
}

type InputAckPayload struct {
	ClientMessageID string `json:"client_msg_id"`
	UserRecordID    string `json:"user_record_id,omitempty"`
	Deduplicated    bool   `json:"deduplicated,omitempty"`
	Control         string `json:"control,omitempty"`
}

type InputRejectedPayload struct {
	RequestID string `json:"request_id,omitempty"`
	Code      string `json:"code"`
	Message   string `json:"message,omitempty"`
	Retryable bool   `json:"retryable,omitempty"`
}

// RejectedBeforeAdmission reports whether this rejection occurred before turn
// execution began and the input can be safely retracted/retried.
func (p InputRejectedPayload) RejectedBeforeAdmission() bool {
	switch p.Code {
	case "delivery_failed", "busy", "invalid_message", "invalid_media", "upload_failed", "empty_content", "read_only":
		return p.RequestID != ""
	}
	return false
}

type InputCancelledPayload struct {
	CancelledInputIDs []string `json:"cancelled_input_ids"`
}

type InteractionDonePayload struct {
	RequestID string `json:"request_id"`
}

type SessionClearedPayload struct {
	RequestID string `json:"request_id,omitempty"`
}

type SessionActivityPayload struct {
	Event     string    `json:"event"`
	Final     bool      `json:"final,omitempty"`
	StartedAt EventTime `json:"started_at,omitempty"`
}

// --- AG-UI aligned execution event payloads ---

type RunStartedPayload struct {
	ThreadID  string    `json:"threadId"`
	RunID     string    `json:"runId"`
	StartedAt EventTime `json:"startedAt,omitempty"`
	Resumed   bool      `json:"resumed,omitempty"`
}

type RunFinishedPayload struct {
	ThreadID          string     `json:"threadId"`
	RunID             string     `json:"runId"`
	Status            TurnStatus `json:"status"`
	ElapsedMS         int64      `json:"elapsedMs,omitempty"`
	CancelledInputIDs []string   `json:"cancelledInputIds,omitempty"`
	Usage             *UsageMeta `json:"usage,omitempty"`
}

type RunErrorPayload struct {
	ThreadID  string     `json:"threadId,omitempty"`
	RunID     string     `json:"runId,omitempty"`
	Code      string     `json:"code,omitempty"`
	Message   string     `json:"message"`
	ElapsedMS int64      `json:"elapsedMs,omitempty"`
	Usage     *UsageMeta `json:"usage,omitempty"`
}

type StepPayload struct {
	StepName  string `json:"stepName"`
	Iteration int    `json:"iteration,omitempty"`
	ModelName string `json:"modelName,omitempty"`
}

type TextMessageStartPayload struct {
	MessageID   string `json:"messageId"`
	Role        string `json:"role"` // "assistant" | "user"
	ModelName   string `json:"modelName,omitempty"`
	Placeholder bool   `json:"placeholder,omitempty"`
	Tag         string `json:"tag,omitempty"`
	Queued      bool   `json:"queued,omitempty"`
	Steered     bool   `json:"steered,omitempty"`
}

type TextMessageContentPayload struct {
	MessageID string `json:"messageId"`
	Delta     string `json:"delta"`
	// Snapshot marks Delta as the full replacement text (used for reconnect
	// snapshots, non-streaming full deliveries, or placeholder edits).
	Snapshot bool `json:"snapshot,omitempty"`
}

type TextMessageEndPayload struct {
	MessageID    string            `json:"messageId"`
	Final        bool              `json:"final,omitempty"`
	ModelName    string            `json:"modelName,omitempty"`
	Usage        *UsageMeta        `json:"usage,omitempty"`
	ContextUsage *ChatContextUsage `json:"contextUsage,omitempty"`
	Sources      *[]Source         `json:"sources,omitempty"`
	Tag          *string           `json:"tag,omitempty"`
}

type ReasoningLifecyclePayload struct {
	MessageID string `json:"messageId"`
}

type ReasoningMessageStartPayload struct {
	MessageID string `json:"messageId"`
	Role      string `json:"role"` // "reasoning"
	ModelName string `json:"modelName,omitempty"`
}

type ReasoningMessageContentPayload struct {
	MessageID string `json:"messageId"`
	Delta     string `json:"delta"`
	Snapshot  bool   `json:"snapshot,omitempty"`
}

type ReasoningMessageEndPayload struct {
	MessageID string `json:"messageId"`
	State     string `json:"state,omitempty"` // "done" | "stopped"
}

type ToolCallStartPayload struct {
	ToolCallID      string `json:"toolCallId"`
	ToolCallName    string `json:"toolCallName"`
	ParentMessageID string `json:"parentMessageId,omitempty"`
	BatchID         string `json:"batchId,omitempty"`
	Position        int    `json:"position"`
	Explanation     string `json:"explanation,omitempty"`
}

type ToolCallArgsPayload struct {
	ToolCallID string `json:"toolCallId"`
	BatchID    string `json:"batchId,omitempty"`
	Position   int    `json:"position"`
	Delta      string `json:"delta"`
}

type ToolCallEndPayload struct {
	ToolCallID string `json:"toolCallId"`
	BatchID    string `json:"batchId,omitempty"`
	Position   int    `json:"position"`
}

type ToolCallResultPayload struct {
	MessageID  string `json:"messageId"`
	ToolCallID string `json:"toolCallId"`
	BatchID    string `json:"batchId,omitempty"`
	Content    string `json:"content"`
	State      string `json:"state,omitempty"` // "done" | "failed" | "denied" | "stopped" | "skipped"
	FilePath   string `json:"filePath,omitempty"`
}

type ActivitySnapshotPayload struct {
	MessageID    string          `json:"messageId,omitempty"`
	ActivityType string          `json:"activityType"`
	Content      json.RawMessage `json:"content"`
	Replace      bool            `json:"replace,omitempty"`
}

type ActivityDeltaPayload struct {
	MessageID    string          `json:"messageId,omitempty"`
	ActivityType string          `json:"activityType"`
	Content      json.RawMessage `json:"content"`
}

// Structured content payloads for standard ACTIVITY_* types.

type GenUISnapshotContent struct {
	Epoch          string          `json:"epoch"`
	Sequence       uint64          `json:"sequence"`
	PendingActions []string        `json:"pendingActions"`
	Items          json.RawMessage `json:"items"`
}

type GenUIDeltaContent struct {
	Epoch      string          `json:"epoch"`
	Sequence   uint64          `json:"sequence"`
	Operations json.RawMessage `json:"ops"`
	Fallback   string          `json:"fallback,omitempty"`
	PreviewID  string          `json:"previewId,omitempty"`
}

type GenUIPreviewContent struct {
	PreviewID   string          `json:"previewId"`
	ToolCallID  string          `json:"toolCallId,omitempty"`
	Kind        string          `json:"kind"`
	Title       string          `json:"title,omitempty"`
	CanvasChunk string          `json:"canvasChunk,omitempty"`
	CanvasKind  string          `json:"canvasKind,omitempty"`
	State       string          `json:"state"`
	Revision    uint64          `json:"revision"`
	Card        json.RawMessage `json:"card,omitempty"`
}

type ApprovalActivityContent struct {
	ToolCallID string    `json:"toolCallId,omitempty"`
	Token      string    `json:"token"`
	Command    string    `json:"command,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	ExpiresAt  EventTime `json:"expiresAt,omitempty"`
	Status     string    `json:"status"` // "pending" | "approved" | "denied" | "expired" | "cancelled"
	Text       string    `json:"text,omitempty"`
	Notice     string    `json:"notice,omitempty"`
}

type ToolOutputActivityContent struct {
	ToolCallID string `json:"toolCallId"`
	BatchID    string `json:"batchId"`
	Content    string `json:"content"`
	State      string `json:"state"` // "run"
}

type ToolFeedbackActivityContent struct {
	Text  string `json:"text"`
	State string `json:"state"` // "run" | "done" | "stopped"
}

// CustomEventPayload wraps PicoClaw-specific extensions under AG-UI CUSTOM.
type CustomEventPayload struct {
	Name  string          `json:"name"`
	Value json.RawMessage `json:"value"`
}

type MediaEventValue struct {
	MessageID   string       `json:"messageId"`
	Role        string       `json:"role,omitempty"`
	Content     string       `json:"content,omitempty"`
	Attachments []Attachment `json:"attachments"`
	ModelName   string       `json:"modelName,omitempty"`
	Final       bool         `json:"final,omitempty"`
	Title       string       `json:"title,omitempty"`
	FilePath    string       `json:"filePath,omitempty"`
}

type ModelFailoverEventValue struct {
	MessageID string        `json:"messageId"`
	Summary   string        `json:"summary"`
	Failover  *FailoverInfo `json:"failover"`
}

type SessionCompactionEventValue struct {
	ID    string `json:"id,omitempty"`
	Phase string `json:"phase"` // "running" | "completed" | "idle"
}

type MessageRetractEventValue struct {
	MessageID string `json:"messageId"`
	Reason    string `json:"reason,omitempty"`
}

// NewCustomFrame builds a StreamFrame with Type=CUSTOM and a typed value.
func NewCustomFrame(sessionID, turnID, name string, value any) (StreamFrame, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return StreamFrame{}, err
	}
	return NewStreamFrame(EventCustom, sessionID, turnID, CustomEventPayload{Name: name, Value: raw})
}

// NewActivityFrame builds an ACTIVITY_SNAPSHOT or ACTIVITY_DELTA StreamFrame.
func NewActivityFrame(frameType, sessionID, turnID, messageID, activityType string, content any) (StreamFrame, error) {
	raw, err := json.Marshal(content)
	if err != nil {
		return StreamFrame{}, err
	}
	if frameType == EventActivityDelta {
		return NewStreamFrame(EventActivityDelta, sessionID, turnID, ActivityDeltaPayload{
			MessageID:    messageID,
			ActivityType: activityType,
			Content:      raw,
		})
	}
	return NewStreamFrame(EventActivitySnapshot, sessionID, turnID, ActivitySnapshotPayload{
		MessageID:    messageID,
		ActivityType: activityType,
		Content:      raw,
		Replace:      true,
	})
}
