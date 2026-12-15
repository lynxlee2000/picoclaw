package main

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

func capture(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("PICOBOT_SNAPSHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestGallery(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h int
	}{
		{"desktop", 740, 780}, {"mobile", 390, 830}, {"small", 320, 780},
	} {
		t.Run(size.name, func(t *testing.T) {
			g, err := newGallery()
			if err != nil {
				t.Fatal(err)
			}
			tt := ui.NewTester(g.view, size.w, size.h)
			tt.SetLocale("zh-Hans")
			if size.name != "desktop" {
				tt.UsePointer(ui.PointerTouch, 1)
			}
			settle := func() { tt.Frame(); tt.Advance(time.Second); tt.Frame() }
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatalf("click %q: %v, %q", label, err, tt.Texts())
				}
				settle()
			}
			settle()
			capture(t, tt, "dinner-"+size.name)
			for _, label := range []string{"川音食堂", "旬味握寿司", "三文鱼双人餐", "¥268", "¥368"} {
				if !tt.HasText(label) {
					t.Fatalf("missing %q: %q", label, tt.Texts())
				}
			}
			click("经营周报")
			capture(t, tt, "report-"+size.name)
			click("订单来源")
			if !tt.HasText("到店") {
				t.Fatalf("missing chart: %q", tt.Texts())
			}
			click("深色")
			capture(t, tt, "orders-"+size.name)
			click("晚餐预订")
			click("19:30")
			capture(t, tt, "dinner-dark-"+size.name)
			click("预订三文鱼双人餐")
			if g.last.Action == nil || g.last.Action.Context["menuId"] != "maki" || g.last.Action.Context["time"] != "19:30" || g.last.Action.Context["index"] != float64(1) {
				t.Fatalf("wrong selection: %+v, screen %q", g.last.Action, tt.Texts())
			}
			capture(t, tt, "checkout-"+size.name)
			click("确认预订")
			if !tt.HasText("请填写称呼") || !tt.HasText("请输入四位数字") {
				t.Fatalf("missing errors: %q", tt.Texts())
			}
			click("重新选择")
			if !tt.HasText("川音食堂") {
				t.Fatalf("back: %q", tt.Texts())
			}
			if slot, ok := tt.AccessByRole(ui.RoleRadio, "19:30"); !ok || !slot.Checked {
				t.Fatalf("slot reset on back: %+v", slot)
			}
			click("预订旬味握寿司")
			click("称呼")
			tt.Type("林")
			click("手机尾号")
			tt.Type("0612")
			click("少芥末")
			settle()
			capture(t, tt, "filled-"+size.name)
			click("确认预订")
			if g.last.Action.Name != "confirm" {
				t.Fatalf("no submission: %q", tt.Texts())
			}
			guest, _ := g.last.Action.Context["guest"].(map[string]any)
			prefs, _ := guest["preferences"].([]any)
			if guest["name"] != "林" || guest["phone"] != "0612" || len(prefs) != 1 || prefs[0] != "mild" {
				t.Fatalf("guest: %#v", guest)
			}
		})
	}
}

// Exercise one mounted surface across resizes so a stale layout measurement
// cannot keep the four desktop columns on a phone-sized screen.
func TestGalleryReflows(t *testing.T) {
	g, err := newGallery()
	if err != nil {
		t.Fatal(err)
	}
	g.page = 1
	tt := ui.NewTester(g.view, 760, 530)
	for _, w := range []int{760, 390, 320, 760} {
		tt.SetSize(w, 530)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		find := func(text string) ui.Rect {
			t.Helper()
			box, ok := tt.Find(text)
			if !ok || box.W <= 0 || box.H <= 0 || box.X < 0 || box.X+box.W > float32(w)+1 {
				t.Fatalf("%d: %q outside window, %+v", w, text, box)
			}
			return box
		}
		first, second, third, fourth := find("营业额"), find("订单量"), find("客单价"), find("好评率")
		if second.X <= first.X || first.Y != second.Y || third.Y != fourth.Y || (w < 500) != (third.Y > first.Y) {
			t.Fatalf("%d: wrong columns %+v %+v %+v %+v", w, first, second, third, fourth)
		}
		if cash := find("¥48,360"); cash.H > 36 || cash.X+cash.W > second.X {
			t.Fatalf("%d: metric overflow %+v", w, cash)
		}
		if tt.FramePending() {
			t.Fatalf("%d: unstable layout", w)
		}
	}
}

