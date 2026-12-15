package chat

import (
	"context"
	"io"
	"net/http"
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
	f.receive("typing.start", "", nil)
	canceled := make(chan string, 1)
	f.mux.HandleFunc("POST "+protocol.StopChatRoute, func(w http.ResponseWriter, r *http.Request) {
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
		called <- struct{}{}
		w.WriteHeader(http.StatusNoContent)
	})
	if err := f.pane.store.OpenSession(f.pane.current.gateway, protocol.SessionSummary{Key: "with-thought", ChatID: "history", Channel: "pico"}); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool { return f.HasText("已完成") })
	f.receive("typing.start", "", nil)
	f.click(t, "停止输出")
	f.wait(t, func() bool { return !f.pane.snapshot.Typing && !f.pane.input.stopping })
	if len(called) != 1 {
		t.Fatal("stop did not reach Gateway")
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
	f.pane.record = func(ctx context.Context, finish <-chan struct{}, started func()) ([]byte, error) {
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
		if attempts.Add(1) == 1 {
			w.WriteHeader(503)
			_, _ = w.Write([]byte(`{"error":"asr_unavailable"}`))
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
	f.wait(t, func() bool { return f.HasText("Gateway 未配置语音识别模型，请配置后重试。") })
	tap("重试")
	f.wait(t, func() bool { return f.pane.input.Draft().String() == "已有语音" })
	start()
	tap("转成文字")
	f.wait(t, func() bool { return f.pane.input.Draft().String() == "已有语音语音" })
	if len(f.sent) > 0 || len(f.pane.input.attachments) > 0 || attempts.Load() != 3 {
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
	f.pane.record = func(context.Context, <-chan struct{}, func()) ([]byte, error) { return nil, voice.ErrPermission }
	f.Frame()
	f.click(t, "录制语音")
	f.wait(t, func() bool { return f.HasText("请在系统设置中允许访问麦克风。") })
	cancelled := make(chan struct{})
	f.pane.record = func(ctx context.Context, _ <-chan struct{}, started func()) ([]byte, error) {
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
	f.pane.record = func(ctx context.Context, finish <-chan struct{}, started func()) ([]byte, error) {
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
	f.pane.record = func(ctx context.Context, finish <-chan struct{}, started func()) ([]byte, error) {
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
