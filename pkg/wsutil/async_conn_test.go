package wsutil

import (
	"bytes"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestSlowConsumerDoesNotBlockAnotherConnection(t *testing.T) {
	connected := make(chan *AsyncConn, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		raw, err := upgrader.Upgrade(w, r, nil)
		if err == nil {
			connected <- NewAsync(New(raw), 2, time.Minute, 2*time.Minute)
		}
	}))
	defer server.Close()
	dial := func() (*websocket.Conn, *AsyncConn) {
		t.Helper()
		reader, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
		if res != nil {
			_ = res.Body.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		writer := <-connected
		t.Cleanup(writer.Close)
		t.Cleanup(func() { _ = reader.Close() })
		return reader, writer
	}
	_, slow := dial()
	fastReader, fast := dial()
	large := bytes.Repeat([]byte("a"), 8<<20)
	closed := make(chan bool, 1)
	go func() {
		for range 16 {
			if slow.Send(large) != nil {
				closed <- true
				return
			}
		}
		closed <- false
	}()
	select {
	case kicked := <-closed:
		if !kicked {
			t.Fatal("the slow client was not disconnected when its queue filled")
		}
	case <-time.After(time.Second):
		t.Fatal("enqueue waited for the socket")
	}
	if err := fast.Send([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	_ = fastReader.SetReadDeadline(time.Now().Add(time.Second))
	_, frame, err := fastReader.ReadMessage()
	if err != nil || string(frame) != "ok" {
		t.Fatalf("other client received %q, %v", frame, err)
	}
}

func TestPingPongReadTimeout(t *testing.T) {
	const readTimeout = 200 * time.Millisecond
	disconnected := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		raw, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			disconnected <- err
			return
		}
		conn := NewAsync(New(raw), 4, 20*time.Millisecond, readTimeout)
		defer conn.Close()
		_, _, err = raw.ReadMessage()
		disconnected <- err
	}))
	defer server.Close()
	raw, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if res != nil {
		_ = res.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	defaultPing := raw.PingHandler()
	started := time.Now()
	pongStopped := make(chan struct{})
	var stopped bool
	raw.SetPingHandler(func(data string) error {
		if time.Since(started) < 2*readTimeout {
			return defaultPing(data)
		}
		if !stopped {
			stopped = true
			close(pongStopped)
		}
		return nil
	})
	go func() { _, _, _ = raw.ReadMessage() }()
	select {
	case err := <-disconnected:
		t.Fatalf("disconnected while the client still answered pings: %v", err)
	case <-pongStopped:
	case <-time.After(3 * time.Second):
		t.Fatal("the client did not receive pings")
	}
	select {
	case err := <-disconnected:
		if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
			t.Fatalf("wanted a read timeout, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the idle client remained connected")
	}
}

func TestSlowConsumerReceivesPolicyClose(t *testing.T) {
	kicked := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		raw, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			kicked <- err
			return
		}
		// Fill a queue whose writer has not yet been scheduled.
		conn := &AsyncConn{conn: New(raw), send: make(chan frame, 1), done: make(chan struct{})}
		if err := conn.Send([]byte("queued")); err != nil {
			kicked <- err
			return
		}
		kicked <- conn.Send([]byte("overflow"))
	}))
	defer server.Close()
	raw, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if res != nil {
		_ = res.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	select {
	case err = <-kicked:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("queue overflow returned %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("queue overflow blocked")
	}
	_ = raw.SetReadDeadline(time.Now().Add(time.Second))
	_, _, err = raw.ReadMessage()
	if closeErr, ok := err.(*websocket.CloseError); !ok || closeErr.Code != websocket.ClosePolicyViolation ||
		closeErr.Text != "slow consumer" {
		t.Fatalf("wanted slow consumer policy close, got %v", err)
	}
}
