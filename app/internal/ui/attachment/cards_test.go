package attachment

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestPureAttachmentCards(t *testing.T) {
	var retried, previewed, saved, toggled int
	playing := false
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).FillWidth().Gap(c.Theme().Space(2)).Children(func() {
			ImageCard(c.Key("img"), ImageCardProps{
				Label:      "chart.png",
				Failed:     true,
				ErrorLabel: "Image unavailable",
				RetryLabel: "Retry",
				OnRetry:    func() { retried++ },
			})
			FileCard(c.Key("file"), FileCardProps{
				Title:        "report.txt",
				Subtitle:     "TXT",
				PreviewLabel: "Preview",
				SaveLabel:    "Save",
				OnPreview:    func() { previewed++ },
				OnSave:       func() { saved++ },
			})
			AudioCard(c.Key("audio"), AudioCardProps{
				Title:      "voice.mp3",
				Playing:    playing,
				Position:   3 * time.Second,
				Duration:   15 * time.Second,
				PlayLabel:  "Play audio",
				PauseLabel: "Pause audio",
				OnToggle:   func() { toggled++; playing = !playing },
			})
		})
	}, 640, 480)
	tester.Frame()

	for _, name := range []string{"Retry", "Preview", "Save", "Play audio"} {
		if _, ok := tester.AccessByRole(ui.RoleButton, name); !ok {
			t.Fatalf("missing button %q", name)
		}
		tester.Click(name)
		tester.Frame()
	}
	if retried != 1 || previewed != 1 || saved != 1 || toggled != 1 {
		t.Fatalf("unexpected callbacks: retried=%d previewed=%d saved=%d toggled=%d", retried, previewed, saved, toggled)
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Pause audio"); !ok {
		t.Fatal("audio card did not switch to pause state")
	}
	if !tester.HasText("00:03 / 00:15") {
		t.Fatalf("missing audio clock: %q", tester.Texts())
	}
}

func TestImageCardAndPreviewFit(t *testing.T) {
	for _, tc := range []struct{ width, height, iw, ih int }{{760, 530, 600, 900}, {375, 812, 900, 600}, {375, 812, 700, 700}} {
		bitmap := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, tc.iw, tc.ih)))
		var viewer Viewer
		saved := false
		tester := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).FillWidth().Padding(24).Children(func() {
				ImageCard(c, ImageCardProps{Label: "photo", Picture: Picture{Bitmap: bitmap}, OnOpen: func() {
					viewer = Viewer{open: true, label: "photo", content: Content{Picture: Picture{Bitmap: bitmap}}, save: func() { saved = true }}
				}})
			})
			viewer.View(c, ViewerLabels{Title: "Preview", Save: "Save", Close: "Close"})
		}, tc.width, tc.height)
		if tc.width == 375 {
			tester.UsePointer(ui.PointerTouch, 1)
		}
		tester.Frame()
		card, ok := tester.AccessByRole(ui.RoleButton, "photo")
		b := card.Bounds
		expected := b.H * float32(tc.iw) / float32(tc.ih)
		if !ok || b.H <= 0 || b.W > float32(tc.width-48) || b.W < expected-2 || b.W > expected+2 {
			t.Fatalf("%dx%d image bounds %+v", tc.iw, tc.ih, b)
		}
		tester.Click("photo")
		tester.Advance(time.Second)
		tester.Click("Save")
		tester.Frame()
		tester.Click("Close")
		tester.Frame()
		if !saved || viewer.open {
			t.Fatalf("saved=%v open=%v", saved, viewer.open)
		}
	}
}
