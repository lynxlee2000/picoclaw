package attachment

import (
	"image"
	"image/color"
	"io"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type stubVideoDecoder struct {
	frames []*image.RGBA
	dur    time.Duration
	index  int
}

func newStubVideoPlayer(t *testing.T, w, h int, frameDur time.Duration, colors ...color.RGBA) *ui.VideoPlayer {
	t.Helper()
	dec := &stubVideoDecoder{dur: frameDur}
	for _, col := range colors {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				img.SetRGBA(x, y, col)
			}
		}
		dec.frames = append(dec.frames, img)
	}
	player, err := ui.NewVideoPlayer(dec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(player.Close)
	return player
}

func (d *stubVideoDecoder) Next() (ui.VideoFrame, error) {
	if d.index >= len(d.frames) {
		return ui.VideoFrame{}, io.EOF
	}
	f := ui.VideoFrame{Image: d.frames[d.index], Duration: d.dur}
	d.index++
	return f, nil
}

func (d *stubVideoDecoder) Rewind() error {
	d.index = 0
	return nil
}

func (d *stubVideoDecoder) Duration() time.Duration {
	return d.dur * time.Duration(len(d.frames))
}

func TestVideoCardStatesAndControls(t *testing.T) {
	controls := VideoControlsLabels{
		Play:        "Play video",
		Pause:       "Pause video",
		Mute:        "Mute video",
		Unmute:      "Unmute video",
		Seek:        "Video position",
		Loading:     "Loading video…",
		Unavailable: "Video unavailable",
		Retry:       "Retry",
	}

	t.Run("first-frame poster and error callbacks", func(t *testing.T) {
		red := color.RGBA{R: 200, G: 40, B: 40, A: 255}
		green := color.RGBA{R: 40, G: 180, B: 60, A: 255}
		poster := newStubVideoPlayer(t, 320, 180, time.Second, red, green)
		poster.Pause()

		var played, previewed, saved, retried int
		tester := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).FillWidth().Gap(c.Theme().Space(2)).Padding(16).Children(func() {
				VideoCard(c.Key("poster"), VideoCardProps{
					Title:        "demo.mp4",
					Player:       poster,
					AlwaysShow:   true,
					PreviewLabel: "Preview",
					SaveLabel:    "Save",
					Controls:     controls,
					OnPlay:       func() { played++ },
					OnPreview:    func() { previewed++ },
					OnSave:       func() { saved++ },
				})
				VideoCard(c.Key("failed"), VideoCardProps{
					Title:    "broken.mp4",
					Failed:   true,
					Controls: controls,
					OnPlay:   func() { retried++ },
				})
			})
		}, 640, 480)
		tester.Frame()

		if !tester.HasText("demo.mp4") || !tester.HasText("00:02") || !tester.HasText("Video unavailable") {
			t.Fatalf("missing expected poster/error text: %q", tester.Texts())
		}
		// Verify first-frame poster rendered its pixels and settled while paused.
		playBtn, ok := tester.AccessByRole(ui.RoleButton, "Play video")
		if !ok {
			t.Fatal("missing Play video overlay on poster")
		}
		got := tester.Image().RGBAAt(int(playBtn.Bounds.X+12), int(playBtn.Bounds.Y+12))
		if got.R < 150 || got.G > 80 {
			t.Fatalf("poster pixel = %v, want red first frame", got)
		}
		tester.Advance(time.Second)
		if tester.FramePending() {
			t.Fatal("paused video poster kept scheduling frames")
		}

		for _, name := range []string{"Play video", "Preview", "Save", "Retry"} {
			if _, ok := tester.AccessByRole(ui.RoleButton, name); !ok {
				t.Fatalf("missing button %q", name)
			}
			tester.Click(name)
			tester.Frame()
		}
		if played != 1 || previewed != 1 || saved != 1 || retried != 1 {
			t.Fatalf("unexpected callbacks: played=%d previewed=%d saved=%d retried=%d", played, previewed, saved, retried)
		}
	})

	t.Run("active inline player controls and settle", func(t *testing.T) {
		player := newStubVideoPlayer(t, 320, 180, time.Second, color.RGBA{R: 200, G: 40, B: 40, A: 255}, color.RGBA{R: 40, G: 180, B: 60, A: 255})
		var previewed, saved int
		tester := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).FillWidth().Padding(16).Children(func() {
				VideoCard(c.Key("active"), VideoCardProps{
					Title:        "clip.mp4",
					Active:       true,
					Player:       player,
					PreviewLabel: "Preview",
					SaveLabel:    "Save",
					Controls:     controls,
					OnPreview:    func() { previewed++ },
					OnSave:       func() { saved++ },
				})
			})
		}, 760, 530)
		tester.Frame()

		if _, ok := tester.AccessByRole(ui.RoleButton, "Pause video"); !ok {
			t.Fatalf("missing Pause video button: %q", tester.Texts())
		}
		if _, ok := tester.AccessByRole(ui.RoleSlider, "Video position"); !ok {
			t.Fatal("missing Video position slider")
		}
		if !tester.HasText("00:00 / 00:02") {
			t.Fatalf("missing video duration clock: %q", tester.Texts())
		}

		tester.Click("Mute video")
		tester.Frame()
		if !player.Muted() {
			t.Fatal("player did not mute")
		}
		if _, ok := tester.AccessByRole(ui.RoleButton, "Unmute video"); !ok {
			t.Fatal("missing Unmute video button after mute")
		}

		tester.Click("Pause video")
		tester.Frame()
		if player.Playing() {
			t.Fatal("player did not pause")
		}
		if _, ok := tester.AccessByRole(ui.RoleButton, "Play video"); !ok {
			t.Fatal("missing Play video button after pause")
		}
		tester.Advance(time.Second)
		if tester.FramePending() {
			t.Fatal("view kept scheduling frames after video paused")
		}

		tester.Click("Preview")
		tester.Click("Save")
		tester.Frame()
		if previewed != 1 || saved != 1 {
			t.Fatalf("unexpected callbacks: previewed=%d saved=%d", previewed, saved)
		}
	})

	t.Run("dragging seek slider pauses during scrub and resumes cleanly", func(t *testing.T) {
		player := newStubVideoPlayer(t, 320, 180, time.Second,
			color.RGBA{R: 200, G: 40, B: 40, A: 255},
			color.RGBA{R: 40, G: 180, B: 60, A: 255},
			color.RGBA{R: 40, G: 80, B: 220, A: 255},
			color.RGBA{R: 220, G: 180, B: 40, A: 255},
		)
		tester := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).FillWidth().Padding(16).Children(func() {
				VideoCard(c.Key("scrub"), VideoCardProps{
					Title:      "clip.mp4",
					Active:     true,
					AlwaysShow: true,
					Player:     player,
					Controls:   controls,
				})
			})
		}, 760, 530)
		tester.Frame()

		slider, ok := tester.AccessByRole(ui.RoleSlider, "Video position")
		if !ok {
			t.Fatal("missing Video position slider")
		}
		cy := slider.Bounds.Y + slider.Bounds.H/2
		startX := slider.Bounds.X + slider.Bounds.W*0.25
		midX := slider.Bounds.X + slider.Bounds.W*0.50

		// Press and drag while playing: pauses during drag without stalling.
		tester.Press(startX, cy)
		tester.Frame()
		if player.Playing() {
			t.Fatal("video should pause while user drags seek slider")
		}
		tester.Move(midX, cy)
		tester.Frame()
		if !tester.HasText("00:02 / 00:04") {
			t.Fatalf("expected scrubbed clock 00:02 / 00:04 while dragging, got %q", tester.Texts())
		}

		// Release: seeks to target and resumes playback cleanly.
		tester.Release(midX, cy)
		tester.Frame()
		if !player.Playing() {
			t.Fatal("video stayed paused/frozen after releasing seek slider")
		}
		if pos := player.Position(); pos < 1500*time.Millisecond || pos > 2500*time.Millisecond {
			t.Fatalf("position after scrub release = %v, want ~2s", pos)
		}
		// Verify playback actually advances past the sought position.
		tester.Advance(1200 * time.Millisecond)
		if pos := player.Position(); pos < 2500*time.Millisecond {
			t.Fatalf("video did not advance after scrub release: pos=%v", pos)
		}
	})
}

