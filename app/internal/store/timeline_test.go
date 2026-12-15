package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestTimelineAppliesLiveChangesOnEitherSideOfHistory(t *testing.T) {
	for _, order := range []string{"history first", "socket first"} {
		t.Run(order, func(t *testing.T) {
			chat := &conversation{ctx: t.Context(), history: historyWindow{mode: historyInitial}}
			chat.edits = make(map[string]rowEdit)
			store := &AppStore{chat: chat}
			created := time.Unix(123, 0).UTC()
			history := historyMessages(protocol.SessionDetail{Messages: []protocol.Message{
				{ID: "question", Index: 0, Role: "user", Content: "question"},
				{ID: "deleted", Index: 1, Role: "assistant", Content: "old"},
				{ID: "reply", Index: 2, Role: "assistant", Content: "old", CreatedAt: &created, Attachments: []protocol.Attachment{{Type: "image", URL: "/pico/media/1"}}},
				{ID: "status", Index: 3, Role: "assistant", Content: "kept"},
				{ID: "empty", Index: 4, Role: "assistant", Content: "cleared"},
			}}, "pico")
			install := func() { chat.mergeHistory(history, historyInitial); chat.history.mode = historyIdle }
			if order == "history first" {
				install()
			}
			send := func(kind, id string, payload map[string]any) {
				t.Helper()
				store.ApplyPicoFrame(protocol.PicoFrame{Type: kind, ID: id, Payload: payload})
			}
			send(protocol.TypeMessageDelete, "deleted", nil)
			send(protocol.TypeMessageUpdate, "reply", map[string]any{"content": "revised", "final": true})
			send(protocol.TypeMessageUpdate, "status", map[string]any{"final": true})
			send(protocol.TypeMessageUpdate, "empty", map[string]any{"content": "", "final": true})
			send(protocol.TypeMessageCreate, "new", map[string]any{"content": "following"})
			if order == "socket first" {
				install()
			}
			rows := store.Snapshot().Messages
			var got []string
			for i, r := range rows {
				if chat.index(r.ID) != i {
					t.Fatalf("index mismatch for %q", r.ID)
				}
				got = append(got, r.Text)
			}
			if !reflect.DeepEqual(got, []string{"question", "revised", "kept", "", "following"}) {
				t.Fatalf("got %q", got)
			}
			if !rows[1].CreatedAt.Equal(created) || len(rows[1].Media) != 1 || !rows[1].Done {
				t.Fatalf("lost metadata: %+v", rows[1])
			}
			send(protocol.TypeMessageDelete, "reply", nil)
			send(protocol.TypeMessageUpdate, "new", map[string]any{"content": "last"})
			rows = store.Snapshot().Messages
			if len(rows) != 4 || rows[3].Text != "last" || chat.index("reply") != -1 || len(chat.positions) != 4 {
				t.Fatalf("after deletion: %+v, %+v", rows, chat.positions)
			}
		})
	}
}

func TestTimelineLocalKeysSurviveDeletion(t *testing.T) {
	chat := &conversation{}
	chat.addMessage(ChatMessage{Text: "one"})
	chat.addMessage(ChatMessage{Text: "two"})
	chat.turnStart = 2
	chat.removeMessage(chat.messages[0].ID)
	chat.addMessage(ChatMessage{Text: "three"})
	if len(chat.messages) != 2 || chat.turnStart != 1 || chat.messages[0].ID == chat.messages[1].ID {
		t.Fatalf("timeline = %+v", chat.messageTimeline)
	}
}

