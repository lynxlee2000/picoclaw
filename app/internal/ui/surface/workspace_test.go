package surface

import (
	"bytes"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/app/internal/client"

	"github.com/egoist/mygo/ui"
)

func workspaceView(t *testing.T, raw string, width int) (*ui.Tester, *State) {
	t.Helper()
	o := Options{Item: fixture(t, raw)}
	s := &State{}
	o.OnAction = func(a client.Action) {
		switch a.Name {
		case "picked":
			s.data["picked"] = a.Context["label"]
		case "clicked":
			s.data["clicked"] = str(a.Context["index"]) + " " + str(a.Context["label"])
		case "edited":
			s.data["edits"] = num(s.data["edits"], 0) + 1
		case "restore":
			s.data["v"] = "draft"
			s.widgets = map[string]*widget{}
		case "done":
			s.data["done"] = true
		}
	}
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
		tt, s := workspaceView(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Split","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","ratio":0.4,"orientation":"`+tc.dir+`","height":240,"minA":80,"minB":100,"children":["c1","c2"]},{"id":"c1","component":"Text","text":"Contents"},{"id":"c2","component":"Text","text":"Details"}],"dataModel":{}}}`, tc.width)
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
	tt, s := workspaceView(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Column","children":["c1","c2"]},{"id":"c1","component":"Tree","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","searchable":true,"items":[{"id":"docs","label":"Docs","open":true,"children":[{"id":"guide","label":"Guide","subtitle":"Read first","icon":"file","badge":"Draft"},{"id":"ref","label":"Reference"}]}],"value":{"@path":"/id"},"action":{"event":{"name":"picked","context":{"label":{"@path":"label"}}}}},{"id":"c2","component":"Text","text":{"@call":"formatString","args":{"value":"Selected ${/id}"}}}],"dataModel":{"id":"docs","picked":""}}}`, 375)
	if !tt.HasText("Read first") || !tt.HasText("Draft") {
		t.Fatal(tt.Texts())
	}
	if info, ok := tt.AccessByRole(ui.RoleTreeItem, "Docs"); !ok || !info.Selected || !info.Expanded {
		t.Fatal(info)
	}
	click(t, tt, "Guide")
	if !tt.HasText("Selected guide") || s.data["picked"] != "Guide" {
		t.Fatal(tt.Texts(), s.data)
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
	tt, s := workspaceView(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Accordion","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","items":[{"title":"First","id":"a"},{"title":"Second","id":"b"}],"value":{"@path":"/section"},"children":["c1","c2"]},{"id":"c1","component":"Text","text":"Alpha"},{"id":"c2","component":"Text","text":"Beta"}],"dataModel":{"section":"a"}}}`, 375)
	if !tt.HasText("Alpha") || tt.HasText("Beta") {
		t.Fatal(tt.Texts())
	}
	click(t, tt, "Second")
	tt.Advance(time.Second)
	if tt.HasText("Alpha") || !tt.HasText("Beta") || s.data["section"] != "b" {
		t.Fatal(tt.Texts(), s.data)
	}
	click(t, tt, "Second")
	tt.Advance(time.Second)
	if tt.HasText("Beta") || s.data["section"] != nil {
		t.Fatal(tt.Texts(), s.data)
	}
	multi, state := workspaceView(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Accordion","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","multiple":true,"children":["one","two"],"items":[{"title":"One","text":"Red"},{"title":"Two","text":"Blue"}],"value":{"@path":"/open"}},{"id":"one","component":"Text","text":"Red"},{"id":"two","component":"Text","text":"Blue"}],"dataModel":{"open":[]}}}`, 760)
	click(t, multi, "One")
	multi.Advance(time.Second)
	click(t, multi, "Two")
	multi.Advance(time.Second)
	if !multi.HasText("Red") || !multi.HasText("Blue") || len(list(state.data["open"])) != 2 {
		t.Fatal(multi.Texts(), state.data)
	}
}

func TestWorkspaceAccordionVisibleChildren(t *testing.T) {
	tt, _ := workspaceView(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Accordion","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","items":[{"title":"Hidden"},{"title":"Visible"}],"children":["c1","c2"]},{"id":"c1","component":"Text","text":"Skipped"},{"id":"c2","component":"Text","text":"Shown"}],"dataModel":{}}}`, 375)
	click(t, tt, "Visible")
	tt.Advance(time.Second)
	if !tt.HasText("Shown") || tt.HasText("Skipped") {
		t.Fatal(tt.Texts())
	}
}

func TestWorkspaceBreadcrumbs(t *testing.T) {
	tt, s := workspaceView(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Breadcrumbs","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","items":["Root",{"label":"Guides","value":"docs"},"Intro"],"value":{"@path":"/current"},"action":{"event":{"name":"clicked","context":{"label":{"@path":"label"},"index":{"@call":"@index","args":{}}}}}}],"dataModel":{"current":null,"clicked":""}}}`, 375)
	click(t, tt, "Guides")
	if s.data["current"] != "docs" || s.data["clicked"] != "1 Guides" {
		t.Fatal(s.data)
	}
	click(t, tt, "Root")
	if str(s.data["current"]) != "0" {
		t.Fatal(s.data)
	}
}

func TestWorkspacePopover(t *testing.T) {
	tt, s := workspaceView(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Popover","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","trigger":"More","icon":"info","value":{"@path":"/show"},"children":["c1"]},{"id":"c1","component":"Text","text":"Help contents"}],"dataModel":{"show":false}}}`, 375)
	for _, dismiss := range []func(){func() { tt.Key(0, ui.KeyEscape) }, func() { tt.ClickAt(20, 500) }} {
		click(t, tt, "More")
		tt.Advance(time.Second)
		if !tt.HasText("Help contents") || s.data["show"] != true {
			t.Fatal(tt.Texts(), s.data)
		}
		dismiss()
		tt.Advance(time.Second)
		if tt.HasText("Help contents") || s.data["show"] != false {
			t.Fatal(tt.Texts(), s.data)
		}
	}
}

func TestWorkspaceTable(t *testing.T) {
	for _, width := range []int{760, 375} {
		tt, s := workspaceView(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Column","children":["c1","c2"]},{"id":"c1","component":"Table","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","compact":true,"sortable":true,"searchable":true,"columns":[{"key":"name","label":"Name"},{"key":"size","type":"number","unit":"kg","precision":1,"label":"Size"},{"key":"share","type":"percent"},{"key":"status","type":"badge","tone":"success"},{"key":"done","type":"progress"},{"key":"points","type":"sparkline"},{"key":"site","type":"link"}],"rows":{"@path":"/rows"},"value":{"@path":"/selected"}},{"id":"c2","component":"Text","text":{"@call":"formatString","args":{"value":"Area ${/selected}"}}}],"dataModel":{"selected":0,"rows":[{"name":"North","size":12,"share":0.3,"status":"Ready","done":60,"points":[1,3,2],"site":{"text":"Docs","url":"https://example.org"}},{"name":"South","size":4,"share":0.2,"status":"Draft","done":30,"points":[3,1,3]}]}}}`, width)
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
		if !tt.HasText("Area 1") {
			t.Fatal("click", tt.Texts(), s.data)
		}
		tt.Key(0, ui.KeyUp)
		if !tt.HasText("Area 0") {
			t.Fatal("key", tt.Texts(), s.data)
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
		if !tt.HasText("Area 1") {
			t.Fatal("source index", tt.Texts(), s.data)
		}
	}
}

func TestWorkspaceSparkline(t *testing.T) {
	tt, s := workspaceView(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Table","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","columns":[{"key":"trend","type":"sparkline"}],"rows":[{"trend":{"@path":"/points"}}]}],"dataModel":{"points":[1,3,2]}}}`, 375)
	before := pngBytes(t, tt)
	if !s.write("/points", []any{3, 1, 3}) {
		t.Fatal("write failed")
	}
	tt.Frame()
	tt.Advance(time.Second)
	if bytes.Equal(before, pngBytes(t, tt)) {
		t.Fatal("sparkline pixels did not change")
	}
}

func TestWorkspaceMediaList(t *testing.T) {
	tt, s := workspaceView(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Column","children":["c1","c2"]},{"id":"c1","component":"MediaList","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","itemKey":"id","items":[{"id":"a","title":"Alpha","actionLabel":"Run","action":{"event":{"name":"done"}}},{"id":"b","title":"Beta"}],"value":{"@path":"/pick"}},{"id":"c2","component":"Table","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","rowKey":"id","columns":["task"],"rows":[{"id":"a","task":"Write"},{"id":"b","task":"Review"}],"value":{"@path":"/pick"}}],"dataModel":{"pick":null,"done":false}}}`, 375)
	b, _ := tt.Find("Beta")
	tt.FingerDown(b.X+b.W/2, b.Y+b.H/2)
	tt.FingerUp(b.X+b.W/2, b.Y+b.H/2)
	tt.Advance(time.Second)
	if s.data["pick"] != "b" || s.widgets["root/1"].index != 1 {
		t.Fatal(s.data)
	}
	click(t, tt, "Write")
	if s.data["pick"] != "a" {
		t.Fatal(s.data)
	}
	click(t, tt, "Run")
	if s.data["done"] != true {
		t.Fatal(s.data)
	}
}
