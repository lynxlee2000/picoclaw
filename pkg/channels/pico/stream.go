package pico

import (
	"context"
	"encoding/json"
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
	parts []streamSnapshot
}

type streamSnapshot struct {
	id, model, text   string
	thought, finished bool
	end               protocol.TextMessageEndPayload
}

// Encode the accumulated text only for replay or a non-streaming recipient.
func (p streamSnapshot) frames(sid, turn string) []protocol.StreamFrame {
	frames := messageFrames(turn, p.id, p.model, p.text, p.thought, true, true, p.finished, p.end)
	for i := range frames {
		frames[i].SessionID = sid
	}
	return frames
}

func (t *typingTurn) start(id string, resumed bool) protocol.StreamFrame {
	return protocol.MustStreamFrame(protocol.EventRunStarted, id, t.id, protocol.RunStartedPayload{ThreadID: id, RunID: t.id, StartedAt: protocol.EventTime{Time: time.UnixMilli(t.startedAt)}, Resumed: resumed})
}

func cancelledFrame(id string, ids []string) protocol.StreamFrame {
	return protocol.MustStreamFrame(protocol.FrameInputCancelled, id, "", protocol.InputCancelledPayload{CancelledInputIDs: ids})
}

func (c *PicoChannel) InputsCancelled(chatID string, ids []string) {
	id := SessionID(chatID)
	c.typingMu.Lock()
	defer c.typingMu.Unlock()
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
	_ = c.broadcastToSession(chatID, turn.start(sessionID, false))
	c.typingMu.Unlock()

	return func(result channels.TurnResult) {
		c.typingMu.Lock()
		defer c.typingMu.Unlock()
		if c.activeTurns[sessionID] != turn {
			return
		}
		delete(c.activeTurns, sessionID)
		if len(result.CancelledInputIDs) > 0 {
			c.messageIDs.markCancelled(sessionID, result.CancelledInputIDs)
		}
		if result.Status == protocol.TurnFailed {
			if len(result.CancelledInputIDs) > 0 {
				_ = c.broadcast(chatID, cancelledFrame(sessionID, result.CancelledInputIDs))
			}
			_ = c.broadcast(chatID, protocol.MustStreamFrame(protocol.EventRunError, sessionID, id, protocol.RunErrorPayload{
				ThreadID:  sessionID,
				RunID:     id,
				Message:   "Turn failed",
				Usage:     protocol.NewUsageMeta(result.Usage),
				ElapsedMS: result.ElapsedMS,
			}))
			return
		}
		_ = c.broadcast(chatID, protocol.MustStreamFrame(protocol.EventRunFinished, sessionID, id, protocol.RunFinishedPayload{
			ThreadID:          sessionID,
			RunID:             id,
			Status:            result.Status,
			Usage:             protocol.NewUsageMeta(result.Usage),
			ElapsedMS:         result.ElapsedMS,
			CancelledInputIDs: result.CancelledInputIDs,
		}))
	}
}

func SessionID(chatID string) string {
	return strings.TrimPrefix(chatID, "pico:")
}

// Queue the snapshot under the same lock as start/stop so a stale replay
// cannot revive a turn that ended while the client was subscribing.
// Caller holds typingMu through registration so a live delta cannot overtake replay.
func (c *PicoChannel) replay(id string, streaming bool) (out []protocol.StreamFrame) {
	if id == allSessionsSessionID {
		for sid, t := range c.activeTurns {
			out = append(out, protocol.MustStreamFrame(protocol.FrameSessionActivity, sid, "", protocol.SessionActivityPayload{Event: protocol.EventRunStarted, StartedAt: protocol.EventTime{Time: time.UnixMilli(t.startedAt)}}))
		}
		return
	}
	if ids := c.messageIDs.cancelledInputs(id); len(ids) > 0 {
		out = append(out, cancelledFrame(id, ids))
	}
	if t := c.activeTurns[id]; t != nil {
		out = append(out, t.start(id, true))
		for _, part := range t.parts {
			if !streaming && !part.finished {
				continue
			}
			out = append(out, part.frames(id, t.id)...)
		}
	}
	return
}

