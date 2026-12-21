package store

import (
	"encoding/json"
	"errors"
	"github.com/sipeed/picoclaw/app/internal/teststream"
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

func TestOfflineMessageSurvivesSwitch(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/info", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "test"})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	gateway := await(t, s.ConnectRemote(srv.URL, "token"))
	if err := s.NewChat(gateway.ID); err != nil {
		t.Fatal(err)
	}
	first := s.Snapshot().ActiveSession
	if _, active, recent := s.ChatSessions(); active != first.ChatID || len(recent) != 0 {
		t.Fatalf("empty chat: active=%q recent=%v", active, recent)
	}
	id, err := s.SendMessage("keep this")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, recent := s.ChatSessions(); len(recent) != 1 || recent[0] != first {
		t.Fatalf("first queued message: recent=%v", recent)
	}
	if err = s.NewChat(gateway.ID); err != nil {
		t.Fatal(err)
	}
	_, _, sessions := s.ChatSessions()
	if len(s.Snapshot().Messages) != 0 || !slices.Contains(sessions, first) {
		t.Fatal("pending chat missing or leaked")
	}
	if err = s.OpenSession(gateway.ID, first); err != nil {
		t.Fatal(err)
	}
	if rows := s.Snapshot().Messages; len(rows) != 1 || rows[0].ID != id || !rows[0].Queued {
		t.Fatalf("pending: %+v", rows)
	}
	if err = s.NewChat(gateway.ID); err != nil {
		t.Fatal(err)
	}
	sent := make(chan string, 2)
	mux.HandleFunc("/pico/ws", func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		if !teststream.Welcome(ws) {
			return
		}
		var frame protocol.StreamFrame
		if ws.ReadJSON(&frame) == nil {
			_ = teststream.Send(ws, teststream.InputAck(frame.ID, ""))
			_, _, _ = ws.ReadMessage()
			sent <- frame.ID
		}
	})
	s.ReconnectAll()
	select {
	case got := <-sent:
		if got != id {
			t.Fatalf("replayed %s instead of %s", got, id)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("inactive chat did not send or close after ack")
	}
}

func TestManualChatCancelsPendingMainLookup(t *testing.T) {
	started, canceled := make(chan struct{}), make(chan struct{})
	socketIDs := make(chan string, 4)
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/info":
			_ = json.NewEncoder(w).Encode(protocol.GatewayInfo{GatewayID: "test"})
		case "/pico/ws":
			ws, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close()
			if !teststream.Welcome(ws) {
				return
			}
			socketIDs <- r.URL.Query().Get("session_id")
			_, _, _ = ws.ReadMessage()
		case "/v1/sessions":
			if r.URL.Query().Get("pico_chat_id") != "main" {
				_, _ = w.Write([]byte("[]"))
				return
			}
			close(started)
			<-r.Context().Done()
			close(canceled)
		default:
			http.NotFound(w, r)
		}
	}))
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
	gateway := await(t, app.ConnectRemote(srv.URL, "test-token"))
	if err := app.OpenMainChat(gateway.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("the history lookup did not start")
	}
	s := waitSnapshot(t, app, changes, func(s Snapshot) bool { return s.ChatConnected })
	if !s.ChatLoading || s.CanSend || s.ActiveSession.ChatID != "main" || <-socketIDs != "main" {
		t.Fatalf("unexpected state during lookup: %+v", s)
	}
	app.ApplyControlEvent(gateway.ID, protocol.ControlEvent{
		Kind: "agent.turn.start", Scope: json.RawMessage(`{"channel":"slack","chat_id":"main","session_key":"other-channel"}`),
	})
	if key := app.Snapshot().ActiveSession.Key; key != "" {
		t.Fatalf("event from a different channel took over the main chat: %s", key)
	}
	if err := app.NewChat(gateway.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-canceled:
	case <-time.After(4 * time.Second):
		t.Fatal("switching chats did not cancel main history")
	}
	s = waitSnapshot(t, app, changes, func(s Snapshot) bool { return s.ChatConnected })
	if id := s.ActiveSession.ChatID; id == "" || id == "main" || id != <-socketIDs || !s.CanSend || s.ChatLoading || s.HistoryFailed {
		t.Fatalf("manual chat was affected by late history: %+v", s)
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
			if !teststream.Welcome(ws) {
				return
			}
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
	app.Notify = func(Change) {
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
		Payload: json.RawMessage(`{"token":"approval-token","tool_call_id":"exec-1","command":"ls -la","reason":"review"}`),
	}
	app.ApplyControlEvent(saved.ID, event)
	app.ApplyControlEvent(saved.ID, event)
	snapshot := app.Snapshot()
	if len(snapshot.Approvals) != 1 || len(snapshot.Messages) != 1 || snapshot.Messages[0].ApprovalCard.Status != "pending" ||
		len(snapshot.FeedGroups[0].Entries) != 1 || snapshot.ActiveSession.Key != "agent:pico:active" {
		t.Fatalf("approval request did not merge: %+v", snapshot)
	}
	teststream.Apply(app, teststream.InSession(chatID, teststream.Approval("", "approval-pico", protocol.ApprovalActivityContent{
		Token:     "approval-token",
		Command:   "ls -la",
		Text:      "Review this request",
		ExpiresAt: protocol.EventTime{Time: time.Now().Add(time.Minute)},
	}))...)
	snapshot = app.Snapshot()
	if len(snapshot.Approvals) != 1 || snapshot.Approvals[0].ToolCallID != "exec-1" || snapshot.Messages[0].ApprovalCard.ToolCallID != "exec-1" {
		t.Fatal("a legacy frame without tool_call_id erased the control event's call identity")
	}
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

func TestLegacyExpiryNoticeMatchesOnlyExpiredRequest(t *testing.T) {
	chat := conversation{messages: []*ChatMessage{{ApprovalCard: &ApprovalCard{Approval: protocol.Approval{Token: "old", Command: "ls", ExpiresAt: time.Unix(1, 0)}, Status: "pending"}}}}
	if !chat.duplicateExpiryNotice("Approval request old expired; the MCP App tool call was denied.") {
		t.Fatal("duplicate legacy receipt")
	}
	for _, notice := range []string{"Approval response received.", "Approval request other expired; the unknown command was denied.", "Approval request old expired; the command needs review."} {
		if chat.duplicateExpiryNotice(notice) {
			t.Fatalf("suppressed unrelated notice %q", notice)
		}
	}
}

func TestApplyStreamFrame(t *testing.T) {
	app := NewAppStore(t.Context(), nil, nil)
	defer app.Close()
	node := &gatewayState{ctx: app.ctx}
	app.chat = &conversation{gateway: node, ctx: app.ctx, cancel: func() {}, session: protocol.SessionSummary{ChatID: "room"}}
	apply := func(frames ...protocol.StreamFrame) {
		teststream.Apply(app, teststream.InSession("room", frames...)...)
	}
	apply(teststream.RunStarted("q", time.Time{}))
	apply(teststream.AssistantText("", "answer", "hel", false)...)
	apply(
		teststream.TextContent("", "answer", "hello", true),
		teststream.TextEnd("", protocol.TextMessageEndPayload{
			MessageID: "answer",
			Final:     true,
			ModelName: "primary",
			Usage: &protocol.UsageMeta{
				UsageTotals: protocol.UsageTotals{
					InputTokens:     100,
					OutputTokens:    32,
					CacheReadTokens: 50,
					CostUSD:         0.25,
				},
			},
		}),
		teststream.Media("", protocol.MediaEventValue{
			MessageID:   "answer",
			Attachments: []protocol.Attachment{{Type: "image", URL: "/pico/media/one"}},
		}),
	)
	apply(teststream.ToolCall("", "calls", 0, "call-1", "read_file", `{"path":"README.md"}`, "")...)
	apply(teststream.ToolCall("", "calls", 1, "call-2", "list_files", "", "")...)
	apply(
		teststream.ToolOutput("", "result", "calls", "call-1", "working"),
		teststream.ToolResult("", "result-final", "calls", "call-1", "complete", "done", ""),
		teststream.ToolFeedback("", "feedback", "Checking files", "run"),
		teststream.ToolFeedback("", "feedback", "Checked files", "run"),
	)
	apply(teststream.Thought("", "thought", "reasoning", false)...)
	apply(
		teststream.Failover("", protocol.ModelFailoverEventValue{
			MessageID: "fallback",
			Failover: &protocol.FailoverInfo{
				FallbackModel: "second",
				Failures:      []protocol.FailoverFailure{{Model: "first", Reason: "rate_limit"}},
			},
		}),
		teststream.Approval("", "approval", protocol.ApprovalActivityContent{
			Token:     "token",
			Command:   "ls -la",
			ExpiresAt: protocol.EventTime{Time: time.UnixMilli(1000)},
		}),
		teststream.ApprovalDelta("", "expiry", protocol.ApprovalActivityContent{Token: "token", Status: "expired", Notice: "Approval request token expired; the unknown command was denied."}),
		teststream.ApprovalDelta("", "legacy", protocol.ApprovalActivityContent{Notice: "Approval request token expired; the unknown command was denied."}),
		teststream.ContextUsage(protocol.ChatContextUsage{UsedTokens: 1200, TotalTokens: 8000, Percent: 15}),
		teststream.Compaction("compact", "running"),
	)
	if !app.Snapshot().Usage.Compacting {
		t.Fatal("compaction did not start")
	}
	apply(
		teststream.Compaction("done", "completed"),
		teststream.RunFinished("q", protocol.TurnCompleted, 0),
	)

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
		snapshot.Activity[4].State != "stopped" || snapshot.Activity[5].Kind != "compaction" || snapshot.Activity[5].State != "done" {
		t.Fatalf("unexpected activity %+v", snapshot.Activity)
	}
	u := snapshot.Usage
	if u.Percent != 15 || u.UsedTokens != 1200 || u.TotalTokens != 8000 || u.Model != "primary" ||
		u.CacheHitPct != 50 || u.CostUSD != 0.25 || u.Compacting || snapshot.Typing {
		t.Fatalf("unexpected context usage %+v, typing=%v", u, snapshot.Typing)
	}
}

func TestHistoryMessagesProjectsAssistantAttachments(t *testing.T) {
	detail := protocol.SessionDetail{
		SessionSummary: protocol.SessionSummary{Channel: "pico"},
		Messages: []protocol.Message{
			{ID: "m1", Role: "assistant", Attachments: []protocol.Attachment{{Type: "image", Filename: "cat.png", URL: "/pico/media/img-1", ContentType: "image/png"}}},
			{ID: "m2", Role: "assistant", Attachments: []protocol.Attachment{{Type: "file", Filename: "report.txt", URL: "/pico/media/file-1", ContentType: "text/plain"}}},
			{ID: "m3", Role: "assistant", Attachments: []protocol.Attachment{{Type: "audio", Filename: "voice.mp3", URL: "/pico/media/aud-1", ContentType: "audio/mpeg"}}},
		},
	}
	rows, _ := historyMessages(detail, "pico")
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	if rows[0].Kind != "assistant" || len(rows[0].Media) != 1 || rows[0].Media[0].URL != "/pico/media/img-1" {
		t.Fatalf("unexpected image row: %+v", rows[0])
	}
	if rows[1].Kind != "artifact" || rows[1].ArtifactCard == nil || rows[1].ArtifactCard.Title != "report.txt" {
		t.Fatalf("unexpected artifact row: %+v", rows[1])
	}
	if rows[2].Kind != "voice" || len(rows[2].Media) != 1 || rows[2].Media[0].URL != "/pico/media/aud-1" {
		t.Fatalf("unexpected voice row: %+v", rows[2])
	}
}

func TestThoughtFrameLifecycle(t *testing.T) {
	app := NewAppStore(t.Context(), nil, nil)
	defer app.Close()
	app.chat = &conversation{ctx: app.ctx, cancel: func() {}}
	apply := func(frames ...protocol.StreamFrame) Snapshot {
		teststream.Apply(app, frames...)
		return app.Snapshot()
	}

	start := teststream.RunStarted("first", time.UnixMilli(1234))
	apply(start)
	s := apply(teststream.Thought("", "step", "  ", false)...)
	if !s.WaitingForReply || len(s.Messages) != 0 {
		t.Fatalf("empty thought replaced waiting state: %+v", s.Messages)
	}
	apply(teststream.Thought("", "step", "partial", false)...)
	app.chat.pauseTurn() // socket disconnected mid-thought
	if replay := apply(start); !replay.Typing || replay.WaitingForReply || len(replay.Turns) != 1 {
		t.Fatal("replayed RUN_STARTED created another turn")
	}
	apply(teststream.Thought("", "step", "complete", false)...)
	s = apply(teststream.ThoughtEnd("", "step", "done"))
	if s.WaitingForReply || len(s.Messages) != 1 || !s.Messages[0].Done || s.Messages[0].Text != "complete" ||
		len(s.Activity) != 1 || s.Activity[0].Output != "complete" || s.Activity[0].State != "done" {
		t.Fatalf("metadata-only update lost the thought: %+v, %+v", s.Messages, s.Activity)
	}
	apply(teststream.Retract("step"))
	apply(teststream.Thought("", "step", "in progress", false)...)
	s = apply(teststream.RunFinished("first", protocol.TurnStopped, 0))
	if len(s.Messages) != 1 || !s.Messages[0].Stopped || !s.Messages[0].Done ||
		s.Messages[0].Text != "in progress" || s.Activity[0].State != "stopped" {
		t.Fatalf("interrupted thought was not retained: %+v, %+v", s.Messages, s.Activity)
	}
	s = apply(teststream.Retract("step"))
	if s.WaitingForReply || len(s.Messages) != 0 {
		t.Fatalf("cancelled thought is still visible: %+v", s.Messages)
	}
	apply(teststream.UserText("", "step", "another request")...)
	apply(teststream.RunStarted("step", time.Time{}))
	if !apply(teststream.InputRejected("different", "", "")).WaitingForReply {
		t.Fatal("unrelated request error interrupted the current turn")
	}
	if apply(teststream.InputRejected("step", "", "")).WaitingForReply {
		t.Fatal("failed request left a waiting indicator")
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