func TestRecordedToolBatchSharesLiveIdentity(t *testing.T) {
	chat := &conversation{ctx: t.Context()}
	chat.mergeHistory(historyMessages(protocol.SessionDetail{Messages: []protocol.Message{
		{ID: "a", Role: "assistant", ToolCalls: []protocol.SessionToolCall{{ID: "call", Name: "read_file", Arguments: `{"path":"one"}`}}},
		{ID: "b", Role: "tool", ToolCallID: "call", Content: "first", ToolState: "done"},
	}}, "pico"), historyInitial)
	chat.applyToolFrame("tool_calls", "next:tools", protocol.ChatPayload{
		ToolCalls: []protocol.ChatToolCall{{ID: "call"}},
	}, time.Now())
	store := &AppStore{chat: chat}
	store.ApplyPicoFrame(protocol.PicoFrame{Type: protocol.TypeMessageCreate, ID: "result", Payload: map[string]any{
		"kind": "tool_result", "tool_batch_id": "a:tools", "tool_call_id": "call", "content": "revised", "state": "done",
	}})
	if len(chat.messages) != 2 || chat.messages[1].ToolCard.Output != "" || chat.messages[0].ToolCard.Output != "revised" || chat.messages[0].ToolCard.FilePath != "one" {
		t.Fatalf("replayed same call as a new row: %+v", chat.messages)
	}
}

func TestSnapshotSharesOnlyUnchangedRows(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	s.chat = &conversation{ctx: s.ctx, cancel: func() {}}
	s.chat.addMessage(ChatMessage{ID: "first", Kind: "user", Text: "first"})
	s.chat.addMessage(ChatMessage{ID: "reply", Kind: "assistant", Text: "a"})
	before := s.Snapshot()
	s.ApplyPicoFrame(protocol.PicoFrame{Type: protocol.TypeMessageUpdate, ID: "reply", Payload: map[string]any{"content": "ab", "final": true}})
	after := s.Snapshot()
	if before.Messages[0] != after.Messages[0] || before.Messages[1] == after.Messages[1] || before.Messages[1].Text != "a" || after.Messages[1].Text != "ab" {
		t.Fatalf("stream did not isolate a single edit: before %v after %v", before.Messages, after.Messages)
	}
	s.ApplyPicoFrame(protocol.PicoFrame{Type: protocol.TypeMessageDelete, ID: "first"})
	if len(s.Snapshot().Messages) != 1 || before.Messages[0].Text != "first" || after.Messages[1].Text != "ab" {
		t.Fatal("deletion changed a previous snapshot")
	}
}

func TestClearConfirmationCancelsPageAndKeepsSubsequentSend(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.chat = &conversation{ctx: s.ctx, cancel: func() {}, history: historyWindow{before: 50, request: &historyRequest{cancel: cancel}}}
	for _, row := range []ChatMessage{
		{ID: "old", Text: "history", delivery: deliveryStored},
		{ID: "clear", Text: "/clear", delivery: deliveryAccepted},
		{ID: "new", Text: "question", delivery: deliveryPending},
	} {
		s.chat.addMessage(row)
	}
	s.ApplyPicoFrame(protocol.PicoFrame{Type: protocol.TypeSessionCleared, Payload: map[string]any{"request_id": "clear"}})
	snap := s.Snapshot()
	if ctx.Err() == nil || snap.HistoryBusy || snap.HistoryBefore != 0 || len(snap.Messages) != 2 || snap.Messages[0].ID != "clear" || snap.Messages[1].ID != "new" {
		t.Fatalf("invalid clear result: %+v", snap.Messages)
	}
}

func BenchmarkUpdateLongConversation(b *testing.B) {
	s := NewAppStore(b.Context(), nil, nil)
	defer s.Close()
	s.chat = &conversation{ctx: s.ctx, cancel: func() {}}
	for range 5000 {
		s.chat.addMessage(ChatMessage{Kind: "assistant", Text: "message", Done: true})
	}
	s.chat.addMessage(ChatMessage{ID: "answer", Kind: "assistant"})
	event := protocol.PicoEvent{Type: protocol.TypeMessageUpdate, ID: "answer"}
	event.Payload.Content = new("next chunk")
	b.ReportAllocs()
	for b.Loop() {
		s.receivePicoFrame(s.chat, nil, event)
		if snap := s.Snapshot(); len(snap.Messages) != 5001 || snap.Messages[5000].Text != "next chunk" {
			b.Fatal("missed update")
		}
	}
}
