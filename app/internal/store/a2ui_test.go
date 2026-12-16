package store

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestStoreA2UILifecycleAndAction(t *testing.T) {
	sentFrames := make(chan protocol.PicoFrame, 4)
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/info", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "remote"})
	})
	mux.HandleFunc("/v1/sessions", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("[]")) })
	mux.HandleFunc("/v1/feed", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("[]")) })
	mux.HandleFunc("/v1/approvals", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("[]")) })
	mux.HandleFunc("/v1/events", func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		_ = ws.WriteJSON(protocol.EventFrame{Type: "hello", Epoch: "initial"})
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	})
	mux.HandleFunc("/pico/ws", func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			var frame protocol.PicoFrame
			if ws.ReadJSON(&frame) != nil {
				return
			}
			sentFrames <- frame
			_ = ws.WriteJSON(protocol.PicoFrame{Type: "message.ack", Payload: map[string]any{"client_msg_id": frame.ID}})
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	s := NewAppStore(context.Background(), nil, nil)
	defer s.Close()
	if res := <-s.ConnectRemote(srv.URL, "tok"); res.Err != nil {
		t.Fatalf("ConnectRemote: %v", res.Err)
	}
	if err := s.NewChat("remote"); err != nil {
		t.Fatalf("NewChat: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s.Snapshot().ChatConnected {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 1. Apply A2UI createSurface + updateComponents + updateDataModel frame.
	s.ApplyPicoFrame(protocol.PicoFrame{
		Type: "message.create",
		ID:   "m1",
		Payload: map[string]any{
			"kind":                 "a2ui",
			protocol.PicoA2UIEpoch: "live", protocol.PicoA2UISequence: 1,
			"content": "[Interactive UI: card-1]",
			"a2ui": []map[string]any{
				{"version": "1.0", "createSurface": map[string]any{"surfaceId": "card-1", "instanceId": "card-instance", "catalogId": a2ui.BasicCatalogID}},
				{"version": "1.0", "updateComponents": map[string]any{"surfaceId": "card-1", "components": []map[string]any{
					{"id": "root", "component": "Button", "child": "title", "action": map[string]any{"event": map[string]any{"name": "approve"}}},
					{"id": "title", "component": "Text", "text": map[string]any{"@path": "/title"}},
				}}},
				{"version": "1.0", "updateDataModel": map[string]any{"surfaceId": "card-1", "path": "/", "value": map[string]any{"title": "Initial"}}},
			},
		},
	})

	snap := s.Snapshot()
	if len(snap.Messages) != 1 || snap.Messages[0].Kind != "a2ui" || snap.Messages[0].A2UISurface == nil {
		t.Fatalf("expected 1 a2ui message, got %+v", snap.Messages)
	}
	if got := snap.Messages[0].A2UISurface.ResolveString(map[string]any{"@path": "/title"}, "/"); got != "Initial" {
		t.Fatalf("title = %q, want Initial", got)
	}

	// 2. SendA2UIAction forwards an a2ui.action frame over /pico/ws.
	act := a2ui.ClientMessage{
		Version: a2ui.Version,
		Action: &a2ui.ClientAction{
			Name:              "approve",
			SurfaceID:         "card-1",
			SourceComponentID: "root",
			InstanceID:        snap.Messages[0].A2UISurface.InstanceID,
			Revision:          snap.Messages[0].A2UISurface.Revision,
			Timestamp:         time.Now().UTC().Format(time.RFC3339),
			Context:           map[string]any{"ok": true},
		},
	}
	id, err := s.SendA2UIAction(act)
	if err != nil {
		t.Fatalf("SendA2UIAction: %v", err)
	}
	s.ApplyPicoFrame(protocol.PicoFrame{Type: "message.ack", Payload: map[string]any{"client_msg_id": id}})
	if duplicate, err := s.SendA2UIAction(act); err != nil || duplicate != id || !s.Snapshot().Messages[0].A2UIPending {
		t.Fatalf("a repeated click after ack queued another action: %q %v", duplicate, err)
	}
	select {
	case frame := <-sentFrames:
		if frame.Type != "a2ui.action" || frame.Payload["stream"] != true {
			t.Fatalf("frame type = %q, want a2ui.action", frame.Type)
		}
		raw, _ := json.Marshal(frame.Payload["a2ui"])
		if !strings.Contains(string(raw), `"name":"approve"`) {
			t.Fatalf("unexpected action payload: %s", string(raw))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a2ui.action frame")
	}

	// Leaving the chat doesn't end the request or authorize a new click.
	session := s.Snapshot().ActiveSession
	if err := s.NewChat("remote"); err != nil {
		t.Fatal(err)
	}
	if err := s.OpenSession("remote", session); err != nil {
		t.Fatal(err)
	}
	if duplicate, err := s.SendA2UIAction(act); err != nil || duplicate != id {
		t.Fatalf("switch lost pending action %q: %q %v", id, duplicate, err)
	}

	// A reconnect while the request is still running must not unlock the form.
	s.ApplyPicoFrame(protocol.PicoFrame{Type: protocol.PicoA2UISnapshot, Payload: map[string]any{
		protocol.PayloadKeyA2UI: s.chat.cards, protocol.PicoPendingActions: []any{id},
	}})
	if !s.Snapshot().Messages[0].A2UIPending {
		t.Fatal("reconnect released an active request")
	}

	// 3. In-place updateDataModel updates existing message without adding a second message.
	s.ApplyPicoFrame(protocol.PicoFrame{
		Type: "message.create",
		ID:   "m2",
		Payload: map[string]any{
			"kind":                 "a2ui",
			protocol.PicoA2UIEpoch: "live", protocol.PicoA2UISequence: 2,
			"a2ui": []map[string]any{
				{"version": "1.0", "updateDataModel": map[string]any{"surfaceId": "card-1", "path": "/title", "value": "Updated"}},
			},
		},
	})
	snap = s.Snapshot()
	if len(snap.Messages) != 1 {
		t.Fatalf("expected in-place update to keep 1 message, got %d", len(snap.Messages))
	}
	if got := snap.Messages[0].A2UISurface.ResolveString(map[string]any{"@path": "/title"}, "/"); got != "Updated" {
		t.Fatalf("updated title = %q, want Updated", got)
	}

	if s.Snapshot().Messages[0].A2UIPending {
		t.Fatal("new card revision still busy")
	}
	// 4. deleteSurface removes the surface message.
	s.ApplyPicoFrame(protocol.PicoFrame{
		Type: "message.create",
		ID:   "m3",
		Payload: map[string]any{
			"kind":                 "a2ui",
			protocol.PicoA2UIEpoch: "live", protocol.PicoA2UISequence: 3,
			"a2ui": []map[string]any{
				{"version": "1.0", "deleteSurface": map[string]any{"surfaceId": "card-1"}},
			},
		},
	})
	if len(s.Snapshot().Messages) != 0 {
		t.Fatalf("expected deleted surface to be removed, got %+v", s.Snapshot().Messages)
	}
}

func TestCardProjectionIgnoresStaleFramesAndPreservesSnapshots(t *testing.T) {
	start := time.Now().UTC()
	chat := &conversation{ctx: t.Context(), session: protocol.SessionSummary{Channel: "pico", ChatID: "main"}}
	s := &AppStore{chat: chat}
	create := []map[string]any{
		{"version": a2ui.Version, "createSurface": map[string]any{"surfaceId": "s", "catalogId": "https://picoclaw.dev/a2ui/v1_0/catalog.json", "instanceId": "one"}},
		{"version": a2ui.Version, "updateComponents": map[string]any{"surfaceId": "s", "components": []map[string]any{{"id": "root", "component": "Text", "text": "Ready"}}}},
	}
	send := func(seq int, ops any) {
		s.ApplyPicoFrame(protocol.PicoFrame{Type: "message.create", ID: "batch", Payload: map[string]any{
			"kind": "a2ui", "a2ui": ops, "timestamp": start, protocol.PicoA2UIEpoch: "epoch", protocol.PicoA2UISequence: seq,
		}})
	}
	send(1, create)
	// HTTP history can arrive after the socket snapshot.
	rows, _ := historyMessages(protocol.SessionDetail{Messages: []protocol.Message{
		{Role: "user", Content: "question"},
		{Role: "assistant", Content: "text fallback", CardID: "one"},
		{Role: "assistant", Index: 2, Content: "answer"},
	}}, "pico")
	chat.mergeHistory(rows, nil, historyInitial)
	before := s.Snapshot()
	if len(before.Messages) != 3 || before.Messages[1].Kind != "a2ui" {
		t.Fatalf("wrong timeline: %+v", before.Messages)
	}
	original := before.Messages[1].A2UISurface
	if original != s.Snapshot().Messages[1].A2UISurface {
		t.Fatal("unchanged surface was copied on every frame")
	}
	send(2, []map[string]any{
		{"version": a2ui.Version, "updateComponents": map[string]any{"surfaceId": "s", "components": []map[string]any{{"id": "root", "component": "Text", "text": "Done"}}}},
	})
	send(1, create)
	if original.Components["root"].Props["text"] != "Ready" || s.Snapshot().Messages[1].A2UISurface.Components["root"].Props["text"] != "Done" {
		t.Fatal("historical revision was mutated or an out-of-order frame rolled the card back")
	}
	for _, seq := range []int{1, 3} {
		s.ApplyPicoFrame(protocol.PicoFrame{Type: protocol.PicoA2UISnapshot, Payload: map[string]any{
			"a2ui": a2ui.Snapshot{Epoch: "epoch", Sequence: uint64(seq)},
		}})
		if (len(s.Snapshot().Messages) == 2) != (seq == 3) {
			t.Fatalf("incoming snapshot %d was applied incorrectly", seq)
		}
	}
}

func TestRetiredCardRowsAndStaleFrameIsolation(t *testing.T) {
	chat := &conversation{ctx: t.Context()}
	chat.addMessage(ChatMessage{ID: "question", Kind: "user", Text: "choices"})
	store := &AppStore{chat: chat}
	create := func(id string) a2ui.ServerMessage {
		return a2ui.ServerMessage{Version: a2ui.Version, CreateSurface: &a2ui.CreateSurface{SurfaceID: id, InstanceID: id, CatalogID: a2ui.BasicCatalogID}}
	}
	apply := func(seq int, text string, ops ...a2ui.ServerMessage) {
		store.ApplyPicoFrame(protocol.PicoFrame{Type: protocol.TypeMessageCreate, Payload: map[string]any{
			protocol.PayloadKeyKind: "a2ui", protocol.PayloadKeyContent: text, protocol.PayloadKeyA2UI: ops,
			protocol.PicoA2UIEpoch: "room", protocol.PicoA2UISequence: seq,
		}})
	}
	apply(1, "original", create("gone"), create("evicted"))
	original := store.Snapshot()
	chat.mergeHistory([]ChatMessage{*chat.messages[0], cardRow("gone", "original", time.Now())}, nil, historyInitial)
	store.ApplyPicoFrame(protocol.PicoFrame{Type: protocol.TypeTypingStart, Payload: map[string]any{"turn_id": "active"}})
	remove := a2ui.ServerMessage{Version: a2ui.Version, DeleteSurface: &a2ui.DeleteSurface{SurfaceID: "gone"}}
	apply(2, "", remove)
	if chat.index("card:gone") >= 0 || len(chat.messages) != 2 || chat.hasTurnOutput() {
		t.Errorf("deleted row retained or old card attributed to new turn: %+v", chat.messages)
	}
	apply(3, "latest", a2ui.ServerMessage{Version: a2ui.Version, UpdateDataModel: &a2ui.UpdateDataModel{SurfaceID: "evicted", Path: "/value", Value: 42}})
	for i := range a2ui.MaxSurfaces {
		apply(4+i, "another", create(fmt.Sprint(i)))
	}
	after := store.Snapshot()
	if len(after.Messages) != a2ui.MaxSurfaces+2 || after.Messages[1].Text != "latest" || after.Messages[1].Kind != "assistant" {
		t.Fatal("eviction lost the latest fallback at its original position")
	}
	if !after.CardRetired("gone") || !after.CardRetired("evicted") || original.CardRetired("gone") {
		t.Error("wrong active set or previous snapshot mutated")
	}
	store.ApplyPicoFrame(protocol.PicoFrame{Type: protocol.TypeError, Payload: map[string]any{protocol.PayloadKeyCode: protocol.ErrStaleAction}})
	apply(2, "", remove)
	if store.Snapshot().CardError != a2ui.ErrStaleAction {
		t.Error("stale duplicate cleared a newer error")
	}
}

func TestPendingCardErrorsAndTextOnlyCompletion(t *testing.T) {
	s := &AppStore{}
	chat := &conversation{cardRequests: map[string]cardRequest{"first": {id: "one"}, "second": {id: "two"}}}
	s.applyPicoFrameLocked(chat, protocol.PicoEvent{Type: "error", Payload: protocol.ChatPayload{Code: "stale_action", RequestID: "one"}}, time.Now())
	if len(chat.cardRequests) != 1 || chat.cardRequests["second"].id != "two" {
		t.Fatalf("wrong request released: %+v", chat.cardRequests)
	}
	s.applyPicoFrameLocked(chat, protocol.PicoEvent{Type: "typing.stop", Payload: protocol.ChatPayload{TurnID: "previous", TurnStatus: protocol.TurnCompleted}}, time.Now())
	s.applyPicoFrameLocked(chat, protocol.PicoEvent{Type: protocol.TypeA2UIActionDone, Payload: protocol.ChatPayload{RequestID: "one"}}, time.Now())
	if len(chat.cardRequests) != 1 {
		t.Fatal("unrelated completion unlocked a queued action")
	}
	s.applyPicoFrameLocked(chat, protocol.PicoEvent{Type: protocol.TypeA2UIActionDone, Payload: protocol.ChatPayload{RequestID: "two"}}, time.Now())
	if len(chat.cardRequests) != 0 {
		t.Fatal("completed request remained pending")
	}
}

func TestCardTimelineUsesJournalPositionsAcrossClockSkewAndPagination(t *testing.T) {
	first := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	frame := func(seq uint64, id string) protocol.PicoFrame {
		return protocol.PicoFrame{Type: protocol.TypeMessageCreate, ID: id, Payload: map[string]any{
			"kind": "a2ui", "content": id, "timestamp": first.Add(-time.Hour), protocol.PicoA2UIEpoch: "e", protocol.PicoA2UISequence: float64(seq),
			"a2ui": []any{map[string]any{"version": "1.0", "createSurface": map[string]any{"surfaceId": id, "instanceId": id, "catalogId": a2ui.BasicCatalogID, "components": []any{map[string]any{"id": "root", "component": "Text", "text": id}}}}},
		}}
	}
	chat := &conversation{ctx: t.Context()}
	chat.addMessage(ChatMessage{ID: "new", Kind: "user", Text: "local", CreatedAt: first})
	s := &AppStore{chat: chat}
	s.ApplyPicoFrame(frame(1, "older"))
	if rows := s.Snapshot().Messages; len(rows) != 2 || rows[0].Text != "local" || rows[1].Text != "older" {
		t.Fatalf("remote clock reordered question and reply: %+v", rows)
	}
	s.ApplyPicoFrame(frame(2, "visible"))
	s.ApplyPicoFrame(frame(3, "gap"))
	history := protocol.SessionDetail{NextBefore: 100, CardEpoch: "e", CardSequence: 2, Messages: []protocol.Message{
		{ID: "question", Role: "user", Content: "question"},
		{ID: "stored", Role: "assistant", CardID: "visible", Content: "fallback"},
		{ID: "answer", Role: "assistant", Content: "answer"},
	}}
	for _, snapshotFirst := range []bool{false, true} {
		reopened := &conversation{ctx: t.Context()}
		if snapshotFirst {
			reopened.history.mode = historyInitial
		}
		applyHistory := func() {
			rows, _ := historyMessages(history, "pico")
			reopened.mergeHistory(rows, nil, historyInitial)
			reopened.history.cardEpoch, reopened.history.cardSequence = history.CardEpoch, history.CardSequence
			reopened.history.mode = historyIdle
			reopened.appendNewCards(history.CardEpoch, history.CardSequence)
		}
		if !snapshotFirst {
			applyHistory()
		}
		reopened.commitCard(cardChange{snapshot: true, next: chat.cards})
		if snapshotFirst {
			applyHistory()
		}
		snapshot := (&AppStore{chat: reopened}).Snapshot()
		if snapshot.CardRetired("older") || !snapshot.CardRetired("gone") {
			t.Fatal("card lifetime followed pagination")
		}
		rows := reopened.timeline()
		if len(rows) != 4 || rows[0].Text != "question" || rows[1].Text != "visible" || rows[2].Text != "answer" || rows[3].Text != "gap" {
			t.Fatalf("snapshot first=%v: %+v", snapshotFirst, rows)
		}
	}
}

func TestMissingGatewayIdentityCannotCreateALocalCard(t *testing.T) {
	for _, tc := range []struct {
		epoch    string
		seq      int
		instance string
	}{
		{"", 1, "abc"}, {"live", 0, "abc"}, {"live", 1, ""},
	} {
		frame := protocol.PicoFrame{Type: protocol.TypeMessageCreate, Payload: map[string]any{
			protocol.PayloadKeyKind: "a2ui", protocol.PicoA2UIEpoch: tc.epoch, protocol.PicoA2UISequence: tc.seq,
			protocol.PayloadKeyA2UI: []any{map[string]any{"version": a2ui.Version, "createSurface": map[string]any{
				"surfaceId": "first", "instanceId": tc.instance, "catalogId": a2ui.BasicCatalogID,
			}}},
		}}
		event, err := frame.Event()
		if err != nil {
			t.Fatal(err)
		}
		result := projectCardFrame(a2ui.Snapshot{}, event, time.Now())
		if result.err == nil || len(result.next.Cards) != 0 || result.delta != nil {
			t.Fatal("accepted unsequenced or anonymous card")
		}
	}
}
