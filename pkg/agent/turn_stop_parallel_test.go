package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels/pico"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/session"
	fstools "github.com/sipeed/picoclaw/pkg/tools/fs"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

type stopBatchStore struct {
	session.SessionStore
	results  []transcript.Entry
	failures int
}

func (s *stopBatchStore) AppendEntry(ctx context.Context, key string, entry transcript.Entry) error {
	if entry.Role == "tool" && s.failures > 0 {
		s.failures--
		return errors.New("simulated receipt write failure")
	}
	if err := s.SessionStore.AppendEntry(ctx, key, entry); err != nil {
		return err
	}
	if entry.Role == "tool" {
		s.results = append(s.results, entry)
	}
	return nil
}

type stopBatchTool struct {
	*parTool
	ready  chan struct{}
	result *toolshared.ToolResult
}

func (t *stopBatchTool) Execute(ctx context.Context, _ map[string]any) *toolshared.ToolResult {
	if t.ready != nil {
		close(t.ready)
		<-ctx.Done()
	}
	return t.result
}

type interruptedMediaDelivery struct {
	recordingChannelManager
	started chan struct{}
}

func (m *interruptedMediaDelivery) SendMedia(ctx context.Context, _ bus.OutboundMediaMessage) error {
	close(m.started)
	<-ctx.Done()
	return ctx.Err()
}

func TestStoppedAttachmentRecordsActualDelivery(t *testing.T) {
	for _, phase := range []string{"prepared", "sending"} {
		t.Run(phase, func(t *testing.T) {
			h := newParHarness(t, 1, []providers.ToolCall{parCall("file", "deliver_file", map[string]any{})})
			agent := h.al.registry.GetDefaultAgent()
			store := &stopBatchStore{SessionStore: agent.Sessions}
			agent.Sessions = store
			manager := &interruptedMediaDelivery{started: make(chan struct{})}
			h.al.channelManager = manager
			tool := &stopBatchTool{
				parTool: &parTool{name: "deliver_file"},
				result:  toolshared.MediaResult("Prepared attachment", []string{"media://note"}).WithResponseHandled(),
			}
			ready, want := manager.started, "Check whether it arrived"
			if phase == "prepared" {
				ready, want = make(chan struct{}), "not sent"
				tool.ready = ready
			}
			h.al.RegisterTool(tool)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			opts := makeTestProcessOpts("par-session")
			msg := pico.SessionMessage("room", "msg-delivery")
			opts.Dispatch.InboundContext = &msg.Context
			done := make(chan error, 1)
			go func() {
				_, err := h.al.runAgentLoop(ctx, agent, opts)
				done <- err
			}()
			select {
			case <-ready:
			case <-ctx.Done():
				t.Fatalf("did not reach %s", phase)
			}
			if err := h.al.StopTurnAndWait(ctx, "par-session", msg.Context.UserRecordID); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if phase == "prepared" {
				select {
				case <-manager.started:
					t.Fatal("sent a file after stop")
				default:
				}
			}
			if len(store.results) != 1 || store.results[0].ToolState != "stopped" ||
				!strings.Contains(store.results[0].Content, want) || strings.Contains(store.results[0].Content, toolshared.HandledToolLLMNote) {
				t.Fatalf("incorrect delivery receipt: %+v", store.results)
			}
		})
	}
}

// Both slots are occupied when stop arrives, so the last call is guaranteed
// to be waiting. One of the in-flight calls succeeds despite cancellation.
func TestUserStopParallelBatchKeepsActualResults(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failures int
	}{
		{"normal", 0}, {"transient-write-failure", 1}, {"persistent-write-failure", 2},
	} {
		t.Run(tc.name, func(t *testing.T) { testStoppedParallelBatch(t, tc.failures) })
	}
}

func testStoppedParallelBatch(t *testing.T, failures int) {
	h := newParHarness(t, 2, []providers.ToolCall{
		parCall("early", "fast_success", map[string]any{}),
		parCall("error", "fast_failure", map[string]any{}),
		parCall("busy", "in_flight", map[string]any{}),
		parCall("late", "late_success", map[string]any{}),
		parCall("pending", "write_file", map[string]any{"path": "after-stop.txt", "content": "must not start"}),
	})
	agent := h.al.registry.GetDefaultAgent()
	store := &stopBatchStore{SessionStore: agent.Sessions, failures: failures}
	agent.Sessions = store
	a, b := make(chan struct{}), make(chan struct{})
	h.al.RegisterTool(&stopBatchTool{&parTool{name: "fast_success"}, nil, toolshared.NewToolResult("completed early")})
	h.al.RegisterTool(&stopBatchTool{&parTool{name: "fast_failure"}, nil, toolshared.ErrorResult("original failure")})
	h.al.RegisterTool(&stopBatchTool{&parTool{name: "in_flight"}, a, toolshared.ErrorResult("cancelled")})
	h.al.RegisterTool(&stopBatchTool{&parTool{name: "late_success"}, b, toolshared.NewToolResult("completed late")})
	h.al.RegisterTool(fstools.NewWriteFileTool(agent.Workspace, true))
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := h.al.runAgentLoop(ctx, agent, makeTestProcessOpts("par-session"))
		done <- err
	}()
	for _, active := range []chan struct{}{a, b} {
		select {
		case <-active:
		case <-ctx.Done():
			t.Fatal("parallel calls did not overlap")
		}
	}
	stopErr := h.al.StopTurnAndWait(ctx, "par-session", "")
	turnErr := <-done
	if failures == 2 {
		if !errors.Is(stopErr, errJournalAppend) || !errors.Is(turnErr, errJournalAppend) || len(store.results) != 0 {
			t.Fatalf("result write failure must reach the caller, stop=%v turn=%v stored=%v", stopErr, turnErr, store.results)
		}
		return
	}
	if stopErr != nil || turnErr != nil {
		t.Fatalf("stop=%v turn=%v", stopErr, turnErr)
	}
	if _, err := os.Stat(filepath.Join(agent.Workspace, "after-stop.txt")); !os.IsNotExist(err) {
		t.Fatalf("waiting write_file was dispatched: %v", err)
	}
	history, err := agent.Sessions.GetHistory(ctx, "par-session")
	if err != nil {
		t.Fatal(err)
	}
	clean := sanitizeHistoryForProvider(history)
	want := []struct{ id, state, contains string }{
		{"early", "done", "completed early"},
		{"error", "failed", "original failure"},
		{"busy", "stopped", "partial effects"},
		{"late", "done", "completed late"},
		{"pending", "skipped", "Skipped before execution"},
	}
	if len(store.results) != len(want) || len(clean) != len(want)+3 {
		t.Fatalf("unexpected batch size in journal %d or prompt %d", len(store.results), len(clean))
	}
	for i, expected := range want {
		row, model := store.results[i], clean[i+2]
		if row.ToolCallID != expected.id || row.ToolState != expected.state || model.ToolCallID != expected.id ||
			row.Content != model.Content || !strings.Contains(model.Content, expected.contains) {
			t.Errorf("result %d got %q/%q/%q, expected %+v", i, row.ToolCallID, row.ToolState, model.Content, expected)
		}
	}
}
