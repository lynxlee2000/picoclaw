package chat

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func sampleIllustrationPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		tY := float64(y) / float64(max(h-1, 1))
		for x := 0; x < w; x++ {
			tX := float64(x) / float64(max(w-1, 1))
			r := uint8(28 + 205*(1-tY)*0.55 + 40*tX)
			g := uint8(52 + 120*(1-tY) + 35*(1-tX))
			b := uint8(110 + 115*tY + 25*tX)
			// Simple sun circle in upper right.
			dx, dy := float64(x-w*3/4), float64(y-h/4)
			if dx*dx+dy*dy < float64((h/6)*(h/6)) {
				r, g, b = 252, 206, 98
			}
			// Foreground mountain silhouette.
			ridge := float64(h)*0.68 - float64(h)*0.22*(1-absFloat(tX*2-0.75))
			if float64(y) > ridge {
				r, g, b = 34, 48, 72
			}
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

type fakeAudioPlayer struct {
	mu       sync.Mutex
	playing  bool
	closed   bool
	pos, dur time.Duration
	onEnd    func()
}

func (f *fakeAudioPlayer) Play() {
	f.mu.Lock()
	f.playing = true
	f.mu.Unlock()
}

func (f *fakeAudioPlayer) Pause() {
	f.mu.Lock()
	f.playing = false
	f.mu.Unlock()
}

func (f *fakeAudioPlayer) Close() {
	f.mu.Lock()
	f.playing = false
	f.closed = true
	f.mu.Unlock()
}

func (f *fakeAudioPlayer) Playing() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.playing
}

func (f *fakeAudioPlayer) Position() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pos
}

func (f *fakeAudioPlayer) Duration() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dur
}

func (f *fakeAudioPlayer) OnEnd(fn func()) func() {
	f.mu.Lock()
	f.onEnd = fn
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		f.onEnd = nil
		f.mu.Unlock()
	}
}

func TestAssistantMediaImageFileAndAudio(t *testing.T) {
	pngBytes := sampleIllustrationPNG(t, 640, 400)
	const fileText = "Generated report contents\nSecond line\n"
	audioBytes := []byte("FAKE-MP3-DATA")

	for _, size := range []struct {
		name string
		w, h int
		dark bool
	}{{"desktop", 1280, 850, true}, {"minimum", 760, 530, false}, {"phone", 375, 812, false}} {
		t.Run(size.name, func(t *testing.T) {
			f := testGateway(t)
			var imageFails atomic.Int32
			f.mux.HandleFunc("/pico/media/gen-img", func(w http.ResponseWriter, r *http.Request) {
				if imageFails.Add(1) == 1 {
					http.Error(w, "temporary", http.StatusServiceUnavailable)
					return
				}
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(pngBytes)
			})
			f.mux.HandleFunc("/pico/media/report-1", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				_, _ = w.Write([]byte(fileText))
			})
			f.mux.HandleFunc("/pico/media/voice-1", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "audio/mpeg")
				_, _ = w.Write(audioBytes)
			})
			f.start(t, size.w, size.h, true, nil)
			f.ready(t)
			f.SetDark(size.dark)
			if size.w == 375 {
				f.pane.phone = true
				f.UsePointer(ui.PointerTouch, 1)
				f.SetInsets(44, 0, 34, 0)
			}

			saveDir := t.TempDir()
			savedPath := filepath.Join(saveDir, "saved.bin")
			f.pane.SaveFile = func(title, filename string) (string, error) {
				return savedPath, nil
			}
			player := &fakeAudioPlayer{pos: 2 * time.Second, dur: 10 * time.Second}
			f.pane.media.openAudio = func(data []byte) (audioPlayer, error) {
				if !bytes.Equal(data, audioBytes) {
					t.Errorf("unexpected audio bytes: %q", string(data))
				}
				return player, nil
			}

			// 1. Assistant generated image (first load fails, then retry succeeds).
			f.receive("message.create", "img-msg", map[string]any{
				"content": "",
				"attachments": []map[string]any{{
					"type": "image", "url": "/pico/media/gen-img", "filename": "cat.png", "content_type": "image/png",
				}},
			})
			f.wait(t, func() bool { return f.HasText("图片不可用") })
			f.click(t, "重试")
			f.wait(t, func() bool {
				_, ok := f.AccessByRole(ui.RoleButton, "cat.png")
				return ok
			})
			f.click(t, "cat.png")
			f.wait(t, func() bool { return f.HasText("关闭预览") && !f.HasText("正在打开预览…") })
			f.snapshot(t, "media-preview-"+size.name)
			f.click(t, "保存")
			f.wait(t, func() bool {
				got, err := os.ReadFile(savedPath)
				return err == nil && bytes.Equal(got, pngBytes)
			})
			f.click(t, "关闭预览")
			f.Frame()

			// 2. Artifact file card: preview text + save file.
			f.receive("message.create", "file-msg", map[string]any{
				"content": "",
				"attachments": []map[string]any{{
					"type": "file", "url": "/pico/media/report-1", "filename": "report.txt", "content_type": "text/plain",
				}},
			})
			f.wait(t, func() bool {
				_, ok := f.AccessByRole(ui.RoleButton, "预览")
				return f.HasText("report.txt") && ok
			})
			f.click(t, "预览")
			f.wait(t, func() bool { return f.HasText("Generated report contents") })
			f.click(t, "关闭预览")
			f.Frame()

			// 3. Voice audio card: play, pause, settle.
			f.receive("message.create", "voice-msg", map[string]any{
				"content": "",
				"attachments": []map[string]any{{
					"type": "audio", "url": "/pico/media/voice-1", "filename": "reply.mp3", "content_type": "audio/mpeg",
				}},
			})
			f.wait(t, func() bool { return f.HasText("reply.mp3") })
			f.click(t, "播放语音")
			f.wait(t, func() bool {
				_, ok := f.AccessByRole(ui.RoleButton, "暂停播放")
				return ok && f.HasText("00:02 / 00:10")
			})
			f.snapshot(t, "media-"+size.name)
			f.click(t, "暂停播放")
			f.Frame()
			if player.Playing() {
				t.Fatal("audio player did not pause")
			}
			f.Advance(5 * time.Second)
			if f.FramePending() {
				t.Fatal("view kept scheduling frames after audio paused")
			}
		})
	}
}

