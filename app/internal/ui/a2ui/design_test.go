package a2ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

func TestCardDesignReflowsInsideChatPane(t *testing.T) {
	s := buildSurface(t, `{"version":"1.0","createSurface":{
		"surfaceId":"pane","catalogId":"https://picoclaw.dev/a2ui/v1_0/catalog.json",
		"components":[
			{"id":"root","component":"Card","child":"body"},
			{"id":"body","component":"Column","children":["cover","heading","stats","details","caption","choice","hint"]},
			{"id":"cover","component":"Image","description":"Cover","fit":"cover"},
			{"id":"heading","component":"Row","children":["title","tag"]},
			{"id":"title","component":"Text","weight":1,"text":"# 雾隐湖的蓝调时刻"},
			{"id":"tag","component":"Badge","text":"已成行","tone":"success"},
			{"id":"stats","component":"Grid","columns":4,"minItemWidth":8,"children":["a","b","c","d"]},
			{"id":"a","component":"Metric","label":"Views","value":"48,600","icon":"play_circle"},
			{"id":"b","component":"Metric","label":"Visitors","value":"1250","icon":"person_add"},
			{"id":"c","component":"Metric","label":"Duration","value":32,"unit":"min"},
			{"id":"d","component":"Metric","label":"Completion","value":"76%"},
			{"id":"details","component":"Row","align":"center","children":["photo","desc"]},
			{"id":"photo","component":"Image","variant":"largeFeature","description":"Meal"},
			{"id":"desc","component":"Column","weight":1,"children":["pref","note"]},
			{"id":"pref","component":"Text","text":"少芥末","variant":"h5"},
			{"id":"note","component":"Text","text":"芥末另碟，按位调整","variant":"caption"},
			{"id":"caption","component":"Text","text":"套餐","variant":"caption"},
			{"id":"choice","component":"ChoicePicker","label":"套餐","displayStyle":"chips","options":[{"value":"暮色"},{"value":"潮汐"}],"value":{"@path":"/meal"}},
			{"id":"hint","component":"Text","variant":"caption","text":"套餐可修改"}
		],"dataModel":{"meal":[]}
	}}`)
	state := NewState()
	state.Update(s)
	width := float32(760)
	dark := false
	// The window stays wide while the actual chat column changes size.
	tt := ui.NewTester(func(c *ui.Context) {
		th, _ := theme.Build(dark)
		c.SetTheme(th)
		ui.Column(c).Width(width).Padding(16).Children(func() { View(c, state, Options{}) })
	}, 1000, 1300)
	tt.UsePointer(ui.PointerTouch, 1)
	settle := func() { tt.Frame(); tt.Advance(time.Second); tt.Frame(); tt.Frame() }
	find := func(text string) ui.Rect {
		t.Helper()
		box, ok := tt.Find(text)
		if !ok || box.W <= 0 || box.X < 0 || box.X+box.W > width+1 {
			t.Fatalf("%g: clipped %q %+v", width, text, box)
		}
		return box
	}
	for i, w := range []float32{760, 390, 320, 760} {
		width = w
		dark = i%2 == 1
		settle()
		title, tag := find("雾隐湖的蓝调时刻"), find("已成行")
		if title.H > 36 || (title.Y+title.H > tag.Y && tag.Y+tag.H > title.Y && title.X+title.W > tag.X+1) {
			t.Errorf("%g: heading or badge collision: %+v %+v", w, title, tag)
		}
		photo, ok := tt.AccessByRole(ui.RoleImage, "Meal")
		note := find("芥末另碟，按位调整")
		if !ok || photo.Bounds.W <= 0 || photo.Bounds.X+photo.Bounds.W > note.X || note.W < 100 || note.H > 43 {
			t.Errorf("%g: squeezed media row %+v %+v", w, photo.Bounds, note)
		}
		a, b, c, d := find("Views"), find("Visitors"), find("Duration"), find("Completion")
		if a.Y != b.Y || c.Y != d.Y || b.X <= a.X || d.X <= c.X || (w < 500) != (c.Y > a.Y) {
			t.Errorf("%g: unbalanced stats %v %v %v %v", w, a, b, c, d)
		}
		// A supplied caption has its own position even when its text matches the label.
		withCaption := find("暮色")
		old := s
		s = old.Clone()
		s.Components["body"].Props["children"] = []any{"cover", "heading", "stats", "details", "choice", "hint"}
		s.Revision++
		state.Update(s)
		settle()
		if without := find("暮色"); without.Y >= withCaption.Y || !tt.HasText("套餐可修改") {
			t.Errorf("%g: explicit caption was discarded %v vs %v", w, withCaption, without)
		}
		s = old
		state.Update(s)
		settle()
		if i == 0 {
			if err := tt.Click("暮色"); err != nil {
				t.Fatal(err)
			}
			settle()
		}
		if chip, ok := tt.AccessByRole(ui.RoleRadio, "暮色"); !ok || !chip.Checked {
			t.Errorf("%g: lost selection", w)
		}
	}
	if s.Components["cover"].Props["variant"] != nil {
		t.Fatal("cover styling modified the saved surface")
	}
}

func TestCardCatalogAliases(t *testing.T) {
	for alias, name := range map[string]string{"flight": "flight", "restaurant": "restaurant", "train": "train", "hotel": "hotel", "lightbulb": "lightbulb", "thumb_up": "thumbUp", "play_circle": "playCircle", "TASK-ALT": "checkCircle", "person_add": "personAdd", "podcasts": "podcasts", "schedule": "schedule", "location_on": "locationOn"} {
		if iconName(alias) != name || lookupCatalogIcon(alias) != catalogIcons[name] || lookupCatalogIcon(alias) == catalogIcons["info"] {
			t.Errorf("unresolved icon %s", alias)
		}
	}
	for alias, name := range map[string]string{"partly_cloudy_day": "partlyCloudy", "sunny": "sun", "rainy": "rain", "clearNight": "night"} {
		if weatherIcon(proto.Forecast{Icon: alias}) != name || weatherGlyphs[name] == nil {
			t.Errorf("unresolved forecast %s", alias)
		}
	}
	if iconName("unsupported") != "" || lookupCatalogIcon("unsupported") != nil {
		t.Error("unknown icon should not imply an info action")
	}
}

func TestTableFormattedCountsSortNumerically(t *testing.T) {
	for _, text := range []string{"1,2", "1,0000", "1,000,3", "1.2,000", "NaN", "12:30"} {
		if _, ok := tableNumber(text); ok {
			t.Errorf("unexpected numeric cell %q", text)
		}
	}
	s := buildSurface(t, `{"version":"1.0","createSurface":{"surfaceId":"sorted","catalogId":"https://picoclaw.dev/a2ui/v1_0/catalog.json","components":[
		{"id":"root","component":"Table","columns":[{"id":"n","title":"播放量","sortable":true}],"rows":[["18,600"],["9,400"],["14,300"],["6,300"]]}
	]}}`)
	state := NewState()
	state.Update(s)
	tt := ui.NewTester(func(c *ui.Context) { View(c, state, Options{}) }, 390, 520)
	tt.Frame()
	for _, want := range [][]string{{"6,300", "9,400", "14,300", "18,600"}, {"18,600", "14,300", "9,400", "6,300"}} {
		if err := tt.Click("播放量"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		var last float32
		for _, label := range want {
			rect, ok := tt.Find(label)
			if !ok || rect.Y <= last {
				t.Fatalf("order %v: %q at %v after %v", want, label, rect, last)
			}
			last = rect.Y
		}
	}
}
