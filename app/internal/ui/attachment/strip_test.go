package attachment

import (
	"fmt"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestStripScrollsWithinComposer(t *testing.T) {
	var items []Preview
	for i := range 7 {
		item := Placeholder(fmt.Sprintf("File %d", i+1), "file", "")
		item.Key = i + 1
		items = append(items, item)
	}
	scroll := ui.ScrollState{X: math.MaxFloat32}
	removed := -1
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Padding(12).Children(func() {
			if index := Strip(c, items, Options{
				Scroll: &scroll, RemoveLabel: func(label string) string { return "Remove " + label },
			}); index >= 0 {
				removed = index
			}
		})
	}, 280, 110)
	tester.Frame()
	last, ok := tester.Find("File 7")
	if !ok || scroll.MaxX <= 0 || last.X < 12 || last.X+last.W > 268 {
		t.Fatalf("last attachment is outside the composer: %+v, scroll=%+.1f/%+.1f", last, scroll.X, scroll.MaxX)
	}
	if err := tester.Click("Remove File 7"); err != nil {
		t.Fatal(err)
	}
	if removed != 6 {
		t.Fatalf("removed attachment index %d, want 6", removed)
	}
}
