package client

import (
	"context"
	"math/rand/v2"
	"net"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/wsutil"
)

const (
	pingInterval = 15 * time.Second
	readTimeout  = 35 * time.Second
	minBackoff   = 500 * time.Millisecond
	maxBackoff   = 15 * time.Second
)

// socketLoop owns the lifetime of the stream and cancels individual attempts
// so a manual reconnect interrupts both the handshake and the read loop.
type socketLoop struct {
	ctx    context.Context
	stop   context.CancelFunc
	wake   chan struct{}
	mu     sync.Mutex
	cancel context.CancelFunc
}

func newSocketLoop(ctx context.Context) *socketLoop {
	ctx, stop := context.WithCancel(ctx)
	return &socketLoop{ctx: ctx, stop: stop, wake: make(chan struct{}, 1)}
}

func (l *socketLoop) reconnect() {
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
	if l.cancel != nil {
		l.cancel()
	}
}

func (l *socketLoop) run(attempt func(context.Context) bool) {
	backoff := minBackoff
	for l.ctx.Err() == nil {
		l.mu.Lock()
		select {
		case <-l.wake:
			backoff = minBackoff
		default:
		}
		ctx, cancel := context.WithCancel(l.ctx)
		l.cancel = cancel
		l.mu.Unlock()

		connected := attempt(ctx)
		interrupted := ctx.Err() != nil
		cancel()
		if interrupted {
			continue
		}
		if connected {
			backoff = minBackoff
		}
		low := max(minBackoff, backoff-backoff/4)
		high := min(maxBackoff, backoff+backoff/4)
		delay := low + time.Duration(rand.Int64N(int64(high-low)))
		timer := time.NewTimer(delay)
		select {
		case <-l.ctx.Done():
			timer.Stop()
			return
		case <-l.wake:
			timer.Stop()
			backoff = minBackoff
		case <-timer.C:
			backoff = min(backoff*2, maxBackoff)
		}
	}
}

func prepareSocket(ctx context.Context, raw *websocket.Conn, queue int, maxBytes int64) (*wsutil.AsyncConn, func()) {
	raw.SetReadLimit(maxBytes)
	conn := wsutil.NewAsync(wsutil.New(raw), queue, pingInterval, readTimeout)
	stop := context.AfterFunc(ctx, conn.Close)
	return conn, func() { stop(); conn.Close() }
}

func reportSocketStatus(ctx context.Context, status func(error), err error) {
	if ctx.Err() == nil && status != nil {
		status(err)
	}
}

type EventStream struct {
	loop *socketLoop
	mu   sync.Mutex
	conn *wsutil.AsyncConn
	// nil means no subscription has been sent yet.
	kinds []string
}

// Events opens a reconnecting stream. receive gets the hello, event, and resync
// frames. The optional resync handler also gets the server's new cursor.
func (c *GatewayClient) Events(ctx context.Context, receive func(protocol.EventFrame), status func(error), resync ...func(protocol.EventFrame)) *EventStream {
	stream := &EventStream{loop: newSocketLoop(ctx)}
	var last uint64
	var epoch string
	go stream.loop.run(func(ctx context.Context) bool {
		q := url.Values{"last_seq": {strconv.FormatUint(last, 10)}, "epoch": {epoch}}
		raw, err := c.dial(ctx, withQuery("/v1/events", q))
		if err != nil {
			reportSocketStatus(ctx, status, err)
			return false
		}
		conn, cleanup := prepareSocket(ctx, raw, 32, 2<<20)
		defer cleanup()
		stream.mu.Lock()
		stream.conn = conn
		if stream.kinds != nil {
			_ = stream.sendSubscription(conn)
		}
		stream.mu.Unlock()
		defer func() {
			stream.mu.Lock()
			stream.conn = nil
			stream.mu.Unlock()
		}()
		reportSocketStatus(ctx, status, nil)
		connected := false
		for ctx.Err() == nil {
			var frame protocol.EventFrame
			if err := raw.ReadJSON(&frame); err != nil {
				reportSocketStatus(ctx, status, err)
				break
			}
			if ctx.Err() != nil {
				break
			}
			_ = raw.SetReadDeadline(time.Now().Add(readTimeout))
			switch frame.Type {
			case "hello":
				connected = true
				if epoch == "" || (epoch == frame.Epoch && last == 0) {
					last, epoch = frame.CurrentSeq, frame.Epoch
				}
			case "resync_required":
				last, epoch = frame.CurrentSeq, frame.Epoch
				for _, handler := range resync {
					if handler != nil {
						handler(frame)
					}
				}
			case "event":
				if frame.Seq != 0 {
					if frame.Seq <= last {
						continue
					}
					last = frame.Seq
				}
			}
			if receive != nil {
				receive(frame)
			}
		}
		return connected
	})
	return stream
}

func (s *EventStream) Reconnect() { s.loop.reconnect() }

func (s *EventStream) Connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn != nil
}

func (s *EventStream) Close() { s.loop.stop() }

func (s *EventStream) Subscribe(kinds []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loop.ctx.Err() != nil {
		return net.ErrClosed
	}
	s.kinds = append([]string{}, kinds...)
	if s.conn != nil {
		return s.sendSubscription(s.conn)
	}
	return nil
}

func (s *EventStream) sendSubscription(conn *wsutil.AsyncConn) error {
	return conn.SendJSON(protocol.EventFrame{Type: "subscribe", Kinds: slices.Clone(s.kinds)})
}
