package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/teststream"
	"github.com/sipeed/picoclaw/pkg/audio/wav"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func speechHarness(t *testing.T, mobile bool) *harness {
	f := testGateway(t)
	if mobile {
		reg := store.NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), pairedSecrets{})
		if err := reg.Save(store.SavedGateway{ID: "remote", Name: "Studio", Endpoint: f.endpoint}, "test-device"); err != nil {
			t.Fatal(err)
		}
		f.start(t, 375, 812, false, reg)
		f.UsePointer(ui.PointerTouch, 1)
		f.SetInsets(44, 0, 330, 0)
	} else {
		f.start(t, 760, 530, true, nil)
	}
	f.ready(t)
	return f
}

func sampleRecorder(data []byte, starts *atomic.Int32) recordFunc {
	return func(ctx context.Context, finish <-chan struct{}, started func(), _ func(float32)) ([]byte, error) {
		starts.Add(1)
		started()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-finish:
			return data, nil
		}
	}
}

func initialAudio() protocol.AudioStatus {
	return protocol.AudioStatus{Provider: "local", CanManage: true,
		AudioModel: protocol.AudioModel{ID: "qwen3-asr-0.6b-q8", Name: "Qwen3-ASR 0.6B · Q8_0", Size: 850423456, TotalBytes: 854488223, Status: "not_installed"},
		Settings:   protocol.AudioSettings{Provider: "auto", Model: "qwen3-asr-0.6b-q8", Device: "auto", IdleTimeoutSeconds: 300, VADEnabled: true}}
}

