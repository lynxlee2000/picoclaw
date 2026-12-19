package protocol

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/providers/protocoltypes"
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

// TurnStatus is the execution outcome, independent of message delivery.
type TurnStatus = transcript.TurnStatus

const (
	TurnRunning   TurnStatus = "running"
	TurnCompleted            = transcript.TurnCompleted
	TurnStopped              = transcript.TurnStopped
	TurnFailed               = transcript.TurnFailed
)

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

func (t EventTime) MarshalJSON() ([]byte, error) {
	if t.Time.IsZero() {
		return []byte("0"), nil
	}
	return json.Marshal(t.Time.UnixMilli())
}

type ChatContextUsage struct {
	UsedTokens        int `json:"used_tokens"`
	TotalTokens       int `json:"total_tokens"`
	HistoryTokens     int `json:"history_tokens,omitempty"`
	CompressAtTokens  int `json:"compress_at_tokens,omitempty"`
	SummarizeAtTokens int `json:"summarize_at_tokens,omitempty"`
	Percent           int `json:"used_percent"`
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
	Model          string  `json:"model,omitempty"`
	ContextTokens  int     `json:"context_tokens,omitempty"`
	DurationMS     int64   `json:"duration_ms,omitempty"`
	ElapsedMS      int64   `json:"elapsed_ms,omitempty"`
	ToolDurationMS int64   `json:"tool_duration_ms,omitempty"`
	ToolCalls      int     `json:"tool_calls,omitempty"`
	AverageTTFTMS  float64 `json:"average_ttft_ms,omitempty"`
}

// NewUsageMeta projects a turn's public counters identically for live chat and history.
func NewUsageMeta(u *protocoltypes.TokenUsage) *UsageMeta {
	if u == nil {
		return nil
	}
	total := u.TotalTokens
	if total <= 0 {
		total = u.InputTokens + u.OutputTokens
	}
	if total <= 0 && u.CostUSD <= 0 {
		return nil
	}
	return &UsageMeta{
		UsageTotals: UsageTotals{
			TotalTokens:         total,
			InputTokens:         u.InputTokens,
			OutputTokens:        u.OutputTokens,
			CacheCreationTokens: u.CacheCreationTokens,
			CacheReadTokens:     u.CacheReadTokens,
			CostUSD:             u.CostUSD,
			Requests:            u.Requests,
		},
		ContextTokens:  u.ContextTokens,
		DurationMS:     u.DurationMS,
		ElapsedMS:      u.ElapsedMS,
		ToolDurationMS: u.ToolDurationMS,
		ToolCalls:      u.ToolCalls,
		AverageTTFTMS:  float64(u.AverageTTFTMS),
	}
}
