package surface

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/a2ui"
)

// Exercise the same six pages together. Rendering each widget as a root
// misses nested Button labels, tab clipping and cross-page bindings.
func TestGalleryPages(t *testing.T) {
	raw, err := os.ReadFile("testdata/gallery.json")
	if err != nil {
		t.Fatal(err)
	}
	item := fixture(t, string(raw))
	kinds := map[any]bool{}
	for _, comp := range item.Components() {
		kinds[comp["component"]] = true
	}
	if len(kinds) != 57 {
		t.Fatalf("gallery has %d component types", len(kinds))
	}
	for _, width := range []int{375, 760, 768, 1024, 1440} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/dark=%v", width, dark), func(t *testing.T) {
				var state State
				palette, _ := theme.Build(dark)
				tt := ui.NewTester(func(c *ui.Context) {
					c.SetTheme(palette)
					c.DisableAnimations()
					ui.Column(c).Fill().Background(palette.Background).Children(func() {
						View(c, &state, Options{Item: item, OnOpenStage: func() {}, ImageSource: func(string) ui.ImageSource { return nil }})
					})
				}, width, 1600)
				tt.SetLocale("zh-Hans")
				if width == 375 {
					tt.UsePointer(ui.PointerTouch, 1)
				}
				tt.Advance(time.Second)
				for _, label := range []string{"基础与媒体", "布局与浮层", "指标与图表", "数据与记录", "代码与绘图", "高级输入"} {
					b, ok := tt.Find(label)
					if !ok || b.X < 0 || b.X+b.W > float32(width)+1 || b.Y+b.H > 530 {
						t.Fatalf("unreachable tab %q %+v", label, b)
					}
				}
				if !tt.HasText("10") || !tt.HasText("30") || !tt.HasText("2026/12/22") {
					t.Fatal(tt.Texts())
				}
				click(t, tt, "打开预览")
				if !tt.HasText("昵称：Pico · 亮度：65%") {
					t.Fatal(tt.Texts())
				}
				click(t, tt, "×")
				click(t, tt, "布局与浮层")
				click(t, tt, "设计说明")
				click(t, tt, "展开折叠区")
				if !tt.HasText("组件按用途分为六组。") || !tt.HasText("这是折叠区内容。") {
					t.Fatal(tt.Texts())
				}
				click(t, tt, "打开气泡")
				if !tt.HasText("Popover · 一条临时提示") {
					t.Fatal(tt.Texts())
				}
				tt.Key(0, ui.KeyEscape)
				tt.Frame()
				click(t, tt, "指标与图表")
				if !tt.HasText("Chart · 七日访问量") || !tt.HasText("Sparkline · 七日趋势") {
					t.Fatal(tt.Texts())
				}
				click(t, tt, "数据与记录")
				if !tt.HasText("Table · 测试记录") || !tt.HasText("Comparison · 方案对比") {
					t.Fatal(tt.Texts())
				}
				click(t, tt, "代码与绘图")
				if !tt.HasText("Diff · 亮度变化") || !tt.HasText("Graphic · 原生图元") {
					t.Fatal(tt.Texts())
				}
				click(t, tt, "高级输入")
				if !tt.HasText("亮度数值") {
					t.Fatal(tt.Texts())
				}
				click(t, tt, "+")
				if !tt.HasText("亮度 66% · 数量 2 · 强调色 #2563eb") {
					t.Fatal(tt.Texts())
				}
				click(t, tt, "基础与媒体")
				click(t, tt, "打开预览")
				if !tt.HasText("昵称：Pico · 亮度：66%") {
					t.Fatal(tt.Texts())
				}
			})
		}
	}
}

