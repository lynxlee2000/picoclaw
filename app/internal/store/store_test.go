package store

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type fakeSecrets struct {
	data  map[string][]byte
	onSet func()
}

func (f *fakeSecrets) Get(key string) ([]byte, error) {
	if value, ok := f.data[key]; ok {
		return slices.Clone(value), nil
	}
	return nil, ErrSecretNotFound
}

func (f *fakeSecrets) Set(key string, value []byte) error {
	f.data[key] = slices.Clone(value)
	if fn := f.onSet; fn != nil {
		f.onSet = nil
		fn()
	}
	return nil
}

func (f *fakeSecrets) Delete(key string) error {
	delete(f.data, key)
	return nil
}

func TestRegistrySaveDedupRemove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateways.json")
	registry := NewRegistry(path, &fakeSecrets{data: make(map[string][]byte)})
	if err := os.WriteFile(path, []byte(`[{"ID":"a","Name":"first"},{"ID":"a","Name":"duplicate"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if saved, err := registry.List(); err != nil || len(saved) != 1 || saved[0].Name != "first" {
		t.Fatalf("loaded registry: %+v %v", saved, err)
	}
	for _, update := range []string{"new-name", "latest-name"} {
		if err := registry.Save(SavedGateway{ID: "a", Name: update, Endpoint: "https://example.invalid"}, "secret"); err != nil {
			t.Fatal(err)
		}
	}
	if saved, err := registry.List(); err != nil || len(saved) != 1 || saved[0].Name != "latest-name" {
		t.Fatalf("updated registry: %+v %v", saved, err)
	}
	if data, err := os.ReadFile(path); err != nil || strings.Contains(string(data), "secret") {
		t.Fatalf("credential appeared in registry: %s %v", data, err)
	}
	if token, err := registry.Token("a"); err != nil || token != "secret" {
		t.Fatalf("stored token: %q %v", token, err)
	}
	if err := registry.Remove("a"); err != nil {
		t.Fatal(err)
	}
	if saved, err := registry.List(); err != nil || len(saved) != 0 {
		t.Fatalf("registry after remove: %+v %v", saved, err)
	}
	if _, err := registry.Token("a"); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("credential remained after remove: %v", err)
	}
}

func TestRegistryRollsBackSecretOnDiskFailure(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "data")
	path := filepath.Join(parent, "gateways.json")
	secrets := &fakeSecrets{data: make(map[string][]byte)}
	registry := NewRegistry(path, secrets)
	saved := SavedGateway{ID: "a", Name: "Gateway"}
	if err := registry.Save(saved, "old"); err != nil {
		t.Fatal(err)
	}
	secrets.onSet = func() {
		if err := os.Rename(parent, parent+"-old"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(parent, []byte("blocked"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := registry.Save(saved, "new"); err == nil {
		t.Fatal("save should fail when the registry directory disappears")
	}
	if token, err := registry.Token("a"); err != nil || token != "old" {
		t.Fatalf("previous credential was lost: %q, %v", token, err)
	}
}

func await[T any](t *testing.T, result <-chan Result[T]) T {
	t.Helper()
	select {
	case r := <-result:
		if r.Err != nil {
			t.Fatal(r.Err)
		}
		return r.Value
	case <-time.After(4 * time.Second):
		t.Fatal("store action timed out")
		var zero T
		return zero
	}
}

func waitSnapshot(t *testing.T, app *AppStore, changes <-chan struct{}, ready func(Snapshot) bool) Snapshot {
	t.Helper()
	timer := time.NewTimer(4 * time.Second)
	defer timer.Stop()
	for {
		snapshot := app.Snapshot()
		if ready(snapshot) {
			return snapshot
		}
		select {
		case <-changes:
		case <-timer.C:
			t.Fatalf("store state did not converge: %+v", snapshot)
		}
	}
}

func TestIncrementalControlEvents(t *testing.T) {
	var sessions, approvals, feed atomic.Int32
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/info":
			_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "alpha", OwnerName: "Alpha"})
		case "/v1/events":
			ws, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close()
			_ = ws.WriteJSON(protocol.EventFrame{Type: "hello", Epoch: "first"})
			for {
				if _, _, err := ws.ReadMessage(); err != nil {
					return
				}
			}
		case "/pico/ws":
			ws, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close()
			for {
				if _, _, err := ws.ReadMessage(); err != nil {
					return
				}
			}
		case "/v1/sessions":
			call := sessions.Add(1)
			list := []protocol.SessionSummary{{Key: "initial"}}
			if call > 1 {
				list = append(list, protocol.SessionSummary{Key: "updated"})
			}
			_ = json.NewEncoder(w).Encode(list)
		case "/v1/approvals":
			approvals.Add(1)
			_, _ = w.Write([]byte("[]"))
		case "/v1/feed":
			feed.Add(1)
			_, _ = w.Write([]byte("[]"))
		default:
			t.Errorf("unexpected HTTP request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	registry := NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), &fakeSecrets{data: make(map[string][]byte)})
	app := NewAppStore(t.Context(), registry, nil)
	defer app.Close()
	changes := make(chan struct{}, 1)
	app.Notify = func() {
		select {
		case changes <- struct{}{}:
		default:
		}
	}
	saved := await(t, app.ConnectRemote(srv.URL, "token"))
	waitSnapshot(t, app, changes, func(s Snapshot) bool { return len(s.Gateways[0].Sessions) == 1 })
	if err := app.NewChat(saved.ID); err != nil {
		t.Fatal(err)
	}
	chatID := app.Snapshot().ActiveSession.ChatID
	scope, _ := json.Marshal(eventScope{ChatID: "pico:" + chatID, SessionKey: "agent:pico:active"})
	event := protocol.ControlEvent{
		ID: "req", Kind: "agent.approval.requested", Time: time.Now(), Scope: scope,
		Payload: json.RawMessage(`{"token":"approval-token","command":"ls -la","reason":"review"}`),
	}
	app.ApplyControlEvent(saved.ID, event)
	app.ApplyControlEvent(saved.ID, event)
	snapshot := app.Snapshot()
	if len(snapshot.Approvals) != 1 || len(snapshot.Messages) != 1 || snapshot.Messages[0].ApprovalCard.Status != "pending" ||
		len(snapshot.FeedGroups[0].Entries) != 1 || snapshot.ActiveSession.Key != "agent:pico:active" {
		t.Fatalf("approval request did not merge: %+v", snapshot)
	}
	app.ApplyPicoFrame(protocol.PicoFrame{Type: "message.create", SessionID: chatID, Payload: map[string]any{
		"message_id": "approval-pico", "kind": "approval", "content": "Review this request",
		"approval": map[string]any{"token": "approval-token", "command": "ls -la", "expires_at": time.Now().Add(time.Minute).UnixMilli()},
	}})
	event.ID, event.Kind = "resolved", "agent.approval.resolved"
	event.Payload = json.RawMessage(`{"token":"approval-token","status":"denied"}`)
	app.ApplyControlEvent(saved.ID, event)
	snapshot = app.Snapshot()
	if len(snapshot.Approvals) != 0 || len(snapshot.Messages) != 1 || snapshot.Messages[0].ApprovalCard.Status != "denied" ||
		snapshot.Messages[0].Text != "Review this request" || snapshot.Activity[0].State != "denied" {
		t.Fatalf("approval resolution did not merge: %+v", snapshot)
	}
	if sessions.Load() != 1 || feed.Load() != 1 || approvals.Load() != 1 {
		t.Fatalf("approval events triggered HTTP refresh: sessions=%d feed=%d approvals=%d", sessions.Load(), feed.Load(), approvals.Load())
	}

	app.ApplyControlEvent(saved.ID, protocol.ControlEvent{
		ID: "cron", Kind: "cron.job.completed", Time: time.Now(), Payload: json.RawMessage(`{"job_name":"Backup"}`),
	})
	app.ApplyControlEvent(saved.ID, protocol.ControlEvent{Kind: "agent.turn.end"})
	waitSnapshot(t, app, changes, func(s Snapshot) bool { return len(s.Gateways[0].Sessions) == 2 })
	if sessions.Load() != 2 || feed.Load() != 1 || approvals.Load() != 1 {
		t.Fatalf("session event triggered excess HTTP: sessions=%d feed=%d approvals=%d", sessions.Load(), feed.Load(), approvals.Load())
	}
	if got := app.Snapshot().FeedGroups[0].Entries[0]; got.ID != "cron" || got.Description != "Backup" {
		t.Fatalf("missing live feed entry: %+v", got)
	}
}

func TestApplyPicoFrame(t *testing.T) {
	app := NewAppStore(t.Context(), nil, nil)
	defer app.Close()
	node := &gatewayState{ctx: app.ctx}
	app.chat = &conversation{gateway: node, ctx: app.ctx, cancel: func() {}, session: protocol.SessionSummary{ChatID: "room"}}
	apply := func(frameType, id string, p map[string]any) {
		app.ApplyPicoFrame(protocol.PicoFrame{Type: frameType, ID: id, SessionID: "room", Payload: p})
	}
	apply("typing.start", "", nil)
	apply("message.create", "answer", map[string]any{"content": "hel"})
	apply("message.update", "answer", map[string]any{
		"content": "hello", "final": true, "model_name": "primary",
		"usage": map[string]any{"input_tokens": 100, "output_tokens": 32, "cache_read_tokens": 50, "cost_usd": 0.25},
	})
	apply("media.create", "answer", map[string]any{"attachments": []protocol.Attachment{{Type: "image", URL: "/pico/media/one"}}})
	apply("message.create", "calls", map[string]any{
		"kind": "tool_calls", "tool_calls": []any{
			map[string]any{"id": "call-1", "function": map[string]any{"name": "read_file", "arguments": `{"path":"README.md"}`}},
			map[string]any{"id": "call-2", "function": map[string]any{"name": "list_files"}},
		},
	})
	apply("message.create", "result", map[string]any{"kind": "tool_result", "tool_call_id": "call-1", "content": "working", "final": false})
	apply("message.update", "result", map[string]any{"content": "complete", "final": true})
	apply("message.create", "feedback", map[string]any{"kind": "tool_feedback", "content": "Checking files"})
	apply("message.update", "feedback", map[string]any{"content": "Checked files"})
	apply("message.create", "thought", map[string]any{"kind": "thought", "content": "reasoning"})
	apply("message.create", "fallback", map[string]any{
		"kind": "model_failover", "model_failover": map[string]any{
			"fallback_model": "second", "failures": []any{map[string]any{"model": "first", "reason": "rate_limit"}},
		},
	})
	apply("message.create", "approval", map[string]any{
		"kind": "approval", "approval": map[string]any{"token": "token", "command": "ls -la", "expires_at": int64(1000)},
	})
	apply("approval.resolved", "", map[string]any{"token": "token", "status": "expired"})
	apply("context.usage", "", map[string]any{
		"context_usage": map[string]any{"used_tokens": 1200.0, "total_tokens": 8000.0, "used_percent": 15.0},
	})
	apply("session.compaction", "compact", map[string]any{"phase": "running"})
	if !app.Snapshot().Usage.Compacting {
		t.Fatal("compaction did not start")
	}
	apply("session.compaction", "done", map[string]any{"phase": "completed"})
	apply("typing.stop", "", nil)

	snapshot := app.Snapshot()
	wantKinds := []string{"assistant", "tool", "tool", "tool", "thought", "failover", "approval"}
	if len(snapshot.Messages) != len(wantKinds) {
		t.Fatalf("message cardinality: %+v", snapshot.Messages)
	}
	for i, kind := range wantKinds {
		if snapshot.Messages[i].Kind != kind {
			t.Fatalf("message %d has kind %q, want %q", i, snapshot.Messages[i].Kind, kind)
		}
	}
	m := snapshot.Messages
	if m[0].Text != "hello" || !m[0].Done || len(m[0].Media) != 1 || m[0].UsageMeta.OutputTokens != 32 {
		t.Fatalf("streamed reply was lost: %+v", m[0])
	}
	if card := m[1].ToolCard; card.CallID != "call-1" || card.Name != "read_file" ||
		card.FilePath != "README.md" || card.Output != "complete" || card.State != "done" {
		t.Fatalf("tool result failed to update its card: %+v", card)
	}
	if m[2].ToolCard.CallID != "call-2" || m[3].ToolCard.Output != "Checked files" ||
		m[4].Text != "reasoning" || m[5].FailoverInfo.FallbackModel != "second" ||
		m[6].ApprovalCard.Status != "expired" || !m[6].ApprovalCard.ExpiresAt.Equal(time.UnixMilli(1000)) {
		t.Fatalf("structured messages failed to update: %+v", m)
	}
	if len(snapshot.Activity) != 6 || snapshot.Activity[0].Output != "complete" ||
		snapshot.Activity[4].State != "stopped" || snapshot.Activity[5].Title != "Context compacted" {
		t.Fatalf("unexpected activity %+v", snapshot.Activity)
	}
	u := snapshot.Usage
	if u.Percent != 15 || u.UsedTokens != 1200 || u.TotalTokens != 8000 || u.Model != "primary" ||
		u.CacheHitPct != 50 || u.CostUSD != 0.25 || u.Compacting || snapshot.Typing {
		t.Fatalf("unexpected context usage %+v, typing=%v", u, snapshot.Typing)
	}
}

func TestSessionTreeGroupsForks(t *testing.T) {
	groups := GroupSessions([]protocol.SessionSummary{
		{Key: "grandchild", ForkedFrom: "child"},
		{Key: "orphan", ForkedFrom: "missing"},
		{Key: "parent"},
		{Key: "child", ForkedFrom: "parent"},
		{Key: "independent"},
	})
	if len(groups) != 3 || groups[0].Session.Key != "orphan" || groups[1].Session.Key != "parent" ||
		len(groups[1].Forks) != 2 || groups[1].Forks[0].Key != "child" || groups[1].Forks[1].Key != "grandchild" ||
		groups[2].Session.Key != "independent" {
		t.Fatalf("session groups: %+v", groups)
	}
}

func TestFeedGroupingAndFormatting(t *testing.T) {
	now := time.Date(2026, 12, 5, 3, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	gateway := SavedGateway{ID: "a", Name: "Alpha"}
	entries := []FeedEntry{
		FormatFeedEntry(gateway, protocol.ControlEvent{Kind: "control.workspace.updated", Time: now.AddDate(0, 0, -5), Payload: json.RawMessage(`{"path":"SOUL.md"}`)}),
		FormatFeedEntry(gateway, protocol.ControlEvent{Kind: "cron.job.completed", Time: now.Add(-4 * time.Hour), Payload: json.RawMessage(`{"job_name":"Backup"}`)}),
		FormatFeedEntry(gateway, protocol.ControlEvent{
			Kind: "agent.approval.requested", Time: now.Add(-time.Hour), Payload: json.RawMessage(`{"command":"ls -la"}`),
			Scope: json.RawMessage(`{"session_key":"agent:pico:abc"}`), Source: json.RawMessage(`{"component":"agent","name":"Pico"}`),
		}),
	}
	groups := GroupFeed(now, entries)
	if len(groups) != 3 || groups[0].Title != "Today" || groups[1].Title != "Yesterday" || groups[2].Title != "Earlier" {
		t.Fatalf("feed groups: %+v", groups)
	}
	approval := groups[0].Entries[0]
	if approval.Title != "Approval requested" || !approval.Attention || approval.Icon != "shield" ||
		approval.Description != "ls -la" || approval.GatewayName != "Alpha" || approval.SessionKey != "agent:pico:abc" ||
		groups[1].Entries[0].Description != "Backup" || groups[2].Entries[0].Description != "SOUL.md" {
		t.Fatalf("feed entries: %+v", groups)
	}
}
