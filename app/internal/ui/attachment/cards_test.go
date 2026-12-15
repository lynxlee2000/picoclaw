package attachment

import (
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
