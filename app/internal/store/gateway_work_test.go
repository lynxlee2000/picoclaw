package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/teststream"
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
	s.Transcribe(ctx, original, []byte{1, 2}, "local", "selection", func(string, SpeechProblem) { called = true })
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
	source.cardRequests = map[string]string{"card": "click"}
	node.sending = map[string]*conversation{"source": source}
	s.chat = newChat("current")
	approvalFrame, _ := protocol.NewActivityFrame(protocol.EventActivitySnapshot, "source", "", "a", protocol.ActivityApproval, protocol.ApprovalActivityContent{Token: "task", Command: "test"})
	s.receiveStreamFrame(source, node, approvalFrame)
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
		Payload: json.RawMessage(`{"turn_id":"input:orig","message_ids":["first","second"]}`),
	})
	for i, m := range chat.messages {
		want := i == 1 || i == 2
		if m.Steered != want || m.Queued == want || want && m.TurnID != "input:orig" {
			t.Errorf("row %s: queued=%v steered=%v", m.ID, m.Queued, m.Steered)
		}
	}
}

func TestContinuationBatchHasNoSteeringBadgeUntilAnotherInputJoins(t *testing.T) {
	node := &gatewayState{ctx: t.Context()}
	chat := &conversation{gateway: node, session: protocol.SessionSummary{Key: "room"}}
	s := &AppStore{chat: chat}
	first := time.Unix(1700000000, 0)
	var detail protocol.SessionDetail
	for i, id := range []string{"first", "last", "follow"} {
		created := first.Add(time.Duration(i) * time.Second)
		chat.addMessage(ChatMessage{ID: id, Kind: "user", TurnID: id, CreatedAt: created})
		detail.Messages = append(
			detail.Messages,
			protocol.Message{
				ID:              id,
				Role:            "user",
				Content:         id,
				MessageMetadata: protocol.MessageMetadata{TurnID: "last", Steered: i == 2, CreatedAt: &created},
			},
		)
	}
	s.applyControlEventLocked(node, protocol.ControlEvent{
		Kind: protocol.SteeringInjectedEvent, Time: first.Add(10 * time.Second), Scope: json.RawMessage(`{"session_key":"room"}`),
		Payload: json.RawMessage(`{"turn_id":"last","initial_count":2,"message_ids":["first","last","follow"]}`),
	})
	rows, turns := historyMessages(detail, "pico")
	if len(rows) != 3 || !turns["last"].StartedAt.Equal(first) || !chat.messages[0].CreatedAt.Equal(first) {
		t.Fatal("the reply destination changed when the batch began")
	}
	for i, row := range rows {
		if row.TurnID != "last" || row.TurnID != chat.messages[i].TurnID || row.Steered != (i == 2) || row.Steered != chat.messages[i].Steered {
			t.Fatalf("initial input marked as mid-turn steering: %+v", row)
		}
	}
}

func TestSteeringUsesGatewayTimeInEitherReceiptOrder(t *testing.T) {
	for _, ackFirst := range []bool{true, false} {
		node := &gatewayState{ctx: t.Context()}
		chat := &conversation{gateway: node, session: protocol.SessionSummary{Key: "room"}}
		s := &AppStore{chat: chat}
		server := time.Unix(1700000000, 0)
		chat.addMessage(ChatMessage{ID: "steer", Kind: "user", TurnID: "steer", Queued: true, delivery: deliveryPending, CreatedAt: server.Add(5 * time.Minute)})
		ack := func() {
			frame := protocol.StreamFrame{Type: "input.ack", ID: "steer", Timestamp: server.Add(4 * time.Second).UnixMilli()}
			s.applyStreamFrameLocked(chat, frame, time.UnixMilli(frame.Timestamp))
		}
		if ackFirst {
			ack()
		}
		s.applyControlEventLocked(node, protocol.ControlEvent{
			Kind: protocol.SteeringInjectedEvent, Scope: json.RawMessage(`{"session_key":"room","message_id":"root"}`),
			Payload: json.RawMessage(`{"turn_id":"root","message_ids":["steer"]}`), Time: server.Add(5 * time.Second),
		})
		if !ackFirst {
			ack()
		}
		if m := chat.messages[0]; !m.Steered || m.TurnID != "root" || server.Add(8*time.Second).Sub(m.CreatedAt) != 3*time.Second {
			t.Fatalf("ackFirst=%t: steer time %v", ackFirst, m.CreatedAt)
		}
	}
}

