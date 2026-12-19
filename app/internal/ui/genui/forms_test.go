package genui

import (
	"fmt"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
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
		data, paths, lo, hi string
		width               int
	}{
		{`"r":{"min":2,"max":8}`, `"path":"/r"`, "/r/min", "/r/max", 375},
		{`"r":[2,8]`, `"path":"/r"`, "/r/0", "/r/1", 760},
		{`"a":2,"b":8`, `"minPath":"/a","maxPath":"/b"`, "/a", "/b", 375},
	} {
		tt, s := workspaceView(t, fmt.Sprintf(`{"data":{%s},"root":{"type":"Stack","children":[{"type":"RangeSlider","props":{%s,"label":"Window","min":0,"max":10,"step":1,"unit":"s"}},{"type":"Text","props":{"text":"Span {{%s - %s}}"}}]}}`, tc.data, tc.paths, tc.hi, tc.lo), tc.width)
		tt.Key(0, ui.KeyTab)
		tt.Key(0, ui.KeyRight)
		if !tt.HasText("Span 5") || !tt.HasText("3 – 8s") {
			t.Fatal(tt.Texts(), s.doc.Data)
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
		if !tt.HasText("Span 2") {
			t.Fatal(tt.Texts(), s.doc.Data)
		}
	}
}

func TestFormCombobox(t *testing.T) {
	for _, custom := range []bool{false, true} {
		tt, s := workspaceView(t, fmt.Sprintf(`{"data":{"v":""},"root":{"type":"Combobox","props":{"label":"Mode","path":"/v","allowCustom":%t,"options":["Alpha",{"label":"Beta","value":2}]}}}`, custom), 375)
		tt.Key(0, ui.KeyTab)
		tt.Type("et")
		if !tt.HasText("Beta") || tt.HasText("Alpha") {
			t.Fatal(tt.Texts())
		}
		if custom {
			tt.Type("c")
			if s.doc.Data["v"] != "etc" {
				t.Fatal(s.doc.Data)
			}
		} else {
			click(t, tt, "Beta")
			if s.doc.Data["v"] != float64(2) {
				t.Fatal(s.doc.Data)
			}
		}
	}
}

func TestFormTokens(t *testing.T) {
	tt, s := workspaceView(t, `{"data":{"v":["one"]},"root":{"type":"TokenField","props":{"label":"Tags","path":"/v","suggestions":["two"]}}}`, 760)
	tt.Key(0, ui.KeyTab)
	tt.Type("new")
	tt.Key(0, ui.KeyEnter)
	if !slices.Equal(list(s.doc.Data["v"]), []any{"one", "new"}) {
		t.Fatal(tt.Texts(), s.doc.Data)
	}
	tt.Key(0, ui.KeyBackspace)
	if !slices.Equal(list(s.doc.Data["v"]), []any{"one"}) {
		t.Fatal(s.doc.Data)
	}
}

