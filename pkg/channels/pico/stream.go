package pico

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

// StartTyping implements channels.TypingCapable.
//
// The activity event is sent even when no client is attached to this session,
// so the sidebar can show a running indicator for background conversations.
// The returned stop function is always registered and emits the matching
// activity event when the turn ends.
func (c *PicoChannel) StartTyping(ctx context.Context, chatID string) (func(), error) {
	sessionID := SessionID(chatID)
	startedAt := time.Now().UnixMilli()
	c.recordTypingStart(sessionID, startedAt)

	startMsg := newMessage(TypeTypingStart, map[string]any{
		PayloadKeyStartedAt: startedAt,
	})
	// No session client is not an error: the all-sessions observer still needs
	// the start event.
	_ = c.broadcastToSession(chatID, startMsg)
	return func() {
		c.clearTypingStart(sessionID, startedAt)
		stopMsg := newMessage(TypeTypingStop, nil)
		c.broadcastToSession(chatID, stopMsg)
	}, nil
}

// SessionID extracts the Pico session ID from a channel chat ID.
func SessionID(chatID string) string {
	return strings.TrimPrefix(chatID, "pico:")
}

func (c *PicoChannel) recordTypingStart(sessionID string, startedAt int64) {
	if sessionID == "" || sessionID == allSessionsSessionID {
		return
	}
	c.typingMu.Lock()
	if c.typingStartedAt == nil {
		c.typingStartedAt = make(map[string]int64)
	}
	c.typingStartedAt[sessionID] = startedAt
	c.typingMu.Unlock()
}

func (c *PicoChannel) clearTypingStart(sessionID string, startedAt int64) {
	if sessionID == "" || sessionID == allSessionsSessionID {
		return
	}
	c.typingMu.Lock()
	if c.typingStartedAt[sessionID] == startedAt {
		delete(c.typingStartedAt, sessionID)
	}
	c.typingMu.Unlock()
}

func (c *PicoChannel) typingSnapshot() map[string]int64 {
	c.typingMu.Lock()
	defer c.typingMu.Unlock()
	if len(c.typingStartedAt) == 0 {
		return nil
	}
	snapshot := make(map[string]int64, len(c.typingStartedAt))
	for sessionID, startedAt := range c.typingStartedAt {
		snapshot[sessionID] = startedAt
	}
	return snapshot
}

// sendTypingSnapshot replays active turn state to a newly connected client so
// the Web UI keeps showing "Working for…" after a page refresh.
func (c *PicoChannel) sendTypingSnapshot(pc *picoConn) {
	if pc == nil {
		return
	}
	if pc.sessionID == allSessionsSessionID {
		for sessionID, startedAt := range c.typingSnapshot() {
			activity := newMessage(TypeSessionActivity, map[string]any{
				PayloadKeyEvent:     TypeTypingStart,
				PayloadKeyStartedAt: startedAt,
			})
			activity.SessionID = sessionID
			_ = pc.writeJSON(activity)
		}
		return
	}
	if pc.sessionID == "" {
		return
	}
	if startedAt, ok := c.typingSnapshot()[pc.sessionID]; ok {
		snapshot := newMessage(TypeTypingStart, map[string]any{
			PayloadKeyStartedAt: startedAt,
		})
		snapshot.SessionID = pc.sessionID
		_ = pc.writeJSON(snapshot)
	}
}

// SetCompactionState implements channels.CompactionStateCapable. It broadcasts
// an ephemeral session-scoped state update so the Web UI can render a
// "Compacting..." divider while context summarization is running and a
// "Context compacted" marker once it finishes.
func (c *PicoChannel) SetCompactionState(ctx context.Context, chatID string, state channels.CompactionState) error {
	msg := newMessage(TypeSessionCompaction, map[string]any{
		PayloadKeyCompactionPhase: string(state),
	})
	msg.ID = uuid.New().String()
	return c.broadcast(chatID, msg)
}

