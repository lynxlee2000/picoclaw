package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/preferences"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestHideToolsPreservesTurnStateAndHidesToolFeedback(t *testing.T) {
	now := time.Now()
	pane := New(nil, false)
	pane.HideTools = true
	defer pane.Close()

	// 1. Running tool must keep the turn running (not collapse) even when hidden.
	runningSnap := store.Snapshot{
		Typing:        true,
		CurrentTurnID: "turn-run",
		Turns: map[string]store.Turn{
			"turn-run": {Status: protocol.TurnRunning, StartedAt: now},
		},
		Messages: []*store.ChatMessage{
			{ID: "u1", TurnID: "turn-run", Kind: "user", Text: "check files", Done: true, CreatedAt: now},
			{ID: "t1", TurnID: "turn-run", Kind: "tool", ToolCard: &store.ToolCard{Name: "read_file", State: "run"}, CreatedAt: now.Add(time.Second)},
			{ID: "fb1", TurnID: "turn-run", Kind: "assistant", Tag: "tool_feedback", Text: "intermediate feedback", Done: true, CreatedAt: now.Add(2 * time.Second)},
		},
	}
	rows := pane.timelineRows(runningSnap)
	for _, r := range rows {
		if r.message != nil && (r.message.ID == "t1" || r.message.ID == "fb1") {
			t.Fatalf("hidden tool or tool_feedback leaked into rows: %+v", r.message)
		}
		if r.header != nil && r.header.expandable {
			t.Fatal("running turn with hidden tool must not collapse prematurely")
		}
	}

	// 2. Completed turn with pre-tool narration + done tool + tool_feedback + errored tool + final answer.
	doneSnap := store.Snapshot{
		Turns: map[string]store.Turn{
			"turn-done": {Status: protocol.TurnCompleted, StartedAt: now, CompletedAt: now.Add(3 * time.Second), ElapsedMS: 3000},
		},
		Messages: []*store.ChatMessage{
			{ID: "u2", TurnID: "turn-done", Kind: "user", Text: "inspect", Done: true, CreatedAt: now},
			{ID: "pre", TurnID: "turn-done", Kind: "assistant", Text: "Let me check that first.", Done: true, CreatedAt: now.Add(time.Second)},
			{ID: "t-ok", TurnID: "turn-done", Kind: "tool", ToolCard: &store.ToolCard{Name: "read_file", State: "done"}, Done: true, CreatedAt: now.Add(2 * time.Second)},
			{ID: "fb2", TurnID: "turn-done", Kind: "assistant", Tag: "tool_feedback", Text: "tool output summary", Done: true, CreatedAt: now.Add(2500 * time.Millisecond)},
			{ID: "t-err", TurnID: "turn-done", Kind: "tool", ToolCard: &store.ToolCard{Name: "exec", State: "error"}, Done: true, CreatedAt: now.Add(2800 * time.Millisecond)},
			{ID: "ans", TurnID: "turn-done", Kind: "assistant", Text: "Final answer.", Done: true, CreatedAt: now.Add(3 * time.Second)},
		},
	}
	rows = pane.timelineRows(doneSnap)
	var header *turnHeader
	var answerFooter *replyFooter
	for _, r := range rows {
		if r.header != nil {
			header = r.header
		}
		if r.message != nil {
			switch r.message.ID {
			case "pre":
				t.Fatal("pre-tool transition narration leaked outside collapsed turn when HideTools=true")
			case "t-ok", "fb2":
				t.Fatalf("hidden tool or tool_feedback %q should not render", r.message.ID)
			case "ans":
				answerFooter = r.footer
			}
		}
	}
	if header == nil || !header.expandable {
		t.Fatal("expected completed turn with visible work (narration + error tool) to remain expandable")
	}
	if answerFooter == nil || answerFooter.text != "Final answer." {
		t.Fatalf("reply footer polluted by pre-tool text: %+v", answerFooter)
	}

	// Expanding the turn reveals pre-tool narration and errored tool, while still hiding done tool and tool_feedback.
	pane.ui.expandedTurns = map[turnKey]bool{header.key: true}
	expanded := pane.timelineRows(doneSnap)
	seen := map[string]bool{}
	for _, r := range expanded {
		if r.message != nil {
			seen[r.message.ID] = true
		}
	}
	if !seen["pre"] || !seen["t-err"] || !seen["ans"] {
		t.Fatalf("expanded turn missing expected visible rows: %+v", seen)
	}
	if seen["t-ok"] || seen["fb2"] {
		t.Fatalf("expanded turn leaked hidden tool/tool_feedback: %+v", seen)
	}
}

