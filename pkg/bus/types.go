package bus

import (
	"time"

	"github.com/sipeed/picoclaw/pkg/providers/protocoltypes"
)

// Interaction identifies a control verified by the receiving transport.
// Form data is user input; this reference grants no tool permissions.
type Interaction struct {
	MCPDeadline                                    time.Time
	MCPServer, MCPTool, MCPArguments, MCPRequestID string
	SurfaceID, Revision                            string
	TargetID                                       string
	Name                                           string
}

// SenderInfo provides structured sender identity information.
type SenderInfo struct {
	Platform    string `json:"platform,omitempty"`     // "telegram", "discord", "slack", ...
	PlatformID  string `json:"platform_id,omitempty"`  // raw platform ID, e.g. "123456"
	CanonicalID string `json:"canonical_id,omitempty"` // "platform:id" format
	Username    string `json:"username,omitempty"`     // username (e.g. @alice)
	DisplayName string `json:"display_name,omitempty"` // display name
}

// AppModelContext is untrusted, transient data from a verified app revision.
type AppModelContext struct {
	TargetID, SurfaceID string
	Revision            string
	Content             string
}

// AppRPCError conveys a public error without exposing internal tool errors.
type AppRPCError string

// InboundContext captures the normalized, platform-agnostic facts about an
// inbound message. This is the source of truth for routing and session
// allocation.
type InboundContext struct {
	Channel string `json:"channel"`
	Account string `json:"account,omitempty"`

	ChatID         string `json:"chat_id"`
	ChatType       string `json:"chat_type,omitempty"` // direct / group / channel
	TopicID        string `json:"topic_id,omitempty"`
	ConversationID string `json:"conversation_id,omitempty"` // channel-specific conversation root

	SpaceID   string `json:"space_id,omitempty"`
	SpaceType string `json:"space_type,omitempty"` // guild / team / workspace / tenant

	SenderID  string `json:"sender_id"`
	MessageID string `json:"message_id,omitempty"`

	Mentioned bool `json:"mentioned,omitempty"`

	// Stream is this request's reply preference. Nil uses the model default.
	Stream *bool `json:"stream,omitempty"`

	// Session-scoped runtime overrides optionally attached to a run.
	ModelID       string `json:"model_id,omitempty"`
	ThinkingLevel string `json:"thinking_level,omitempty"`

	// Transcript IDs are assigned by the receiving channel after validating
	// its client namespace. An empty ID lets storage allocate a fresh one.
	RunID         string `json:"-"` // External execution ID, distinct from durable message IDs.
	UserRecordID  string `json:"-"`
	ReplyRecordID string `json:"-"`

	Capabilities ClientCapabilities `json:"-"`
	AppContext   *AppModelContext   `json:"-"`
	Interaction  *Interaction       `json:"-"`

	ReplyToMessageID string `json:"reply_to_message_id,omitempty"`
	ReplyToSenderID  string `json:"reply_to_sender_id,omitempty"`

	ReplyHandles map[string]string `json:"reply_handles,omitempty"`
	Raw          map[string]string `json:"raw,omitempty"`
}

// InboundReceipt is filled synchronously at admission. Only the admitting
// agent knows whether a short reply addresses an outstanding approval.
type InboundReceipt struct {
	Control string
}

type InboundMessage struct {
	Receipt *InboundReceipt `json:"-"` // output for the publisher, never passed to the worker
	// Reservation covers the interval between transport acceptance and the
	// session scheduler taking ownership. It never leaves this process.
	Reservation InboundReservation         `json:"-"`
	Context     InboundContext             `json:"context"`
	Sender      SenderInfo                 `json:"sender"`
	Content     string                     `json:"content"`
	Media       []string                   `json:"media,omitempty"`
	Attachments []protocoltypes.Attachment `json:"attachments,omitzero"`
	MediaScope  string                     `json:"media_scope,omitempty"` // media lifecycle scope
	SessionKey  string                     `json:"session_key"`
	AgentID     string                     `json:"agent_id,omitempty"`

	// Convenience mirrors derived from Context for runtime consumers.
	Channel   string `json:"channel"`
	SenderID  string `json:"sender_id"`
	ChatID    string `json:"chat_id"`
	MessageID string `json:"message_id,omitempty"` // platform message ID
}