func TestChatStatusCardsUsageCompactionAndErrors(t *testing.T) {
	f := newHarness(t, 1160, 760, true)
	f.ready(t)

	// Steered user message.
	f.receive("message.create", "u-steer", map[string]any{
		"role": "user", "content": "换一种方案", "steered": true,
	})
	if !f.HasText("已插话引导") {
		t.Fatalf("missing steered indicator: %q", f.Texts())
	}

	// Failover card (collapsed -> expand -> details -> collapse).
	f.receive("message.create", "fo-1", map[string]any{"kind": "model_failover",
		"model_failover": map[string]any{
			"fallback_display_name": "GPT-5",
			"failures": []map[string]any{
				{"display_name": "Claude", "status": 429, "reason": "rate_limit", "message": "quota exceeded", "duration_ms": 420},
				{"display_name": "Gemini", "reason": "timeout", "duration_ms": 1500},
			},
		},
	})
	if !f.HasText("已切换至 GPT-5") || !f.HasText("· 2 次尝试失败") || f.HasText("quota exceeded") {
		t.Fatalf("unexpected failover summary: %q", f.Texts())
	}
	f.click(t, "已切换至 GPT-5")
	f.Advance(time.Second)
	if !f.HasText("quota exceeded") || !f.HasText("Claude · HTTP 429 · rate_limit · 420ms") {
		t.Fatalf("missing failover details after expand: %q", f.Texts())
	}
	f.click(t, "已切换至 GPT-5")
	f.Advance(time.Second)
	if f.HasText("quota exceeded") {
		t.Fatal("failover card did not collapse")
	}

	// Approval notice + assistant reply with UsageMeta.
	f.receive("message.create", "notice-1", map[string]any{
		"kind": "approval_notice", "content": "命令已批准并继续执行。",
	})
	f.receive("message.create", "ans-1", map[string]any{
		"content":    "完成了。",
		"final":      true,
		"model_name": "gpt-5",
		"usage": map[string]any{
			"input_tokens": 1200, "output_tokens": 350, "cache_read_tokens": 600, "cost_usd": 0.012, "elapsed_ms": 2400,
		},
	})
	if !f.HasText("命令已批准并继续执行。") {
		t.Fatalf("missing approval notice: %q", f.Texts())
	}
	if _, ok := f.AccessByRole(ui.RoleButton, "本轮用量"); !ok {
		t.Fatalf("missing turn stats icon button: %q", f.Texts())
	}
	f.click(t, "本轮用量")
	f.Frame()
	if !f.HasText("模型") || !f.HasText("gpt-5") || !f.HasText("1.2k ↑ · 350 ↓") || !f.HasText("2.4s") {
		t.Fatalf("missing turn stats popover metrics: %q", f.Texts())
	}
	f.snapshot(t, "turn-stats-popover-light")
	f.click(t, "本轮用量")
	f.Frame()

	// Context compaction divider in timeline + context ring inside composer.
	f.receive("session.compaction", "cmp-1", map[string]any{"phase": "running"})
	f.receive("context.usage", "", map[string]any{
		"context_usage": map[string]any{"used_tokens": 8800, "total_tokens": 10000, "used_percent": 88},
	})
	if !f.HasText("正在压缩上下文…") {
		t.Fatalf("missing compaction divider: %q", f.Texts())
	}
	if _, ok := f.AccessByRole(ui.RoleButton, "上下文 88%"); !ok {
		t.Fatalf("missing context usage ring button inside composer: %q", f.Texts())
	}
	f.receive("session.compaction", "cmp-1", map[string]any{"phase": "completed"})
	if f.HasText("正在压缩上下文…") {
		t.Fatal("compaction indicator did not clear")
	}

	// Live Gateway chat error banner + dismiss.
	f.receive("error", "err-1", map[string]any{"code": "provider_error", "message": "upstream overloaded"})
	if !f.HasText("upstream overloaded") {
		t.Fatalf("missing live chat error: %q", f.Texts())
	}
	// Expand failover & compaction divider and capture clean layout, then open context ring popover.
	f.click(t, "已切换至 GPT-5")
	f.Advance(time.Second)
	f.receive("session.compaction", "cmp-2", map[string]any{"phase": "running"})
	f.Frame()
	f.snapshot(t, "status-cards-light")
	f.click(t, "上下文 88%")
	f.Frame()
	if !f.HasText("上下文窗口") || !f.HasText("8.8k / 10.0k tokens") {
		t.Fatalf("missing context ring popover details: %q", f.Texts())
	}
	f.snapshot(t, "status-cards-popover-light")
	f.SetDark(true)
	f.Frame()
	f.snapshot(t, "status-cards-popover-dark")
	f.click(t, "上下文 88%")
	f.Frame()
	f.snapshot(t, "status-cards-dark")
	f.receive("session.compaction", "cmp-2", map[string]any{"phase": "completed"})
	f.click(t, "关闭错误提示")
	f.Frame()
	if f.HasText("upstream overloaded") {
		t.Fatal("live chat error did not dismiss")
	}
}
