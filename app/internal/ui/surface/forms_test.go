package surface

import (
	"fmt"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/pkg/a2ui"
)

func formBounds(t *testing.T, tt *ui.Tester, role ui.Role, label string) ui.Rect {
	t.Helper()
	a, ok := tt.AccessByRole(role, label)
	if !ok || a.Bounds.W <= 0 || a.Bounds.H <= 0 {
		t.Fatal(label, tt.Texts())
	}
	return a.Bounds
}

func TestFormRange(t *testing.T) {
	for _, tc := range []struct {
		data, paths, lo, hi, catalog string
		width                        int
	}{
		{`"r":{"min":2,"max":8}`, `"value":{"@path":"/r"}`, "/r/min", "/r/max", a2ui.CustomCatalog, 375},
		{`"r":[2,8]`, `"value":{"@path":"/r"}`, "/r/0", "/r/1", a2ui.CustomCatalog, 760},
		{`"a":2,"b":8`, `"minPath":"/a","maxPath":"/b"`, "/a", "/b", a2ui.LegacyCustomCatalog, 375},
	} {
		tt, s := workspaceView(t, fmt.Sprintf(`{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","dataModel":{%s},"components":[{"id":"root","component":"Column","children":["range","span"]},{"id":"range","component":"RangeSlider","@catalogId":"%s",%s,"label":"Window","min":0,"max":10,"step":1,"unit":"s"},{"id":"span","component":"Text","text":{"@call":"formatString","args":{"value":"Span ${%s} ${%s}"}}}]}}`, tc.data, tc.catalog, tc.paths, tc.hi, tc.lo), tc.width)
		tt.Key(0, ui.KeyTab)
		tt.Key(0, ui.KeyRight)
		if !tt.HasText("Span 8 3") || !tt.HasText("3 – 8s") {
			t.Fatal(tt.Texts(), s.data)
		}
		knob := formBounds(t, tt, ui.RoleSlider, "Window maximum")
		track := formBounds(t, tt, ui.RoleGroup, "Window")
		if tc.width == 375 {
			tt.UsePointer(ui.PointerTouch, 1)
		}
		y := knob.Y + knob.H/2
		tt.Press(knob.X+knob.W/2, y)
		tt.Move(track.X+track.W/2, y)
		tt.Release(track.X+track.W/2, y)
		if !tt.HasText("Span 5 3") {
			t.Fatal(tt.Texts(), s.data)
		}
	}
}

func TestFormCombobox(t *testing.T) {
	for _, custom := range []bool{false, true} {
		tt, s := workspaceView(t, fmt.Sprintf(`{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Combobox","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","label":"Mode","allowCustom":%t,"options":["Alpha",{"label":"Beta","value":2}],"value":{"@path":"/v"}}],"dataModel":{"v":""}}}`, custom), 375)
		tt.Key(0, ui.KeyTab)
		tt.Type("et")
		if !tt.HasText("Beta") || tt.HasText("Alpha") {
			t.Fatal(tt.Texts())
		}
		if custom {
			tt.Type("c")
			if s.data["v"] != "etc" {
				t.Fatal(s.data)
			}
		} else {
			click(t, tt, "Beta")
			if s.data["v"] != float64(2) {
				t.Fatal(s.data)
			}
		}
	}
}

func TestFormTokens(t *testing.T) {
	tt, s := workspaceView(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"TokenField","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","label":"Tags","suggestions":["two"],"value":{"@path":"/v"}}],"dataModel":{"v":["one"]}}}`, 760)
	tt.Key(0, ui.KeyTab)
	tt.Type("new")
	tt.Key(0, ui.KeyEnter)
	if !slices.Equal(list(s.data["v"]), []any{"one", "new"}) {
		t.Fatal(tt.Texts(), s.data)
	}
	tt.Key(0, ui.KeyBackspace)
	if !slices.Equal(list(s.data["v"]), []any{"one"}) {
		t.Fatal(s.data)
	}
}

func TestFormCalendar(t *testing.T) {
	tt, s := workspaceView(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Calendar","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","label":"Day","minDate":"2026-10-10","maxDate":"2026-10-20","value":{"@path":"/day"}}],"dataModel":{"day":"2026-10-15"}}}`, 375)
	tt.UsePointer(ui.PointerTouch, 1)
	for _, tc := range []struct{ day, want int }{{17, 17}, {25, 20}, {4, 10}} {
		click(t, tt, fmt.Sprintf("October %d, 2026", tc.day))
		if s.data["day"] != fmt.Sprintf("2026-10-%02d", tc.want) {
			t.Fatal(s.data)
		}
	}
}

