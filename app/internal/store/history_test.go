package store

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/app/internal/teststream"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestChatRevalidatesLoadedWindowAfterReconnect(t *testing.T) {
	var sockets, reads atomic.Int32
	var phase atomic.Int32
	blocked, release := make(chan struct{}), make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/info", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "test"})
	})
	mux.HandleFunc("/pico/ws", func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		if !teststream.Welcome(conn) {
			return
		}
		sockets.Add(1)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	mux.HandleFunc("/v1/sessions/chat", func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		var page protocol.SessionDetail
		switch phase.Load() {
		case 0:
			if r.URL.Query().Get("before") == "" {
				page.NextBefore = 12
				page.Messages = []protocol.Message{
					{ID: "q", Role: "user", Content: "question", MessageMetadata: protocol.MessageMetadata{Index: 12}},
				}
			} else {
				if r.URL.Query().Get("before") != "12" {
					t.Errorf("cursor: %s", r.URL)
				}
				page.Messages = []protocol.Message{
					{ID: "old", Role: "user", Content: "first", MessageMetadata: protocol.MessageMetadata{Index: 1}},
				}
			}
		case 1:
			if limit := r.URL.Query().Get("limit"); limit != "200" {
				t.Errorf("reconnect forgot older page: %s", limit)
			}
			page.Messages = []protocol.Message{
				{ID: "old", Role: "user", Content: "first", MessageMetadata: protocol.MessageMetadata{Index: 1}},
				{ID: "q", Role: "user", Content: "question", MessageMetadata: protocol.MessageMetadata{Index: 12}},
				{
					ID:              "r",
					Role:            "assistant",
					Content:         "offline reply",
					MessageMetadata: protocol.MessageMetadata{Index: 13},
				},
			}
		case 2:
			close(blocked)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			page.Messages = []protocol.Message{
				{ID: "r", Role: "assistant", Content: "stale", MessageMetadata: protocol.MessageMetadata{Index: 13}},
				{
					ID:              "removed",
					Role:            "assistant",
					Content:         "deleted while loading",
					MessageMetadata: protocol.MessageMetadata{Index: 14},
				},
			}
		}
		_ = json.NewEncoder(w).Encode(page)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	app := NewAppStore(t.Context(), nil, nil)
	defer app.Close()
	changes := make(chan struct{}, 1)
	app.Notify = func(Change) {
		select {
		case changes <- struct{}{}:
		default:
		}
	}
	gateway := await(t, app.ConnectRemote(srv.URL, "test"))
	if err := app.OpenSession(gateway.ID, protocol.SessionSummary{Channel: "pico", ChatID: "room", Key: "chat"}); err != nil {
		t.Fatal(err)
	}
	wait := func(n int) Snapshot {
		return waitSnapshot(t, app, changes, func(s Snapshot) bool {
			return s.ChatConnected && !s.ChatLoading && !s.HistoryBusy && len(s.Messages) == n
		})
	}
	if s := wait(1); s.HistoryBefore != 12 {
		t.Fatal(s.HistoryBefore)
	}
	app.LoadEarlierHistory()
	if s := wait(2); s.HistoryBefore != 0 || s.Messages[0].ID != "old" {
		t.Fatalf("older page: %+v", s)
	}
	phase.Store(1)
	app.ReconnectAll()
	if s := wait(3); s.Messages[2].Text != "offline reply" || sockets.Load() != 2 || reads.Load() != 3 {
		t.Fatalf("reconnected: %+v %d %d", s, sockets.Load(), reads.Load())
	}
	phase.Store(2)
	app.ReconnectAll()
	select {
	case <-blocked:
	case <-time.After(4 * time.Second):
		t.Fatal("no revalidation on reconnect")
	}
	teststream.Apply(app,
		teststream.ReplaceText("", "r", "live"),
		teststream.Retract("removed"),
	)
	id, err := app.SendMessage("send during refresh")
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	if s := wait(2); s.Messages[0].Text != "live" || s.Messages[1].ID != id || !s.Messages[1].Queued {
		t.Fatalf("in-flight changes lost: %+v", s.Messages)
	}
	phase.Store(3)
	app.ReconnectAll()
	if s := wait(1); s.Messages[0].ID != id {
		t.Fatal("cleared history kept a stale message")
	}
}

func TestDeletionWhileMainHistoryIsLoading(t *testing.T) {
	// The launcher can remove a session before the first session list arrives.
	// Block its detail response after the chat ID lookup returns a key.
	var deleted atomic.Bool
	started, release := make(chan struct{}), make(chan struct{})
	main := protocol.SessionSummary{Key: "old", Channel: "pico", ChatID: MainChatID}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/info", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "test"})
	})
	mux.HandleFunc("/v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		if !deleted.Load() && r.URL.Query().Get("pico_chat_id") != "" {
			_ = json.NewEncoder(w).Encode([]protocol.SessionSummary{main})
			return
		}
		_, _ = w.Write([]byte("[]"))
	})
	mux.HandleFunc("/v1/sessions/old", func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
			return
		case <-release:
		}
		_ = json.NewEncoder(w).Encode(protocol.SessionDetail{
			SessionSummary: main, Messages: []protocol.Message{{ID: "old", Role: "user", Content: "deleted"}},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	app := NewAppStore(t.Context(), nil, nil)
	defer app.Close()
	changes := make(chan struct{}, 1)
	app.Notify = func(Change) {
		select {
		case changes <- struct{}{}:
		default:
		}
	}
	gateway := await(t, app.ConnectRemote(srv.URL, "test"))
	if err := app.OpenMainChat(gateway.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("main history did not load")
	}
	deleted.Store(true)
	app.ApplyControlEvent(gateway.ID, protocol.ControlEvent{
		Kind: "control.session.deleted", Payload: json.RawMessage(`{"key":"old"}`),
	})
	close(release)
	snap := waitSnapshot(t, app, changes, func(s Snapshot) bool { return !s.HistoryBusy && !s.ChatLoading })
	if len(snap.Messages) != 0 || snap.ActiveSession.Key == main.Key {
		t.Fatalf("deleted session reopened from the pending request: %+v", snap.ActiveSession)
	}
}

func TestRefreshDoesNotMoveSettledMessagesBehindTheLatestPage(t *testing.T) {
	chat := &conversation{ctx: t.Context()}
	for i := range 120 {
		chat.addMessage(ChatMessage{ID: strconv.Itoa(i), Kind: "assistant", Text: "message", Done: true})
	}
	chat.addMessage(ChatMessage{ID: "pending", Kind: "user", delivery: deliveryPending})
	chat.addMessage(ChatMessage{ID: "accepted", TurnID: "accepted", Kind: "user", delivery: deliveryAccepted})
	page := make([]ChatMessage, 100)
	for i, m := range chat.messages[20:120] {
		page[i] = *m
	}
	chat.mergeHistory(page, nil, historyRefresh)
	if len(chat.messages) != 102 || chat.index("0") >= 0 || chat.index("119") != 99 || chat.index("accepted") != 101 {
		t.Fatalf("wrong message order: %+v", chat.positions)
	}
	chat.finishTurn("accepted", protocol.TurnCompleted, time.Now(), 0)
	chat.mergeHistory(nil, nil, historyRefresh)
	if len(chat.messages) != 1 || chat.messages[0].ID != "pending" {
		t.Fatal("settled inputs survived an empty snapshot")
	}
}

func TestEarlierPageReplacedAfterHistoryRewrite(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/info", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "test"})
	})
	var reads atomic.Int32
	mux.HandleFunc("/v1/sessions/chat", func(w http.ResponseWriter, r *http.Request) {
		page := protocol.SessionDetail{HistoryEpoch: "old", NextBefore: 7}
		id := "previous"
		switch n := reads.Add(1); n {
		case 1:
		case 2:
			if r.URL.Query().Get("before") != "7" {
				t.Error("missing cursor")
			}
			page.HistoryEpoch, id, page.NextBefore = "new", "wrong-prefix", 0
		case 3:
			if r.URL.Query().Has("before") {
				t.Error("did not restart at the newest page")
			}
			page.HistoryEpoch, id, page.NextBefore = "new", "current", 0
		default:
			t.Errorf("extra request: %d", n)
		}
		page.Messages = []protocol.Message{{ID: id, Role: "assistant", Content: id}}
		_ = json.NewEncoder(w).Encode(page)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	app := NewAppStore(t.Context(), nil, nil)
	defer app.Close()
	updates := make(chan struct{}, 1)
	app.Notify = func(Change) {
		select {
		case updates <- struct{}{}:
		default:
		}
	}
	gateway := await(t, app.ConnectRemote(srv.URL, "test"))
	if err := app.OpenSession(gateway.ID, protocol.SessionSummary{Channel: "other", Key: "chat"}); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, app, updates, func(s Snapshot) bool { return s.HistoryBefore == 7 })
	app.LoadEarlierHistory()
	s := waitSnapshot(t, app, updates, func(s Snapshot) bool { return !s.HistoryBusy && s.HistoryBefore == 0 })
	if len(s.Messages) != 1 || s.Messages[0].ID != "current" {
		t.Fatalf("mixed old and new journals: %+v", s.Messages)
	}
}
