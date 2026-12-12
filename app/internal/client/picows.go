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

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/wsutil"
)

const (
	maxPendingMessages = 32
	maxChatFrameBytes  = 24 << 20
)

type pendingMessage struct {
	id   string
	data []byte
}

type ChatStream struct {
	loop    *socketLoop
	mu      sync.Mutex
	conn    *wsutil.AsyncConn
	pending []pendingMessage
}

func (c *GatewayClient) Chat(ctx context.Context, session string, receive func(protocol.PicoFrame), status func(error)) *ChatStream {
	stream := &ChatStream{loop: newSocketLoop(ctx)}
	route := withQuery("/pico/ws", url.Values{"session_id": {session}})
	go stream.loop.run(func(ctx context.Context) bool {
		raw, err := c.dial(ctx, route)
		if err != nil {
			reportSocketStatus(ctx, status, err)
			return false
		}
		conn, cleanup := prepareSocket(ctx, raw, 64, maxChatFrameBytes)
		defer cleanup()
		stream.mu.Lock()
		stream.conn = conn
		for _, frame := range stream.pending {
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
			var frame protocol.PicoFrame
			if err := raw.ReadJSON(&frame); err != nil {
				reportSocketStatus(ctx, status, err)
				break
			}
			if ctx.Err() != nil {
				break
			}
			_ = raw.SetReadDeadline(time.Now().Add(readTimeout))
			switch frame.Type {
			case "message.ack":
				id, _ := frame.Payload["client_msg_id"].(string)
				if id == "" {
					id = frame.ID
				}
				stream.clear(id)
			case "error":
				id, _ := frame.Payload["request_id"].(string)
				stream.clear(id)
			}
			if receive != nil {
				receive(frame)
			}
		}
		return true
	})
	return stream
}

func (s *ChatStream) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loop.stop()
	s.pending = nil
}

func (s *ChatStream) Reconnect() { s.loop.reconnect() }

func (s *ChatStream) Send(text string, attachments ...protocol.Attachment) (string, error) {
	if s.loop.ctx.Err() != nil {
		return "", net.ErrClosed
	}
	id := rand.Text()
	frame := protocol.PicoFrame{Type: "message.send", ID: id, Payload: map[string]any{"content": text, "client_msg_id": id}}
	if len(attachments) != 0 {
		frame.Payload["attachments"] = attachments
	}
	data, err := json.Marshal(frame)
	if err != nil {
		return "", err
	}
	if len(data) > maxChatFrameBytes {
		return "", errors.New("message exceeds the Gateway's 24 MiB frame limit")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loop.ctx.Err() != nil {
		return "", net.ErrClosed
	}
	if len(s.pending) >= maxPendingMessages {
		return "", errors.New("too many messages waiting for the Gateway")
	}
	s.pending = append(s.pending, pendingMessage{id: id, data: data})
	if s.conn != nil {
		// A failed write closes the connection. The next attempt replays the queue.
		_ = s.conn.Send(data)
	}
	return id, nil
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
