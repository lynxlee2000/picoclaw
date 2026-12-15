package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// A delayed window callback must not use a replacement connection even
// when the user reconnects to the same Gateway ID and address.
func TestReplacedGatewayRetiresPendingWork(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/info", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "same"})
	})
	mux.HandleFunc("POST "+protocol.TranscriptionRoute, func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "first recording"})
	})
	readStarted := make(chan struct{})
	readCanceled := make(chan struct{})
	mux.HandleFunc("GET /pico/media/file", func(w http.ResponseWriter, r *http.Request) {
		close(readStarted)
		<-r.Context().Done()
		close(readCanceled)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	queue := make(chan func(), 4)
	s.Dispatch = func(fn func()) {
		select {
		case queue <- fn:
		case <-ctx.Done():
		}
	}
	await(t, s.ConnectRemote(srv.URL, "first"))
	original := s.Snapshot().ActiveConnection
	read := s.AttachmentReader(original)
	finished := make(chan error, 1)
	go func() { _, err := read(ctx, "/pico/media/file"); finished <- err }()
	select {
	case <-readStarted:
	case <-ctx.Done():
		t.Fatal("download did not start")
	}
	called := false
	s.Transcribe(ctx, original, []byte{1, 2}, "local", func(string, SpeechProblem) { called = true })
	var late func()
	select {
	case late = <-queue:
	case <-ctx.Done():
		t.Fatal("missing dispatched transcription")
	}
	await(t, s.ConnectRemote(srv.URL, "second"))
	if current := s.Snapshot().ActiveConnection; current.ID != original.ID || current == original {
		t.Fatal("connection identity did not change")
	}
	late()
	if called {
		t.Fatal("stale transcription updated the new connection")
	}
	select {
	case <-readCanceled:
	case <-ctx.Done():
		t.Fatal("download survived reconnection")
	}
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Fatalf("old attachment read: %v", err)
	}
	if _, err := read(ctx, "/pico/media/file"); !errors.Is(err, errGatewayDisconnected) {
		t.Fatalf("stale reader reached a replacement connection: %v", err)
	}
}

func TestSpeechProviderChangeBlocksRecording(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/info", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "remote"})
	})
	mux.HandleFunc("GET "+protocol.AudioStatusRoute, func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.AudioStatus{Provider: "cloud", AudioModel: protocol.AudioModel{Status: "ready", Available: true}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	await(t, s.ConnectRemote(srv.URL, "token"))
	got := make(chan SpeechUpdate, 1)
	cancel := s.RequestSpeech(t.Context(), s.Snapshot().ActiveConnection, SpeechRequest{Current: protocol.AudioStatus{Provider: "local"}}, func(u SpeechUpdate) { got <- u })
	defer cancel()
	select {
	case u := <-got:
		if u.ReadyToRecord || u.Problem != SpeechProviderChanged {
			t.Fatalf("unexpected provider switch: %+v", u)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing preflight result")
	}
}

func TestBackgroundApprovalStaysWithSourceChat(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	node := &gatewayState{ctx: s.ctx, connection: GatewayRef{ID: "gateway", generation: 1}}
	node.ID = node.connection.ID
	s.nodes, s.activeID = []*gatewayState{node}, node.ID
	newChat := func(id string) *conversation {
		ctx, cancel := context.WithCancel(s.ctx)
		return &conversation{ctx: ctx, cancel: cancel, gateway: node, session: protocol.SessionSummary{
			Channel: "pico", ChatID: id, Key: "session-" + id,
		}}
	}
	source := newChat("source")
	source.cardRequests = map[string]cardRequest{"card": {id: "click", acked: true}}
	node.sending = map[string]*conversation{"source": source}
	s.chat = newChat("current")
	s.receivePicoFrame(source, node, protocol.PicoEvent{
		Type: protocol.TypeMessageCreate, SessionID: "source",
		Payload: protocol.ChatPayload{
			Kind: "approval", MessageID: "a", Approval: protocol.ChatApproval{Token: "task", Command: "test"},
		},
	})
	// A replay with the same display address must respect an explicit storage key.
	s.ApplyControlEvent(node.ID, protocol.ControlEvent{
		Kind:    "agent.approval.requested",
		Scope:   json.RawMessage(`{"session_key":"session-source","chat_id":"pico:current"}`),
		Payload: json.RawMessage(`{"token":"task","command":"test"}`),
	})
	got := s.Snapshot()
	if len(got.Approvals) != 1 || len(source.messages) != 1 || len(got.Messages) != 0 {
		t.Fatalf("inbox=%d, source=%d, current=%d", len(got.Approvals), len(source.messages), len(got.Messages))
	}
	if result := <-s.ResolveApproval(node.connection, "task", true); result.Err == nil {
		t.Fatal("submitted a decision for an inactive conversation")
	}
	s.ApplyControlEvent(node.ID, protocol.ControlEvent{Kind: "agent.approval.resolved", Payload: json.RawMessage(`{"token":"task","status":"denied"}`)})
	if source.messages[0].ApprovalCard.Status != "denied" || len(s.Snapshot().Approvals) != 0 {
		t.Fatal("inactive approval did not receive the decision")
	}
}

func TestSessionDeletionDuringChatLookupAndDelivery(t *testing.T) {
	for _, tc := range []struct {
		name, transport, key string
		background, removed  bool
	}{
		{"opening main", "pico", "", false, true},
		{"queued before key lookup", "pico", "", true, true},
		{"same key", "pico", "deleted", true, true},
		{"replacement at same address", "pico", "replacement", true, false},
		{"different channel", "slack", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node := &gatewayState{}
			node.ID = "gateway"
			node.Sessions = []protocol.SessionSummary{{
				Key: "deleted", Channel: "work", Transport: tc.transport, ChatID: "pico:main",
			}}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			chat := &conversation{gateway: node, ctx: ctx, cancel: cancel, session: protocol.SessionSummary{
				Key: tc.key, Channel: "work", Transport: "pico", ChatID: MainChatID,
			}}
			var app AppStore
			if tc.background {
				chat.addMessage(ChatMessage{ID: "pending", delivery: deliveryPending})
				node.sending = map[string]*conversation{MainChatID: chat}
			} else {
				chat.history.mode = historyInitial
				app.chat = chat
			}
			app.removeSessionLocked(node, "deleted")
			if removed := app.chat == nil && node.sending[MainChatID] == nil; removed != tc.removed || (ctx.Err() != nil) != tc.removed {
				t.Fatalf("removed = %v, canceled = %v, want both %v", removed, ctx.Err(), tc.removed)
			}
		})
	}
}

func TestSteeringEventMarksOnlyInjectedRows(t *testing.T) {
	node := &gatewayState{ctx: t.Context()}
	chat := &conversation{gateway: node, session: protocol.SessionSummary{Key: "room"}}
	s := &AppStore{chat: chat}
	for _, id := range []string{"orig", "first", "second", "waiting"} {
		chat.addMessage(ChatMessage{ID: id, Kind: "user", Queued: true})
	}
	s.applyControlEventLocked(node, protocol.ControlEvent{
		Kind: protocol.SteeringInjectedEvent, Scope: json.RawMessage(`{"session_key":"room","message_id":"orig"}`),
		Payload: json.RawMessage(`{"message_ids":["first","second"]}`),
	})
	for i, m := range chat.messages {
		want := i == 1 || i == 2
		if m.Steered != want || m.Queued == want {
			t.Errorf("row %s: queued=%v steered=%v", m.ID, m.Queued, m.Steered)
		}
	}
}