func TestFormNumbers(t *testing.T) {
	for _, tc := range []struct {
		value, props string
		want         any
	}{
		{"2", `"step":0.25,"max":3`, 2.25},
		{`"9007199254740993.09"`, `"decimal":true,"precision":2`, "9007199254740993.10"},
		{`"0.10"`, `"step":0.2,"precision":2`, "0.30"},
		{`"1.10"`, `"step":1,"min":0.05`, "2.10"},
		{`"1.10"`, `"decimal":true`, "2.10"},
	} {
		tt, s := workspaceView(t, fmt.Sprintf(`{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"NumberInput","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","label":"Length","unit":"cm",%s,"value":{"@path":"/v"}}],"dataModel":{"v":%s}}}`, tc.props, tc.value), 375)
		tt.Key(0, ui.KeyTab)
		tt.Key(0, ui.KeyUp)
		if s.data["v"] != tc.want || !tt.HasText("cm") {
			t.Fatal(tt.Texts(), s.data, tc.want)
		}
	}
}

func TestFormRating(t *testing.T) {
	for _, ro := range []bool{false, true} {
		tt, s := workspaceView(t, fmt.Sprintf(`{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Rating","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","label":"Stars","readOnly":%t,"value":{"@path":"/v"}}],"dataModel":{"v":1}}}`, ro), 760)
		box := formBounds(t, tt, ui.RoleSlider, "Stars")
		tt.ClickAt(box.X+46, box.Y+box.H/2)
		want := 3.
		if ro {
			want = 1
		}
		if s.data["v"] != want {
			t.Fatal(s.data, box)
		}
	}
}

func TestFormColors(t *testing.T) {
	for _, inline := range []bool{true, false} {
		tt, s := workspaceView(t, fmt.Sprintf(`{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"ColorPicker","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","label":"Tint","inline":%t,"value":{"@path":"/v"}}],"dataModel":{"v":"#2563EB"}}}`, inline), 375)
		if !inline {
			b := formBounds(t, tt, ui.RoleColorWell, "Tint")
			tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
		}
		click(t, tt, "Green")
		if s.data["v"] != "#22C55E" {
			t.Fatal(tt.Texts(), s.data)
		}
		hex := formBounds(t, tt, ui.RoleTextField, "Hex")
		tt.ClickAt(hex.X+hex.W/2, hex.Y+hex.H/2)
		tt.Command("selectAll")
		tt.Type("#abcd0180")
		if s.data["v"] != "#ABCD0180" {
			t.Fatal(s.data)
		}
		tt.Key(0, ui.KeyEscape)
	}
}

func TestFormToggleGroup(t *testing.T) {
	tt, s := workspaceView(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Column","children":["c1","c2"]},{"id":"c1","component":"ToggleGroup","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","options":[{"label":"One","value":1},{"label":"Two","value":2,"icon":"file"}],"value":{"@path":"/mode"}},{"id":"c2","component":"ToggleGroup","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","multiple":true,"options":["A","B"],"value":{"@path":"/flags"}}],"dataModel":{"mode":1,"flags":["A"]}}}`, 375)
	tt.UsePointer(ui.PointerTouch, 1)
	click(t, tt, "Two")
	click(t, tt, "B")
	if s.data["mode"] != float64(2) || !slices.Equal(list(s.data["flags"]), []any{"A", "B"}) {
		t.Fatal(s.data)
	}
	click(t, tt, "A")
	if !slices.Equal(list(s.data["flags"]), []any{"B"}) {
		t.Fatal(s.data)
	}
}

func TestFormEditors(t *testing.T) {
	for _, tc := range []struct {
		kind, extra, name string
		width             int
	}{
		{"Code", `"language":"go","code":{"@path":"/v"}`, "", 375},
		{"Diff", `"before":"old","mode":"split","after":{"@path":"/v"}`, "New text", 760},
	} {
		tt, s := workspaceView(t, fmt.Sprintf(`{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","dataModel":{"v":"draft","edits":0},"components":[{"id":"root","component":"Column","children":["editor","btn"]},{"id":"editor","component":"%s","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","editable":true,%s,"action":{"event":{"name":"edited"}}},{"id":"btn","component":"Button","child":"txt","action":{"event":{"name":"restore"}}},{"id":"txt","component":"Text","text":"Restore"}]}}`, tc.kind, tc.extra), tc.width)
		b := formBounds(t, tt, ui.RoleTextField, tc.name)
		tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
		tt.Type("X")
		tt.Type("Y")
		if s.data["v"] != "draftXY" || s.data["edits"] != float64(2) {
			t.Fatal(tc.kind, s.data, b)
		}
		tt.Command("undo")
		if s.data["v"] == "draftXY" {
			t.Fatal(tc.kind, "lost undo history")
		}
		tt.Command("redo")
		if s.data["v"] != "draftXY" {
			t.Fatal(tc.kind, "lost redo history")
		}
		click(t, tt, "Restore")
		if s.data["v"] != "draft" || s.widgets["root/0"].text != "draft" {
			t.Fatal(tc.kind, s.data)
		}
		tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
		tt.Type("Z")
		if s.data["v"] != "draftZ" {
			t.Fatal(tc.kind, s.data)
		}
	}
}