// SetContextUsage implements channels.ContextUsageCapable. It broadcasts an
// ephemeral session-scoped snapshot so the Web UI context ring can grow with
// the turn instead of waiting for the final message.
func (c *PicoChannel) SetContextUsage(_ context.Context, chatID string, usage *bus.ContextUsage) error {
	if usage == nil {
		return nil
	}
	payload := make(map[string]any, 1)
	setContextUsagePayload(payload, usage)
	return c.broadcast(chatID, newMessage(TypeContextUsage, payload))
}

// SendPlaceholder implements channels.PlaceholderCapable.
// It sends a placeholder message via the Pico Protocol that will later be
// edited to the actual response via EditMessage (channels.MessageEditor).
func (c *PicoChannel) SendPlaceholder(ctx context.Context, chatID string) (string, error) {
	if !c.bc.Placeholder.Enabled {
		return "", nil
	}

	text := c.bc.Placeholder.GetRandomText()

	msgID := uuid.New().String()
	outMsg := newMessage(TypeMessageCreate, map[string]any{
		PayloadKeyContent:     text,
		PayloadKeyPlaceholder: true,
		"message_id":          msgID,
	})

	if err := c.broadcastToSession(chatID, outMsg); err != nil {
		return "", err
	}

	return msgID, nil
}

// BeginStream implements channels.StreamingCapable for Pico WebUI.
func (c *PicoChannel) BeginStream(ctx context.Context, chatID string) (channels.Streamer, error) {
	if c == nil || c.config == nil || !c.config.Streaming.Enabled {
		return nil, fmt.Errorf("streaming disabled in config")
	}
	if !c.IsRunning() {
		return nil, channels.ErrNotRunning
	}
	streamCfg := c.config.Streaming.WithDefaults(0, 1)
	return &picoStreamer{
		recordID:         uuid.New().String(),
		channel:          c,
		chatID:           chatID,
		throttleInterval: time.Duration(streamCfg.ThrottleSeconds) * time.Second,
		minGrowth:        streamCfg.MinGrowthChars,
	}, nil
}

type picoStreamer struct {
	recordID         string
	channel          *PicoChannel
	chatID           string
	modelName        string
	turnUsage        *bus.TokenUsage
	messageID        string
	reasoningID      string
	throttleInterval time.Duration
	minGrowth        int
	lastLen          int
	lastAt           time.Time
	lastContent      string
	reasoningLastLen int
	reasoningLastAt  time.Time
	reasoningContent string
	mu               sync.Mutex
}

func (s *picoStreamer) SetRecordID(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id != "" && s.messageID == "" && s.reasoningID == "" {
		s.recordID = id
	}
}

func (s *picoStreamer) SetModelName(modelName string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.modelName = strings.TrimSpace(modelName)
}

// SetTurnUsage records the real per-turn LLM token usage to emit on finalize.
func (s *picoStreamer) SetTurnUsage(usage bus.TokenUsage) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	u := usage
	s.turnUsage = &u
}

func (s *picoStreamer) Update(ctx context.Context, content string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updateLocked(ctx, content, false, nil, false)
}

func (s *picoStreamer) Finalize(ctx context.Context, content string) error {
	return s.FinalizeWithContext(ctx, content, nil)
}

func (s *picoStreamer) FinalizeWithContext(ctx context.Context, content string, contextUsage *bus.ContextUsage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updateLocked(ctx, content, true, contextUsage, true)
}

func (s *picoStreamer) UpdateReasoning(ctx context.Context, content string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updateReasoningLocked(ctx, content, false)
}

func (s *picoStreamer) FinalizeReasoning(ctx context.Context, content string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updateReasoningLocked(ctx, content, true)
}

func (s *picoStreamer) Cancel(ctx context.Context) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.channel == nil || s.messageID == "" {
		if s.channel != nil && s.reasoningID != "" {
			_ = s.channel.DeleteMessage(ctx, s.chatID, s.reasoningID)
			s.reasoningID = ""
		}
		return
	}
	_ = s.channel.DeleteMessage(ctx, s.chatID, s.messageID)
	s.messageID = ""
	if s.reasoningID != "" {
		_ = s.channel.DeleteMessage(ctx, s.chatID, s.reasoningID)
		s.reasoningID = ""
	}
}

