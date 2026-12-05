package wsutil

import (
	"encoding/json"
	"net"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type frame struct {
	kind int
	data []byte
}

// Conn owns all data writes to a WebSocket. The caller owns its read loop.
type Conn struct {
	raw          *websocket.Conn
	send         chan frame
	done         chan struct{}
	once         sync.Once
	writeTimeout time.Duration
}

func New(raw *websocket.Conn, queue int, ping, readTimeout time.Duration, first ...[]byte) *Conn {
	return NewWithDeadline(raw, queue, ping, readTimeout, 10*time.Second, first...)
}

func NewWithDeadline(raw *websocket.Conn, queue int, ping, readTimeout, writeTimeout time.Duration, first ...[]byte) *Conn {
	c := &Conn{raw: raw, send: make(chan frame, queue), done: make(chan struct{}), writeTimeout: writeTimeout}
	_ = raw.SetReadDeadline(time.Now().Add(readTimeout))
	raw.SetPongHandler(func(string) error { return raw.SetReadDeadline(time.Now().Add(readTimeout)) })
	raw.SetPingHandler(func(data string) error {
		if err := raw.SetReadDeadline(time.Now().Add(readTimeout)); err != nil {
			return err
		}
		return c.enqueue(frame{websocket.PongMessage, []byte(data)})
	})
	go c.writeLoop(ping, first)
	return c
}

func (c *Conn) Close() {
	c.once.Do(func() {
		close(c.done)
		_ = c.raw.Close()
	})
}

// CloseWithCode marks the connection closed and attempts a bounded close handshake.
func (c *Conn) CloseWithCode(code int, reason string) {
	c.once.Do(func() {
		close(c.done)
		go func() {
			defer c.raw.Close()
			// WriteControl serializes with the data writer and bounds the wait
			// for both the write lock and the socket.
			_ = c.raw.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(500*time.Millisecond))
		}()
	})
}

// Send queues immutable JSON bytes without waiting on the socket.
func (c *Conn) Send(data []byte) error { return c.enqueue(frame{websocket.TextMessage, data}) }

func (c *Conn) SendJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.Send(data)
}

func (c *Conn) enqueue(f frame) error {
	select {
	case <-c.done:
		return net.ErrClosed
	default:
	}
	select {
	case <-c.done:
		return net.ErrClosed
	case c.send <- f:
		return nil
	default:
		c.CloseWithCode(websocket.ClosePolicyViolation, "slow consumer")
		return net.ErrClosed
	}
}

func (c *Conn) write(f frame) error {
	select {
	case <-c.done:
		return net.ErrClosed
	default:
	}
	_ = c.raw.SetWriteDeadline(time.Now().Add(c.writeTimeout))
	return c.raw.WriteMessage(f.kind, f.data)
}

func (c *Conn) writeLoop(interval time.Duration, first [][]byte) {
	defer c.Close()
	for _, data := range first {
		if c.write(frame{websocket.TextMessage, data}) != nil {
			return
		}
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		var f frame
		select {
		case <-c.done:
			return
		case f = <-c.send:
		case <-ticker.C:
			f.kind = websocket.PingMessage
		}
		if c.write(f) != nil {
			return
		}
	}
}