func TestSpeechFirstUse(t *testing.T) {
	for _, mobile := range []bool{false, true} {
		t.Run(fmt.Sprint("mobile-", mobile), func(t *testing.T) {
			f := speechHarness(t, mobile)
			var step, starts, downloads, loads atomic.Int32
			f.pane.record = sampleRecorder(wav.Encode([]byte{1, 2}), &starts)
			f.mux.HandleFunc("PATCH /v1/config", func(http.ResponseWriter, *http.Request) {
				t.Error("dictation must leave Gateway settings unchanged")
			})
			f.mux.HandleFunc("GET "+protocol.AudioStatusRoute, func(w http.ResponseWriter, r *http.Request) {
				st := initialAudio()
				switch step.Load() {
				case 1:
					st.Status = "downloading"
					st.Progress = .25
					st.DownloadedBytes = st.TotalBytes / 4
					st.BytesPerSecond = 2 << 20
				case 2:
					st.Status = "installed"
					st.Installed = true
					st.Available = true
				case 3:
					st.Status = "ready"
					st.Loaded = true
					st.Installed = true
					st.Available = true
				}
				_ = json.NewEncoder(w).Encode(st)
			})
			f.mux.HandleFunc("POST "+protocol.AudioModelsRoute+"/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
				if r.PathValue("id") != initialAudio().ID || r.Header.Get("Authorization") != "Bearer test-device" {
					t.Error("bad model request")
				}
				switch r.PathValue("action") {
				case "download":
					downloads.Add(1)
					step.Store(1)
				case "cancel":
					step.Store(-1)
				case "load":
					loads.Add(1)
					step.Store(3)
				default:
					t.Error(r.URL.Path)
				}
				_, _ = io.WriteString(w, "{}")
			})
			f.mux.HandleFunc("POST "+protocol.TranscriptionRoute, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get(protocol.AudioProviderHeader) != "local" {
					t.Error("provider not pinned")
				}
				_, _ = io.WriteString(w, `{"text":"语音"}`)
			})
			f.Frame()
			tap := func(label string) {
				t.Helper()
				if !mobile {
					f.click(t, label)
					return
				}
				b, ok := f.Find(label)
				if !ok || b.W <= 0 || b.H <= 0 || b.X < 0 || b.Y < 44 || b.X+b.W > 375 || b.Y+b.H > 482 {
					t.Fatalf("offscreen %s %+v %q", label, b, f.Texts())
				}
				f.FingerDown(b.X+b.W/2, b.Y+b.H/2)
				f.FingerUp(b.X+b.W/2, b.Y+b.H/2)
				f.Frame()
			}
			tap("消息")
			f.Type("保留")
			f.Key(0, ui.KeyLeft)
			f.receive(teststream.ContextUsage(protocol.ChatContextUsage{UsedTokens: 8800, TotalTokens: 10000, Percent: 88}))
			mic, ok := f.Find("录制语音")
			send, found := f.Find("发送")
			if !ok || !found || mic.X >= send.X || send.X-mic.X-mic.W > mic.W {
				t.Fatalf("microphone %+v is not next to send %+v", mic, send)
			}
			if downloads.Load() != 0 {
				t.Fatal("download before microphone tap")
			}
			tap("录制语音")
			f.wait(t, func() bool { return f.HasText("下载到网关") })
			if starts.Load() != 0 || downloads.Load() != 0 {
				t.Fatal("download or capture before confirmation")
			}
			tap("取消")
			f.wait(t, func() bool { return f.pane.speech == nil })
			if starts.Load() != 0 || downloads.Load() != 0 {
				t.Fatal("download or capture on cancel")
			}
			tap("录制语音")
			f.wait(t, func() bool { return f.HasText("下载到网关") })
			tap("下载到网关")
			f.wait(t, func() bool { return f.HasText("正在下载 25.0%") })
			if starts.Load() != 0 || downloads.Load() != 1 || f.HasText("识别方式") {
				t.Fatal("expected one confirmed download before recording", f.Texts())
			}
			cancel, found := f.Find("取消下载")
			active, ok := f.Find("录制语音 · 正在下载 25.0%")
			if !found || !ok || active != mic || cancel.Y != mic.Y || cancel.W != mic.W || cancel.H != mic.H ||
				cancel.X+cancel.W > mic.X || mic.X-cancel.X-cancel.W > mic.W/2 {
				t.Fatalf("cancel %+v should sit beside the microphone %+v without moving it from %+v", cancel, active, mic)
			}
			usage, ok := f.Find("上下文 88%")
			progress, shown := f.Find("正在下载 25.0%")
			if !ok || !shown || progress.W <= 0 || progress.X < usage.X+usage.W || progress.X+progress.W > cancel.X ||
				progress.Y < mic.Y || progress.Y+progress.H > mic.Y+mic.H {
				t.Fatalf("progress %+v must fit between context %+v and cancel %+v", progress, usage, cancel)
			}
			if percent, ok := f.Find("25.0%"); !ok || percent.W < 2*percent.H || percent.X+percent.W > cancel.X {
				t.Fatalf("clipped download percentage %+v", percent)
			}
			f.snapshot(t, fmt.Sprintf("speech-progress-%t", mobile))
			if mobile {
				f.SetSize(320, 812)
				f.Frame()
				active, ok = f.Find("录制语音 · 正在下载 25.0%")
				send, found = f.Find("发送")
				if !ok || !found || active.X+active.W > send.X || send.X+send.W > 320 {
					t.Fatalf("narrow phone microphone %+v overlaps send %+v", active, send)
				}
				f.snapshot(t, "speech-small")
				tap("录制语音 · 正在下载 25.0%")
				if !f.HasText("上下文 88%") {
					t.Fatal("context meter did not return after collapsing download")
				}
				f.SetSize(375, 812)
				f.Frame()
			} else {
				f.Key(0, ui.KeyEscape)
			}
			if f.HasText("取消下载") || !f.HasText("录制语音 · 正在下载 25.0%") || step.Load() != 1 || starts.Load() != 0 {
				t.Fatal("closing should leave only the shared download running")
			}
			f.snapshot(t, fmt.Sprintf("speech-background-%t", mobile))
			tap("录制语音 · 正在下载 25.0%")
			f.wait(t, func() bool { return f.HasText("正在下载 25.0%") })
			tap("取消下载")
			f.wait(t, func() bool { return f.pane.speech == nil })
			if starts.Load() != 0 || step.Load() != -1 || downloads.Load() != 1 {
				t.Fatal("cancel did not stop download")
			}
			tap("录制语音")
			f.wait(t, func() bool { return f.HasText("下载到网关") })
			tap("下载到网关")
			f.wait(t, func() bool { return f.HasText("正在下载 25.0%") })
			step.Store(2)
			f.wait(t, func() bool { return f.HasText("转成文字") })
			tap("转成文字")
			f.wait(t, func() bool { return f.pane.recording == nil })
			if got := f.pane.input.Draft().String(); got != "保语音留" || len(f.sent) != 0 || starts.Load() != 1 || downloads.Load() != 2 || loads.Load() != 1 {
				t.Fatalf("draft %q, starts %d, downloads %d, loads %d", got, starts.Load(), downloads.Load(), loads.Load())
			}
		})
	}
}

