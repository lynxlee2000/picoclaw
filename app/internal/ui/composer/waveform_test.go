package composer_test

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/composer"
)

func TestWaveformRingBuffer(t *testing.T) {
	w := composer.NewWaveform()
	w.Push(-0.5)
	w.Push(0.5)
	w.Push(2.0)

	got := make([]float32, 5)
	w.Snapshot(got)
	if got[0] != 0 || got[1] != 0 {
		t.Fatalf("expected zero-padded older slots on the left, got %v", got)
	}
	if got[2] != 0 || !(got[3] > 0 && got[3] < got[4] && got[4] <= 1) {
		t.Fatalf("unexpected smoothed progression: %v", got)
	}

	for range 300 {
		w.Push(0.9)
	}
	full := make([]float32, 8)
	w.Snapshot(full)
	for i, v := range full {
		if v < 0.85 || v > 1 {
			t.Fatalf("slot %d after wraparound = %v", i, v)
		}
	}
}

func TestWaveformViewRendersBarsAndSettlesWhenIdle(t *testing.T) {
	w := composer.NewWaveform()
	mode := composer.WaveformRecording
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Background(c.Theme().Surface).Padding(12).Children(func() {
			composer.WaveformView(c, w, mode, 44, "waveform")
		})
	}, 420, 68)
	tt.SetDark(true)
	tt.Frame()

	if !tt.FramePending() {
		t.Fatal("recording waveform must request frames while active")
	}
	silentImg := tt.Image()

	for range 36 {
		w.Push(0.95)
	}
	for range 12 {
		w.Push(0)
	}
	tt.Advance(50 * time.Millisecond)
	activeImg := tt.Image()

	silentLit := countBrightPixels(silentImg, 120, 300)
	activeLit := countBrightPixels(activeImg, 120, 300)
	edgeLit := countBrightPixels(activeImg, 12, 32)
	if activeLit <= silentLit*3 {
		t.Fatalf("expected active speech bars to illuminate far more pixels than silence: active=%d silent=%d", activeLit, silentLit)
	}
	if edgeLit >= activeLit/4 {
		t.Fatalf("expected edge fade to dim outer bars: edge=%d center=%d", edgeLit, activeLit)
	}

	// Processing honors ReduceMotion and settles when reduced motion is enabled.
	mode = composer.WaveformProcessing
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	if tt.FramePending() {
		t.Fatal("processing waveform should settle under ReduceMotion")
	}

	// Idle state (e.g. waiting for retry) must not request animation frames.
	mode = composer.WaveformIdle
	tt.SetPreferences(ui.Preferences{})
	tt.Frame()
	if tt.FramePending() {
		t.Fatal("idle waveform must not request frames")
	}
}

func countBrightPixels(img *image.RGBA, x0, x1 int) int {
	b := img.Bounds()
	x0 = max(b.Min.X, x0)
	x1 = min(b.Max.X, x1)
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if int(c.R)+int(c.G)+int(c.B) > 280 {
				n++
			}
		}
	}
	return n
}
