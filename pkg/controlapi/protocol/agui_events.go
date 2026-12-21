package protocol

import (
	"encoding/json"
	"time"
)

const (
	// StreamProtocolVersion versions Pico session control, independently of AG-UI.
	StreamProtocolVersion = "3.0"
	AGUIProtocolVersion   = "1.0"
	// MaxStreamFrameBytes bounds any inbound or outbound WebSocket frame.
	MaxStreamFrameBytes = 24 << 20
)

// Client-to-server transport control frame types.
const (
	FrameClientHello = "client.hello"
	// FrameRun is an internal discriminator. RunAgentInput has no type field.
	FrameRun               = "run"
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
	FrameSessionUpdate   = "session.update"
	FrameSessionCleared  = "session.cleared"
	FrameSessionActivity = "session.activity"
	FramePong            = "pong"
)

// AG-UI server-to-client agent execution event types.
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

// Pico activityType discriminators for ACTIVITY_SNAPSHOT / ACTIVITY_DELTA.
const (
	ActivityGenUISnapshot = "genui-snapshot"
	ActivityGenUIDelta    = "genui-delta"
	ActivityGenUIPreview  = "genui-preview"
	ActivityApproval      = "approval"
	ActivityToolOutput    = "tool_output"
	ActivityToolFeedback  = "tool_feedback"
)