func TestWrappedTabsKeyboard(t *testing.T) {
	item := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"wrap","components":[{"id":"root","component":"Tabs","tabs":[{"title":"First tab","child":"a"},{"title":"Second tab","child":"b"},{"title":"Third tab","child":"c"}]},{"id":"a","component":"Text","text":"Page A"},{"id":"b","component":"Text","text":"Page B"},{"id":"c","component":"Text","text":"Page C"}]}}`)
	var s State
	tt := ui.NewTester(func(c *ui.Context) { View(c, &s, Options{Item: item}) }, 280, 530)
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.HasText("Page B") {
		t.Fatal(tt.Texts())
	}
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	if !tt.HasText("Page C") {
		t.Fatal(tt.Texts())
	}
}

func TestOfficialFormActionScope(t *testing.T) {
	raw, err := os.ReadFile("../../../../pkg/a2ui/testdata/basic/advanced-form-validator.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct{ Messages []a2ui.Message }
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	item, err := a2ui.DecodeSurface(doc.Messages)
	if err != nil {
		t.Fatal(err)
	}
	var state State
	var sent []string
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, &state, Options{Item: &item, OnAction: func(a client.Action) { sent = append(sent, a.Name) }})
	}, 760, 1300)
	tt.Frame()
	click(t, tt, "Submit Registration")
	if len(sent) > 0 {
		t.Fatal("invalid submit")
	}
	state.write("/formData/agree", true)
	state.write("/formData/email", "demo@example.org")
	state.write("/formData/zip", "12345")
	tt.Frame()
	click(t, tt, "Submit Registration")
	if len(sent) != 1 || sent[0] != "register" {
		t.Fatal(sent, tt.Texts())
	}
}

func TestBoundGraphicsRefresh(t *testing.T) {
	item := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"draw","components":[{"id":"root","component":"Column","children":["svg","graphic"]},{"id":"svg","component":"SVG","@catalogId":"`+a2ui.CustomCatalog+`","source":{"@path":"/source"}},{"id":"graphic","component":"Graphic","@catalogId":"`+a2ui.CustomCatalog+`","elements":{"@path":"/shapes"},"viewBox":{"@path":"/bounds"}}],"dataModel":{"source":"<svg viewBox='0 0 20 10'><circle r='2'/></svg>","bounds":"0 0 20 10","shapes":[{"tag":"circle","r":2}]}}}`)
	var s State
	tt := ui.NewTester(func(c *ui.Context) { View(c, &s, Options{Item: item}) }, 375, 700)
	tt.Frame()
	a, b := s.widgets["root/0"], s.widgets["root/1"]
	first, second := a.svg, b.svg
	s.write("/source", "<svg viewBox='0 0 20 10'><circle r='4'/></svg>")
	s.write("/shapes/0/r", float64(5))
	tt.Frame()
	if a.svg == nil || a.svg == first || b.svg == nil || b.svg == second {
		t.Fatal("stale drawing")
	}
	s.write("/bounds", "0 0 40 10")
	tt.Frame()
	if b.ratio != 4 {
		t.Fatal(b.ratio)
	}
}

func TestInlineFormatting(t *testing.T) {
	if inlineFormatting("user_id_1") || !inlineFormatting("[OK] **ready** > 2") || inlineFormatting("[link](https://example.org)") {
		t.Fatal("incorrect inline formatting")
	}
}

func TestColumnKeepsDeclaredOrderOnDesktop(t *testing.T) {
	raw, err := os.ReadFile("testdata/gallery.json")
	if err != nil {
		t.Fatal(err)
	}
	item := fixture(t, string(raw))
	var s State
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, &s, Options{Item: item, ImageSource: func(string) ui.ImageSource { return nil }})
	}, 1024, 1500)
	tt.Advance(time.Second)
	assertBelow := func(first, second string) {
		t.Helper()
		a, ok := tt.Find(first)
		b, found := tt.Find(second)
		if !ok || !found || a.Y+a.H > b.Y {
			t.Fatalf("%q %+v should precede %q %+v", first, a, second, b)
		}
	}
	click(t, tt, "指标与图表")
	assertBelow("Metric · 亮度", "Gauge · 仪表")
	click(t, tt, "高级输入")
	assertBelow("日历", "亮度数值")
}

func TestUncheckedActionIndependentOfInvalidField(t *testing.T) {
	item := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"reset","components":[
 {"id":"root","component":"Column","children":["field","cancel"]},
 {"id":"field","component":"TextField","label":"Email","value":{"@path":"/email"},"@checks":[{"condition":{"@call":"required","args":{"value":{"@path":"/email"}}},"message":"Required"}]},
 {"id":"cancel","component":"Button","child":"caption","action":{"event":{"name":"cancel"}}},
 {"id":"caption","component":"Text","text":"Cancel"}]}}`)
	var s State
	var name string
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, &s, Options{Item: item, OnAction: func(a client.Action) { name = a.Name }})
	}, 375, 530)
	tt.Frame()
	click(t, tt, "Cancel")
	if name != "cancel" {
		t.Fatal("unrelated field blocked cancel")
	}
}