func TestSceneGallery(t *testing.T) {
	for _, width := range []int{760, 390, 320} {
		g, err := newGallery()
		if err != nil {
			t.Fatal(err)
		}
		g.page = 2
		g.dark = width == 320
		tt := ui.NewTester(g.view, width, 1050)
		tt.SetLocale("zh-Hans")
		if width < 500 {
			tt.UsePointer(ui.PointerTouch, 1)
		}
		settle := func() { tt.Frame(); tt.Advance(time.Second); tt.Frame() }
		assertText := func(values ...string) {
			t.Helper()
			for _, s := range values {
				if !tt.HasText(s) {
					t.Fatalf("%d missing %q in %q", width, s, tt.Texts())
				}
				if box, ok := tt.Find(s); !ok || box.W <= 0 || box.X < 0 || box.X+box.W > float32(width)+1 {
					t.Fatalf("%d clipped %q: %+v", width, s, box)
				}
			}
		}
		click := func(s string) {
			t.Helper()
			if err := tt.Click(s); err != nil {
				t.Fatal(err)
			}
			settle()
		}
		save := func(name string) { capture(t, tt, fmt.Sprintf("%s-%d", name, width)) }
		settle()
		assertText("中山 · 周六", "22°C", "5%", "18 km/h")
		save("weather")
		g.page = 3
		settle()
		assertText("通勤耳机怎么选", "松风 Air", "拾光 Pro", "推荐")
		save("comparison")
		click("选这款 拾光 Pro")
		if g.last.Action == nil || g.last.Action.Context["selectedId"] != "pro" || !tt.HasText("已选择 拾光 Pro") {
			t.Fatalf("lost selection %+v, %q", g.last.Action, tt.Texts())
		}
		g.page = 4
		settle()
		assertText("步行白堤", "西湖游船")
		save("travel")
		click("周日 · 龙井")
		assertText("茶园漫步", "杭州东站")
		if tt.HasText("步行白堤") {
			t.Fatal("first day still displayed")
		}
		g.page = 5
		settle()
		assertText("接口响应周报", "57.1%", "P95")
		save("dashboard")
		click("请求来源")
		assertText("移动端", "桌面端")
		if tt.HasText("阈值") {
			t.Fatal("old chart still displayed")
		}
		save("dashboard-split")
	}
}

func TestInlineLayout(t *testing.T) {
	for _, width := range []int{760, 390, 320} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			g, err := newGallery()
			if err != nil {
				t.Fatal(err)
			}
			g.page = len(g.cards.Cards) - 1
			g.dark = width == 320
			tt := ui.NewTester(g.view, width, 1050)
			tt.SetLocale("zh-Hans")
			if width < 500 {
				tt.UsePointer(ui.PointerTouch, 1)
			}
			settle := func() { tt.Frame(); tt.Advance(time.Second); tt.Frame() }
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatalf("click %q: %v %q", label, err, tt.Texts())
				}
				settle()
			}
			settle()
			for _, label := range []string{"山野观星夜", "开放报名", "称呼", "确认报名"} {
				if box, ok := tt.Find(label); !ok || box.W <= 0 || box.X < 0 || box.X+box.W > float32(width)+1 {
					t.Fatalf("clipped %q %+v", label, box)
				}
			}
			click("确认报名")
			if g.last.Action != nil || !tt.HasText("请填写称呼") {
				t.Fatalf("missing required check %q", tt.Texts())
			}
			click("称呼")
			tt.Type("夏夜")
			settle()
			click("摄影组")
			click("自带望远镜")
			click("活动安排")
			if tt.HasText("备好保暖外套") {
				t.Fatal("answer was already open")
			}
			click("行前准备")
			if !tt.HasText("备好保暖外套") || g.last.Action != nil {
				t.Fatalf("local interaction %q", tt.Texts())
			}
			click("报名")
			capture(t, tt, fmt.Sprintf("layout-%d", width))
			click("确认报名")
			if g.last.Action == nil || !tt.HasText("夏夜") {
				t.Fatalf("submission failed %q", tt.Texts())
			}
			fields := g.last.Action.Context["fields"].(map[string]any)
			if fields["nickname"] != "夏夜" || fields["telescope"] != true || fmt.Sprint(fields["group"]) != "[摄影组]" {
				t.Fatalf("form lost edits on tab change: %+v", fields)
			}
		})
	}
}

func TestDocumentedLayouts(t *testing.T) {
	raw, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	examples := bytes.Split(raw, []byte("```json\n"))[1:]
	if len(examples) < 2 {
		t.Fatal("missing layout examples")
	}
	for _, example := range examples {
		body, _, ok := bytes.Cut(example, []byte("\n```"))
		if !ok {
			t.Fatal("unterminated example")
		}
		ops, cause := compileLayout(body)
		if cause != nil {
			t.Fatal(cause)
		}
		cards, _, cause := (proto.Snapshot{}).Apply(ops, "", time.Now())
		if cause != nil || len(cards.Cards) != 1 {
			t.Fatalf("documented layout: %v", cause)
		}
	}
}