// Pico CUSTOM event names for PicoClaw extensions not covered by core AG-UI.
const (
	CustomMedia             = "picoclaw.media"
	CustomModelFailover     = "picoclaw.model_failover"
	CustomContextUsage      = "picoclaw.context_usage"
	CustomSessionCompaction = "picoclaw.session_compaction"
	CustomSteeringInjected  = "picoclaw.steering_injected"
	CustomMessageReplace    = "picoclaw.message.replace"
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

// StreamFrame transports session controls and AG-UI events on /pico/ws.
// Control frames use lowercase dotted types; AG-UI execution events use
// uppercase underscore types.
type StreamFrame struct {
	SessionOnly bool            `json:"-"` // unsolicited delivery, outside the AG-UI run stream
	Run         *RunAgentInput  `json:"-"`
	Type        string          `json:"type"`
	ID          string          `json:"id,omitempty"`
	SessionID   string          `json:"session_id,omitempty"`
	TurnID      string          `json:"turn_id,omitempty"`
	Timestamp   int64           `json:"timestamp,omitempty"`
	Payload     json.RawMessage `json:"payload,omitempty"`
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
	Event     string     `json:"event"`
	Status    TurnStatus `json:"status,omitempty"`
	StartedAt EventTime  `json:"started_at,omitempty"`
}

// --- AG-UI execution event payloads ---

type RunStartedPayload struct {
	ThreadID        string `json:"threadId"`
	RunID           string `json:"runId"`
	ProtocolVersion string `json:"protocolVersion,omitempty"`

	RunStartMetadata `json:"metadata,omitzero"`
}

type RunStartMetadata struct {
	StartedAt EventTime `json:"startedAt,omitzero"`
	Resumed   bool      `json:"resumed,omitempty"`
}

const OutcomeCancelled = "cancelled" //nolint:misspell // AG-UI 1.0 wire value.

// RunOutcome distinguishes successful completion from user cancellation.
type RunOutcome struct {
	Type string `json:"type"`
}

func OutcomeFor(status TurnStatus) RunOutcome {
	if status == TurnStopped {
		return RunOutcome{Type: OutcomeCancelled}
	}
	return RunOutcome{Type: "success"}
}

func (o RunOutcome) Status() TurnStatus {
	switch o.Type {
	case OutcomeCancelled:
		return TurnStopped
	case "", "success":
		return TurnCompleted
	default:
		return ""
	}
}

type RunFinishedPayload struct {
	ThreadID   string       `json:"threadId"`
	RunID      string       `json:"runId"`
	Outcome    RunOutcome   `json:"outcome"`
	TokenUsage []TokenUsage `json:"usage,omitempty"`

	RunMetadata `json:"metadata,omitzero"`
}

type RunMetadata struct {
	ElapsedMS         int64      `json:"elapsedMs,omitempty"`
	CancelledInputIDs []string   `json:"cancelledInputIds,omitempty"`
	Usage             *UsageMeta `json:"metrics,omitempty"`
}

// TokenUsage counts cache hits and writes as subsets of the input total.
type TokenUsage struct {
	Model                 string `json:"model,omitempty"`
	InputTokens           int    `json:"inputTokens,omitempty"`
	OutputTokens          int    `json:"outputTokens,omitempty"`
	TotalTokens           int    `json:"totalTokens,omitempty"`
	CachedInputTokens     int    `json:"cachedInputTokens,omitempty"`
	CacheWriteInputTokens int    `json:"cacheWriteInputTokens,omitempty"`
}

func RunUsage(u *UsageMeta) []TokenUsage {
	if u == nil {
		return nil
	}
	return []TokenUsage{
		{
			Model:                 u.Model,
			InputTokens:           u.InputTokens,
			OutputTokens:          u.OutputTokens,
			TotalTokens:           u.TotalTokens,
			CachedInputTokens:     u.CacheReadTokens,
			CacheWriteInputTokens: u.CacheCreationTokens,
		},
	}
}

type RunErrorPayload struct {
	Code       string       `json:"code,omitempty"`
	Message    string       `json:"message"`
	TokenUsage []TokenUsage `json:"usage,omitempty"`

	RunMetadata `json:"metadata,omitzero"`
}

type StepPayload struct {
	StepName string `json:"stepName"`

	StepMetadata `json:"metadata,omitzero"`
}
type StepMetadata struct {
	Iteration int    `json:"iteration,omitempty"`
	ModelName string `json:"modelName,omitempty"`
}

type TextMessageStartPayload struct {
	MessageID string `json:"messageId"`
	Role      string `json:"role"`

	TextStartMetadata `json:"metadata,omitzero"`
}

type TextStartMetadata struct {
	ModelName   string `json:"modelName,omitempty"`
	Placeholder bool   `json:"placeholder,omitempty"`
	Tag         string `json:"tag,omitempty"`
	Queued      bool   `json:"queued,omitempty"`
	Steered     bool   `json:"steered,omitempty"`
}

// TextMessageContentPayload appends a fragment to an open message.
type TextMessageContentPayload struct {
	MessageID string `json:"messageId"`
	Delta     string `json:"delta"`
}

type TextMessageEndPayload struct {
	MessageID string `json:"messageId"`

	TextEndMetadata `json:"metadata,omitzero"`
}

type TextEndMetadata struct {
	ModelName    string            `json:"modelName,omitempty"`
	Usage        *UsageMeta        `json:"metrics,omitempty"`
	ContextUsage *ChatContextUsage `json:"contextUsage,omitempty"`
	Sources      *[]Source         `json:"sources,omitempty"`
	Tag          *string           `json:"tag,omitempty"`
}

type ReasoningLifecyclePayload struct {
	MessageID string `json:"messageId"`
}

type ReasoningMessageStartPayload struct {
	MessageID string `json:"messageId"`
	Role      string `json:"role"`

	ReasoningMetadata `json:"metadata,omitzero"`
}

type ReasoningMetadata struct {
	ModelName string `json:"modelName,omitempty"`
	State     string `json:"state,omitempty"`
}

type ReasoningMessageContentPayload = TextMessageContentPayload

type ReasoningMessageEndPayload struct {
	MessageID string `json:"messageId"`

	ReasoningMetadata `json:"metadata,omitzero"`
}

type ToolCallStartPayload struct {
	ToolCallID      string `json:"toolCallId"`
	ToolCallName    string `json:"toolCallName"`
	ParentMessageID string `json:"parentMessageId,omitempty"`

	ToolCallMetadata `json:"metadata,omitzero"`
}

type ToolCallMetadata struct {
	ProviderCallID string `json:"providerCallId,omitempty"`
	Explanation    string `json:"explanation,omitempty"`
}

type ToolCallArgsPayload struct {
	ToolCallID string `json:"toolCallId"`
	Delta      string `json:"delta"`
}

type ToolCallEndPayload struct {
	ToolCallID string `json:"toolCallId"`
}

type ToolCallResultPayload struct {
	MessageID  string `json:"messageId"`
	ToolCallID string `json:"toolCallId"`
	Content    string `json:"content"`

	ToolResultMetadata `json:"metadata,omitzero"`
}

type ToolResultMetadata struct {
	State    string `json:"state,omitempty"`
	FilePath string `json:"filePath,omitempty"`
}

type ActivitySnapshotPayload struct {
	MessageID    string          `json:"messageId"`
	ActivityType string          `json:"activityType"`
	Content      json.RawMessage `json:"content"`
	Replace      bool            `json:"replace,omitempty"`
}

type ActivityDeltaPayload struct {
	MessageID    string           `json:"messageId"`
	ActivityType string           `json:"activityType"`
	Patch        []PatchOperation `json:"patch"`
}

type PatchOperation struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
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
	ExpiresAt  EventTime `json:"expiresAt,omitzero"`
	Status     string    `json:"status"` // "pending" | "approved" | "denied" | "expired" | "cancelled"
	Text       string    `json:"text,omitempty"`
	Notice     string    `json:"notice,omitempty"`
}

type ToolOutputActivityContent struct {
	ToolCallID string `json:"toolCallId"`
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

// MessageReplaceEventValue replaces previously published text.
type MessageReplaceEventValue struct {
	Tag       string `json:"tag,omitempty"`
	MessageID string `json:"messageId"`
	Role      string `json:"role"`
	Content   string `json:"content"`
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
