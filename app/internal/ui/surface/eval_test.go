package surface

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
)

func TestLocalSliderTabsAndSearch(t *testing.T) {
	i := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Tabs","tabs":[{"title":"Amount","child":"c1"},{"title":"Regions","child":"c4"}]},{"id":"c1","component":"Column","children":["c2","c3"]},{"id":"c2","component":"Slider","label":"Units","min":0,"max":10,"value":{"@path":"/value"}},{"id":"c3","component":"Text","text":{"@call":"formatString","args":{"value":"Total ${/value}"}}},{"id":"c4","component":"Table","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","searchable":true,"columns":[{"label":"Region","key":"name"}],"rows":[{"name":"North"},{"name":"South"}]}],"dataModel":{"value":2,"tab":0}}}`)
	var state State
	tt := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		View(c, &state, Options{Item: i, OnAction: func(client.Action) { t.Fatal("unexpected server event") }})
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
	if tt.HasText("Total 2") {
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
