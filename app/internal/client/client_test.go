package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/app/internal/teststream"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func newClient(t *testing.T, endpoint string) *GatewayClient {
	t.Helper()
	c, err := New(endpoint, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func waitFor[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case item := <-ch:
		return item
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for server")
		var zero T
		return zero
	}
}

func TestAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(protocol.APIErrorBody{Error: "bad_gateway_config", Message: "Model name is required."})
	}))
	defer srv.Close()
	_, err := newClient(t, srv.URL).Info(t.Context())
	var api *APIError
	if !errors.As(err, &api) || api.Status != 400 || api.Code != "bad_gateway_config" ||
		api.Message != "Model name is required." || !strings.Contains(err.Error(), api.Message) {
		t.Fatalf("unexpected API error %#v", err)
	}
}

func TestRedirectPolicy(t *testing.T) {
	var hops atomic.Int32
	var sameHostAuth, otherHostAuth, returnAuth atomic.Value
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHostAuth.Store(r.Header.Get("Authorization"))
		http.Redirect(w, r, r.URL.Query().Get("back"), http.StatusFound)
	}))
	defer foreign.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/info":
			http.Redirect(w, r, "/same", http.StatusFound)
		case "/same":
			sameHostAuth.Store(r.Header.Get("Authorization"))
			http.Redirect(w, r, foreign.URL+"?back="+url.QueryEscape("http://"+r.Host+"/end"), http.StatusFound)
		case "/end":
			returnAuth.Store(r.Header.Get("Authorization"))
			_, _ = w.Write([]byte(`{"gateway_id":"test"}`))
		case "/loop":
			hops.Add(1)
			http.Redirect(w, r, "/loop", http.StatusFound)
		}
	}))
	defer origin.Close()
	c := newClient(t, origin.URL)
	info, err := c.Info(t.Context())
	if err != nil || info.GatewayID != "test" {
		t.Fatalf("redirect chain failed: %+v %v", info, err)
	}
	if sameHostAuth.Load() != "Bearer test-token" || otherHostAuth.Load() != "" || returnAuth.Load() != "" {
		t.Fatalf("authorization on hops = %q, %q, %q", sameHostAuth.Load(), otherHostAuth.Load(), returnAuth.Load())
	}
	if _, err := c.Request(t.Context(), "GET", "/loop", nil, nil, ""); err == nil || hops.Load() != 4 {
		t.Fatalf("expected three redirects, got %d requests and %v", hops.Load(), err)
	}

	var downgradeHits atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downgradeHits.Add(1)
	}))
	defer plain.Close()
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL, http.StatusFound)
	}))
	defer tls.Close()
	transport := tls.Client()
	transport.CheckRedirect = checkRedirect
	res, err := transport.Get(tls.URL)
	if res != nil {
		res.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "downgrade") || downgradeHits.Load() != 0 {
		t.Fatalf("expected refused HTTPS downgrade, got %v and %d plain requests", err, downgradeHits.Load())
	}
}

func TestMediaSameOrigin(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if (r.URL.Path != "/pico/media/item" && r.URL.Path != "/proxy/pico/media/item") ||
			r.URL.Query().Get("v") != "a+b" || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("unexpected media request %s", r.URL)
		}
		_, _ = w.Write([]byte("media"))
	}))
	defer srv.Close()
	c := newClient(t, srv.URL)
	for _, route := range []string{"/pico/media/item?v=a%2Bb", srv.URL + "/pico/media/item?v=a%2Bb"} {
		body, err := c.Media(t.Context(), route)
		if err != nil || string(body) != "media" {
			t.Fatalf("Media(%s) = %q, %v", route, body, err)
		}
	}
	for _, route := range []string{
		"https://example.invalid/pico/media/item", "//localhost/pico/media/item", "/pico/media/a%2Fb", "/pico/media/%2e%2e",
	} {
		if _, err := c.Media(t.Context(), route); err == nil {
			t.Errorf("Media(%s) accepted an invalid route", route)
		}
	}
	if requests.Load() != 2 {
		t.Fatalf("unexpected request count %d", requests.Load())
	}
	prefixed := newClient(t, srv.URL+"/proxy")
	if body, err := prefixed.Media(t.Context(), "/pico/media/item?v=a%2Bb"); err != nil || string(body) != "media" {
		t.Fatalf("Gateway behind proxy: %q, %v", body, err)
	}
}