func (s *picoStreamer) updateLocked(
	ctx context.Context,
	content string,
	force bool,
	contextUsage *bus.ContextUsage,
	final bool,
) error {
	if s == nil || s.channel == nil {
		return fmt.Errorf("streamer is not initialized")
	}
	if strings.TrimSpace(content) == "" && s.messageID == "" {
		return nil
	}

	now := time.Now()
	contentLen := len([]rune(content))
	if s.messageID != "" && !force {
		growth := contentLen - s.lastLen
		if now.Sub(s.lastAt) < s.throttleInterval || growth < s.minGrowth {
			return nil
		}
	}

	return s.sendLocked(ctx, content, contextUsage, final)
}

func (s *picoStreamer) updateReasoningLocked(ctx context.Context, content string, force bool) error {
	if s == nil || s.channel == nil {
		return fmt.Errorf("streamer is not initialized")
	}
	if strings.TrimSpace(content) == "" && s.reasoningID == "" {
		return nil
	}

	now := time.Now()
	contentLen := len([]rune(content))
	if s.reasoningID != "" && !force {
		growth := contentLen - s.reasoningLastLen
		if now.Sub(s.reasoningLastAt) < s.throttleInterval || growth < s.minGrowth {
			return nil
		}
	}

	return s.sendReasoningLocked(ctx, content)
}

func (s *picoStreamer) sendLocked(
	ctx context.Context,
	content string,
	contextUsage *bus.ContextUsage,
	final bool,
) error {
	now := time.Now()
	contentLen := len([]rune(content))

	if s.messageID == "" {
		msgID := s.recordID
		payload := map[string]any{
			PayloadKeyContent: content,
			"message_id":      msgID,
		}
		if s.modelName != "" {
			payload[PayloadKeyModelName] = s.modelName
		}
		if final {
			payload[PayloadKeyFinal] = true
		}
		setContextUsagePayload(payload, contextUsage)
		setTokenUsagePayload(payload, s.turnUsage)
		outMsg := newMessage(TypeMessageCreate, payload)
		if err := s.channel.broadcast(s.chatID, outMsg); err != nil {
			return err
		}
		s.messageID = msgID
	} else if content != s.lastContent || contextUsage != nil || final || s.turnUsage != nil {
		payload := map[string]any{
			PayloadKeyContent: content,
			"message_id":      s.messageID,
		}
		if s.modelName != "" {
			payload[PayloadKeyModelName] = s.modelName
		}
		if final {
			payload[PayloadKeyFinal] = true
		}
		setTokenUsagePayload(payload, s.turnUsage)
		if err := s.channel.editMessagePayload(ctx, s.chatID, s.messageID, payload, contextUsage); err != nil {
			return err
		}
	}

	s.lastContent = content
	s.lastLen = contentLen
	s.lastAt = now
	return nil
}

func (s *picoStreamer) sendReasoningLocked(ctx context.Context, content string) error {
	now := time.Now()
	contentLen := len([]rune(content))

	if s.reasoningID == "" {
		reasoningID := transcript.PartID(s.recordID, "thought")
		payload := map[string]any{
			PayloadKeyContent: content,
			"message_id":      reasoningID,
			PayloadKeyKind:    MessageKindThought,
			PayloadKeyThought: true,
		}
		if s.modelName != "" {
			payload[PayloadKeyModelName] = s.modelName
		}
		outMsg := newMessage(TypeMessageCreate, payload)
		if err := s.channel.broadcast(s.chatID, outMsg); err != nil {
			return err
		}
		s.reasoningID = reasoningID
	} else if content != s.reasoningContent {
		payload := map[string]any{
			PayloadKeyContent: content,
			"message_id":      s.reasoningID,
			PayloadKeyKind:    MessageKindThought,
			PayloadKeyThought: true,
		}
		if s.modelName != "" {
			payload[PayloadKeyModelName] = s.modelName
		}
		outMsg := newMessage(TypeMessageUpdate, payload)
		if err := s.channel.broadcastToSession(s.chatID, outMsg); err != nil {
			return err
		}
	}

	s.reasoningContent = content
	s.reasoningLastLen = contentLen
	s.reasoningLastAt = now
	return nil
}
