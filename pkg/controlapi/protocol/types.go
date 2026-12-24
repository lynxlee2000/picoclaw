// Package protocol contains the PicoBot wire contract and has no runtime dependencies.
package protocol

import (
	"encoding/json"
	"time"
)

type GatewayInfo struct {
	CanReadSettings   bool               `json:"can_read_settings"`
	CanManageSettings bool               `json:"can_manage_settings"`
	NeedsModel        bool               `json:"needs_model"`
	ChatChannel       string             `json:"chat_channel,omitempty"`
	GatewayID         string             `json:"gateway_id"`
	Version           string             `json:"version"`
	OwnerName         string             `json:"owner_name"`
	UptimeSeconds     int64              `json:"uptime_seconds"`
	Capabilities      []string           `json:"capabilities"`
	AgentCapabilities *AgentCapabilities `json:"agent_capabilities,omitempty"`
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

// SessionToolCall carries the same ID, name and arguments as the live call.
type SessionToolCall struct {
	ID               string `json:"id"`
	Type             string `json:"type"`
	ToolFunction     `json:"function"`
	ToolCallMetadata `json:"metadata,omitzero"`
}

type ToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type Message struct {
	ID              string            `json:"id"`
	Role            string            `json:"role"`
	Content         string            `json:"content"`
	ToolCalls       []SessionToolCall `json:"toolCalls,omitempty"`
	ToolCallID      string            `json:"toolCallId,omitempty"`
	MessageMetadata `json:"metadata"`
	// Original position in a window, for server-side fork resolution only.
	Source int `json:"-"`
}

type MessageMetadata struct {
	TurnID            string              `json:"turnId,omitempty"`
	TurnStatus        TurnStatus          `json:"turnStatus,omitempty"`
	Steered           bool                `json:"steered,omitempty"`
	CancelledInputIDs []string            `json:"cancelledInputIds,omitempty"`
	Index             int                 `json:"index"`
	SurfaceID         string              `json:"surfaceId,omitempty"`
	A2UI              *A2UISurfaceContent `json:"a2ui,omitempty"`
	CreatedAt         *time.Time          `json:"createdAt,omitempty"`
	ElapsedMS         int64               `json:"elapsedMs,omitempty"`
	Usage             *UsageMeta          `json:"metrics,omitempty"`
	ModelName         string              `json:"modelName,omitempty"`
	Attachments       []Attachment        `json:"attachments,omitzero"`
	State             string              `json:"state,omitempty"`
}

type SessionDetail struct {
	SessionSummary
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
	Operation *ApplyStatus    `json:"operation,omitempty"`
	Config    json.RawMessage `json:"config"`
	ETag      string          `json:"etag"`
	Version   uint64          `json:"version"`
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