func TestVideoViewerDesktopAndPhone(t *testing.T) {
	controls := VideoControlsLabels{
		Play:        "Play video",
		Pause:       "Pause video",
		Mute:        "Mute video",
		Unmute:      "Unmute video",
		Seek:        "Video position",
		Loading:     "Loading video…",
		Unavailable: "Video unavailable",
	}

	for _, tc := range []struct {
		name         string
		w, h, vw, vh int
	}{
		{"desktop-landscape", 760, 530, 640, 360},
		{"phone-portrait", 375, 812, 360, 640},
	} {
		t.Run(tc.name, func(t *testing.T) {
			player := newStubVideoPlayer(t, tc.vw, tc.vh, time.Second, color.RGBA{R: 30, G: 90, B: 210, A: 255}, color.RGBA{R: 210, G: 150, B: 30, A: 255})
			saved := false
			viewer := Viewer{
				open:    true,
				label:   "preview.mp4",
				content: Content{Video: player},
				save:    func() { saved = true },
			}
			tester := ui.NewTester(func(c *ui.Context) {
				viewer.View(c, ViewerLabels{
					Title: "Preview",
					Close: "Close",
					Save:  "Save",
					Video: controls,
				})
			}, tc.w, tc.h)
			if tc.w == 375 {
				tester.UsePointer(ui.PointerTouch, 1)
			}
			tester.Frame()

			if _, ok := tester.AccessByRole(ui.RoleButton, "Pause video"); !ok {
				t.Fatal("missing Pause video in modal viewer")
			}
			if _, ok := tester.AccessByRole(ui.RoleSlider, "Video position"); !ok {
				t.Fatal("missing Video position slider in modal viewer")
			}
			tester.Click("Mute video")
			tester.Frame()
			if !player.Muted() {
				t.Fatal("modal viewer did not mute video")
			}
			tester.Click("Save")
			tester.Frame()
			if !saved {
				t.Fatal("modal viewer save callback did not fire")
			}
			tester.Click("Close")
			tester.Frame()
			if viewer.open {
				t.Fatal("modal viewer did not close")
			}
			tester.Advance(time.Second)
			if tester.FramePending() {
				t.Fatal("view kept scheduling frames after closing video viewer")
			}
		})
	}
}
