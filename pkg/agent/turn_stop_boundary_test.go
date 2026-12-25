package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/session"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

type stopBoundaryManager struct {
	ContextManager
	started chan struct{}
	release chan struct{}
	key     string
	phase   string
}

func (m *stopBoundaryManager) Assemble(ctx context.Context, req *AssembleRequest) (*AssembleResponse, error) {
	// Finalize assembles usage after committing the reply. Pause there so
	// StopTurnAndWait races with the committed turn, not the initial prompt.
	if m.phase == "final" && req.SessionKey == m.key {
		history, err := req.tools.agent.Sessions.GetHistory(ctx, req.SessionKey)
		if err != nil {
			return nil, err
		}
		if len(history) == 2 && history[1].Role == "assistant" {
			close(m.started)
			select {
			case <-m.release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	if m.phase == "assemble" && req.SessionKey == m.key {
		select {
		case <-m.started:
			return nil, ctx.Err()
		default:
			close(m.started)
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return m.ContextManager.Assemble(ctx, req)
}

func TestUserStopDuringFinalCommit(t *testing.T) {
	al, agent, cleanup := newTurnCoordTestLoop(t, &simpleConvProvider{})
	defer cleanup()
	key := "stop-finalize"
	cm := &stopBoundaryManager{al.contextManager, make(chan struct{}), make(chan struct{}), key, "final"}
	al.contextManager = cm
	opts := makeTestProcessOpts(key)
	opts.Dispatch.InboundContext = &bus.InboundContext{UserRecordID: "r1", ReplyRecordID: "r1-reply"}
	opts.EnableSummary = true
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var content string
	done := make(chan error, 1)
	go func() {
		var err error
		content, err = al.runAgentLoop(ctx, agent, opts)
		done <- err
	}()
	select {
	case <-cm.started:
	case err := <-done:
		t.Fatalf("no final usage calculation: %v", err)
	case <-ctx.Done():
		t.Fatal("timeout")
	}
	pre, err := agent.Sessions.GetHistory(ctx, key)
	if err != nil || len(pre) != 2 || pre[1].Role != "assistant" {
		t.Fatalf("expected complete answer before stop but got %+v err=%v", pre, err)
	}
	if err := al.StopTurnAndWait(ctx, key, "r1"); !errors.Is(err, ErrTurnChanged) {
		t.Errorf("stop after final commit: %v", err)
	}
	close(cm.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	history, err := agent.Sessions.GetHistory(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[1].Content != pre[1].Content || content != pre[1].Content {
		t.Errorf("answer stored before stop and retained %q, but returned %q", pre[1].Content, content)
	}
}

func TestUserStopDuringContinuationSetup(t *testing.T) {
	al, agent, cleanup := newTurnCoordTestLoop(t, &simpleConvProvider{})
	defer cleanup()
	key := "stop-continuation"
	cm := &stopBoundaryManager{al.contextManager, make(chan struct{}), make(chan struct{}), key, "assemble"}
	al.contextManager = cm
	entry := turnInput{
		Entry:  transcript.Entry{Message: providers.Message{Role: "user", Content: "second direction"}, ID: "r2"},
		origin: &bus.InboundContext{Channel: "pico", ChatID: "pico:test", UserRecordID: "r2", ReplyRecordID: "r2-reply"},
	}
	al.scheduler.requeue(key, steeringBatch{entry})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := al.continueSession(ctx, key, "pico", "pico:test"); done <- err }()
	select {
	case <-cm.started:
	case err := <-done:
		t.Fatalf("no prompt assembly: %v", err)
	case <-ctx.Done():
		t.Fatal("timeout")
	}
	claimed, err := agent.Sessions.GetHistory(ctx, key)
	if err != nil || len(claimed) != 1 || claimed[0].Content != entry.Content {
		t.Fatalf("continuation was not persisted before assembly: %+v err=%v", claimed, err)
	}
	if err := al.StopTurnAndWait(ctx, key, "r2"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	history, err := agent.Sessions.GetHistory(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].Content != entry.Content || history[1].Role != "assistant" {
		t.Error("claimed continuation r2 lost during setup")
	}
}

func TestUserStopCannotCancelCommittedPublication(t *testing.T) {
	al, agent, cleanup := newTurnCoordTestLoop(t, &simpleConvProvider{})
	defer cleanup()
	const key = "publishing"
	w := al.scheduler.slotLocked(key).claim(t.Context())
	defer al.finishSession(key, w)
	answer, err := al.runAgentLoop(w.turnContext(), agent, makeTestProcessOpts(key))
	if err != nil || answer == "" || al.getActiveTurnState(key) != nil {
		t.Fatalf("missing committed answer %q: %v", answer, err)
	}
	for _, stage := range []string{"after release", "before publish"} {
		if stage == "before publish" {
			al.scheduler.nextInput(key, w)
		}
		result, err := al.stopActiveTurnForSession(key)
		if err != nil || result.Stopped || w.ctx.Err() != nil {
			t.Fatalf("%s: stop cancelled the committing worker: %+v %v", stage, result, err)
		}
	}
	al.scheduler.finishPublication(w)
	if result, err := al.stopActiveTurnForSession(key); err != nil || !result.Stopped || w.ctx.Err() == nil {
		t.Fatalf("pending preparation did not become cancellable: %+v %v", result, err)
	}
}

func TestContinuationInputsAppearOnceInPromptAndJournal(t *testing.T) {
	for _, engine := range []string{"legacy", "seahorse"} {
		t.Run(engine, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Agents.Defaults.ContextManager = engine
			provider := &turnProfileCaptureProvider{}
			al := newTurnProfileAgentLoop(t, cfg, provider)
			defer al.Close()
			if _, ok := al.contextManager.(*seahorseContextManager); (engine == "seahorse") != ok {
				t.Fatal("unexpected context engine")
			}
			al.scheduler.mode = SteeringAll
			const key = "continuation"
			for _, prompt := range []string{"first correction", "second correction"} {
				if err := al.enqueueSteeringMessage(key, "main", providers.Message{Role: "user", Content: prompt}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := al.Continue(t.Context(), key, "test", "chat"); err != nil {
				t.Fatal(err)
			}
			history, err := al.registry.GetDefaultAgent().Sessions.GetHistory(t.Context(), key)
			if err != nil {
				t.Fatal(err)
			}
			for _, messages := range [][]providers.Message{history, provider.messages} {
				var prompts []string
				for _, m := range messages {
					if m.Role == "user" {
						prompts = append(prompts, m.Content)
					}
				}
				if strings.Join(prompts, "|") != "first correction|second correction" {
					t.Fatalf("wrong user messages: %q", prompts)
				}
			}
		})
	}
}

type stoppedStreamingProvider struct {
	configuredStreamingProvider
	visible chan struct{}
}

func (p *stoppedStreamingProvider) ChatStreamEvents(ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any, update func(providers.StreamChunk)) (*providers.LLMResponse, error) {
	update(providers.StreamChunk{Content: "live-text"})
	close(p.visible)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestStopFinalizesStreamsAcrossChannels(t *testing.T) {
	for _, channel := range []string{"pico", "wecom"} {
		t.Run(channel, func(t *testing.T) {
			cfg := newConfiguredStreamingTestConfig(t, true, true, nil)
			st := &cleanableRecordingStreamer{}
			mb := bus.NewMessageBus()
			mb.SetStreamDelegate(configuredStreamingDelegate{streamer: st})
			p := &stoppedStreamingProvider{visible: make(chan struct{})}
			al := NewAgentLoop(cfg, mb, p)
			defer al.Close()
			agent := al.GetRegistry().GetDefaultAgent()
			opts := configuredStreamingProcessOptions(channel)
			opts.NoHistory = false
			if channel == "pico" {
				opts.Dispatch.InboundContext.UserRecordID = "msg-stream"
				opts.Dispatch.InboundContext.ReplyRecordID = "reply:msg-stream"
			}
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := al.runAgentLoop(ctx, agent, opts)
				done <- err
			}()
			select {
			case <-p.visible:
			case <-ctx.Done():
				t.Fatal("stream not started")
			}
			if err := al.StopTurnAndWait(ctx, opts.Dispatch.SessionKey, opts.Dispatch.UserRecordID()); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			ms, err := agent.Sessions.GetHistory(ctx, opts.Dispatch.SessionKey)
			if err != nil || len(ms) != 2 || !strings.Contains(ms[1].Content, "live-text") {
				t.Fatalf("missing history: %v", err)
			}
			if len(st.finalized) != 1 || st.finalized[0] != "live-text" || st.clearMarkers != 1 || st.canceled != 0 {
				t.Fatalf("missing stream settlement: final=%q cancelled=%d cleared=%d", st.finalized, st.canceled, st.clearMarkers)
			}
		})
	}
}

type steeringWriteStore struct {
	session.SessionStore
	blocked   chan struct{}
	mode      string
	cancelled []string
}

func (s *steeringWriteStore) AppendEntry(ctx context.Context, k string, e transcript.Entry) error {
	if e.ID == "msg-steer" {
		close(s.blocked)
		<-ctx.Done()
		if s.mode == "cancel-aware" {
			return ctx.Err()
		}
		if s.mode == "one-write-failure" || s.mode == "terminal-write-failure" {
			return errors.New("transient write failure")
		}
	}
	if e.TurnStatus == transcript.TurnStopped {
		if s.mode == "terminal-write-failure" {
			return errors.New("failed to save the interrupted turn")
		}
		s.cancelled = e.CancelledInputIDs
	}
	return s.SessionStore.AppendEntry(ctx, k, e)
}

func TestStopDuringSteeringWriteKeepsOrWithdrawsEachInput(t *testing.T) {
	for _, mode := range []string{"jsonl", "cancel-aware", "one-write-failure", "terminal-write-failure"} {
		t.Run(mode, func(t *testing.T) {
			al, a, cleanup := newTurnCoordTestLoop(t, &simpleConvProvider{})
			defer cleanup()
			sessionStore := &steeringWriteStore{SessionStore: a.Sessions, blocked: make(chan struct{}), mode: mode}
			a.Sessions = sessionStore
			receipts := &cancellationRecorder{}
			al.channelManager = &staticChannelManager{channel: receipts}
			const key = "stop-steer"
			opts := makeTestProcessOpts(key)
			opts.Dispatch.InboundContext = &bus.InboundContext{
				Channel: "pico", ChatID: "pico:room", UserRecordID: "msg-root", ReplyRecordID: "reply-root",
			}
			steer := turnInput{
				Entry:  transcript.Entry{ID: "msg-steer", Message: providers.Message{Role: "user", Content: "steer-not-yet-written"}},
				origin: &bus.InboundContext{Channel: "pico", ChatID: "pico:room", UserRecordID: "msg-steer", MessageID: "msg-steer"},
			}
			al.scheduler.requeue(key, steeringBatch{steer})
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			ended := make(chan error, 1)
			go func() {
				_, err := al.runAgentLoop(ctx, a, opts)
				ended <- err
			}()
			select {
			case <-sessionStore.blocked:
			case <-ctx.Done():
				t.Fatal("fixture did not reach pending append")
			}
			stopErr := al.StopTurnAndWait(ctx, key, "msg-root")
			turnErr := <-ended
			ms, err := sessionStore.GetHistory(ctx, key)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, m := range ms {
				if m.Content == steer.Content {
					found = true
				}
			}
			if mode == "terminal-write-failure" {
				if stopErr == nil || turnErr == nil || found || receipts.terminal.Status != transcript.TurnFailed ||
					strings.Join(receipts.ids, ",") != steer.ID || strings.Join(receipts.terminal.CancelledInputIDs, ",") != steer.ID {
					t.Fatalf("failed turn lost its withdrawal: stop=%v turn=%v input=%v receipt=%+v", stopErr, turnErr, receipts.ids, receipts.terminal)
				}
				return
			}
			if stopErr != nil || turnErr != nil {
				t.Fatalf("stop=%v turn=%v", stopErr, turnErr)
			}
			if mode == "jsonl" {
				if !found || len(sessionStore.cancelled) != 0 {
					t.Fatal("committed input was withdrawn")
				}
			} else if found || len(sessionStore.cancelled) != 1 || sessionStore.cancelled[0] != steer.ID {
				t.Fatalf("uncommitted input not returned for retry: %v", sessionStore.cancelled)
			}
		})
	}
}