func TestListModelsDecodesRegistry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"model_id":"m_1","provider_id":"p_1","name":"Pico","upstream_id":"test/model","eligible":["chat"],"params":{"streaming":true}}]`))
	}))
	defer srv.Close()
	models, err := newClient(t, srv.URL).ListModels(t.Context())
	if err != nil || len(models) != 1 || models[0].ID != "m_1" || models[0].ProviderID != "p_1" || models[0].Name != "Pico" ||
		models[0].Params.Streaming == nil || !*models[0].Params.Streaming || len(models[0].Eligible) != 1 {
		t.Fatalf("unexpected models %#v, %v", models, err)
	}
}

func TestEventStreamReplayAndResync(t *testing.T) {
	type query struct{ last, epoch string }
	queries := make(chan query, 8)
	frames := make(chan protocol.EventFrame, 12)
	resync := make(chan protocol.EventFrame, 2)
	subs := make(chan []string, 4)
	var visits atomic.Int32
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/events" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		n := visits.Add(1)
		q := r.URL.Query()
		queries <- query{q.Get("last_seq"), q.Get("epoch")}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		switch n {
		case 1:
			_ = ws.WriteJSON(protocol.EventFrame{Type: "hello", Epoch: "old", CurrentSeq: 10})
			_ = ws.WriteJSON(protocol.EventFrame{Type: "event", Seq: 11})
		case 2:
			_ = ws.WriteJSON(protocol.EventFrame{Type: "hello", Epoch: "old", CurrentSeq: 12})
			_ = ws.WriteJSON(protocol.EventFrame{Type: "event", Seq: 11})
			_ = ws.WriteJSON(protocol.EventFrame{Type: "event", Seq: 12})
		case 3:
			_ = ws.WriteJSON(protocol.EventFrame{Type: "hello", Epoch: "new", CurrentSeq: 2})
			_ = ws.WriteJSON(protocol.EventFrame{Type: "resync_required", Epoch: "new", CurrentSeq: 2})
			_ = ws.WriteJSON(protocol.EventFrame{Type: "event", Seq: 3})
		}
		for {
			var f protocol.EventFrame
			if ws.ReadJSON(&f) != nil {
				return
			}
			if f.Type == "subscribe" {
				subs <- f.Kinds
			}
		}
	}))
	defer srv.Close()
	stream := newClient(t, srv.URL).Events(t.Context(), func(frame protocol.EventFrame) { frames <- frame }, nil,
		func(frame protocol.EventFrame) { resync <- frame })
	defer stream.Close()
	if got := waitFor(t, queries); got != (query{"0", ""}) {
		t.Fatalf("first query = %+v", got)
	}
	waitFor(t, frames)
	if got := waitFor(t, frames); got.Seq != 11 {
		t.Fatalf("first event = %+v", got)
	}
	if err := stream.Subscribe([]string{"cron.*"}); err != nil {
		t.Fatal(err)
	}
	if got := waitFor(t, subs); len(got) != 1 || got[0] != "cron.*" {
		t.Fatalf("subscription = %v", got)
	}

	stream.Reconnect()
	if got := waitFor(t, queries); got != (query{"11", "old"}) {
		t.Fatalf("replay query = %+v", got)
	}
	waitFor(t, frames)
	if got := waitFor(t, frames); got.Seq != 12 {
		t.Fatalf("replayed event = %+v", got)
	}
	if got := waitFor(t, subs); len(got) != 1 || got[0] != "cron.*" {
		t.Fatalf("reconnected subscription = %v", got)
	}

	stream.Reconnect()
	if got := waitFor(t, queries); got != (query{"12", "old"}) {
		t.Fatalf("resync query = %+v", got)
	}
	waitFor(t, frames)
	if got := waitFor(t, resync); got.CurrentSeq != 2 || got.Epoch != "new" {
		t.Fatalf("resync = %+v", got)
	}
	waitFor(t, frames)
	if got := waitFor(t, frames); got.Seq != 3 {
		t.Fatalf("event after resync = %+v", got)
	}

	stream.Reconnect()
	if got := waitFor(t, queries); got != (query{"3", "new"}) {
		t.Fatalf("query after resync = %+v", got)
	}
}

func TestReconnectCancelsStalledHandshake(t *testing.T) {
	visits := make(chan struct{}, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visits <- struct{}{}
		<-r.Context().Done()
	}))
	defer srv.Close()
	stream := newClient(t, srv.URL).Events(t.Context(), nil, nil)
	defer stream.Close()
	waitFor(t, visits)
	stream.Reconnect()
	waitFor(t, visits)
}

func enqueueChat(chat *ChatStream, req ChatRequest) (string, error) {
	msg, err := chat.PrepareChatRequest(req)
	if err != nil {
		return "", err
	}
	return chat.Enqueue(msg, false)
}

func TestChatStreamRetryDedup(t *testing.T) {
	received := make(chan protocol.StreamFrame, 8)
	acks := make(chan protocol.StreamFrame, 8)
	connections := make(chan int, 8)
	var visits atomic.Int32
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/pico/ws" || r.URL.Query().Get("session_id") != "session one" {
			t.Errorf("unexpected WS route %s", r.URL)
		}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		if !teststream.Welcome(ws) {
			return
		}
		n := int(visits.Add(1))
		connections <- n
		var frame protocol.StreamFrame
		for ws.ReadJSON(&frame) == nil {
			received <- frame
			if n == 1 {
				return // server accepted the message but lost the acknowledgment
			}
			if teststream.Input(frame).Content == "/stop" {
				_ = ws.WriteJSON(
					protocol.MustStreamFrame(
						protocol.EventTextMessageEnd,
						"",
						frame.ID,
						protocol.TextMessageEndPayload{MessageID: "reply:" + frame.ID},
					),
				)
				return
			}
			_ = ws.WriteJSON(protocol.MustStreamFrame(protocol.FrameInputAck, "", "", protocol.InputAckPayload{ClientMessageID: frame.ID, Deduplicated: n == 2}))
			frame = protocol.StreamFrame{}
		}
	}))
	defer srv.Close()
	chat := newClient(t, srv.URL).Chat(t.Context(), "session one", func(f protocol.StreamFrame) { acks <- f }, nil)
	defer chat.Close()
	waitFor(t, connections)
	stream := false
	id, err := enqueueChat(chat, ChatRequest{
		Content: "first", Stream: &stream,
		Attachments: []protocol.Attachment{{Filename: "one.txt", URL: "data:text/plain;base64,MQ=="}},
	})
	if err != nil {
		t.Fatal(err)
	}
	first := waitFor(t, received)
	stream = true // A retry must replay the original request, not the caller's current preference.
	chat.Reconnect()
	waitFor(t, connections)
	retry := waitFor(t, received)
	if first.ID != id || retry.ID != id || teststream.Input(retry).ClientMessageID != id || teststream.Input(retry).Content != "first" {
		t.Fatalf("retry did not preserve client ID: %+v, %+v", first, retry)
	}
	if *teststream.Input(first).Stream != false || *teststream.Input(retry).Stream != false || teststream.Input(retry).Attachments == nil {
		t.Fatalf("retry lost non-streaming mode or attachments: %+v, %+v", first, retry)
	}
	if frame := waitFor(t, acks); !teststream.Ack(frame).Deduplicated {
		t.Fatalf("missing duplicate acknowledgment: %+v", frame)
	}

	chat.Reconnect()
	waitFor(t, connections)
	newID, err := enqueueChat(chat, ChatRequest{Content: "second"})
	if err != nil {
		t.Fatal(err)
	}
	if next := waitFor(t, received); next.ID != newID || newID == id || teststream.Input(next).Stream != nil {
		t.Fatalf("wanted a fresh streaming message after reconnect: %+v", next)
	}
	waitFor(t, acks)
	stopID, err := enqueueChat(chat, ChatRequest{Content: "/stop"})
	if err != nil {
		t.Fatal(err)
	}
	if sent, reply := waitFor(t, received), waitFor(t, acks); sent.ID != stopID || reply.TurnID != stopID {
		t.Fatal("expected final command reply before ACK")
	}
	chat.Reconnect()
	waitFor(t, connections)
	last, err := enqueueChat(chat, ChatRequest{Content: "next task"})
	if err != nil {
		t.Fatal(err)
	}
	if sent := waitFor(t, received); sent.ID != last {
		t.Fatalf("replayed completed command after reconnect: %+v", sent)
	}
}

func TestChatQueueIsBoundedAndCloseIsFinal(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	chat := &ChatStream{threadID: "test", loop: newSocketLoop(ctx)}
	for i := range maxPendingMessages {
		if _, err := enqueueChat(chat, ChatRequest{Content: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := enqueueChat(chat, ChatRequest{Content: "overflow"}); err == nil {
		t.Fatal("message queue accepted an overflow")
	}
	chat.Close()
	if _, err := enqueueChat(chat, ChatRequest{Content: "after close"}); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("send after close: %v", err)
	}
}

func TestChatStreamHoldSurvivesReplacement(t *testing.T) {
	received := make(chan protocol.StreamFrame, 6)
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		if !teststream.Welcome(ws) {
			return
		}
		for {
			var frame protocol.StreamFrame
			if ws.ReadJSON(&frame) != nil {
				return
			}
			received <- frame
		}
	}))
	defer srv.Close()
	old := &ChatStream{threadID: "one", loop: newSocketLoop(t.Context())}
	var ids []string
	for _, text := range []string{"first", "second"} {
		req, err := old.PrepareChatRequest(
			ChatRequest{
				Content:     text,
				Attachments: []protocol.Attachment{{Filename: "one.txt", URL: "data:text/plain;base64,MQ=="}},
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		id, err := old.Enqueue(req, true)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	chat := newClient(t, srv.URL).Chat(t.Context(), "one", nil, nil, old.Close()...)
	defer chat.Close()
	// A control frame after connecting establishes that replay has completed.
	probe, err := enqueueChat(chat, ChatRequest{Content: "probe"})
	if err != nil {
		t.Fatal(err)
	}
	if frame := waitFor(t, received); frame.ID != probe {
		t.Fatalf("premature replay of held request %s", frame.ID)
	}
	if unsent := chat.ReleaseHeld(true); len(unsent) != 0 {
		t.Fatalf("lost requests: %v", unsent)
	}
	for _, id := range ids {
		frame := waitFor(t, received)
		if frame.ID != id || teststream.Input(frame).Attachments == nil {
			t.Fatalf("wrong queued frame: %+v", frame)
		}
	}
}

func TestMultiGatewayPool(t *testing.T) {
	var pool MultiGatewayPool
	entry := func(id string) *Entry {
		return &Entry{ID: id, Events: &EventStream{loop: newSocketLoop(t.Context())}}
	}
	a, replacement, b := entry("a"), entry("a"), entry("b")
	pool.Upsert("a", a)
	pool.Upsert("a", a)
	if a.Events.loop.ctx.Err() != nil || pool.Get("a") != a {
		t.Fatal("upserting the same entry closed it")
	}
	pool.Upsert("a", replacement)
	pool.Upsert("b", b)
	if a.Events.loop.ctx.Err() == nil || pool.Get("a") != replacement || len(pool.List()) != 2 {
		t.Fatal("replacement failed")
	}
	pool.ReconnectAll()
	waitFor(t, replacement.Events.loop.wake)
	waitFor(t, b.Events.loop.wake)
	pool.Remove("a")
	if pool.Get("a") != nil || replacement.Events.loop.ctx.Err() == nil {
		t.Fatal("remove did not close the entry")
	}
	pool.Close()
	pool.Close()
	if b.Events.loop.ctx.Err() == nil || len(pool.List()) != 0 {
		t.Fatal("pool close did not close the remaining entries")
	}
	late := entry("late")
	pool.Upsert("late", late)
	if late.Events.loop.ctx.Err() == nil || pool.Get("late") != nil {
		t.Fatal("closed pool accepted a stream")
	}
}

func TestChatStreamHandshakeTimeoutRecovers(t *testing.T) {
	prev := chatHandshakeTimeout
	chatHandshakeTimeout = 120 * time.Millisecond
	t.Cleanup(func() { chatHandshakeTimeout = prev })

	var attempts atomic.Int32
	received := make(chan protocol.StreamFrame, 2)
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		if attempts.Add(1) == 1 {
			// Read client.hello, keep sending WebSocket pings, never send server.hello.
			var hello protocol.StreamFrame
			if ws.ReadJSON(&hello) != nil {
				return
			}
			ticker := time.NewTicker(25 * time.Millisecond)
			defer ticker.Stop()
			for range ticker.C {
				if err := ws.WriteControl(websocket.PingMessage, []byte("keepalive"), time.Now().Add(time.Second)); err != nil {
					return
				}
			}
		}
		if !teststream.Welcome(ws) {
			return
		}
		var frame protocol.StreamFrame
		if ws.ReadJSON(&frame) == nil {
			received <- frame
			_ = ws.WriteJSON(protocol.MustStreamFrame(protocol.FrameInputAck, "", "", protocol.InputAckPayload{ClientMessageID: frame.ID}))
		}
	}))
	defer srv.Close()

	chat := newClient(t, srv.URL).Chat(t.Context(), "timeout-room", nil, nil)
	defer chat.Close()
	id, err := enqueueChat(chat, ChatRequest{Content: "after-timeout"})
	if err != nil {
		t.Fatal(err)
	}
	got := waitFor(t, received)
	if got.ID != id || teststream.Input(got).Content != "after-timeout" || attempts.Load() < 2 {
		t.Fatalf("expected recovery after handshake timeout: got=%+v attempts=%d", got, attempts.Load())
	}
}

func TestReconnectFiltersRetiredActions(t *testing.T) {
	incoming := make(chan protocol.StreamFrame, 3)
	welcome := make(chan protocol.StreamFrame, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		ws, e := upgrader.Upgrade(w, r, nil)
		if e != nil {
			return
		}
		defer ws.Close()
		var f protocol.StreamFrame
		if ws.ReadJSON(&f) != nil {
			return
		}
		ids := []string{"alive"}
		if ws.WriteJSON(protocol.MustStreamFrame(protocol.FrameServerHello, "chat", "", protocol.ServerHelloPayload{ProtocolVersion: protocol.StreamProtocolVersion, ActiveSurfaceIDs: &ids})) != nil {
			return
		}
		for {
			var row protocol.StreamFrame
			if ws.ReadJSON(&row) != nil {
				return
			}
			incoming <- row
		}
	}))
	defer server.Close()
	var pending []PreparedChatRequest
	for _, id := range []string{"retired", "alive"} {
		req, e := PrepareAction(Action{SurfaceID: id, Revision: "v1", Name: "select", Source: "submit", RequestID: id})
		if e != nil {
			t.Fatal(e)
		}
		pending = append(pending, req)
	}
	stream := newClient(t, server.URL).Chat(t.Context(), "chat", func(f protocol.StreamFrame) { welcome <- f }, nil, pending...)
	defer stream.Close()
	hello, e := protocol.DecodePayload[protocol.ServerHelloPayload](waitFor(t, welcome))
	if e != nil || hello.ActiveSurfaceIDs == nil || len(*hello.ActiveSurfaceIDs) != 1 || (*hello.ActiveSurfaceIDs)[0] != "alive" {
		t.Fatal(hello, e)
	}
	probe, e := enqueueChat(stream, ChatRequest{Content: "probe"})
	if e != nil {
		t.Fatal(e)
	}
	if first, second := waitFor(t, incoming), waitFor(t, incoming); first.ID != "alive" || second.ID != probe {
		t.Fatal(first, second)
	}
}

func TestRequestEnforcesResponseSizeLimit(t *testing.T) {
	prev := maxControlResponseBytes
	maxControlResponseBytes = 128
	t.Cleanup(func() { maxControlResponseBytes = prev })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/small":
			_, _ = w.Write([]byte(`{"gateway_id":"ok"}`))
		case "/v1/large":
			_, _ = w.Write([]byte(`{"gateway_id":"` + strings.Repeat("x", 256) + `"}`))
		}
	}))
	defer srv.Close()

	c := newClient(t, srv.URL)
	var out protocol.GatewayInfo
	if _, err := c.Request(t.Context(), http.MethodGet, "/v1/small", nil, &out, ""); err != nil || out.GatewayID != "ok" {
		t.Fatalf("small response failed: %+v %v", out, err)
	}
	if _, err := c.Request(t.Context(), http.MethodGet, "/v1/large", nil, &out, ""); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("expected size limit error, got %v", err)
	}
}

func TestChatModelStateCancelsSiblingsAndRecordsWarnings(t *testing.T) {
	t.Run("core failure cancels sibling requests", func(t *testing.T) {
		canceled := make(chan string, 8)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/providers":
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"boom"}`))
			case "/v1/models", "/v1/models/default-chain", protocol.SecurityPolicyRoute, protocol.ChatSettingsRoute:
				<-r.Context().Done()
				canceled <- r.URL.Path
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		_, err := newClient(t, srv.URL).ChatModelState(ctx, "main")
		if err == nil {
			t.Fatal("expected error from core /v1/providers failure")
		}
		if ctx.Err() != nil {
			t.Fatal("ChatModelState waited for parent timeout instead of canceling siblings")
		}
	})

	t.Run("auxiliary errors recorded as warnings", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/providers":
				_, _ = w.Write([]byte(`[{"provider_id":"p1"}]`))
			case "/v1/models":
				_, _ = w.Write([]byte(`[{"model_id":"m1","provider_id":"p1"}]`))
			case "/v1/models/default-chain":
				_, _ = w.Write([]byte(`{"default_model":"m1"}`))
			case protocol.SecurityPolicyRoute:
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"policy_unavailable"}`))
			case protocol.ChatSettingsRoute:
				_, _ = w.Write([]byte(`{"model_id":"m1"}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		snap, err := newClient(t, srv.URL).ChatModelState(t.Context(), "main")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(snap.Accounts) != 1 || len(snap.Models) != 1 || !snap.HasDefault || snap.HasPolicy || !snap.HasSession {
			t.Fatalf("unexpected snapshot: %+v", snap)
		}
		if len(snap.Warnings) != 1 || !strings.Contains(snap.Warnings[0].Error(), protocol.SecurityPolicyRoute) {
			t.Fatalf("expected auxiliary warning for security policy, got %v", snap.Warnings)
		}
	})
}