func TestSpeechEscapeDoesNotHijackFocusedComposer(t *testing.T) {
	f := newHarness(t, 960, 640, true)
	f.ready(t)
	f.pane.speech = &speechPanel{
		open: true,
		busy: true,
		status: protocol.AudioStatus{
			AudioModel: protocol.AudioModel{
				Status:   "downloading",
				Progress: 0.4,
			},
		},
	}
	f.Frame()

	// Composer already has AutoFocus on desktop; type "/" directly without
	// clicking outside the speech controls (which would trigger PressedOutside).
	f.Type("/")
	f.Frame()
	if !f.pane.input.PickerOpen() {
		t.Fatal("expected slash completion popup to open")
	}
	// Escape must dismiss the completion popup and NOT hijack the key to close speech download UI.
	f.Key(0, ui.KeyEscape)
	f.Frame()
	if f.pane.input.PickerOpen() {
		t.Fatal("Escape did not dismiss completion popup")
	}
	if !f.pane.speech.open {
		t.Fatal("speech download bar hijacked Escape from focused composer/picker")
	}
	// Once the completion popup is dismissed, a second Escape cleanly collapses the download bar.
	f.Key(0, ui.KeyEscape)
	f.Frame()
	if f.pane.speech.open {
		t.Fatal("second Escape after picker closed should collapse speech download bar")
	}
}

func TestModelPickerResetsWhenDisconnectedOrRecordingAndPolicyGated(t *testing.T) {
	f := testGateway(t)
	f.mux.HandleFunc("/v1/providers", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]protocol.AccountView{
			{ProviderAccount: protocol.ProviderAccount{ID: "p1", Name: "OpenAI", Protocol: "openai"}, Configured: true},
		})
	})
	f.mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]protocol.ModelView{
			{RegisteredModel: protocol.RegisteredModel{ID: "m1", ProviderID: "p1", UpstreamID: "gpt-5", Name: "GPT-5", Enabled: true}, ProviderName: "OpenAI", Protocol: "openai", Eligible: []string{protocol.PurposeChat}},
		})
	})
	f.start(t, 960, 640, true, nil)
	f.ready(t)

	// Populate models with HasPolicy=false even though gateway can manage settings.
	f.pane.modelState.data = client.ChatModelSnapshot{
		Accounts:     []protocol.AccountView{{ProviderAccount: protocol.ProviderAccount{ID: "p1", Name: "OpenAI", Protocol: "openai"}, Configured: true}},
		Models:       []protocol.ModelView{{RegisteredModel: protocol.RegisteredModel{ID: "m1", ProviderID: "p1", UpstreamID: "gpt-5", Name: "GPT-5", Enabled: true}, ProviderName: "OpenAI", Protocol: "openai", Eligible: []string{protocol.PurposeChat}}},
		DefaultModel: "m1",
		HasPolicy:    false,
		SecurityPolicy: protocol.SecurityPolicyState{
			Policy:    protocol.SecurityPolicyDefault,
			CanManage: true,
		},
	}
	f.pane.modelState.picker.Open = true
	f.Frame()

	// Security footer must NOT be visible while HasPolicy == false.
	if f.HasText("默认防护") || f.HasText("Default guard") {
		t.Fatalf("security policy footer shown before policy loaded: %v", f.Texts())
	}

	// Entering recording must reset modelState.picker.Open so it cannot stay stuck true.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.pane.recording = &recording{ctx: ctx, cancel: cancel}
	f.Frame()
	if f.pane.modelState.picker.Open {
		t.Fatal("model picker Open remained true while recording")
	}
	f.pane.recording = nil

	// DismissOverlays closes picker, modals, and popovers; PauseMedia pauses playing audio.
	audio := &fakeAudioPlayer{playing: true}
	f.pane.media.audio = &activeAudio{url: "/audio.mp3", player: audio}
	f.pane.modelState.picker.Open = true
	f.pane.ui.contextPopoverOpen = true
	f.pane.ui.openStatsKey = "k1"
	f.pane.pairing = true
	f.pane.DismissOverlays()
	f.pane.PauseMedia()
	if f.pane.modelState.picker.Open || f.pane.ui.contextPopoverOpen || f.pane.ui.openStatsKey != nil || f.pane.pairing {
		t.Fatal("DismissOverlays did not clear all transient overlays")
	}
	if audio.Playing() {
		t.Fatal("PauseMedia did not pause active audio")
	}
}

