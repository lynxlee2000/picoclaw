package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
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
	return func(ctx context.Context, finish <-chan struct{}, started func()) ([]byte, error) {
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
			f.mux.HandleFunc("GET "+protocol.AudioStatusRoute, func(w http.ResponseWriter, r *http.Request) {
				st := initialAudio()
				switch step.Load() {
				case -1:
					st.DownloadedBytes = st.TotalBytes / 4
					st.Progress = .25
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
			begin := func() {
				t.Helper()
				tap("录制语音")
				f.wait(t, func() bool { return f.HasText("下载并启用") })
				f.snapshot(t, fmt.Sprintf("speech-install-%t", mobile))
				if mobile && !strings.Contains(strings.Join(f.Texts(), " "), "远程 Gateway") {
					t.Fatal("remote location missing")
				}
			}
			begin()
			if starts.Load() != 0 || downloads.Load() != 0 {
				t.Fatal("capture or download before consent")
			}
			tap("取消")
			begin()
			tap("下载并启用")
			f.wait(t, func() bool { return f.HasText("正在下载 25.0%") })
			f.snapshot(t, fmt.Sprintf("speech-progress-%t", mobile))
			tap("取消下载")
			f.wait(t, func() bool { return f.HasText("继续下载") })
			if starts.Load() != 0 || step.Load() != -1 {
				t.Fatal("cancel did not stop download")
			}
			tap("继续下载")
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

func TestSpeechSettings(t *testing.T) {
	for _, mobile := range []bool{false, true} {
		t.Run(fmt.Sprint("mobile-", mobile), func(t *testing.T) {
			f := speechHarness(t, mobile)
			var starts, requests, removed atomic.Int32
			f.pane.record = sampleRecorder(wav.Encode([]byte{2, 5}), &starts)
			f.mux.HandleFunc("GET "+protocol.AudioStatusRoute, func(w http.ResponseWriter, r *http.Request) {
				st := initialAudio()
				if removed.Load() == 0 {
					st.Status = "ready"
					st.Installed = true
					st.Available = true
					st.Loaded = true
					st.Device = "metal"
				}
				_ = json.NewEncoder(w).Encode(st)
			})
			f.mux.HandleFunc("DELETE "+protocol.AudioModelsRoute+"/{id}", func(w http.ResponseWriter, r *http.Request) {
				removed.Add(1)
				_, _ = io.WriteString(w, "{}")
			})
			f.mux.HandleFunc("POST "+protocol.TranscriptionRoute, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				_, _ = io.WriteString(w, `{"text":"仅用于测试"}`)
			})
			f.Frame()
			if f.HasText("打开侧边栏") {
				f.click(t, "打开侧边栏")
				f.Advance(time.Second)
			}
			f.click(t, "语音识别")
			f.wait(t, func() bool { return f.HasText("识别方式") })
			f.Advance(time.Second)
			f.snapshot(t, fmt.Sprintf("speech-settings-%t", mobile))
			if mobile {
				b, ok := f.Find("关闭")
				if !ok || b.H == 0 || b.Y+b.H > 482 {
					t.Fatalf("settings footer %+v", b)
				}
				f.click(t, "关闭")
				return
			}
			f.click(t, "删除模型")
			f.click(t, "取消")
			if removed.Load() != 0 {
				t.Fatal("unexpected delete")
			}
			f.Scroll(380, 260, 0, 600)
			f.Frame()
			f.click(t, "测试麦克风")
			f.wait(t, func() bool { return f.HasText("完成测试") })
			f.click(t, "完成测试")
			f.wait(t, func() bool { return f.HasText("已检测到麦克风输入。") })
			if requests.Load() != 0 {
				t.Fatal("microphone test uploaded recording")
			}
			f.click(t, "测试语音识别")
			f.wait(t, func() bool { return f.HasText("转成文字") })
			f.click(t, "转成文字")
			f.wait(t, func() bool { return f.HasText("仅用于测试") })
			if requests.Load() != 1 || f.pane.input.Draft().String() != "" || len(f.sent) != 0 {
				t.Fatal("test affected chat")
			}
		})
	}
}

func TestSpeechSettingsSaveAndRemove(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.ready(t)
	var changes, removes atomic.Int32
	f.mux.HandleFunc("GET "+protocol.AudioStatusRoute, func(w http.ResponseWriter, _ *http.Request) {
		st := initialAudio()
		if removes.Load() == 0 {
			st.Status = "installed"
			st.Installed, st.Available = true, true
		}
		if changes.Load() > 0 {
			st.Settings.Provider = "local"
			st.Settings.Device = "cpu"
			st.Settings.VADEnabled = false
			st.Settings.IdleTimeoutSeconds = 60
		}
		_ = json.NewEncoder(w).Encode(st)
	})
	f.mux.HandleFunc("PATCH /v1/config", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var got any
		want := map[string]any{"voice": map[string]any{
			"provider": "local",
			"local":    map[string]any{"device": "cpu", "idle_timeout_seconds": float64(60), "vad_enabled": false},
		}}
		if json.Unmarshal(b, &got) != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("unexpected settings patch %s", b)
		}
		changes.Add(1)
		_, _ = io.WriteString(w, "{}")
	})
	f.mux.HandleFunc("DELETE "+protocol.AudioModelsRoute+"/{id}", func(w http.ResponseWriter, _ *http.Request) {
		removes.Add(1)
		_, _ = io.WriteString(w, "{}")
	})
	f.click(t, "语音识别")
	f.wait(t, func() bool { return f.HasText("识别方式") })
	f.click(t, "本地")
	f.click(t, "CPU")
	f.click(t, "静音检测")
	f.click(t, "1 分钟")
	if changes.Load() != 0 {
		t.Fatal("unconfirmed edits applied")
	}
	f.click(t, "保存设置")
	f.wait(t, func() bool { return f.HasText("语音设置已保存。") })
	f.click(t, "删除模型")
	if removes.Load() != 0 {
		t.Fatal("delete before confirmation")
	}
	f.Key(0, ui.KeyEnter)
	f.Frame()
	if removes.Load() != 0 {
		t.Fatal("destructive default")
	}
	f.click(t, "删除模型")
	f.click(t, "删除模型")
	f.wait(t, func() bool { return f.HasText("下载模型") })
	if removes.Load() != 1 || changes.Load() != 1 {
		t.Fatalf("changes %d deletes %d", changes.Load(), removes.Load())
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
	m.Status, m.Loaded, m.Installed, m.Available = "ready", true, true, true
	b, _ = json.Marshal(m)
	f.pane.store.ApplyControlEvent(f.pane.current.gateway, protocol.ControlEvent{Kind: protocol.AudioModelEvent, Payload: b})
	f.Frame()
	if starts.Load() != 0 || f.pane.recording != nil {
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
			f.wait(t, func() bool { return f.pane.speech != nil && !f.pane.speech.busy })
			if starts.Load() != 0 || f.HasText("下载并启用") {
				t.Fatal("unexpected capture or install", f.Texts())
			}
		})
	}
}
