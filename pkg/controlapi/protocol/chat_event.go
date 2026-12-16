package protocol

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/transcript"
)

const SteeringInjectedEvent = "agent.steering.injected"

// TurnID is the journal identity, independent of the transport IDs in
// MessageIDs. The first InitialCount inputs started the turn together.
type SteeringInjected struct {
	TurnID          string   `json:"turn_id,omitempty"`
	InitialCount    int      `json:"initial_count,omitempty"`
	Count           int      `json:"count"`
	TotalContentLen int      `json:"total_content_len"`
	MessageIDs      []string `json:"message_ids,omitempty"`
}

// IsFeedEvent reports whether a runtime event kind belongs in the persistent
// activity feed shown by Control API and PicoBot.
func IsFeedEvent(kind string) bool {
	return strings.HasPrefix(kind, "control.") || strings.HasPrefix(kind, "agent.approval.") ||
		strings.HasPrefix(kind, "cron.") || strings.HasPrefix(kind, "heartbeat.") ||
		kind == "agent.subturn.end" || kind == "channel.message.outbound_sent" || kind == "bus.inbound.published"
}

// PicoEvent is the typed server-to-client direction of the Pico socket.
// Large card batches remain raw until the card projection validates them.
type PicoEvent struct {
	Timestamp int64       `json:"timestamp"`
	Type      string      `json:"type"`
	ID        string      `json:"id"`
	SessionID string      `json:"session_id"`
	Payload   ChatPayload `json:"payload"`
}

// Event accepts in-process frames from embedded channels. Network clients
// decode straight into PicoEvent without re-encoding a map.
func (f PicoFrame) Event() (PicoEvent, error) {
	event := PicoEvent{Timestamp: f.Timestamp, Type: f.Type, ID: f.ID, SessionID: f.SessionID}
	data, err := json.Marshal(f.Payload)
	if err == nil {
		err = json.Unmarshal(data, &event.Payload)
	}
	return event, err
}

// TurnStatus is the execution outcome, independent of message delivery.
type TurnStatus = transcript.TurnStatus

const (
	TurnRunning   TurnStatus = "running"
	TurnCompleted            = transcript.TurnCompleted
	TurnStopped              = transcript.TurnStopped
	TurnFailed               = transcript.TurnFailed
)

type ChatPayload struct {
	MessageID         string     `json:"message_id"`
	ClientMessageID   string     `json:"client_msg_id"`
	UserRecordID      string     `json:"user_record_id"`
	Control           string     `json:"control"`
	RequestID         string     `json:"request_id"`
	Deduplicated      bool       `json:"deduplicated"`
	Timestamp         EventTime  `json:"timestamp"`
	StartedAt         EventTime  `json:"started_at"`
	TurnID            string     `json:"turn_id"`
	TurnStatus        TurnStatus `json:"turn_status"`
	CancelledInputIDs []string   `json:"cancelled_input_ids,omitempty"`
	ElapsedMS         int64      `json:"elapsed_ms"`
	Kind              string     `json:"kind"`
	Role              string     `json:"role"`
	// A missing field preserves streamed text. An empty replacement clears it.
	Content        *string           `json:"content"`
	Final          *bool             `json:"final"`
	Stopped        bool              `json:"stopped"`
	Queued         bool              `json:"queued"`
	Steered        bool              `json:"steered"`
	Tag            *string           `json:"tag"`
	Sources        []Source          `json:"sources"`
	Phase          string            `json:"phase"`
	Code           string            `json:"code"`
	Message        string            `json:"message"`
	Status         string            `json:"status"`
	Token          string            `json:"token"`
	Approval       ChatApproval      `json:"approval"`
	ModelFailover  *FailoverInfo     `json:"model_failover"`
	ModelName      string            `json:"model_name"`
	Usage          *UsageMeta        `json:"usage"`
	ContextUsage   *ChatContextUsage `json:"context_usage"`
	ToolCalls      []ChatToolCall    `json:"tool_calls"`
	ToolCallID     string            `json:"tool_call_id"`
	ToolBatchID    string            `json:"tool_batch_id"`
	State          string            `json:"state"`
	Attachments    []Attachment      `json:"attachments"`
	Title          string            `json:"title"`
	URL            string            `json:"url"`
	Filename       string            `json:"filename"`
	FilePath       string            `json:"file_path"`
	MediaType      string            `json:"type"`
	ContentType    string            `json:"content_type"`
	A2UI           json.RawMessage   `json:"a2ui"`
	Epoch          string            `json:"a2ui_epoch"`
	Sequence       uint64            `json:"a2ui_seq"`
	PendingActions []string          `json:"pending_actions"`

	// Standalone activity events predate message.create with a kind.
	Thought  bool            `json:"thought"`
	Done     bool            `json:"done"`
	ToolName string          `json:"tool_name"`
	Args     json.RawMessage `json:"args"`
	IsError  bool            `json:"is_error"`
}