func TestGatewayReplacementRetainsUnsentInputWithoutKeepingSocket(t *testing.T) {
	started := make(chan struct{})
	sent := make(chan protocol.StreamFrame, 2)
	mux := http.NewServeMux()
	mux.HandleFunc("/pico/ws", func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		if !teststream.Welcome(conn) {
			return
		}
		for {
			var frame protocol.StreamFrame
			if err := conn.ReadJSON(&frame); err != nil {
				return
			}
			sent <- frame
		}
	})
	mux.HandleFunc("GET /v1/info", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "same"})
	})
	mux.HandleFunc("POST "+protocol.StopChatRoute, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	gateway := await(t, s.ConnectRemote(server.URL, "original"))
	if err := s.NewChat(gateway.ID); err != nil {
		t.Fatal(err)
	}
	chat := s.activeConversation()
	_, session := s.ActiveSession()
	teststream.Apply(s, teststream.RunStarted("active", time.Time{}))
	stop := s.StopTurn("active")
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("no stop request")
	}
	const text = "change direction"
	file := protocol.Attachment{Filename: "draft.txt", URL: "data:text/plain;base64,MQ=="}
	stream := false
	id, err := s.SendChatRequest(client.ChatRequest{Content: text, Attachments: []protocol.Attachment{file}, Stream: &stream})
	if err != nil {
		t.Fatal(err)
	}
	stream = true // Changing the caller's preference cannot change the retry.
	if err = s.NewChat(gateway.ID); err != nil {
		t.Fatal(err)
	}
	await(t, s.ConnectRemote(server.URL, "replacement"))
	select {
	case r := <-stop:
		if !errors.Is(r.Err, errGatewayDisconnected) {
			t.Fatalf("obsolete connection acknowledged stop: %v", r.Err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("old connection retained stop")
	}
	s.mu.Lock()
	retained := chat.gateway.sending[session.ChatID] != nil || chat.ctx.Err() == nil
	s.mu.Unlock()
	if retained {
		t.Fatal("background connection kept open for a local draft")
	}
	if err = s.OpenSession(gateway.ID, session); err != nil {
		t.Fatal(err)
	}
	rows := s.Snapshot().Messages
	if len(rows) != 1 || rows[0].ID != id || rows[0].Text != text || !rows[0].Cancelled() ||
		len(rows[0].Media) != 1 || rows[0].Media[0].URL != file.URL {
		t.Fatalf("retry or attachment missing after gateway swap: %+v", rows)
	}
	newID := await(t, s.ResendCancelled(id))
	if newID == "" || newID == id {
		t.Fatal("explicit retry reused the old receipt")
	}
	select {
	case frame := <-sent:
		if frame.ID != newID || teststream.Input(frame).Content != text || *teststream.Input(frame).Stream != false || teststream.Input(frame).Attachments == nil {
			t.Fatalf("retry changed the requested payload: %+v", frame)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("retry never reached replacement connection")
	}
}

func TestDisconnectedGatewayNotifiesWorkCallers(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	staleRef := GatewayRef{ID: "gone", generation: 1}

	// RequestSpeech on disconnected ref delivers explicit failure instead of hanging.
	speechCh := make(chan SpeechUpdate, 1)
	stopSpeech := s.RequestSpeech(t.Context(), staleRef, SpeechRequest{}, func(u SpeechUpdate) {
		speechCh <- u
	})
	defer stopSpeech()
	select {
	case u := <-speechCh:
		if u.Problem != SpeechFailed {
			t.Fatalf("expected SpeechFailed on disconnected ref, got %+v", u)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RequestSpeech hung on disconnected ref")
	}

	// Transcribe on disconnected ref delivers SpeechFailed instead of hanging.
	transcribeCh := make(chan SpeechProblem, 1)
	s.Transcribe(t.Context(), staleRef, []byte{1, 2}, "local", "sel", func(_ string, prob SpeechProblem) {
		transcribeCh <- prob
	})
	select {
	case prob := <-transcribeCh:
		if prob != SpeechFailed {
			t.Fatalf("expected SpeechFailed on disconnected ref, got %v", prob)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Transcribe hung on disconnected ref")
	}

	// LoadCatalog on disconnected ref delivers error for all 3 sections instead of hanging.
	catCh := make(chan CatalogUpdate, 3)
	cancelCat := s.LoadCatalog(t.Context(), staleRef, func(u CatalogUpdate) {
		catCh <- u
	})
	defer cancelCat()
	for range 3 {
		select {
		case u := <-catCh:
			if !errors.Is(u.Err, errGatewayDisconnected) {
				t.Fatalf("expected errGatewayDisconnected for %s, got %v", u.Kind, u.Err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("LoadCatalog hung on disconnected ref")
		}
	}

	// SettingsWork when gateway is replaced before queued callback runs:
	// skips apply() so stale data never pollutes new gateway, and calls finish(errGatewayDisconnected).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/info" {
			_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "gw-sw"})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	queue := make(chan func(), 8)
	s.SetDispatch(func(fn func()) {
		select {
		case queue <- fn:
		case <-t.Context().Done():
		}
	})
	await(t, s.ConnectRemote(srv.URL, "t1"))
	orig := s.GatewaysSummary()[0].Connection
	applied := false
	finishedErr := make(chan error, 1)
	s.SettingsWork(t.Context(), orig, func(context.Context, *client.GatewayClient) (func(), error) {
		return func() { applied = true }, nil
	}, func(err error) {
		finishedErr <- err
	})
	var cb func()
	select {
	case cb = <-queue:
	case <-time.After(3 * time.Second):
		t.Fatal("SettingsWork callback was not dispatched")
	}
	await(t, s.ConnectRemote(srv.URL, "t2"))
	cb()
	select {
	case err := <-finishedErr:
		if !errors.Is(err, errGatewayDisconnected) {
			t.Fatalf("expected errGatewayDisconnected, got %v", err)
		}
	default:
		t.Fatal("finish callback did not run on gateway replacement")
	}
	if applied {
		t.Fatal("stale SettingsWork apply() ran after gateway replacement")
	}
}

func TestSetDispatchAndSetNotifyConcurrentSafe(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 50 {
			s.SetDispatch(func(fn func()) { fn() })
			s.SetNotify(func(Change) {})
			_ = s.Dispatcher()
			s.SetDispatch(nil)
			s.SetNotify(nil)
		}
	}()
	for range 50 {
		s.notify()
	}
	<-done
}
