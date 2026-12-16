package chat

import (
	"context"
	"io"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/voice"
	"github.com/sipeed/picoclaw/pkg/audio/wav"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestStopOutputKeepsDraft(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.ready(t)
	f.click(t, "消息")
	f.Type("下一条")
	f.beginTurn("active-turn")
	canceled := make(chan string, 1)
	f.mux.HandleFunc("POST "+protocol.StopChatRoute, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get(protocol.TurnIDQuery) != "active-turn" {
			t.Error("missing active turn ID")
		}
		canceled <- r.URL.Query().Get(protocol.ChatIDQuery)
		w.WriteHeader(http.StatusNoContent)
	})
	f.click(t, "停止输出")
	f.wait(t, func() bool { return !f.pane.snapshot.Typing && !f.pane.input.stopping })
	if len(canceled) != 1 || <-canceled != f.pane.current.chat || len(f.sent) != 0 {
		t.Fatal("stop must target the active chat without sending a message")
	}
	if got := f.pane.input.Draft().String(); got != "下一条" {
		t.Fatalf("draft = %q", got)
	}
	called := make(chan struct{}, 1)
	f.mux.HandleFunc("POST /v1/sessions/with-thought/stop", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get(protocol.TurnIDQuery) != "history-turn" {
			t.Error("session stop omitted the active turn ID")
		}
		called <- struct{}{}
		w.WriteHeader(http.StatusNoContent)
	})
	if err := f.pane.store.OpenSession(f.pane.current.gateway, protocol.SessionSummary{Key: "with-thought", ChatID: "history", Channel: "pico"}); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool { return f.HasText("已完成") })
	f.beginTurn("history-turn")
	f.click(t, "停止输出")
	f.wait(t, func() bool { return !f.pane.snapshot.Typing && !f.pane.input.stopping })
	if len(called) != 1 {
		t.Fatal("stop did not reach Gateway")
	}
}

func TestStopFailureKeepsNewInputForRetry(t *testing.T) {
	for _, mode := range []string{"desktop", "phone", "switched"} {
		t.Run(mode, func(t *testing.T) {
			f := testGateway(t)
			if mode == "phone" {
				f.startOn(t, 375, 812, true, true, nil)
				f.UsePointer(ui.PointerTouch, 1)
				f.SetInsets(44, 0, 280, 0)
			} else {
				f.start(t, 760, 530, true, nil)
			}
			f.ready(t)
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			f.mux.HandleFunc("POST "+protocol.StopChatRoute, func(w http.ResponseWriter, r *http.Request) {
				close(entered)
				<-release
				http.Error(w, "stop unavailable", http.StatusServiceUnavailable)
			})
			f.click(t, "消息")
			f.Type("保留这条新指令")
			f.beginTurn("previous")
			f.click(t, "停止输出")
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("missing stop")
			}
			if mode == "phone" {
				f.click(t, "发送")
			} else {
				f.Key(0, ui.KeyEnter)
			}
			f.Frame()
			gateway, session := f.pane.store.ActiveSession()
			input := f.pane.input
			if mode == "switched" {
				if err := f.pane.store.NewChat(gateway); err != nil {
					t.Fatal(err)
				}
				f.wait(t, func() bool {
					return f.pane.snapshot.ChatConnected && f.pane.snapshot.ActiveSession.ChatID != session.ChatID
				})
			}
			unblock()
			if mode == "switched" {
				f.wait(t, func() bool { return !input.stopping })
				if err := f.pane.store.OpenSession(gateway, session); err != nil {
					t.Fatal(err)
				}
				f.ready(t)
			}
			f.wait(t, func() bool { return f.HasText("已取消") && f.HasText("重新发送") })
			if len(f.sent) != 0 {
				t.Fatal("new input sent despite failed stop")
			}
			f.completeTurn("previous")
			f.click(t, "重新发送")
			f.checkFrame(t, "保留这条新指令")
			f.wait(t, func() bool { return !f.HasText("已取消") })
		})
	}
}

func TestDictationRequiresPreflight(t *testing.T) {
	f := speechHarness(t, false)
	var starts atomic.Int32
	f.pane.record = sampleRecorder(nil, &starts)
	f.Frame() // Publish the injected recorder even in builds without a microphone driver.
	f.click(t, "录制语音")
	f.wait(t, func() bool { return f.HasText("请升级 Gateway 以使用语音转写。") || f.pane.recording != nil })
	if f.pane.recording != nil || starts.Load() != 0 {
		t.Fatal("recording started without a provider")
	}
}

