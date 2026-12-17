package store

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/sipeed/picoclaw/app/internal/teststream"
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
	sentFrames := make(chan protocol.StreamFrame, 4)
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
		if !teststream.Welcome(ws) {
			return
		}
		for {
			var frame protocol.StreamFrame
			if ws.ReadJSON(&frame) != nil {
				return
			}
			sentFrames <- frame
			_ = teststream.Send(ws, teststream.InputAck(frame.ID, ""))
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
	teststream.Apply(s, teststream.A2UIDelta("", "m1", "live", 1, []map[string]any{
		{"version": "1.0", "createSurface": map[string]any{"surfaceId": "card-1", "instanceId": "card-instance", "catalogId": a2ui.BasicCatalogID}},
		{"version": "1.0", "updateComponents": map[string]any{"surfaceId": "card-1", "components": []map[string]any{
			{"id": "root", "component": "Button", "child": "title", "action": map[string]any{"event": map[string]any{"name": "approve"}}},
			{"id": "title", "component": "Text", "text": map[string]any{"@path": "/title"}},
		}}},
		{"version": "1.0", "updateDataModel": map[string]any{"surfaceId": "card-1", "path": "/", "value": map[string]any{"title": "Initial"}}},
	}, "[Interactive UI: card-1]"))

	snap := s.Snapshot()
	if len(snap.Messages) != 1 || snap.Messages[0].Kind != "a2ui" || snap.Messages[0].A2UISurface == nil {
		t.Fatalf("expected 1 a2ui message, got %+v", snap.Messages)
	}
	if got := snap.Messages[0].A2UISurface.ResolveString(map[string]any{"@path": "/title"}, "/"); got != "Initial" {
		t.Fatalf("title = %q, want Initial", got)
	}

	// 2. SendA2UIAction forwards an interaction.submit frame over /pico/ws.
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
	teststream.Apply(s, teststream.InputAck(id, ""))
	if duplicate, err := s.SendA2UIAction(act); err != nil || duplicate != id || !s.Snapshot().Messages[0].A2UIPending {
		t.Fatalf("a repeated click after ack queued another action: %q %v", duplicate, err)
	}
	select {
	case frame := <-sentFrames:
		if frame.Type != "interaction.submit" || teststream.Input(frame).Stream != nil && !*teststream.Input(frame).Stream {
			t.Fatalf("frame type = %q, want interaction.submit", frame.Type)
		}
		raw, _ := json.Marshal(teststream.Action(frame).A2UI)
		if !strings.Contains(string(raw), `"name":"approve"`) {
			t.Fatalf("unexpected action payload: %s", string(raw))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for interaction.submit frame")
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
	teststream.Apply(s, teststream.A2UISnapshot(s.chat.cards, id))
	if !s.Snapshot().Messages[0].A2UIPending {
		t.Fatal("reconnect released an active request")
	}

	// 3. In-place updateDataModel updates existing message without adding a second message.
	teststream.Apply(s, teststream.A2UIDelta("", "m2", "live", 2, []map[string]any{
		{"version": "1.0", "updateDataModel": map[string]any{"surfaceId": "card-1", "path": "/title", "value": "Updated"}},
	}, ""))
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
	teststream.Apply(s, teststream.A2UIDelta("", "m3", "live", 3, []map[string]any{
		{"version": "1.0", "deleteSurface": map[string]any{"surfaceId": "card-1"}},
	}, ""))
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
		teststream.Apply(s, teststream.At(start, teststream.A2UIDelta("", "batch", "epoch", uint64(seq), ops, ""))...)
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
		teststream.Apply(s, teststream.A2UISnapshot(a2ui.Snapshot{Epoch: "epoch", Sequence: uint64(seq)}))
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
		teststream.Apply(store, teststream.A2UIDelta("", "", "room", uint64(seq), ops, text))
	}
	apply(1, "original", create("gone"), create("evicted"))
	original := store.Snapshot()
	chat.mergeHistory([]ChatMessage{*chat.messages[0], cardRow("gone", "original", time.Now())}, nil, historyInitial)
	teststream.Apply(store, teststream.RunStarted("active", time.Time{}))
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
	teststream.Apply(store, teststream.InputRejected("", protocol.ErrStaleAction, ""))
	apply(2, "", remove)
	if store.Snapshot().CardError != a2ui.ErrStaleAction {
		t.Error("stale duplicate cleared a newer error")
	}
}

func TestPendingCardErrorsAndTextOnlyCompletion(t *testing.T) {
	s := &AppStore{}
	chat := &conversation{cardRequests: map[string]cardRequest{"first": {id: "one"}, "second": {id: "two"}}}
	s.applyStreamFrameLocked(chat, protocol.MustStreamFrame("input.rejected", "", "", protocol.InputRejectedPayload{Code: "stale_action", RequestID: "one"}), time.Now())
	if len(chat.cardRequests) != 1 || chat.cardRequests["second"].id != "two" {
		t.Fatalf("wrong request released: %+v", chat.cardRequests)
	}
	s.applyStreamFrameLocked(chat, protocol.MustStreamFrame("RUN_FINISHED", "", "", protocol.RunFinishedPayload{RunID: "previous", Status: protocol.TurnCompleted}), time.Now())
	s.applyStreamFrameLocked(chat, protocol.MustStreamFrame("interaction.done", "", "", protocol.InteractionDonePayload{RequestID: "one"}), time.Now())
	if len(chat.cardRequests) != 1 {
		t.Fatal("unrelated completion unlocked a queued action")
	}
	s.applyStreamFrameLocked(chat, protocol.MustStreamFrame("interaction.done", "", "", protocol.InteractionDonePayload{RequestID: "two"}), time.Now())
	if len(chat.cardRequests) != 0 {
		t.Fatal("completed request remained pending")
	}
}

func TestCardTimelineUsesJournalPositionsAcrossClockSkewAndPagination(t *testing.T) {
	first := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	frame := func(seq uint64, id string) protocol.StreamFrame {
		return teststream.At(first.Add(-time.Hour), teststream.A2UIDelta("", id, "e", seq, []any{
			map[string]any{"version": "1.0", "createSurface": map[string]any{"surfaceId": id, "instanceId": id, "catalogId": a2ui.BasicCatalogID, "components": []any{map[string]any{"id": "root", "component": "Text", "text": id}}}},
		}, id))[0]
	}
	chat := &conversation{ctx: t.Context()}
	chat.addMessage(ChatMessage{ID: "new", Kind: "user", Text: "local", CreatedAt: first})
	s := &AppStore{chat: chat}
	teststream.Apply(s, frame(1, "older"))
	if rows := s.Snapshot().Messages; len(rows) != 2 || rows[0].Text != "local" || rows[1].Text != "older" {
		t.Fatalf("remote clock reordered question and reply: %+v", rows)
	}
	teststream.Apply(s, frame(2, "visible"))
	teststream.Apply(s, frame(3, "gap"))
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
		event := teststream.A2UIDelta("", "", tc.epoch, uint64(tc.seq), []any{
			map[string]any{"version": a2ui.Version, "createSurface": map[string]any{
				"surfaceId": "first", "instanceId": tc.instance, "catalogId": a2ui.BasicCatalogID,
			}},
		}, "")
		result := projectCardFrame(a2ui.Snapshot{}, event, time.Now())
		if result.err == nil || len(result.next.Cards) != 0 || result.delta != nil {
			t.Fatal("accepted unsequenced or anonymous card")
		}
	}
}

