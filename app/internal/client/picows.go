package client

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/wsutil"
)

const maxPendingMessages = 32

var ErrChatFrameTooLarge = errors.New("message exceeds the Gateway's 24 MiB frame limit")

// PreparedChatRequest holds the original ID and wire bytes across reconnects.
type PreparedChatRequest struct {
	id   string
	data []byte
	held bool // accepted locally while the previous turn's HTTP stop is pending
}

// ChatRequest controls a single message. A nil Stream requests streaming,
// the default for interactive chat. No preference is stored on the socket.
type ChatRequest struct {
	Content     string
	Attachments []protocol.Attachment
	Stream      *bool
}

type ChatStream struct {
	loop    *socketLoop
	mu      sync.Mutex
	conn    *wsutil.AsyncConn
	pending []PreparedChatRequest
}

func (c *GatewayClient) Chat(ctx context.Context, session string, receive func(protocol.PicoEvent), status func(error), pending ...PreparedChatRequest) *ChatStream {
	stream := &ChatStream{loop: newSocketLoop(ctx), pending: pending}
	route := withQuery("/pico/ws", url.Values{"session_id": {session}, protocol.PayloadKeyA2UI: {"1"}})
	go stream.loop.run(func(ctx context.Context) bool {
		raw, err := c.dial(ctx, route)
		if err != nil {
			reportSocketStatus(ctx, status, err)
			return false
		}
		conn, cleanup := prepareSocket(ctx, raw, 64, protocol.MaxPicoFrameBytes)
		defer cleanup()
		stream.mu.Lock()
		stream.conn = conn
		for _, frame := range stream.pending {
			if frame.held {
				continue
			}
			if conn.Send(frame.data) != nil {
				break
			}
		}
		stream.mu.Unlock()
		defer func() {
			stream.mu.Lock()
			stream.conn = nil
			stream.mu.Unlock()
		}()
		reportSocketStatus(ctx, status, nil)
		for ctx.Err() == nil {
			var frame protocol.PicoEvent
			if err := raw.ReadJSON(&frame); err != nil {
				reportSocketStatus(ctx, status, err)
				break
			}
			if ctx.Err() != nil {
				break
			}
			_ = raw.SetReadDeadline(time.Now().Add(readTimeout))
			if receive != nil {
				receive(frame)
			}
			switch frame.Type {
			case protocol.TypeTypingStart, protocol.TypeTypingStop:
				// Execution can overtake the ACK. Never put an input whose
				// turn already exists back on the wire on reconnect.
				stream.clear(frame.Payload.TurnID)
				fallthrough
			case protocol.TypeMessageCancelled:
				for _, id := range frame.Payload.CancelledInputIDs {
					stream.clear(id)
				}
			case protocol.TypeMessageCreate, protocol.TypeMessageUpdate, protocol.TypeMediaCreate:
				if frame.Payload.Complete() {
					stream.clear(frame.Payload.TurnID)
				}
			case protocol.TypeMessageAck:
				id := frame.Payload.ClientMessageID
				if id == "" {
					id = frame.ID
				}
				stream.clear(id)
			case protocol.TypeError, protocol.TypeA2UIActionDone:
				stream.clear(frame.Payload.RequestID)
			}
		}
		return true
	})
	return stream
}

// Close transfers unacknowledged requests to a replacement stream, if any.
func (s *ChatStream) Close() []PreparedChatRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loop.stop()
	pending := s.pending
	s.pending = nil
	return pending
}

func (s *ChatStream) Reconnect() { s.loop.reconnect() }

func (s *ChatStream) Connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn != nil
}

func PrepareA2UIAction(msg a2ui.ClientMessage) (PreparedChatRequest, error) {
	id := rand.Text()
	frame := protocol.PicoFrame{
		Type: protocol.TypeA2UIAction,
		ID:   id,
		Payload: map[string]any{
			protocol.PayloadKeyClientMsgID: id,
			protocol.PayloadKeyA2UI:        msg,
			protocol.PayloadKeyStream:      true,
		},
	}
	return prepareFrame(frame)
}

func PrepareChatRequest(req ChatRequest) (PreparedChatRequest, error) {
	id := "msg-" + rand.Text()
	frame := protocol.PicoFrame{Type: protocol.TypeMessageSend, ID: id, Payload: map[string]any{
		protocol.PayloadKeyContent:     req.Content,
		protocol.PayloadKeyClientMsgID: id,
		protocol.PayloadKeyStream:      req.Stream == nil || *req.Stream,
	}}
	if len(req.Attachments) != 0 {
		frame.Payload["attachments"] = req.Attachments
	}
	return prepareFrame(frame)
}

func prepareFrame(frame protocol.PicoFrame) (PreparedChatRequest, error) {
	data, err := json.Marshal(frame)
	if err != nil {
		return PreparedChatRequest{}, err
	}
	if len(data) > protocol.MaxPicoFrameBytes {
		return PreparedChatRequest{}, ErrChatFrameTooLarge
	}
	return PreparedChatRequest{id: frame.ID, data: data}, nil
}

// Enqueue keeps held sends in the same bounded queue as ordinary sends.
// They retain their ID and order through a socket replacement.
func (s *ChatStream) Enqueue(message PreparedChatRequest, hold bool) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loop.ctx.Err() != nil {
		return "", net.ErrClosed
	}
	if len(s.pending) >= maxPendingMessages {
		return "", errors.New("too many messages waiting for the Gateway")
	}
	message.held = hold
	s.pending = append(s.pending, message)
	if !hold && s.conn != nil {
		// A failed write closes the connection. The next attempt replays the queue.
		_ = s.conn.Send(message.data)
	}
	return message.id, nil
}

// ReleaseHeld runs after the HTTP stop is resolved. On failure, keep the
// drafts in the conversation for explicit retry, off the socket replay list.
func (s *ChatStream) ReleaseHeld(send bool) (unsent []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.pending {
		msg := &s.pending[i]
		if !msg.held {
			continue
		}
		if !send {
			unsent = append(unsent, msg.id)
			continue
		}
		msg.held = false
		if s.conn != nil {
			_ = s.conn.Send(msg.data)
		}
	}
	if len(unsent) > 0 {
		s.pending = slices.DeleteFunc(s.pending, func(m PreparedChatRequest) bool { return m.held })
	}
	return unsent
}

func (s *ChatStream) clear(id string) {
	if id == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, frame := range s.pending {
		if frame.id == id {
			s.pending = slices.Delete(s.pending, i, i+1)
			return
		}
	}
}
