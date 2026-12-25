package motion_test

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
)

func TestLiveRadialRevealExpandsFromOriginAndSettles(t *testing.T) {
	red := ui.RGB(220, 40, 40)
	blue := ui.RGB(40, 80, 220)
	var reveal motion.LiveRadialReveal
	showTop := false

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Children(func() {
			ui.Box(c).Absolute().Fill().Background(red)
			if showTop {
				top := ui.Box(c).Absolute().Fill().Background(blue)
				if fx := reveal.Effect(c); fx != nil {
					top.Effect(fx)
				}
			}
		})
	}, 200, 200)
	tt.Frame()

	showTop = true
	reveal.Start(ui.Point{X: 20, Y: 20}, 300*time.Millisecond)
	tt.Frame()
	// Advance partway: near origin (20,20) should be blue, far corner (190,190) still red.
	tt.Advance(60 * time.Millisecond)
	img := tt.Image()
	near := img.RGBAAt(20, 20)
	far := img.RGBAAt(190, 190)
	wantBlue := color.RGBA{R: 40, G: 80, B: 220, A: 255}
	wantRed := color.RGBA{R: 220, G: 40, B: 40, A: 255}
	if near != wantBlue {
		t.Fatalf("near origin pixel = %v, want %v", near, wantBlue)
	}
	if far != wantRed {
		t.Fatalf("far corner pixel = %v, want %v", far, wantRed)
	}
	if !tt.FramePending() {
		t.Fatal("expected pending frame mid-reveal")
	}

	tt.Advance(300 * time.Millisecond)
	if got := tt.Image().RGBAAt(190, 190); got != wantBlue {
		t.Fatalf("settled far corner = %v, want %v", got, wantBlue)
	}
	if tt.FramePending() || reveal.Active() {
		t.Fatalf("reveal did not settle: pending=%v active=%v", tt.FramePending(), reveal.Active())
	}
}

func TestSnapshotRevealExpandHoleAndShrinkDisc(t *testing.T) {
	light := ui.RGB(245, 245, 248)
	dark := ui.RGB(24, 24, 28)
	wantLight := color.RGBA{R: 245, G: 245, B: 248, A: 255}
	wantDark := color.RGBA{R: 24, G: 24, B: 28, A: 255}

	t.Run("expand hole", func(t *testing.T) {
		var reveal motion.SnapshotReveal
		isDark := false
		tt := ui.NewTester(func(c *ui.Context) {
			reveal.Step(c)
			bg := light
			if isDark && !reveal.Capturing() {
				bg = dark
			}
			root := ui.Box(c).Fill().Background(bg)
			if fx := reveal.CaptureEffect(); fx != nil {
				root.Effect(fx)
			}
			root.Children(func() {
				reveal.Overlay(c)
			})
		}, 200, 200)
		tt.Frame()

		isDark = true
		reveal.BeginCapture(ui.Point{X: 20, Y: 20}, motion.RevealExpandHole, 300*time.Millisecond)
		tt.Frame() // capture frame
		tt.Frame() // transition into reveal
		tt.Advance(60 * time.Millisecond)
		img := tt.Image()
		if got := img.RGBAAt(20, 20); got != wantDark {
			t.Fatalf("inside expanding hole = %v, want %v", got, wantDark)
		}
		if got := img.RGBAAt(190, 190); got != wantLight {
			t.Fatalf("outside expanding hole = %v, want %v", got, wantLight)
		}
		tt.Advance(320 * time.Millisecond)
		if got := tt.Image().RGBAAt(190, 190); got != wantDark || tt.FramePending() {
			t.Fatalf("settled expand hole = %v, pending=%v", got, tt.FramePending())
		}
	})

	t.Run("shrink disc", func(t *testing.T) {
		var reveal motion.SnapshotReveal
		inSettings := true
		tt := ui.NewTester(func(c *ui.Context) {
			reveal.Step(c)
			bg := light
			if inSettings || reveal.Capturing() {
				bg = dark
			}
			root := ui.Box(c).Fill().Background(bg)
			if fx := reveal.CaptureEffect(); fx != nil {
				root.Effect(fx)
			}
			root.Children(func() {
				reveal.Overlay(c)
			})
		}, 200, 200)
		tt.Frame()

		inSettings = false
		reveal.BeginCapture(ui.Point{X: 20, Y: 20}, motion.RevealShrinkDisc, 300*time.Millisecond)
		tt.Frame() // capture frame
		tt.Frame() // transition into reveal
		tt.Advance(80 * time.Millisecond)
		img := tt.Image()
		if got := img.RGBAAt(20, 20); got != wantDark {
			t.Fatalf("inside shrinking disc = %v, want %v", got, wantDark)
		}
		if got := img.RGBAAt(190, 190); got != wantLight {
			t.Fatalf("outside shrinking disc = %v, want %v", got, wantLight)
		}
		tt.Advance(300 * time.Millisecond)
		if got := tt.Image().RGBAAt(20, 20); got != wantLight || tt.FramePending() {
			t.Fatalf("settled shrink disc = %v, pending=%v", got, tt.FramePending())
		}
	})

	t.Run("reduce motion snaps immediately", func(t *testing.T) {
		var reveal motion.SnapshotReveal
		isDark := false
		tt := ui.NewTester(func(c *ui.Context) {
			reveal.Step(c)
			bg := light
			if isDark && !reveal.Capturing() {
				bg = dark
			}
			root := ui.Box(c).Fill().Background(bg)
			if fx := reveal.CaptureEffect(); fx != nil {
				root.Effect(fx)
			}
			root.Children(func() {
				reveal.Overlay(c)
			})
		}, 200, 200)
		tt.SetPreferences(ui.Preferences{ReduceMotion: true})
		tt.Frame()

		isDark = true
		reveal.BeginCapture(ui.Point{X: 20, Y: 20}, motion.RevealExpandHole, 300*time.Millisecond)
		tt.Frame()
		if got := tt.Image().RGBAAt(190, 190); got != wantDark || tt.FramePending() {
			t.Fatalf("ReduceMotion did not snap: pixel=%v pending=%v", got, tt.FramePending())
		}
	})
}