func TestA2UIPreviewProgressivePromoteAndRevert(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	chat := &conversation{ctx: t.Context(), turns: map[string]Turn{}, cardRequests: map[string]cardRequest{}}
	s.chat = chat

	// Start a turn so WaitingForReply is observable.
	s.ApplyStreamFrame(teststream.RunStarted("turn-1", time.Now()))
	if !s.Snapshot().WaitingForReply {
		t.Fatal("expected WaitingForReply before any preview arrives")
	}

	// 1. Progressive preview frame 1 (partial text).
	pv1, ok := a2ui.CompilePreview(`{"layout":[{"component":"Text","text":"## Building`, "rec-0", "", 1)
	if !ok {
		t.Fatal("CompilePreview frame 1 failed")
	}
	s.ApplyStreamFrame(teststream.A2UIPreview("turn-1", "rec-0", "", "streaming", 1, pv1.Surface))
	snap := s.Snapshot()
	if snap.WaitingForReply {
		t.Fatal("expected WaitingForReply=false once preview card is visible")
	}
	if len(snap.Messages) != 1 || !snap.Messages[0].A2UIStreaming || !snap.Messages[0].A2UIPending {
		t.Fatalf("unexpected preview snapshot messages: %+v", snap.Messages)
	}
	if snap.CardRetired(pv1.Surface.InstanceID) {
		t.Fatal("active preview instance must not be reported retired")
	}

	// 2. Progressive preview frame 2 (more components).
	pv2, ok := a2ui.CompilePreview(`{"layout":[{"component":"Text","text":"## Building Report"},{"component":"Button","text":"Approve"}]}`, "rec-0", "", 2)
	if !ok {
		t.Fatal("CompilePreview frame 2 failed")
	}
	s.ApplyStreamFrame(teststream.A2UIPreview("turn-1", "rec-0", "", "streaming", 2, pv2.Surface))
	snap = s.Snapshot()
	if len(snap.Messages) != 1 || snap.Messages[0].A2UISurface.Revision != 2 {
		t.Fatalf("expected in-place preview update, got %+v", snap.Messages)
	}

	// 3. Authoritative committed delta promotes preview row in place.
	s.ApplyStreamFrame(teststream.A2UIDeltaWithPreview("turn-1", "ui-1", "live", 1, []map[string]any{
		{
			"version": a2ui.Version,
			"createSurface": map[string]any{
				"surfaceId":  "report-1",
				"instanceId": "inst-1",
				"catalogId":  a2ui.PicoClawCatalogID,
				"components": []map[string]any{
					{"id": "root", "component": "Text", "text": "## Final Report"},
				},
			},
		},
	}, "Final Report", "rec-0"))
	snap = s.Snapshot()
	if len(snap.Messages) != 1 {
		t.Fatalf("expected single promoted card row, got %d messages", len(snap.Messages))
	}
	m := snap.Messages[0]
	if m.A2UIStreaming || m.A2UIPending || !m.Done || m.A2UISurface == nil || m.A2UISurface.InstanceID != "inst-1" {
		t.Fatalf("unexpected promoted row: %+v", m)
	}
	if !snap.CardRetired(pv1.Surface.InstanceID) {
		t.Fatal("promoted preview instance should now be retired")
	}

	// 4. Updating existing card overlays preview in place, then reverts cleanly on clear.
	pvUpdate, ok := a2ui.CompilePreview(`{"surface_id":"report-1","layout":[{"component":"Text","text":"## Updating..."}]}`, "rec-1", "", 1)
	if !ok {
		t.Fatal("CompilePreview update failed")
	}
	s.ApplyStreamFrame(teststream.A2UIPreview("turn-1", "rec-1", "report-1", "streaming", 1, pvUpdate.Surface))
	snap = s.Snapshot()
	if len(snap.Messages) != 1 || !snap.Messages[0].A2UIStreaming || snap.Messages[0].A2UISurface.InstanceID != "inst-1" {
		t.Fatalf("expected in-place overlay on existing card, got %+v", snap.Messages)
	}
	s.ApplyStreamFrame(teststream.A2UIPreview("turn-1", "rec-1", "report-1", "clear", 2, nil))
	snap = s.Snapshot()
	if len(snap.Messages) != 1 || snap.Messages[0].A2UIStreaming || snap.Messages[0].A2UISurface.Revision != 1 {
		t.Fatalf("expected revert to authoritative card on clear, got %+v", snap.Messages)
	}

	// 5. Dangling preview is cleaned up when turn finishes.
	s.ApplyStreamFrame(teststream.A2UIPreview("turn-1", "dangling", "", "streaming", 1, pv1.Surface))
	if len(s.Snapshot().Messages) != 2 {
		t.Fatalf("expected dangling preview row, got %d", len(s.Snapshot().Messages))
	}
	s.ApplyStreamFrame(teststream.RunFinished("turn-1", protocol.TurnCompleted, 100))
	if len(s.Snapshot().Messages) != 1 {
		t.Fatalf("expected dangling preview cleared on turn finish, got %d", len(s.Snapshot().Messages))
	}
}