func TestNoSpeechSettingsInSidebar(t *testing.T) {
	for _, mobile := range []bool{false, true} {
		f := speechHarness(t, mobile)
		if !mobile {
			f.SetSize(1160, 760)
			f.Frame()
		}
		if f.HasText("打开侧边栏") {
			f.click(t, "打开侧边栏")
			f.Advance(time.Second)
		}
		if !f.HasText("新建会话") || f.HasText("语音识别") {
			t.Fatalf("mobile=%t sidebar %q", mobile, f.Texts())
		}
	}
}

func TestSpeechSilentIntermediateStatesAndFailedDownloadToasts(t *testing.T) {
	f := speechHarness(t, false)
	var starts, downloads, loadingPhase atomic.Int32
	f.pane.record = sampleRecorder(nil, &starts)
	releaseCheck := make(chan struct{})
	f.mux.HandleFunc("GET "+protocol.AudioStatusRoute, func(w http.ResponseWriter, _ *http.Request) {
		<-releaseCheck
		st := initialAudio()
		switch {
		case loadingPhase.Load() == 1:
			st.Status, st.Installed = "loading", true
		case downloads.Load() == 1:
			st.Status, st.Error = "failed", "download_failed"
		case downloads.Load() == 2:
			st.Status, st.Installed, st.Loaded, st.Available = "ready", true, true, true
		}
		_ = json.NewEncoder(w).Encode(st)
	})
	f.mux.HandleFunc("POST "+protocol.AudioModelsRoute+"/{id}/download", func(w http.ResponseWriter, _ *http.Request) {
		downloads.Add(1)
		_, _ = io.WriteString(w, "{}")
	})
	f.Frame()
	f.click(t, "录制语音")
	f.Frame()
	if f.HasText("检查中…") || f.HasText("加载中…") {
		t.Fatalf("preflight check must stay silent: %q", f.Texts())
	}
	close(releaseCheck)
	f.wait(t, func() bool { return f.HasText("下载到网关") })
	f.click(t, "下载到网关")
	f.wait(t, func() bool {
		return f.pane.speech == nil && f.HasText("模型下载中断，请重新点击麦克风继续。")
	})
	if downloads.Load() != 1 || starts.Load() != 0 || slices.Contains(f.Texts(), "重试") {
		t.Fatalf("failed download should toast and wait for next mic tap: downloads=%d starts=%d texts=%q", downloads.Load(), starts.Load(), f.Texts())
	}
	loadingPhase.Store(1)
	mic, ok := f.Find("录制语音")
	if !ok {
		t.Fatal("missing mic button")
	}
	f.click(t, "录制语音")
	f.wait(t, func() bool { return f.pane.speech != nil && f.pane.speech.status.Status == "loading" })
	f.Frame()
	loadingBtn, found := f.AccessByRole(ui.RoleButton, "加载中…")
	if !found || loadingBtn.Bounds != mic {
		t.Fatalf("loading spinner must replace mic in place without shifting layout: got=%+v ok=%v want=%+v", loadingBtn.Bounds, found, mic)
	}
	for _, a := range f.AccessAll() {
		if a.Name == "加载中…" && a.Role != ui.RoleButton {
			t.Fatalf("unexpected visible text node for loading state: %+v", a)
		}
	}
	downloads.Store(2)
	loadingPhase.Store(0)
	f.wait(t, func() bool { return f.HasText("转成文字") })
	if starts.Load() != 1 {
		t.Fatal("next mic tap did not resume dictation")
	}
}

func TestSpeechBackgroundDownloadNeverOpensMic(t *testing.T) {
	f := speechHarness(t, false)
	f.SetSize(1160, 760)
	f.SetDark(true)
	var starts atomic.Int32
	var ready atomic.Bool
	f.pane.record = sampleRecorder(nil, &starts)
	f.mux.HandleFunc("GET "+protocol.AudioStatusRoute, func(w http.ResponseWriter, _ *http.Request) {
		st := initialAudio()
		st.Status, st.Progress = "downloading", .1
		if ready.Load() {
			st.Status, st.Installed, st.Available, st.Loaded = "ready", true, true, true
		}
		_ = json.NewEncoder(w).Encode(st)
	})
	f.Frame()
	f.click(t, "录制语音")
	f.wait(t, func() bool { return f.HasText("取消下载") })
	f.snapshot(t, "speech-desktop")
	f.click(t, "消息")
	f.Type("继续输入")
	if f.HasText("取消下载") || !f.HasText("录制语音 · 正在下载 10.0%") {
		t.Fatal("missing background progress", f.Texts())
	}
	ready.Store(true)
	f.wait(t, func() bool { return f.pane.speech == nil })
	if starts.Load() != 0 || f.pane.recording != nil || !f.HasText("录制语音") || f.pane.input.Draft().String() != "继续输入" {
		t.Fatal("background download changed dictation or draft", f.Texts())
	}
}

