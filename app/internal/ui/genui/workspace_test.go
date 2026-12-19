package genui

import (
	"bytes"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func workspaceView(t *testing.T, raw string, width int) (*ui.Tester, *State) {
	t.Helper()
	o := Options{Item: fixture(t, raw)}
	s := &State{}
	tt := ui.NewTester(func(c *ui.Context) { View(c, s, o) }, width, 700)
	tt.SetDark(width == 375)
	tt.Advance(time.Second)
	t.Cleanup(func() {
		tt.ClickAt(3, 650)
		tt.Advance(2 * time.Second)
		if tt.FramePending() {
			t.Error("workspace still animating")
		}
	})
	return tt, s
}

func TestWorkspaceSplit(t *testing.T) {
	for _, tc := range []struct {
		width int
		dir   string
		side  bool
	}{{760, "row", true}, {375, "row", false}, {760, "col", false}} {
		tt, s := workspaceView(t, `{"root":{"type":"Split","props":{"ratio":0.4,"dir":"`+tc.dir+`","height":240,"minA":80,"minB":100},"children":[{"type":"Text","props":{"text":"Contents"}},{"type":"Text","props":{"text":"Details"}}]}}`, tc.width)
		a, ok := tt.Find("Contents")
		b, found := tt.Find("Details")
		if !ok || !found || a.W <= 0 || b.W <= 0 || a.X < 0 || b.X+b.W > float32(tc.width) || tc.side && (a.X+a.W > b.X || a.Y != b.Y) || !tc.side && a.Y+a.H > b.Y {
			t.Fatal(tc, a, b)
		}
		if tc.side {
			tt.Key(0, ui.KeyTab)
			tt.Key(0, ui.KeyRight)
			moved, _ := tt.Find("Details")
			if moved.X <= b.X || s.widgets["root"].percent <= 40 {
				t.Fatal(b, moved, s.widgets["root"].percent)
			}
			sep, ok := tt.AccessByRole(ui.RoleSplitter, "")
			if !ok {
				t.Fatal("missing split separator")
			}
			sx, sy := sep.Bounds.X+sep.Bounds.W/2, sep.Bounds.Y+sep.Bounds.H/2
			tt.Press(sx, sy)
			tt.Move(sx+40, sy)
			tt.Release(sx+40, sy)
			tt.Frame()
			if dragged, _ := tt.Find("Details"); dragged.X <= moved.X {
				t.Fatal("divider drag did not persist", moved, dragged)
			}
		}
	}
}

func TestWorkspaceTree(t *testing.T) {
	tt, s := workspaceView(t, `{"data":{"id":"docs","picked":""},"root":{"type":"Stack","children":[
 {"type":"Tree","props":{"searchable":true,"path":"/id","items":[{"id":"docs","label":"Docs","open":true,"children":[{"id":"guide","label":"Guide","subtitle":"Read first","icon":"file","badge":"Draft"},{"id":"ref","label":"Reference"}]}]},"action":{"type":"set","path":"/picked","value":{"@":"@item/label"}}},
 {"type":"Text","props":{"text":"Selected {{/id}}"}}]}}`, 375)
	if !tt.HasText("Read first") || !tt.HasText("Draft") {
		t.Fatal(tt.Texts())
	}
	if info, ok := tt.AccessByRole(ui.RoleTreeItem, "Docs"); !ok || !info.Selected || !info.Expanded {
		t.Fatal(info)
	}
	click(t, tt, "Guide")
	if !tt.HasText("Selected guide") || s.doc.Data["picked"] != "Guide" {
		t.Fatal(tt.Texts(), s.doc.Data)
	}
	tt.Key(0, ui.KeyLeft)
	tt.Key(0, ui.KeyLeft)
	if tt.HasText("Guide") {
		t.Fatal("collapse", tt.Texts())
	}
	tt.Key(0, ui.KeyRight)
	if !tt.HasText("Guide") {
		t.Fatal("expand", tt.Texts())
	}
	tt.Key(0, ui.KeyLeft)
	tt.ClickAt(48, 28)
	tt.Type("guide")
	if !tt.HasText("Docs") || !tt.HasText("Guide") || tt.HasText("Reference") {
		t.Fatal("filter", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if tt.HasText("Guide") {
		t.Fatal("search changed expansion")
	}
}

func TestWorkspaceAccordion(t *testing.T) {
	tt, s := workspaceView(t, `{"data":{"section":"a"},"root":{"type":"Accordion","props":{"path":"/section","items":[{"title":"First","id":"a"},{"title":"Second","id":"b"}]},"children":[{"type":"Text","props":{"text":"Alpha"}},{"type":"Text","props":{"text":"Beta"}}]}}`, 375)
	if !tt.HasText("Alpha") || tt.HasText("Beta") {
		t.Fatal(tt.Texts())
	}
	click(t, tt, "Second")
	tt.Advance(time.Second)
	if tt.HasText("Alpha") || !tt.HasText("Beta") || s.doc.Data["section"] != "b" {
		t.Fatal(tt.Texts(), s.doc.Data)
	}
	click(t, tt, "Second")
	tt.Advance(time.Second)
	if tt.HasText("Beta") || s.doc.Data["section"] != nil {
		t.Fatal(tt.Texts(), s.doc.Data)
	}
	multi, state := workspaceView(t, `{"data":{"open":[]},"root":{"type":"Accordion","props":{"path":"/open","multiple":true,"items":[{"title":"One","text":"Red"},{"title":"Two","text":"Blue"}]}}}`, 760)
	click(t, multi, "One")
	multi.Advance(time.Second)
	click(t, multi, "Two")
	multi.Advance(time.Second)
	if !multi.HasText("Red") || !multi.HasText("Blue") || len(list(state.doc.Data["open"])) != 2 {
		t.Fatal(multi.Texts(), state.doc.Data)
	}
}

func TestWorkspaceAccordionVisibleChildren(t *testing.T) {
	tt, _ := workspaceView(t, `{"root":{"type":"Accordion","props":{"items":[{"title":"Hidden"},{"title":"Visible"}]},"children":[{"type":"Text","visible":false,"props":{"text":"Skipped"}},{"type":"Text","props":{"text":"Shown"}}]}}`, 375)
	click(t, tt, "Visible")
	tt.Advance(time.Second)
	if !tt.HasText("Shown") || tt.HasText("Skipped") {
		t.Fatal(tt.Texts())
	}
}

func TestWorkspaceBreadcrumbs(t *testing.T) {
	tt, s := workspaceView(t, `{"data":{"current":null,"clicked":""},"root":{"type":"Breadcrumbs","props":{"path":"/current","items":["Root",{"label":"Guides","value":"docs"},"Intro"]},"action":{"type":"set","path":"/clicked","value":"{{@index}} {{@item/label}}"}}}`, 375)
	click(t, tt, "Guides")
	if s.doc.Data["current"] != "docs" || s.doc.Data["clicked"] != "1 Guides" {
		t.Fatal(s.doc.Data)
	}
	click(t, tt, "Root")
	if str(s.doc.Data["current"]) != "0" {
		t.Fatal(s.doc.Data)
	}
}

func TestWorkspacePopover(t *testing.T) {
	tt, s := workspaceView(t, `{"data":{"show":false},"root":{"type":"Popover","props":{"trigger":"More","path":"/show","icon":"info"},"children":[{"type":"Text","props":{"text":"Help contents"}}]}}`, 375)
	for _, dismiss := range []func(){func() { tt.Key(0, ui.KeyEscape) }, func() { tt.ClickAt(20, 500) }} {
		click(t, tt, "More")
		tt.Advance(time.Second)
		if !tt.HasText("Help contents") || s.doc.Data["show"] != true {
			t.Fatal(tt.Texts(), s.doc.Data)
		}
		dismiss()
		tt.Advance(time.Second)
		if tt.HasText("Help contents") || s.doc.Data["show"] != false {
			t.Fatal(tt.Texts(), s.doc.Data)
		}
	}
}

func TestWorkspaceTable(t *testing.T) {
	for _, width := range []int{760, 375} {
		tt, s := workspaceView(t, `{"data":{"selected":0,"rows":[{"name":"North","size":12,"share":0.3,"status":"Ready","done":60,"points":[1,3,2],"site":{"text":"Docs","url":"https://example.org"}},{"name":"South","size":4,"share":0.2,"status":"Draft","done":30,"points":[3,1,3]}]},"root":{"type":"Stack","children":[
  {"type":"Table","props":{"path":"/selected","compact":true,"sortable":true,"searchable":true,"columns":[{"key":"name","label":"Name"},{"key":"size","type":"number","unit":"kg","precision":1,"label":"Size"},{"key":"share","type":"percent"},{"key":"status","type":"badge","tone":"success"},{"key":"done","type":"progress"},{"key":"points","type":"sparkline"},{"key":"site","type":"link"}],"rows":{"@":"/rows"}}},
  {"type":"Text","props":{"text":"Area {{at(/rows,/selected,'name')}}"}}]}}`, width)
		if !tt.HasText("12.0kg") || !tt.HasText("30%") || !tt.HasText("Ready") || !tt.HasText("60") || !tt.HasText("Docs") {
			t.Fatal(tt.Texts())
		}
		row, _ := tt.Find("North")
		if width == 375 {
			tt.Scroll(row.X, row.Y+row.H/2, 1000, 0)
		}
		click(t, tt, "Docs")
		if urls := tt.OpenedURLs(); len(urls) != 1 || urls[0] != "https://example.org" {
			t.Fatal(urls)
		}
		if width == 375 {
			tt.Scroll(row.X, row.Y+row.H/2, -1000, 0)
		}
		click(t, tt, "South")
		if !tt.HasText("Area South") {
			t.Fatal("click", tt.Texts(), s.doc.Data)
		}
		tt.Key(0, ui.KeyUp)
		if !tt.HasText("Area North") {
			t.Fatal("key", tt.Texts(), s.doc.Data)
		}
		click(t, tt, "Size")
		a, _ := tt.Find("North")
		b, _ := tt.Find("South")
		if a.Y <= b.Y {
			t.Fatal(a, b)
		}
		tt.ClickAt(50, 28)
		tt.Type("south")
		if _, found := tt.Find("North"); found {
			t.Fatal(tt.Texts())
		}
		click(t, tt, "South")
		if !tt.HasText("Area South") {
			t.Fatal("source index", tt.Texts(), s.doc.Data)
		}
	}
}

func TestWorkspaceSparkline(t *testing.T) {
	tt, s := workspaceView(t, `{"data":{"points":[1,3,2]},"root":{"type":"Table","props":{"columns":[{"key":"trend","type":"sparkline"}],"rows":[{"trend":{"@":"/points"}}]}}}`, 375)
	before := pngBytes(t, tt)
	if err := s.edit.SetData("/points", []any{3, 1, 3}); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(time.Second)
	if bytes.Equal(before, pngBytes(t, tt)) {
		t.Fatal("sparkline pixels did not change")
	}
}

func TestWorkspaceMediaList(t *testing.T) {
	tt, s := workspaceView(t, `{"data":{"pick":null,"done":false},"root":{"type":"Stack","children":[{"type":"MediaList","props":{"path":"/pick","itemKey":"id","items":[{"id":"a","title":"Alpha","actionLabel":"Run","action":{"type":"toggle","path":"/done"}},{"id":"b","title":"Beta"}]}},{"type":"Table","props":{"path":"/pick","rowKey":"id","columns":["task"],"rows":[{"id":"a","task":"Write"},{"id":"b","task":"Review"}]}}]}}`, 375)
	b, _ := tt.Find("Beta")
	tt.FingerDown(b.X+b.W/2, b.Y+b.H/2)
	tt.FingerUp(b.X+b.W/2, b.Y+b.H/2)
	tt.Advance(time.Second)
	if s.doc.Data["pick"] != "b" || s.widgets["root/1"].index != 1 {
		t.Fatal(s.doc.Data)
	}
	click(t, tt, "Write")
	if s.doc.Data["pick"] != "a" {
		t.Fatal(s.doc.Data)
	}
	click(t, tt, "Run")
	if s.doc.Data["done"] != true {
		t.Fatal(s.doc.Data)
	}
}
