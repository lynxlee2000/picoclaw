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

// AsyncConn queues writes to a shared WebSocket transport. The caller owns its read loop.
type AsyncConn struct {
	conn *Conn
	send chan frame
	done chan struct{}
	once sync.Once
}

// NewAsync starts a single writer for data and heartbeats. It sends first before
// draining the queue, using the write timeout configured on conn.
func NewAsync(conn *Conn, queue int, ping, readTimeout time.Duration, first ...[]byte) *AsyncConn {
	c := &AsyncConn{conn: conn, send: make(chan frame, queue), done: make(chan struct{})}
	_ = conn.SetReadDeadline(time.Now().Add(readTimeout))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(readTimeout)) })
	conn.SetPingHandler(func(data string) error {
		if err := conn.SetReadDeadline(time.Now().Add(readTimeout)); err != nil {
			return err
		}
		return c.enqueue(frame{websocket.PongMessage, []byte(data)})
	})
	go c.writeLoop(ping, first)
	return c
}

func (c *AsyncConn) Close() {
	c.once.Do(func() {
		close(c.done)
		_ = c.conn.Close()
	})
}

// CloseWithCode marks the connection closed and attempts a bounded close handshake.
func (c *AsyncConn) CloseWithCode(code int, reason string) {
	c.once.Do(func() {
		close(c.done)
		go func() {
			defer c.conn.Close()
			// WriteControl serializes with the data writer and bounds the wait
			// for both the write lock and the socket.
			_ = c.conn.WriteControl(
				websocket.CloseMessage,
				websocket.FormatCloseMessage(code, reason),
				time.Now().Add(500*time.Millisecond),
			)
		}()
	})
}

// Send queues immutable JSON bytes without waiting on the socket.
func (c *AsyncConn) Send(data []byte) error { return c.enqueue(frame{websocket.TextMessage, data}) }

func (c *AsyncConn) SendJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.Send(data)
}

func (c *AsyncConn) enqueue(f frame) error {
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

func (c *AsyncConn) write(f frame) error {
	select {
	case <-c.done:
		return net.ErrClosed
	default:
	}
	return c.conn.WriteMessage(f.kind, f.data)
}

func (c *AsyncConn) writeLoop(interval time.Duration, first [][]byte) {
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