type EventTime struct{ time.Time }

func (t *EventTime) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		return t.Time.UnmarshalJSON(data)
	}
	var ms int64
	if err := json.Unmarshal(data, &ms); err != nil {
		return err
	}
	if ms > 0 {
		t.Time = time.UnixMilli(ms)
	}
	return nil
}

type ChatApproval struct {
	ToolCallID string    `json:"tool_call_id"`
	Token      string    `json:"token"`
	Command    string    `json:"command"`
	Reason     string    `json:"reason"`
	ExpiresAt  EventTime `json:"expires_at"`
}

type ChatContextUsage struct {
	UsedTokens  int `json:"used_tokens"`
	TotalTokens int `json:"total_tokens"`
	Percent     int `json:"used_percent"`
}

type ChatToolCall struct {
	ID           string `json:"id"`
	Input        string `json:"input"`
	Output       string `json:"output"`
	ExtraContent struct {
		Explanation string `json:"tool_feedback_explanation"`
	} `json:"extra_content"`
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
	// A standalone tool_calls event can carry the function fields directly.
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func (p ChatPayload) Text() string {
	if p.Content != nil {
		return *p.Content
	}
	return ""
}

func (p ChatPayload) Complete() bool { return p.Done || p.Final != nil && *p.Final }

func (p ChatPayload) ToolState(kind string) string {
	if p.Stopped {
		return "stopped"
	}
	if p.IsError {
		return "failed"
	}
	switch p.State {
	case "run", "done", "denied", "failed", "stopped":
		return p.State
	}
	if p.Complete() || (kind == "tool_result" && p.Final == nil) {
		return "done"
	}
	return "run"
}

// FunctionInput returns the tool name and full input. Function.Arguments may contain only
// a short preview, and can be either a JSON string or an object.
func (call ChatToolCall) FunctionInput() (string, string) {
	name, arguments := call.Function.Name, call.Function.Arguments
	if name == "" {
		name, arguments = call.Name, call.Arguments
	}
	if call.Input != "" {
		return name, call.Input
	}
	return name, argumentText(arguments)
}

func (p ChatPayload) ToolInput() string { return argumentText(p.Args) }

func argumentText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	if raw[0] == '"' {
		var str string
		if json.Unmarshal(raw, &str) == nil {
			return str
		}
	}
	return string(raw)
}

type Source struct {
	URL     string `json:"url"`
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
}

type FailoverInfo struct {
	Failures            []FailoverFailure `json:"failures"`
	FallbackProvider    string            `json:"fallback_provider"`
	FallbackModel       string            `json:"fallback_model"`
	FallbackDisplayName string            `json:"fallback_display_name"`
	Exhausted           bool              `json:"exhausted"`
}

type FailoverFailure struct {
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	DisplayName string `json:"display_name"`
	Reason      string `json:"reason"`
	Status      int    `json:"status"`
	Message     string `json:"message"`
	Skipped     bool   `json:"skipped"`
	DurationMS  int64  `json:"duration_ms"`
}

type UsageMeta struct {
	UsageTotals
	Model          string  `json:"model"`
	ContextTokens  int     `json:"context_tokens"`
	DurationMS     int64   `json:"duration_ms"`
	ElapsedMS      int64   `json:"elapsed_ms"`
	ToolDurationMS int64   `json:"tool_duration_ms"`
	ToolCalls      int     `json:"tool_calls"`
	AverageTTFTMS  float64 `json:"average_ttft_ms"`
}
