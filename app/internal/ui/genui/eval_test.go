package genui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	model "github.com/sipeed/picoclaw/pkg/genui"
)

func TestFixtureLayoutAndLocalEvents(t *testing.T) {
	files, err := filepath.Glob("../../../examples/genui/*.json")
	if err != nil || len(files) == 0 {
		t.Fatal(err)
	}
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var item model.Item
		if err = json.Unmarshal(b, &item); err != nil {
			t.Fatal(err)
		}
		for _, size := range [][2]int{{900, 640}, {480, 800}, {390, 844}} {
			for _, dark := range []bool{false, true} {
				var state State
				var scroll ui.ScrollState
				events := 0
				th, _ := theme.Build(dark)
				tt := ui.NewTester(func(c *ui.Context) {
					c.DisableAnimations()
					c.SetTheme(th)
					ui.Scroll(c).Fill().TrackScroll(&scroll).Children(func() {
						View(c, &state, Options{Item: &item, InStage: size[0] == 480, OnAction: func(model.ClientEvent) { events++ }})
					})
				}, size[0], size[1])
				if size[0] == 390 {
					tt.UsePointer(ui.PointerTouch, 1)
				}
				tt.Frame()
				if !tt.HasText(item.Title) || scroll.MaxX > 1 {
					t.Fatalf("%s %v %v layout %v", file, size, dark, tt.Texts())
				}
				for _, label := range tt.Texts() {
					if rect, ok := tt.Find(label); ok && (rect.X < -1 || rect.X+rect.W > float32(size[0])+1) {
						t.Errorf("%s %v overflow %q %v", item.ID, size, label, rect)
					}
				}
				switch item.ID {
				case "journey":
					for _, label := range []string{"Kyoto", "62%", "Nozomi 21", "Green", "Station bento"} {
						if !tt.HasText(label) {
							t.Fatal(label, tt.Texts())
						}
					}
					click(t, tt, "Add")
					if !tt.HasText("Selections 2") {
						t.Fatal(tt.Texts())
					}
				case "mortgage":
					click(t, tt, "+")
					if tt.HasText("USD 1816.92") {
						t.Fatal("stale value")
					}
				case "compare":
					click(t, tt, "Desktop")
					if tt.HasText("Alto Mini") {
						t.Fatal("stale filter")
					}
				}
				if events != 0 {
					t.Fatal("local edit emitted event")
				}
			}
		}
	}
}

func TestLocalSliderTabsAndSearch(t *testing.T) {
	i := fixture(t, `{"data":{"value":2,"tab":0},"root":{"type":"Tabs","props":{"labels":["Amount","Regions"],"path":"/tab"},"children":[
 {"type":"Stack","children":[{"type":"Slider","props":{"label":"Units","path":"/value","min":0,"max":10,"step":1}},{"type":"Text","props":{"text":"Total {{/value * 2}}"}}]},
 {"type":"Table","props":{"searchable":true,"columns":[{"label":"Region","key":"name"}],"rows":[{"name":"North"},{"name":"South"}]}}
 ]}}`)
	var state State
	tt := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		View(c, &state, Options{Item: i, OnAction: func(model.ClientEvent) { t.Fatal("unexpected server event") }})
	}, 390, 844)
	tt.UsePointer(ui.PointerTouch, 1)
	tt.Frame()
	slider, ok := tt.AccessByRole(ui.RoleSlider, "Units")
	if !ok {
		t.Fatal(tt.Texts())
	}
	b := slider.Bounds
	y := b.Y + b.H/2
	tt.Press(b.X+b.W*.2, y)
	tt.Move(b.X+b.W*.8, y)
	tt.Release(b.X+b.W*.8, y)
	if tt.HasText("Total 4") {
		t.Fatal(tt.Texts())
	}
	click(t, tt, "Regions")
	if !tt.HasText("North") {
		t.Fatal(tt.Texts())
	}
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleTextField {
			tt.ClickAt(a.Bounds.X+10, a.Bounds.Y+a.Bounds.H/2)
			break
		}
	}
	tt.Type("south")
	if tt.HasText("North") || !tt.HasText("South") {
		t.Fatal(tt.Texts())
	}
}

func TestArtifactUsesEntryCard(t *testing.T) {
	host := &fakeCanvasHost{}
	item := &model.Item{InstanceID: "artifact", Title: "Dashboard", Revision: 1, Canvas: &model.CanvasDoc{Kind: model.CanvasHTML, Placement: model.PlacementStage}}
	var state State
	opened := false
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, &state, Options{Item: item, Canvas: host, OnOpenStage: func() { opened = true }})
	}, 390, 844)
	tt.Frame()
	click(t, tt, "Open in Stage")
	if host.calls != 0 || !opened {
		t.Fatal(host.calls, opened)
	}
}