func TestFormCalendar(t *testing.T) {
	tt, s := workspaceView(t, `{"data":{"day":"2026-10-15"},"root":{"type":"Calendar","props":{"path":"/day","label":"Day","minDate":"2026-10-10","maxDate":"2026-10-20"}}}`, 375)
	tt.UsePointer(ui.PointerTouch, 1)
	for _, tc := range []struct{ day, want int }{{17, 17}, {25, 20}, {4, 10}} {
		click(t, tt, fmt.Sprintf("October %d, 2026", tc.day))
		if s.doc.Data["day"] != fmt.Sprintf("2026-10-%02d", tc.want) {
			t.Fatal(s.doc.Data)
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
		tt, s := workspaceView(t, fmt.Sprintf(`{"data":{"v":%s},"root":{"type":"NumberInput","props":{"path":"/v","label":"Length","unit":"cm",%s}}}`, tc.value, tc.props), 375)
		tt.Key(0, ui.KeyTab)
		tt.Key(0, ui.KeyUp)
		if s.doc.Data["v"] != tc.want || !tt.HasText("cm") {
			t.Fatal(tt.Texts(), s.doc.Data, tc.want)
		}
	}
}

func TestFormRating(t *testing.T) {
	for _, ro := range []bool{false, true} {
		tt, s := workspaceView(t, fmt.Sprintf(`{"data":{"v":1},"root":{"type":"Rating","props":{"label":"Stars","path":"/v","readOnly":%t}}}`, ro), 760)
		box := formBounds(t, tt, ui.RoleSlider, "Stars")
		tt.ClickAt(box.X+46, box.Y+box.H/2)
		want := 3.
		if ro {
			want = 1
		}
		if s.doc.Data["v"] != want {
			t.Fatal(s.doc.Data, box)
		}
	}
}

func TestFormColors(t *testing.T) {
	for _, inline := range []bool{true, false} {
		tt, s := workspaceView(t, fmt.Sprintf(`{"data":{"v":"#2563EB"},"root":{"type":"ColorPicker","props":{"label":"Tint","path":"/v","inline":%t}}}`, inline), 375)
		if !inline {
			b := formBounds(t, tt, ui.RoleColorWell, "Tint")
			tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
		}
		click(t, tt, "Green")
		if s.doc.Data["v"] != "#22C55E" {
			t.Fatal(tt.Texts(), s.doc.Data)
		}
		hex := formBounds(t, tt, ui.RoleTextField, "Hex")
		tt.ClickAt(hex.X+hex.W/2, hex.Y+hex.H/2)
		tt.Command("selectAll")
		tt.Type("#abcd0180")
		if s.doc.Data["v"] != "#ABCD0180" {
			t.Fatal(s.doc.Data)
		}
		tt.Key(0, ui.KeyEscape)
	}
}

func TestFormToggleGroup(t *testing.T) {
	tt, s := workspaceView(t, `{"data":{"mode":1,"flags":["A"]},"root":{"type":"Stack","children":[{"type":"ToggleGroup","props":{"path":"/mode","options":[{"label":"One","value":1},{"label":"Two","value":2,"icon":"file"}]}},{"type":"ToggleGroup","props":{"path":"/flags","multiple":true,"options":["A","B"]}}]}}`, 375)
	tt.UsePointer(ui.PointerTouch, 1)
	click(t, tt, "Two")
	click(t, tt, "B")
	if s.doc.Data["mode"] != float64(2) || !slices.Equal(list(s.doc.Data["flags"]), []any{"A", "B"}) {
		t.Fatal(s.doc.Data)
	}
	click(t, tt, "A")
	if !slices.Equal(list(s.doc.Data["flags"]), []any{"B"}) {
		t.Fatal(s.doc.Data)
	}
}

func TestFormEditors(t *testing.T) {
	for _, tc := range []struct {
		kind, extra, name string
		width             int
	}{
		{"Code", `"language":"go"`, "", 375},
		{"Diff", `"before":"old","mode":"split"`, "New text", 760},
	} {
		tt, s := workspaceView(t, fmt.Sprintf(`{"data":{"v":"draft","edits":0},"root":{"type":"Stack","children":[{"type":"%s","props":{"editable":true,"path":"/v",%s},"action":{"type":"inc","path":"/edits"}},{"type":"Button","props":{"text":"Restore"},"action":{"type":"reset","path":"/v"}}]}}`, tc.kind, tc.extra), tc.width)
		b := formBounds(t, tt, ui.RoleTextField, tc.name)
		tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
		tt.Type("X")
		tt.Type("Y")
		if s.doc.Data["v"] != "draftXY" || s.doc.Data["edits"] != float64(2) {
			t.Fatal(tc.kind, s.doc.Data, b)
		}
		tt.Command("undo")
		if s.doc.Data["v"] == "draftXY" {
			t.Fatal(tc.kind, "lost undo history")
		}
		tt.Command("redo")
		if s.doc.Data["v"] != "draftXY" {
			t.Fatal(tc.kind, "lost redo history")
		}
		click(t, tt, "Restore")
		if s.doc.Data["v"] != "draft" || s.widgets["root/0"].text != "draft" {
			t.Fatal(tc.kind, s.doc.Data)
		}
		tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
		tt.Type("Z")
		if s.doc.Data["v"] != "draftZ" {
			t.Fatal(tc.kind, s.doc.Data)
		}
	}
}
