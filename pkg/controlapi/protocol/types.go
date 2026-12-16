// Package protocol contains the PicoBot wire contract and has no runtime dependencies.
package protocol

import (
	"encoding/json"
	"time"

	"github.com/sipeed/picoclaw/pkg/transcript"
)

type GatewayInfo struct {
	ChatChannel   string   `json:"chat_channel,omitempty"`
	GatewayID     string   `json:"gateway_id"`
	Version       string   `json:"version"`
	OwnerName     string   `json:"owner_name"`
	UptimeSeconds int64    `json:"uptime_seconds"`
	Capabilities  []string `json:"capabilities"`
}

type Device struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Platform   string     `json:"platform"`
	Principal  string     `json:"principal"`
	Scopes     []string   `json:"scopes"`
	CreatedAt  time.Time  `json:"created_at"`
	LastSeenAt time.Time  `json:"last_seen_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

type PairingTicket struct {
	ID          string    `json:"ticket_id"`
	Code        string    `json:"code"`
	ExpiresAt   time.Time `json:"expires_at"`
	Endpoints   []string  `json:"endpoints"`
	Fingerprint string    `json:"fingerprint"`
}

type PairingRequest struct {
	Code       string `json:"code"`
	DeviceName string `json:"device_name"`
	Platform   string `json:"platform"`
}

type PairingResult struct {
	DeviceID    string      `json:"device_id"`
	Token       string      `json:"token"`
	GatewayInfo GatewayInfo `json:"gateway_info"`
}

type ControlEvent struct {
	ID       string          `json:"id"`
	Kind     string          `json:"kind"`
	Time     time.Time       `json:"time"`
	Source   json.RawMessage `json:"source,omitempty"`
	Scope    json.RawMessage `json:"scope,omitempty"`
	Severity string          `json:"severity,omitempty"`
	Payload  json.RawMessage `json:"payload,omitempty"`
}

type EventFrame struct {
	Type       string        `json:"type"`
	GatewayID  string        `json:"gateway_id,omitempty"`
	Epoch      string        `json:"epoch,omitempty"`
	CurrentSeq uint64        `json:"current_seq,omitempty"`
	OldestSeq  uint64        `json:"oldest_seq,omitempty"`
	Seq        uint64        `json:"seq,omitempty"`
	Event      *ControlEvent `json:"event,omitempty"`
	Kinds      []string      `json:"kinds,omitempty"`
}

const (
	MaxPicoFrameBytes = 24 << 20
	PicoA2UISnapshot  = "a2ui.snapshot"
	PicoA2UISequence  = "a2ui_seq"
	PicoA2UIEpoch     = "a2ui_epoch"
)

type PicoFrame struct {
	Timestamp int64          `json:"timestamp,omitempty"`
	Type      string         `json:"type"`
	ID        string         `json:"id,omitempty"`
	SessionID string         `json:"session_id,omitempty"`
	Payload   map[string]any `json:"payload,omitempty"`
}

type SessionSummary struct {
	Transport  string    `json:"transport,omitempty"`
	Key        string    `json:"key"`
	Title      string    `json:"title,omitempty"`
	ChatID     string    `json:"chat_id,omitempty"`
	Channel    string    `json:"channel,omitempty"`
	UpdatedAt  time.Time `json:"updated_at"`
	Count      int       `json:"count"`
	ForkedFrom string    `json:"forked_from,omitempty"`
	ForkIndex  int       `json:"fork_index,omitempty"`
}

// SessionToolCall is the public portion of an assistant's recorded invocation.
// Provider-specific metadata stays with the stored model message.
type SessionToolCall = transcript.Call

type Message struct {
	ID                string            `json:"id,omitempty"`
	TurnID            string            `json:"turn_id,omitempty"`
	TurnStatus        TurnStatus        `json:"turn_status,omitempty"`
	Steered           bool              `json:"steered,omitempty"`
	CancelledInputIDs []string          `json:"cancelled_input_ids,omitempty"`
	Index             int               `json:"index"`
	CardID            string            `json:"card_id,omitempty"`
	Split             bool              `json:"split_on_marker,omitempty"`
	Media             []string          `json:"media,omitempty"`
	CreatedAt         *time.Time        `json:"created_at,omitempty"`
	ElapsedMS         int64             `json:"elapsed_ms,omitempty"`
	Attachments       []Attachment      `json:"attachments,omitzero"`
	Role              string            `json:"role"`
	Content           string            `json:"content"`
	ReasoningContent  string            `json:"reasoning_content,omitempty"`
	ToolCalls         []SessionToolCall `json:"tool_calls,omitempty"`
	ToolCallID        string            `json:"tool_call_id,omitempty"`
	ToolState         string            `json:"tool_state,omitempty"`
}

type SessionDetail struct {
	SessionSummary
	CardEpoch    string    `json:"card_epoch,omitempty"`
	CardSequence uint64    `json:"card_sequence,omitempty"`
	Messages     []Message `json:"messages"`
	NextBefore   int       `json:"next_before,omitempty"`
	HistoryEpoch string    `json:"history_epoch,omitempty"`
}

type Approval struct {
	ToolCallID string    `json:"tool_call_id,omitempty"`
	Token      string    `json:"token"`
	Command    string    `json:"command"`
	Reason     string    `json:"reason,omitempty"`
	SessionKey string    `json:"session_key,omitempty"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type ConfigEnvelope struct {
	Config  json.RawMessage `json:"config"`
	ETag    string          `json:"etag"`
	Version uint64          `json:"version"`
}

type Attachment struct {
	Type        string `json:"type"`
	Filename    string `json:"filename"`
	URL         string `json:"url"`
	ContentType string `json:"content_type,omitempty"`
}

type APIErrorBody struct {
	Error   string `json:"error"`
	Message string `json:"message,omitempty"`
}

type SlashCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
	ArgHint     string `json:"arg_hint"`
}

type WorkspaceFileContent struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	Truncated bool   `json:"truncated"`
}

type ModelTestResult struct {
	Success   bool   `json:"success"`
	LatencyMS int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

type UsageTotals struct {
	Requests            int     `json:"requests"`
	Turns               int     `json:"turns"`
	InputTokens         int     `json:"input_tokens"`
	OutputTokens        int     `json:"output_tokens"`
	TotalTokens         int     `json:"total_tokens"`
	CacheReadTokens     int     `json:"cache_read_tokens,omitempty"`
	CacheCreationTokens int     `json:"cache_creation_tokens,omitempty"`
	CostUSD             float64 `json:"cost_usd,omitempty"`
}

type ModelUsage struct {
	Model string `json:"model"`
	UsageTotals
}

type SessionUsage struct {
	UsageTotals
	Models []ModelUsage `json:"models,omitempty"`
}