// OutboundScope captures the structured session scope associated with an
// outbound turn result without depending on the session package.
type OutboundScope struct {
	Version    int               `json:"version,omitempty"`
	AgentID    string            `json:"agent_id,omitempty"`
	Channel    string            `json:"channel,omitempty"`
	Transport  string            `json:"transport,omitempty"`
	Account    string            `json:"account,omitempty"`
	Dimensions []string          `json:"dimensions,omitempty"`
	Values     map[string]string `json:"values,omitempty"`
}

// ContextUsage describes how much of the model's context window the current
// session consumes, and how far it is from triggering compression.
type ContextUsage struct {
	UsedTokens        int `json:"used_tokens"`
	TotalTokens       int `json:"total_tokens"`        // model context window
	HistoryTokens     int `json:"history_tokens"`      // history-message tokens only
	CompressAtTokens  int `json:"compress_at_tokens"`  // hard budget compression threshold (contextWindow - maxTokens)
	SummarizeAtTokens int `json:"summarize_at_tokens"` // soft summarization trigger (vs used tokens)
	UsedPercent       int `json:"used_percent"`        // 0-100, relative to compressAt
}

// TokenUsage describes provider-reported token counts for an assistant reply.
// It is carried on outbound messages so non-streaming channels can display the
// same usage metadata that streaming channels receive from their streamer.
//
// The type lives in protocoltypes next to UsageInfo so the conversion between
// the canonical accounting shape and this transport shape has a single owner.
type TokenUsage = protocoltypes.TokenUsage

// Presentation is a single, indivisible channel payload. Only a receiver
// supporting its format interprets it. Content remains the text fallback.
type Presentation interface {
	PresentationType() string
}

type OutboundMessage struct {
	HistoryID        string         `json:"-"`
	Presentation     Presentation   `json:"-"`
	Channel          string         `json:"channel"`
	ChatID           string         `json:"chat_id"`
	Context          InboundContext `json:"context"`
	AgentID          string         `json:"agent_id,omitempty"`
	SessionKey       string         `json:"session_key,omitempty"`
	Scope            *OutboundScope `json:"scope,omitempty"`
	Content          string         `json:"content"`
	ReplyToMessageID string         `json:"reply_to_message_id,omitempty"`
	ContextUsage     *ContextUsage  `json:"context_usage,omitempty"`
	Usage            *TokenUsage    `json:"usage,omitempty"`
}

// MediaPart describes a single media attachment to send.
type MediaPart struct {
	Type        string `json:"type"`                   // "image" | "audio" | "video" | "file"
	Ref         string `json:"ref"`                    // media store ref, e.g. "media://abc123"
	Caption     string `json:"caption,omitempty"`      // optional caption text
	Filename    string `json:"filename,omitempty"`     // original filename hint
	ContentType string `json:"content_type,omitempty"` // MIME type hint
}

// OutboundMediaMessage carries media attachments from Agent to channels via the bus.
type OutboundMediaMessage struct {
	HistoryID  string         `json:"-"`
	Channel    string         `json:"channel"`
	ChatID     string         `json:"chat_id"`
	Context    InboundContext `json:"context"`
	AgentID    string         `json:"agent_id,omitempty"`
	SessionKey string         `json:"session_key,omitempty"`
	Scope      *OutboundScope `json:"scope,omitempty"`
	Parts      []MediaPart    `json:"parts"`
}

// AudioChunk represents a chunk of streaming voice data.
type AudioChunk struct {
	SessionID  string `json:"session_id"`
	SpeakerID  string `json:"speaker_id"` // User ID or SSRC
	ChatID     string `json:"chat_id"`    // Where to respond
	Channel    string `json:"channel"`    // Source channel type (e.g. "discord")
	Sequence   uint64 `json:"sequence"`
	Timestamp  uint32 `json:"timestamp"`
	SampleRate int    `json:"sample_rate"`
	Channels   int    `json:"channels"`
	Format     string `json:"format"` // "opus", "pcm", etc
	Data       []byte `json:"data"`
}

// VoiceControl represents state or commands for voice sessions.
type VoiceControl struct {
	SessionID string `json:"session_id"`
	ChatID    string `json:"chat_id"`
	Type      string `json:"type"`   // "state", "command"
	Action    string `json:"action"` // "idle", "listening", "start", "stop", "leave"
}