func (c *PicoChannel) SetCompactionState(ctx context.Context, chatID string, state channels.CompactionState) error {
	return c.broadcast(chatID, custom("", protocol.CustomSessionCompaction, protocol.SessionCompactionEventValue{ID: uuid.NewString(), Phase: string(state)}))
}

func (c *PicoChannel) SetContextUsage(_ context.Context, chatID string, usage *bus.ContextUsage) error {
	if usage == nil {
		return nil
	}
	return c.broadcast(chatID, custom("", protocol.CustomContextUsage, contextUsage(usage)))
}

func (c *PicoChannel) SendPlaceholder(ctx context.Context, chatID string) (string, error) {
	if !c.bc.Placeholder.Enabled {
		return "", nil
	}

	text := c.bc.Placeholder.GetRandomText()

	msgID := uuid.New().String()
	frames := messageFrames("", msgID, "", text, false, true, true, true, protocol.TextMessageEndPayload{})
	frames[0] = protocol.MustStreamFrame(protocol.EventTextMessageStart, "", "", protocol.TextMessageStartPayload{MessageID: msgID, Role: "assistant", Placeholder: true})
	if err := c.sendFrames(chatID, frames); err != nil {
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

func (s *picoStreamer) UpdateGenUIPreview(_ context.Context, event bus.GenUIPreviewEvent) error {
	if s == nil || s.channel == nil || strings.TrimSpace(event.PreviewID) == "" {
		return nil
	}
	var rawCard json.RawMessage
	if event.Card != nil {
		data, err := json.Marshal(event.Card)
		if err != nil {
			return err
		}
		rawCard = data
	}
	c := s.channel
	c.typingMu.Lock()
	defer c.typingMu.Unlock()
	sid := SessionID(s.chatID)
	turnID := ""
	if s.turn != nil {
		if c.activeTurns[sid] != s.turn {
			return nil
		}
		turnID = s.turn.id
	}
	frame, err := protocol.NewActivityFrame(
		protocol.EventActivityDelta,
		sid,
		turnID,
		"genui-preview-"+event.PreviewID,
		protocol.ActivityGenUIPreview,
		protocol.GenUIPreviewContent{
			PreviewID:   event.PreviewID,
			ToolCallID:  event.ToolCallID,
			Kind:        event.Kind,
			Title:       event.Title,
			CanvasChunk: event.CanvasChunk,
			CanvasKind:  event.CanvasKind,
			State:       event.State,
			Revision:    event.Revision,
			Card:        rawCard,
		},
	)
	if err != nil {
		return err
	}
	if c.broadcastFn != nil {
		return c.sendFrames(s.chatID, []protocol.StreamFrame{frame})
	}
	for _, pc := range c.sessionConnectionsSnapshot(sid) {
		if pc.closed.Load() || !pc.caps.HasGenUI() {
			continue
		}
		_ = pc.project(frame)
	}
	return nil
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
	id := part.id
	if id == "" {
		if strings.TrimSpace(content) == "" {
			return nil
		}
		id = s.recordID
		if kind == MessageKindThought {
			id = transcript.PartID(id, kind)
		}
	} else {
		if !flush && now.Sub(part.sentAt) < s.throttleInterval {
			return nil
		}
		if content == part.content && !flush {
			return nil
		}
	}
	length := utf8.RuneCountInString(content)
	if part.id != "" && !flush && strings.HasPrefix(content, part.content) && length-part.length < s.minGrowth {
		return nil
	}

	c := s.channel
	c.typingMu.Lock()
	defer c.typingMu.Unlock()
	turnID := ""
	sid := SessionID(s.chatID)
	if s.turn != nil {
		if c.activeTurns[sid] != s.turn {
			return nil
		}
		turnID = s.turn.id
	}
	thought := kind == MessageKindThought
	end := protocol.TextMessageEndPayload{Final: flush, Usage: protocol.NewUsageMeta(s.turnUsage), ContextUsage: contextUsage(usage)}
	delta, prefix := strings.CutPrefix(content, part.content)
	live := messageFrames(turnID, id, s.modelName, delta, thought, part.id == "", !prefix, flush, end)
	snap := streamSnapshot{id: id, model: s.modelName, text: content, thought: thought, finished: flush, end: end}
	if s.turn != nil {
		replaced := false
		for i, p := range s.turn.parts {
			if p.thought == thought {
				s.turn.parts[i] = snap
				replaced = true
				break
			}
		}
		if !replaced {
			s.turn.parts = append(s.turn.parts, snap)
		}
	}
	if c.broadcastFn != nil {
		if err := c.sendFrames(s.chatID, live); err != nil {
			return err
		}
	} else {
		sent := false
		var full []protocol.StreamFrame
		for _, pc := range c.sessionConnectionsSnapshot(sid) {
			if pc.closed.Load() {
				continue
			}
			frames := live
			if !pc.caps.Streaming {
				if !flush {
					sent = true
					continue
				}
				if full == nil {
					full = snap.frames(sid, turnID)
				}
				frames = full
			}
			ok := true
			for _, f := range frames {
				f.SessionID = sid
				if pc.project(f) != nil {
					ok = false
					break
				}
			}
			sent = sent || ok
		}
		for _, f := range live {
			f.SessionID = sid
			c.notifyActivity(f)
		}
		if !sent && s.turn == nil {
			return channels.ErrSendFailed
		}
	}
	*part = streamPart{id: id, content: content, length: length, sentAt: now}
	return nil
}

func (c *PicoChannel) sendFrames(chatID string, frames []protocol.StreamFrame) error {
	for _, f := range frames {
		if err := c.broadcast(chatID, f); err != nil {
			return err
		}
	}
	return nil
}

func messageFrames(turn, id, model, delta string, thought, start, snapshot, finish bool, end protocol.TextMessageEndPayload) (frames []protocol.StreamFrame) {
	add := func(kind string, p any) { frames = append(frames, protocol.MustStreamFrame(kind, "", turn, p)) }
	if thought {
		life := protocol.ReasoningLifecyclePayload{MessageID: id}
		if start {
			add(protocol.EventReasoningStart, life)
			add(protocol.EventReasoningMessageStart, protocol.ReasoningMessageStartPayload{MessageID: id, Role: "reasoning", ModelName: model})
		}
		if delta != "" || snapshot {
			add(protocol.EventReasoningMessageContent, protocol.ReasoningMessageContentPayload{MessageID: id, Delta: delta, Snapshot: snapshot})
		}
		if finish {
			add(protocol.EventReasoningMessageEnd, protocol.ReasoningMessageEndPayload{MessageID: id, State: "done"})
			add(protocol.EventReasoningEnd, life)
		}
		return
	}
	if start {
		add(protocol.EventTextMessageStart, protocol.TextMessageStartPayload{MessageID: id, Role: "assistant", ModelName: model})
	}
	if delta != "" || snapshot {
		add(protocol.EventTextMessageContent, protocol.TextMessageContentPayload{MessageID: id, Delta: delta, Snapshot: snapshot})
	}
	if finish {
		end.MessageID = id
		end.ModelName = model
		add(protocol.EventTextMessageEnd, end)
	}
	return
}

func (c *PicoChannel) ModelStep(chatID, turnID string, iteration int, started bool) {
	event := protocol.EventStepStarted
	if !started {
		event = protocol.EventStepFinished
	}
	_ = c.broadcast(chatID, protocol.MustStreamFrame(event, SessionID(chatID), turnID, protocol.StepPayload{StepName: "model", Iteration: iteration}))
}

func (c *PicoChannel) SteeringInjected(chatID, turnID string, initial, count, length int, ids []string) {
	_ = c.broadcast(chatID, custom(turnID, protocol.CustomSteeringInjected, protocol.SteeringInjected{
		TurnID:          turnID,
		InitialCount:    initial,
		Count:           count,
		TotalContentLen: length,
		MessageIDs:      ids,
	}))
}
