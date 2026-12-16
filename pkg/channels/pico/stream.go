package pico

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

type typingTurn struct {
	id        string
	startedAt int64
	// Only the current answer and thought, in first publication order.
	// Protected by typingMu and discarded with the turn.
	parts []PicoMessage
}

func (turn *typingTurn) payload() map[string]any {
	return map[string]any{PayloadKeyStartedAt: turn.startedAt, "turn_id": turn.id}
}

func (turn *typingTurn) remember(frame PicoMessage) {
	for i, part := range turn.parts {
		if part.Payload[PayloadKeyKind] == frame.Payload[PayloadKeyKind] {
			turn.parts[i] = frame
			return
		}
	}
	turn.parts = append(turn.parts, frame)
}

func setTurnID(payload map[string]any, id string) {
	if id != "" {
		payload["turn_id"] = id
	}
}

func cancelledFrame(sessionID string, ids []string) PicoMessage {
	frame := newMessage(protocol.TypeMessageCancelled, map[string]any{"cancelled_input_ids": ids})
	frame.SessionID = sessionID
	return frame
}

func (c *PicoChannel) InputsCancelled(chatID string, ids []string) {
	id := SessionID(chatID)
	c.messageIDs.markCancelled(id, ids)
	_ = c.broadcastToSession(chatID, cancelledFrame(id, ids))
}

// BeginTurn pairs the start, any reconnect snapshots and the terminal event.
func (c *PicoChannel) BeginTurn(chatID, id string, started time.Time) func(channels.TurnResult) {
	sessionID := SessionID(chatID)
	if id == "" || sessionID == "" || sessionID == allSessionsSessionID {
		return func(channels.TurnResult) {}
	}
	turn := &typingTurn{id: id, startedAt: started.UnixMilli()}
	c.typingMu.Lock()
	if c.activeTurns == nil {
		c.activeTurns = make(map[string]*typingTurn)
	}
	c.activeTurns[sessionID] = turn
	_ = c.broadcastToSession(chatID, newMessage(TypeTypingStart, turn.payload()))
	c.typingMu.Unlock()

	return func(result channels.TurnResult) {
		c.typingMu.Lock()
		defer c.typingMu.Unlock()
		if c.activeTurns[sessionID] != turn {
			return
		}
		delete(c.activeTurns, sessionID)
		payload := turn.payload()
		payload["turn_status"] = result.Status
		if result.ElapsedMS > 0 {
			payload["elapsed_ms"] = result.ElapsedMS
		}
		if len(result.CancelledInputIDs) > 0 {
			// Includes inputs already dequeued for injection when stop arrived.
			c.messageIDs.markCancelled(sessionID, result.CancelledInputIDs)
			payload["cancelled_input_ids"] = result.CancelledInputIDs
		}
		_ = c.broadcastToSession(chatID, newMessage(TypeTypingStop, payload))
	}
}

// SessionID extracts the Pico session ID from a channel chat ID.
func SessionID(chatID string) string {
	return strings.TrimPrefix(chatID, "pico:")
}