func enableDictation(f *harness) {
	f.mux.HandleFunc("GET "+protocol.AudioStatusRoute, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"provider":"cloud","available":true}`)
	})
}

func TestDictationTouch(t *testing.T) {
	f := newHarness(t, 375, 812, false)
	f.UsePointer(ui.PointerTouch, 1)
	f.SetInsets(44, 0, 330, 0)
	f.click(t, "配对设备")
	f.Type(f.endpoint)
	f.click(t, "配对码")
	f.Type("123456")
	f.Key(0, ui.KeyEnter)
	f.ready(t)
	enableDictation(f)
	f.pane.record = func(ctx context.Context, finish <-chan struct{}, started func(), _ func(float32)) ([]byte, error) {
		started()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-finish:
			return wav.Encode([]byte{1, 2}), nil
		}
	}
	var attempts atomic.Int32
	f.mux.HandleFunc("POST "+protocol.TranscriptionRoute, func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil || !wav.Valid(data) || r.Header.Get("Content-Type") != "audio/wav" || r.Header.Get("Authorization") != "Bearer test-device" {
			t.Error("bad transcription request")
		}
		switch attempts.Add(1) {
		case 1:
			w.WriteHeader(503)
			_, _ = w.Write([]byte(`{"error":"asr_unavailable"}`))
			return
		case 2:
			w.WriteHeader(422)
			_, _ = w.Write([]byte(`{"error":"no_speech"}`))
			return
		}
		_, _ = w.Write([]byte(`{"text":" 语音 "}`))
	})
	f.click(t, "消息")
	f.Type("已有")
	tap := func(label string) {
		t.Helper()
		b, ok := f.Find(label)
		if !ok || b.Y < 44 || b.Y+b.H > 482 || b.X < 0 || b.X+b.W > 375 {
			t.Fatalf("%s outside screen: %+v %q", label, b, f.Texts())
		}
		f.FingerDown(b.X+b.W/2, b.Y+b.H/2)
		f.FingerUp(b.X+b.W/2, b.Y+b.H/2)
		f.Frame()
	}
	start := func() {
		f.Frame()
		tap("录制语音")
		f.wait(t, func() bool { return f.pane.recording != nil && !f.pane.recording.started.IsZero() })
	}
	start()
	tap("取消录音")
	if f.pane.recording != nil || len(f.pane.input.attachments) > 0 {
		t.Fatal("recording not discarded")
	}
	start()
	if attempts.Load() != 0 {
		t.Fatal("discarded recording uploaded")
	}
	tap("转成文字")
	f.wait(t, func() bool {
		return f.pane.recording == nil && f.HasText("Gateway 语音识别暂时不可用，请稍后重试。")
	})
	if slices.Contains(f.Texts(), "重试") || f.pane.input.Draft().String() != "已有" {
		t.Fatalf("failed transcription should exit cleanly with toast only: texts=%q draft=%q", f.Texts(), f.pane.input.Draft())
	}
	start()
	tap("转成文字")
	f.wait(t, func() bool { return f.pane.recording == nil && f.HasText("未识别到语音") })
	if slices.Contains(f.Texts(), "重试") || f.pane.input.Draft().String() != "已有" {
		t.Fatalf("no_speech should exit cleanly with anchored hint only: texts=%q draft=%q", f.Texts(), f.pane.input.Draft())
	}
	f.Advance(220 * time.Millisecond)
	mic, micOK := f.Find("录制语音")
	hint, hintOK := f.Find("未识别到语音")
	if !micOK || !hintOK || hint.Y+hint.H > mic.Y || mic.Y-(hint.Y+hint.H) > 24 {
		t.Fatalf("no_speech hint %+v should sit just above mic %+v", hint, mic)
	}
	f.snapshot(t, "voice-no-speech-hint")
	f.Advance(3 * time.Second)
	if f.HasText("未识别到语音") {
		t.Fatalf("no_speech hint did not auto-dismiss: %q", f.Texts())
	}
	start()
	tap("转成文字")
	f.wait(t, func() bool { return f.pane.input.Draft().String() == "已有语音" })
	start()
	tap("转成文字")
	f.wait(t, func() bool { return f.pane.input.Draft().String() == "已有语音语音" })
	if len(f.sent) > 0 || len(f.pane.input.attachments) > 0 || attempts.Load() != 4 {
		t.Fatal("unexpected message or audio attachment")
	}
	f.click(t, "消息")
	f.Key(0, ui.KeyEnd)
	f.Type("修改")
	tap("发送")
	f.checkFrame(t, "已有语音语音修改")
}

func TestRecordingDeniedAndCancelledOnSwitch(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.ready(t)
	enableDictation(f)
	f.pane.record = func(context.Context, <-chan struct{}, func(), func(float32)) ([]byte, error) {
		return nil, voice.ErrPermission
	}
	f.Frame()
	f.click(t, "录制语音")
	f.wait(t, func() bool { return f.HasText("请在系统设置中允许访问麦克风。") })
	cancelled := make(chan struct{})
	f.pane.record = func(ctx context.Context, _ <-chan struct{}, started func(), _ func(float32)) ([]byte, error) {
		started()
		<-ctx.Done()
		close(cancelled)
		return []byte("late"), nil
	}
	f.click(t, "录制语音")
	f.wait(t, func() bool { return f.pane.recording != nil && !f.pane.recording.started.IsZero() })
	if err := f.pane.store.NewChat(f.pane.current.gateway); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool { return f.pane.recording == nil })
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("microphone still active")
	}
	f.Frame()
	if len(f.pane.input.attachments) != 0 {
		t.Fatal("audio leaked into another chat")
	}
}

func TestCancelInFlightDictation(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.ready(t)
	enableDictation(f)
	f.click(t, "消息")
	f.Type("保留")
	f.Key(0, ui.KeyLeft)
	f.pane.record = func(ctx context.Context, finish <-chan struct{}, started func(), _ func(float32)) ([]byte, error) {
		started()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-finish:
			return wav.Encode([]byte{1, 2}), nil
		}
	}
	received := make(chan struct{})
	cancelled := make(chan struct{})
	var calls atomic.Int32
	f.mux.HandleFunc("POST "+protocol.TranscriptionRoute, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if calls.Add(1) == 1 {
			close(received)
			select {
			case <-r.Context().Done():
				close(cancelled)
			case <-time.After(5 * time.Second):
			}
			return
		}
		_, _ = w.Write([]byte(`{"text":"插入"}`))
	})
	start := func() {
		f.Frame()
		f.click(t, "录制语音")
		f.wait(t, func() bool { return f.pane.recording != nil && !f.pane.recording.started.IsZero() })
		f.click(t, "转成文字")
	}
	start()
	f.wait(t, func() bool { return f.HasText("正在转写…") })
	if busy, ok := f.AccessByRole(ui.RoleButton, "正在转写…"); !ok || busy.Bounds.W <= 0 {
		t.Fatalf("expected transcribing spinner button in place of stop: %+v ok=%v", busy, ok)
	}
	f.snapshot(t, "voice-transcribing-dark")
	select {
	case <-received:
	case <-time.After(3 * time.Second):
		t.Fatal("upload not received")
	}
	f.click(t, "取消录音")
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("request was not cancelled")
	}
	start()
	f.wait(t, func() bool { return f.pane.recording == nil })
	if got := f.pane.input.Draft().String(); got != "保插入留" || len(f.sent) > 0 {
		t.Fatalf("draft = %q", got)
	}
}

func TestRecordingTimerUsesVirtualClock(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.ready(t)
	enableDictation(f)
	f.pane.record = func(ctx context.Context, finish <-chan struct{}, started func(), _ func(float32)) ([]byte, error) {
		started()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-finish:
			return wav.Encode([]byte{1, 2}), nil
		}
	}

	// Shift virtual clock far ahead of wall time before starting recording;
	// elapsed duration must still begin at 00:00 and follow c.Now().
	f.Advance(5 * time.Minute)
	f.click(t, "录制语音")
	f.wait(t, func() bool { return f.pane.recording != nil && f.pane.recording.active })
	f.Frame()
	if !f.HasText("录音中 00:00") {
		t.Fatalf("expected 00:00 on start with shifted virtual clock, got %q", f.Texts())
	}

	f.Advance(5 * time.Second)
	f.Frame()
	if !f.HasText("录音中 00:05") {
		t.Fatalf("expected 00:05 after advancing virtual clock 5s, got %q", f.Texts())
	}

	f.click(t, "取消录音")
}

func TestRecordingWaveformLayoutAndEscape(t *testing.T) {
	f := newHarness(t, 760, 530, true)
	f.SetDark(true)
	f.ready(t)
	enableDictation(f)
	f.click(t, "消息")
	f.Type("草稿保留")

	mic, ok := f.Find("录制语音")
	send, sendOK := f.Find("发送")
	attach, attachOK := f.Find("添加附件")
	if !ok || !sendOK || !attachOK {
		t.Fatalf("missing idle composer controls: mic=%v send=%v attach=%v", ok, sendOK, attachOK)
	}

	f.pane.record = func(ctx context.Context, finish <-chan struct{}, started func(), onLevel func(float32)) ([]byte, error) {
		started()
		// Emit a speech-like burst followed by a quiet tail so the waveform snapshot
		// shows both baseline dots and active vertical bars.
		pattern := []float32{
			0, 0, 0, 0, 0.04, 0.08, 0.14, 0.06, 0.12, 0.16,
			0.72, 0.92, 0.88, 0.95, 0.85, 0.90, 0.94, 0.86, 0.92, 0.89,
			0.95, 0.87, 0.91, 0.84, 0.88, 0.78, 0.65, 0.72, 0.80, 0.74,
			0.66, 0.62, 0.58, 0.50, 0.44, 0.36, 0.52, 0.68, 0.76, 0.70,
			0.60, 0.48, 0.55, 0.62, 0.50, 0.42, 0.34, 0.28, 0.22, 0.16,
			0.12, 0.08, 0.05, 0.03, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		}
		for _, v := range pattern {
			onLevel(v)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-finish:
			return wav.Encode([]byte{1, 2}), nil
		}
	}

	f.click(t, "录制语音")
	f.wait(t, func() bool { return f.pane.recording != nil && f.pane.recording.active })
	f.Frame()

	stop, stopOK := f.Find("转成文字")
	cancel, cancelOK := f.Find("取消录音")
	sendRec, sendRecOK := f.Find("发送")
	attachRec, attachRecOK := f.Find("添加附件")
	if !stopOK || !cancelOK || !sendRecOK || !attachRecOK {
		t.Fatalf("missing recording controls: stop=%v cancel=%v send=%v attach=%v texts=%q", stopOK, cancelOK, sendRecOK, attachRecOK, f.Texts())
	}
	if stop != mic {
		t.Fatalf("stop button %+v shifted from microphone slot %+v", stop, mic)
	}
	if sendRec != send || attachRec != attach {
		t.Fatalf("composer buttons shifted during recording: attach=%+v->%+v send=%+v->%+v", attach, attachRec, send, sendRec)
	}
	if cancel.X+cancel.W > stop.X || cancel.X < attachRec.X+attachRec.W {
		t.Fatalf("cancel %+v overlaps attach %+v or stop %+v", cancel, attachRec, stop)
	}
	f.snapshot(t, "voice-recording-dark")

	f.SetDark(false)
	f.Frame()
	f.snapshot(t, "voice-recording-light")

	// Narrow mobile layout must keep all controls unclipped.
	f.SetDark(true)
	f.SetSize(320, 640)
	f.Frame()
	stopNarrow, ok1 := f.Find("转成文字")
	cancelNarrow, ok2 := f.Find("取消录音")
	sendNarrow, ok3 := f.Find("发送")
	if !ok1 || !ok2 || !ok3 || cancelNarrow.X+cancelNarrow.W > stopNarrow.X || stopNarrow.X+stopNarrow.W > sendNarrow.X || sendNarrow.X+sendNarrow.W > 320 {
		t.Fatalf("narrow recording controls overlap: cancel=%+v stop=%+v send=%+v", cancelNarrow, stopNarrow, sendNarrow)
	}
	f.snapshot(t, "voice-recording-narrow")

	// Escape discards recording and restores the draft cleanly.
	f.Key(0, ui.KeyEscape)
	f.Frame()
	if f.pane.recording != nil {
		t.Fatal("escape did not cancel recording")
	}
	if got := f.pane.input.Draft().String(); got != "草稿保留" {
		t.Fatalf("draft = %q", got)
	}
}
