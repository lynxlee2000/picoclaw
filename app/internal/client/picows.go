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

var chatHandshakeTimeout = 10 * time.Second

var ErrChatFrameTooLarge = errors.New("message exceeds the Gateway's 24 MiB frame limit")

// PreparedChatRequest holds the original ID and wire bytes across reconnects.
type PreparedChatRequest struct {
	surfaceID string // Only actions have an owning A2UI surface.
	id        string
	data      []byte
	held      bool // accepted locally while the previous turn's HTTP stop is pending
}

// ChatRequest controls a single message. A nil Stream requests streaming,
// the default for interactive chat. No preference is stored on the socket.
type ChatRequest struct {
	Content       string
	Attachments   []protocol.Attachment
	Stream        *bool
	ModelID       string
	ThinkingLevel string
}

type ChatStream struct {
	threadID string
	loop     *socketLoop
	mu       sync.Mutex
	conn     *wsutil.AsyncConn
	pending  []PreparedChatRequest
}

func (c *GatewayClient) Chat(ctx context.Context, session string, receive func(protocol.StreamFrame), status func(error), pending ...PreparedChatRequest) *ChatStream {
	stream := &ChatStream{threadID: session, loop: newSocketLoop(ctx), pending: pending}
	route := withQuery("/pico/ws", url.Values{"session_id": {session}})
	go stream.loop.run(func(ctx context.Context) bool {
		raw, err := c.dial(ctx, route)
		if err != nil {
			reportSocketStatus(ctx, status, err)
			return false
		}
		raw.SetReadLimit(protocol.MaxStreamFrameBytes)
		stopHandshake := context.AfterFunc(ctx, func() { _ = raw.Close() })
		hello := protocol.MustStreamFrame(protocol.FrameClientHello, session, "", protocol.ClientHelloPayload{
			ProtocolVersion: protocol.StreamProtocolVersion,
			Capabilities:    protocol.NativeClientCapabilities(),
		})
		handshakeDeadline := time.Now().Add(chatHandshakeTimeout)
		_ = raw.SetWriteDeadline(handshakeDeadline)
		_ = raw.SetReadDeadline(handshakeDeadline)
		var reply protocol.StreamFrame
		if err = raw.WriteJSON(hello); err == nil {
			err = raw.ReadJSON(&reply)
		}
		stopHandshake()
		welcome, decodeErr := protocol.DecodePayload[protocol.ServerHelloPayload](reply)
		if err != nil || decodeErr != nil || reply.Type != protocol.FrameServerHello || welcome.ProtocolVersion != protocol.StreamProtocolVersion {
			_ = raw.Close()
			if err == nil {
				err = errors.New("invalid chat handshake")
			}
			reportSocketStatus(ctx, status, err)
			return false
		}
		_ = raw.SetWriteDeadline(time.Time{})
		conn, cleanup := prepareSocket(ctx, raw, 64, protocol.MaxStreamFrameBytes)
		defer cleanup()
		stream.mu.Lock()
		stream.conn = conn
		if ids := welcome.ActiveSurfaceIDs; ids != nil {
			stream.pending = slices.DeleteFunc(stream.pending, func(f PreparedChatRequest) bool { return f.surfaceID != "" && !slices.Contains(*ids, f.surfaceID) })
		}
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
		// Publish the manifest before history refresh or activity replay.
		if receive != nil && ctx.Err() == nil && welcome.ActiveSurfaceIDs != nil {
			receive(reply)
		}
		reportSocketStatus(ctx, status, nil)
		for ctx.Err() == nil {
			var frame protocol.StreamFrame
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
			case protocol.EventRunStarted, protocol.EventRunError, protocol.EventTextMessageEnd:
				// A command's reply may arrive before its transport ACK.
				stream.clear(frame.TurnID)
			case protocol.EventRunFinished:
				p, _ := protocol.DecodePayload[protocol.RunFinishedPayload](frame)
				stream.clear(frame.TurnID)
				for _, id := range p.CancelledInputIDs {
					stream.clear(id)
				}
			case protocol.FrameInputCancelled:
				p, _ := protocol.DecodePayload[protocol.InputCancelledPayload](frame)
				for _, id := range p.CancelledInputIDs {
					stream.clear(id)
				}
			case protocol.FrameInputAck:
				p, _ := protocol.DecodePayload[protocol.InputAckPayload](frame)
				stream.clear(p.ClientMessageID)
			case protocol.FrameInputRejected:
				p, _ := protocol.DecodePayload[protocol.InputRejectedPayload](frame)
				stream.clear(p.RequestID)
			case protocol.FrameInteractionDone:
				p, _ := protocol.DecodePayload[protocol.InteractionDonePayload](frame)
				stream.clear(p.RequestID)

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

type Action struct {
	RequestID   string         `json:"-"`
	SurfaceID   string         `json:"surfaceId"`
	Source      string         `json:"sourceComponentId"`
	CatalogID   string         `json:"catalogId,omitempty"`
	Name        string         `json:"name"`
	UserMessage string         `json:"userMessage,omitempty"`
	Timestamp   string         `json:"timestamp"`
	Context     map[string]any `json:"context"`
	Revision    string         `json:"-"`
	MCP         bool           `json:"-"`
}

func PrepareAction(msg Action) (PreparedChatRequest, error) {
	id := msg.RequestID
	if id == "" {
		id = rand.Text()
	}
	if msg.SurfaceID == "" || msg.Revision == "" || msg.Source == "" || msg.Name == "" {
		return PreparedChatRequest{}, errors.New("incomplete action")
	}
	msg.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	if msg.Context == nil {
		msg.Context = map[string]any{}
	}
	data, err := json.Marshal(map[string]any{"version": "1.0", "action": msg})
	if err != nil {
		return PreparedChatRequest{}, err
	}
	if len(data) > a2ui.MaxMessageBytes {
		return PreparedChatRequest{}, ErrChatFrameTooLarge
	}
	f, err := protocol.NewStreamFrame(protocol.FrameInteractionSubmit, "", "", protocol.InteractionSubmitPayload{ClientMessageID: id, Kind: "a2ui", Revision: msg.Revision, Event: data})
	if err != nil {
		return PreparedChatRequest{}, err
	}
	f.ID = id
	request, err := prepareFrame(f)
	request.surfaceID = msg.SurfaceID
	return request, err
}

func (s *ChatStream) PrepareChatRequest(req ChatRequest) (PreparedChatRequest, error) {
	id := "msg-" + rand.Text()
	run, err := protocol.NewRunInput(
		s.threadID,
		id,
		protocol.UserInput{
			ClientMessageID: id,
			Content:         req.Content,
			Attachments:     req.Attachments,
			Stream:          req.Stream,
			ModelID:         req.ModelID,
			ThinkingLevel:   req.ThinkingLevel,
		},
	)
	if err != nil {
		return PreparedChatRequest{}, err
	}
	return prepareFrame(run.Frame())
}

func prepareFrame(frame protocol.StreamFrame) (PreparedChatRequest, error) {
	data, err := json.Marshal(frame)
	if err != nil {
		return PreparedChatRequest{}, err
	}
	if len(data) > protocol.MaxStreamFrameBytes {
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