// Queue the snapshot under the same lock as start/stop so a stale replay
// cannot revive a turn that ended while the client was subscribing.
func (c *PicoChannel) sendTypingSnapshot(pc *picoConn) {
	if pc == nil || pc.sessionID == "" {
		return
	}
	c.typingMu.Lock()
	defer c.typingMu.Unlock()
	if pc.sessionID == allSessionsSessionID {
		for sessionID, turn := range c.activeTurns {
			activity := newMessage(TypeSessionActivity, map[string]any{
				PayloadKeyEvent:     TypeTypingStart,
				PayloadKeyStartedAt: turn.startedAt,
			})
			activity.SessionID = sessionID
			_ = pc.writeJSON(activity)
		}
		return
	}
	if ids := c.messageIDs.cancelledInputs(pc.sessionID); len(ids) > 0 {
		_ = pc.writeJSON(cancelledFrame(pc.sessionID, ids))
	}
	if turn := c.activeTurns[pc.sessionID]; turn != nil {
		snapshot := newMessage(TypeTypingStart, turn.payload())
		snapshot.SessionID = pc.sessionID
		_ = pc.writeJSON(snapshot)
		for _, part := range turn.parts {
			part.Type, part.SessionID = TypeMessageCreate, pc.sessionID
			_ = pc.writeJSON(part)
		}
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
	c.typingMu.Lock()
	turn := c.activeTurns[SessionID(chatID)]
	c.typingMu.Unlock()
	return &picoStreamer{
		turn:             turn,
		recordID:         uuid.New().String(),
		channel:          c,
		chatID:           chatID,
		throttleInterval: time.Duration(streamCfg.ThrottleSeconds) * time.Second,
		minGrowth:        streamCfg.MinGrowthChars,
	}, nil
}

type picoStreamer struct {
	mu               sync.Mutex
	channel          *PicoChannel
	chatID           string
	turn             *typingTurn
	recordID         string
	modelName        string
	turnUsage        *bus.TokenUsage
	throttleInterval time.Duration
	minGrowth        int
	answer, thought  streamPart
}

// The answer and reasoning advance independently, even when interleaved.
type streamPart struct {
	id, content string
	length      int
	sentAt      time.Time
}

func (s *picoStreamer) SetRecordID(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id != "" && s.answer.id == "" && s.thought.id == "" {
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
	s.turnUsage = &usage
}

func (s *picoStreamer) Update(_ context.Context, content string) error {
	return s.publish("", content, false, nil)
}

func (s *picoStreamer) Finalize(ctx context.Context, content string) error {
	return s.FinalizeWithContext(ctx, content, nil)
}

func (s *picoStreamer) FinalizeWithContext(_ context.Context, content string, usage *bus.ContextUsage) error {
	return s.publish("", content, true, usage)
}

func (s *picoStreamer) UpdateReasoning(_ context.Context, content string) error {
	return s.publish(MessageKindThought, content, false, nil)
}

func (s *picoStreamer) FinalizeReasoning(_ context.Context, content string) error {
	return s.publish(MessageKindThought, content, true, nil)
}

func (s *picoStreamer) Cancel(ctx context.Context) {
	if s == nil || s.channel == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turn != nil {
		s.channel.typingMu.Lock()
		s.turn.parts = nil
		s.channel.typingMu.Unlock()
	}
	for _, part := range []*streamPart{&s.answer, &s.thought} {
		if part.id != "" {
			_ = s.channel.DeleteMessage(ctx, s.chatID, part.id)
			*part = streamPart{}
		}
	}
}

// Both parts use the same throttle and advance once the channel accepts them.
// Flushing a thought never marks the answer final or sends its usage.
func (s *picoStreamer) publish(kind, content string, flush bool, usage *bus.ContextUsage) error {
	if s == nil || s.channel == nil {
		return fmt.Errorf("streamer is not initialized")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	part := &s.answer
	if kind == MessageKindThought {
		part = &s.thought
	}

	now := time.Now()
	event, id := TypeMessageUpdate, part.id
	if id == "" {
		if strings.TrimSpace(content) == "" {
			return nil
		}
		event, id = TypeMessageCreate, s.recordID
		if kind == MessageKindThought {
			id = transcript.PartID(id, kind)
		}
	} else {
		if !flush && now.Sub(part.sentAt) < s.throttleInterval {
			return nil
		}
		if content == part.content && (kind == MessageKindThought || !flush && s.turnUsage == nil) {
			return nil
		}
	}
	length := utf8.RuneCountInString(content)
	if event == TypeMessageUpdate && !flush && length-part.length < s.minGrowth {
		return nil
	}

	payload := map[string]any{PayloadKeyContent: content, "message_id": id}
	if s.turn != nil {
		setTurnID(payload, s.turn.id)
	}
	if s.modelName != "" {
		payload[PayloadKeyModelName] = s.modelName
	}
	if kind == MessageKindThought {
		payload[PayloadKeyKind] = kind
	} else {
		if flush {
			payload[PayloadKeyFinal] = true
		}
		setContextUsagePayload(payload, usage)
		setTokenUsagePayload(payload, s.turnUsage)
	}
	if err := s.publishPart(newMessage(event, payload)); err != nil {
		return err
	}
	*part = streamPart{id: id, content: content, length: length, sentAt: now}
	return nil
}

// The live turn owns the accumulated text even with no WebSocket attached.
// Changing subscribers must never turn a successful model call into a retry.
// Standalone streams have no snapshot or journal to recover from.
func (s *picoStreamer) publishPart(frame PicoMessage) error {
	c := s.channel
	if s.turn == nil {
		return c.broadcast(s.chatID, frame)
	}
	c.typingMu.Lock()
	s.turn.remember(frame)
	c.typingMu.Unlock()
	err := c.broadcast(s.chatID, frame)
	if errors.Is(err, channels.ErrSendFailed) {
		return nil
	}
	return err
}
