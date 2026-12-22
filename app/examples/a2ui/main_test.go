package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestGallery(t *testing.T) {
	g, err := load()
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{375, 760} {
		for _, dark := range []bool{true, false} {
			g.dark = dark
			for j, i := range g.items {
				g.index = j
				height := 680
				if width == 760 {
					height = 530
				}
				tt := ui.NewTester(func(c *ui.Context) { c.DisableAnimations(); g.view(c) }, width, height)
				tt.Frame()
				if !tt.HasText(i.Components()[1]["text"].(string)) {
					t.Errorf("%s %v", i.SurfaceID, tt.Texts())
				}
				if i.SurfaceID == "mortgage" {
					if !tt.HasText("USD 1816.92") {
						t.Fatal(tt.Texts())
					}
					if err := tt.Click("+"); err != nil || tt.HasText("USD 1816.92") {
						t.Fatal(err, tt.Texts())
					}
					if err := tt.Click("Reset"); err != nil {
						t.Fatal(err)
					}
				}
				if i.SurfaceID == "compare" {
					if err := tt.Click("Desktop"); err != nil {
						t.Fatal(err)
					}
					if tt.HasText("Alto Mini") || !tt.HasText("Field Studio") {
						t.Fatal(tt.Texts())
					}
					tt.Click("All")
				}
				if i.SurfaceID == "dashboard" {
					if err := tt.Click("Open in Stage"); err != nil {
						t.Fatal(err)
					}
					if !g.expanded {
						t.Fatal("stage")
					}
					g.expanded = false
				}
			}
		}
	}
}
