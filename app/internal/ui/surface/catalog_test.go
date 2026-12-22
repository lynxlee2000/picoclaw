package surface

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/a2ui"
)

func TestSharedCatalog(t *testing.T) {
	raw, err := os.ReadFile("../../../../testdata/protocol-fixtures/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	surface := fixture(t, string(raw))
	for _, width := range []int{375, 760} {
		var state State
		var events []client.Action
		tt := ui.NewTester(func(c *ui.Context) {
			View(c, &state, Options{Item: surface, OnAction: func(a client.Action) { events = append(events, a) }})
		}, width, 960)
		if width == 375 {
			tt.UsePointer(ui.PointerTouch, 1)
		}
		tt.Advance(time.Second)
		for _, label := range []string{"Standard", "Seats", "2", "Sample", "Choose", "Select"} {
			if !tt.HasText(label) {
				t.Fatalf("%d: missing %q: %v", width, label, tt.Texts())
			}
		}
		image := tt.Image()
		pixels := 0
		for y := 0; y < image.Bounds().Dy()/3; y++ {
			for x := 0; x < image.Bounds().Dx(); x++ {
				r, g, b, _ := image.At(x, y).RGBA()
				if r == 0 && g>>8 == 0x88 && b>>8 == 0x7a {
					pixels++
				}
			}
		}
		if pixels < 32 {
			t.Fatalf("%d: Graphic paint missing (%d pixels)", width, pixels)
		}
		for _, field := range []struct{ label, key, original string }{{"", "snippet", "hello"}, {"New text", "replacement", "world"}} {
			b := formBounds(t, tt, ui.RoleTextField, field.label)
			tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
			tt.Type("!")
			if state.data[field.key] != field.original+"!" || surface.DataModel()[field.key] != field.original {
				t.Fatalf("%d: edit %s: %v", width, field.key, state.data)
			}
		}
		click(t, tt, "Choose")
		click(t, tt, "Select")
		if len(events) != 2 || events[0].Source != "plans" || events[0].Name != "choose" || events[0].Context["plan"] != "standard" || events[1].Source != "media" || events[1].Name != "select" || events[1].Context["clip"] != "sample" {
			t.Fatalf("%d: actions: %+v", width, events)
		}
		for _, e := range events {
			if e.SurfaceID != "workbench" || e.CatalogID != a2ui.CustomCatalog || e.Revision != surface.Revision {
				t.Fatal(e)
			}
		}
	}
}

func TestMediaListImageAndURL(t *testing.T) {
	item := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"media","components":[{"id":"root","component":"MediaList","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","items":[{"title":"First","image":"https://example.org/first","url":"https://example.org/wrong"},{"title":"Second","url":"https://example.org/second"}]}]}}`)
	var state State
	used := map[string]bool{}
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, &state, Options{Item: item, ImageSource: func(url string) ui.ImageSource { used[url] = true; return nil }})
	}, 375, 610)
	tt.Frame()
	if len(used) != 2 || !used["https://example.org/first"] || !used["https://example.org/second"] {
		t.Fatal(used)
	}
}

// Exercise a single mixed surface like a catalog gallery. Each example's
// child IDs are local to it, so namespace them before merging the examples.
func TestCustomCatalogGallery(t *testing.T) {
	var doc struct {
		Components map[string]struct{ Examples []a2ui.Component }
	}
	if err := json.Unmarshal(a2ui.CatalogSchema(a2ui.CustomCatalog), &doc); err != nil {
		t.Fatal(err)
	}
	var names []string
	for name := range doc.Components {
		names = append(names, name)
	}
	slices.Sort(names)
	if len(names) != 39 {
		t.Fatal(len(names))
	}
	components := []a2ui.Component{{"id": "root", "component": "Column", "children": names}}
	for _, name := range names {
		c := doc.Components[name].Examples[0]
		c["id"] = name
		c["@catalogId"] = a2ui.CustomCatalog
		if children, ok := c["children"].([]any); ok {
			for i, child := range children {
				id := name + "_" + child.(string)
				children[i] = id
				components = append(components, a2ui.Component{"id": id, "component": "Text", "text": id})
			}
		}
		components = append(components, c)
	}
	data := a2ui.Component{"rangeSlider": []int{1, 5}, "combobox": "A", "tokenField": []string{"a"}, "calendar": "2026-12-22", "numberInput": 5, "rating": 3, "colorPicker": "#00887a", "toggleGroup": "A", "switch": true, "stepper": 3}
	raw, err := json.Marshal(a2ui.Component{"version": "1.0", "createSurface": a2ui.Component{"surfaceId": "gallery", "components": components, "dataModel": data}})
	if err != nil {
		t.Fatal(err)
	}
	item := fixture(t, string(raw))
	for _, width := range []int{375, 760} {
		var state State
		tt := ui.NewTester(func(c *ui.Context) { View(c, &state, Options{Item: item, ReadOnly: true}) }, width, 12000)
		if width == 375 {
			tt.UsePointer(ui.PointerTouch, 1)
		}
		tt.Advance(time.Second)
		for _, label := range []string{"Sales", "Overview", "Home", "Ready"} {
			if !tt.HasText(label) {
				t.Fatalf("width %d missing %q in %v", width, label, tt.Texts())
			}
		}
	}
}