func TestRecordingStartsTimerOnFirstActiveFrameAndFavoriteShortcutsNeedChat(t *testing.T) {
	f := newHarness(t, 960, 640, true)
	f.ready(t)
	prefs := preferences.Open("", nil)
	prefs.Value.FavoriteModels = []string{"m1"}
	f.pane.Prefs = prefs
	f.pane.modelState.data = client.ChatModelSnapshot{
		Models: []protocol.ModelView{{RegisteredModel: protocol.RegisteredModel{ID: "m1", ProviderID: "p1", UpstreamID: "gpt-5", Name: "GPT-5", Enabled: true}, Eligible: []string{protocol.PurposeChat}}},
	}

	// Without an active chat ID, pressing Cmd+Shift+1 must not emit a misleading toast.
	savedChat := f.pane.current
	f.pane.current = conversation{gateway: savedChat.gateway, chat: ""}
	f.Key(ui.Cmd|ui.Shift, ui.Key1)
	f.Frame()
	if len(f.pane.toasts) != 0 || f.HasText("GPT-5") {
		t.Fatalf("favorite shortcut fired toast without active chat: toasts=%v texts=%v", f.pane.toasts, f.Texts())
	}
	f.pane.current = savedChat

	// Recording timer must initialize from c.Now() on first active frame, not stale frameNow.
	f.pane.frameNow = time.Now().Add(-45 * time.Second)
	startedCh := make(chan struct{})
	f.pane.record = func(ctx context.Context, finish <-chan struct{}, onStart func(), _ func(float32)) ([]byte, error) {
		onStart()
		close(startedCh)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	f.pane.startRecording(locales.In("zh-Hans"), "", "")
	<-startedCh
	deadline := time.After(2 * time.Second)
	for f.pane.recording == nil || !f.pane.recording.active {
		select {
		case fn := <-f.updates:
			fn()
		case <-deadline:
			t.Fatal("timed out waiting for active recording callback")
		}
	}
	if !f.pane.recording.started.IsZero() {
		t.Fatalf("recording.started must stay zero until first active waveform frame, got %v", f.pane.recording.started)
	}
	f.Frame()
	if f.pane.recording.started.IsZero() {
		t.Fatal("recording.started was not initialized on active waveform frame")
	}
	if f.HasText("00:45") {
		t.Fatalf("recording timer jumped to stale frameNow: %v", f.Texts())
	}
	f.pane.CancelRecording()
}

func TestStepBottomScrollSurvivesForwardGrowthAndStopsOnBackwardJump(t *testing.T) {
	pane := New(nil, false)
	defer pane.Close()

	// Forward shift (e.g., streaming reply or decoded image increasing height) must not abort glide.
	tt := ui.NewTester(func(c *ui.Context) {
		pane.stepBottomScroll(c)
	}, 400, 300)
	tt.Frame()
	pane.ui.bottomScroll.begin(tt.Now())
	pane.ui.bottomScroll.committedY = 100
	pane.ui.bottomScroll.hasCommitted = true
	pane.ui.scroll.MaxY = 500
	pane.ui.scroll.Y = 105 // drifted forward by layout growth
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	if !pane.ui.bottomScroll.active || pane.ui.scroll.Y <= 105 {
		t.Fatalf("stepBottomScroll aborted on forward scroll.Y shift: active=%v y=%v", pane.ui.bottomScroll.active, pane.ui.scroll.Y)
	}

	// Significant backward shift (< committedY - 2) aborts glide cleanly.
	pane.ui.bottomScroll.committedY = 200
	pane.ui.bottomScroll.hasCommitted = true
	pane.ui.scroll.Y = 190
	tt.Frame()
	if pane.ui.bottomScroll.active {
		t.Fatal("stepBottomScroll did not abort on backward jump")
	}
}