func TestSpeechWaitDoesNotFollowConversation(t *testing.T) {
	f := speechHarness(t, false)
	var starts atomic.Int32
	f.pane.record = sampleRecorder(wav.Encode([]byte{1, 2}), &starts)
	f.mux.HandleFunc("GET "+protocol.AudioStatusRoute, func(w http.ResponseWriter, r *http.Request) {
		st := initialAudio()
		st.Status = "downloading"
		st.Progress = .1
		_ = json.NewEncoder(w).Encode(st)
	})
	f.Frame()
	f.click(t, "录制语音")
	f.wait(t, func() bool { return f.HasText("正在下载 10.0%") })
	m := initialAudio().AudioModel
	m.Status, m.Progress = "downloading", .73
	b, _ := json.Marshal(m)
	f.pane.store.ApplyControlEvent(f.pane.current.gateway, protocol.ControlEvent{Kind: protocol.AudioModelEvent, Payload: b})
	f.Frame()
	if !f.HasText("正在下载 73.0%") || len(f.pane.snapshot.FeedGroups) > 0 {
		t.Fatal("status event did not update cleanly", f.Texts())
	}
	if err := f.pane.store.NewChat(f.pane.current.gateway); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool { return f.pane.speech == nil })
	if !f.HasText("录制语音 · 正在下载 73.0%") || f.HasText("取消下载") {
		t.Fatal("switching chats should keep the shared download indicator only", f.Texts())
	}
	m.Status, m.Loaded, m.Installed, m.Available = "ready", true, true, true
	b, _ = json.Marshal(m)
	f.pane.store.ApplyControlEvent(f.pane.current.gateway, protocol.ControlEvent{Kind: protocol.AudioModelEvent, Payload: b})
	f.Frame()
	if starts.Load() != 0 || f.pane.recording != nil || !f.HasText("录制语音") {
		t.Fatal("late microphone activation")
	}
}

func TestSpeechUnavailableAndCloud(t *testing.T) {
	for _, mode := range []string{"read-only", "unsupported", "cloud"} {
		t.Run(mode, func(t *testing.T) {
			f := speechHarness(t, false)
			var starts atomic.Int32
			f.pane.record = sampleRecorder(wav.Encode([]byte{1, 2}), &starts)
			f.mux.HandleFunc("GET "+protocol.AudioStatusRoute, func(w http.ResponseWriter, r *http.Request) {
				st := initialAudio()
				switch mode {
				case "read-only":
					st.CanManage = false
				case "unsupported":
					st.Status = "unsupported"
				case "cloud":
					m := st.AudioModel
					st.Local = &m
					st.Provider = "cloud"
					st.AudioModel = protocol.AudioModel{Name: "whisper", Status: "ready", Available: true}
				}
				_ = json.NewEncoder(w).Encode(st)
			})
			f.mux.HandleFunc("POST "+protocol.AudioModelsRoute+"/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
				t.Errorf("unexpected model action %s", r.URL.Path)
			})
			f.mux.HandleFunc("POST "+protocol.TranscriptionRoute, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get(protocol.AudioProviderHeader) != "cloud" {
					t.Error("missing cloud preflight")
				}
				_, _ = io.WriteString(w, `{"text":"cloud transcript"}`)
			})
			f.Frame()
			f.click(t, "录制语音")
			if mode == "cloud" {
				f.wait(t, func() bool { return f.HasText("转成文字") })
				f.click(t, "转成文字")
				f.wait(t, func() bool { return f.pane.input.Draft().String() == "cloud transcript" })
				return
			}
			wantToast := "请联系 Gateway 管理员安装或管理语音模型。"
			if mode == "unsupported" {
				wantToast = "当前 Gateway 平台不支持本地语音识别。"
			}
			f.wait(t, func() bool { return f.pane.speech == nil && f.HasText(wantToast) })
			if starts.Load() != 0 || slices.Contains(f.Texts(), "重试") {
				t.Fatal("unexpected capture, install, or retry prompt", f.Texts())
			}
		})
	}
}
