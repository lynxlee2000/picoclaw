package shell_test

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/settings"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
)

func TestOpenDesktopSettingsAndReturn(t *testing.T) {
	state := shell.New()
	slots := shell.DefaultSlots(state)
	panel := settings.New(nil, nil)
	slots.Settings = panel
	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 1024, 939)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	for _, label := range []string{"设置", "对话设置"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v %v", label, err, tt.Texts())
		}
	}
	toggle, ok := tt.AccessByRole(ui.RoleSwitch, "流式回复")
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.ClickAt(toggle.Bounds.X+toggle.Bounds.W/2, toggle.Bounds.Y+toggle.Bounds.H/2)
	tt.Frame()
	if panel.Prefs.Value.Stream {
		t.Fatal("streaming unchanged")
	}
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if state.Tab != store.TabSettings || !tt.HasText("外观") {
		t.Fatalf("first back should return to general settings: tab=%v", state.Tab)
	}
	if err := tt.Click("前进"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("流式回复") {
		t.Fatalf("forward should return to chat settings: %v", tt.Texts())
	}
	for range 2 {
		if err := tt.Click("返回"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if state.Tab != store.TabChat {
		t.Fatalf("back past start of settings should exit: %v", state.Tab)
	}
	if err := tt.Click("前进"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if state.Tab != store.TabSettings || !tt.HasText("外观") {
		t.Fatalf("forward from workspace should reopen settings: tab=%v", state.Tab)
	}
}

func TestSettingsReturnHomeButton(t *testing.T) {
	state := shell.New()
	slots := shell.DefaultSlots(state)
	slots.Settings = settings.New(nil, nil)
	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 1160, 760)
	tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 66, Bottom: 26})
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// Enter settings from Feed, browse multiple pages, then click bottom-left return button.
	if err := tt.Click("动态"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, label := range []string{"对话设置", "关于 PicoBot"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	ret, ok := tt.AccessByRole(ui.RoleButton, "返回主界面")
	if !ok {
		t.Fatalf("missing return home button: %v", tt.Texts())
	}
	if ret.Bounds.X >= 248 || ret.Bounds.Y < 600 {
		t.Fatalf("return home button not placed at bottom-left: %+v", ret.Bounds)
	}
	if err := tt.Click("返回主界面"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if state.Tab != store.TabFeed || tt.FramePending() {
		t.Fatalf("return home should return to previous main tab and settle: tab=%v pending=%v", state.Tab, tt.FramePending())
	}

	// Unified Back returns to the last settings page.
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if state.Tab != store.TabSettings || !tt.HasText("客户端版本") {
		t.Fatalf("back after return home should revisit About settings: tab=%v", state.Tab)
	}

	// English locale and narrow desktop list also work cleanly.
	if err := tt.Click("返回主界面"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.SetLocale("en")
	tt.SetSize(760, 530)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, "Back to Home"); !ok {
		t.Fatalf("missing English return home button in narrow settings list: %v", tt.Texts())
	}
	if err := tt.Click("Back to Home"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if state.Tab != store.TabFeed || tt.FramePending() {
		t.Fatalf("narrow return home did not return to workspace: tab=%v pending=%v", state.Tab, tt.FramePending())
	}
}

func TestDesktopWorkspaceTitleBarNavAndUnifiedHistory(t *testing.T) {
	state := shell.New()
	slots := shell.DefaultSlots(state)
	slots.Settings = settings.New(nil, nil)
	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 1160, 760)
	bar := ui.TitleBar{Height: 40, Left: 66, Bottom: 26}
	tt.SetTitleBar(bar)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	btn := func(label string) ui.AccessInfo {
		t.Helper()
		b, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok {
			t.Fatalf("missing button %q", label)
		}
		return b
	}

	toggle := btn("折叠侧边栏")
	back := btn("返回")
	fwd := btn("前进")
	if !back.Disabled || !fwd.Disabled {
		t.Fatalf("initial workspace history should disable back/forward: back=%v fwd=%v", back.Disabled, fwd.Disabled)
	}
	for _, b := range []ui.AccessInfo{toggle, back, fwd} {
		if b.Bounds.X < bar.Left || b.Bounds.Y < 0 || b.Bounds.Y+b.Bounds.H > bar.Height {
			t.Fatalf("workspace title bar button %q out of title bar bounds: %+v", b.Name, b.Bounds)
		}
	}

	// Collapsing the workspace sidebar animates smoothly without moving title bar controls.
	if err := tt.Click("折叠侧边栏"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !state.LeftCollapsed || !tt.FramePending() {
		t.Fatal("expected workspace sidebar collapse to animate")
	}
	tt.Advance(90 * time.Millisecond)
	if got := btn("展开侧边栏").Bounds; got != toggle.Bounds {
		t.Fatalf("toggle moved mid-collapse: before=%+v mid=%+v", toggle.Bounds, got)
	}
	tt.Advance(450 * time.Millisecond)
	if tt.FramePending() {
		t.Fatal("workspace sidebar collapse did not settle")
	}
	if got := btn("展开侧边栏").Bounds; got != toggle.Bounds {
		t.Fatalf("toggle moved on workspace collapse: before=%+v after=%+v", toggle.Bounds, got)
	}
	if got := btn("返回").Bounds; got != back.Bounds {
		t.Fatalf("back moved on workspace collapse: before=%+v after=%+v", back.Bounds, got)
	}
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if state.LeftCollapsed || tt.FramePending() {
		t.Fatal("Cmd+B did not expand workspace sidebar and settle")
	}

	// ReduceMotion snaps sidebar collapse immediately.
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	if !state.LeftCollapsed || tt.HasText("Sidebar") {
		t.Fatal("ReduceMotion did not snap workspace sidebar closed")
	}
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	tt.SetPreferences(ui.Preferences{ReduceMotion: false})

	// Navigate Chat -> Feed -> Settings(General) -> Settings(Chat).
	if err := tt.Click("动态"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if state.Tab != store.TabFeed || btn("返回").Disabled {
		t.Fatalf("expected Feed with back enabled: tab=%v", state.Tab)
	}
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := btn("折叠侧边栏").Bounds; got != toggle.Bounds {
		t.Fatalf("toggle shifted entering settings: workspace=%+v settings=%+v", toggle.Bounds, got)
	}
	if got := btn("返回").Bounds; got != back.Bounds {
		t.Fatalf("back shifted entering settings: workspace=%+v settings=%+v", back.Bounds, got)
	}
	if got := btn("前进").Bounds; got != fwd.Bounds {
		t.Fatalf("forward shifted entering settings: workspace=%+v settings=%+v", fwd.Bounds, got)
	}
	if err := tt.Click("对话设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// Step back across settings and workspace: Settings(Chat) -> Settings(General) -> Feed -> Chat.
	tt.Key(ui.Cmd, ui.KeyBracketLeft)
	tt.Frame()
	if state.Tab != store.TabSettings || !tt.HasText("外观") {
		t.Fatalf("expected General settings after first back: tab=%v", state.Tab)
	}
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if state.Tab != store.TabFeed {
		t.Fatalf("expected Feed after exiting settings via back, got %v", state.Tab)
	}
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if state.Tab != store.TabChat || !btn("返回").Disabled || btn("前进").Disabled {
		t.Fatalf("expected Chat at history start with forward enabled: tab=%v", state.Tab)
	}

	// Step forward all the way back to Settings(Chat).
	for _, check := range []func(){
		func() {
			if state.Tab != store.TabFeed {
				t.Fatalf("expected Feed, got %v", state.Tab)
			}
		},
		func() {
			if state.Tab != store.TabSettings || !tt.HasText("外观") {
				t.Fatalf("expected Settings(General), got tab=%v", state.Tab)
			}
		},
		func() {
			if state.Tab != store.TabSettings || !tt.HasText("流式回复") {
				t.Fatalf("expected Settings(Chat), got tab=%v", state.Tab)
			}
		},
	} {
		tt.Key(ui.Cmd, ui.KeyBracketRight)
		tt.Frame()
		check()
	}
	if !btn("前进").Disabled {
		t.Fatal("forward should be disabled at tip of history")
	}
}

func TestSettingsBackgroundMatchesWorkspace(t *testing.T) {
	for _, dark := range []bool{false, true} {
		state := shell.New()
		slots := shell.DefaultSlots(state)
		slots.Settings = settings.New(nil, nil)
		tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 1024, 939)
		tt.SetDark(dark)
		tt.SetLocale("en")
		tt.Frame()
		bg := tt.Image().RGBAAt(5, 5)
		if err := tt.Click("Settings"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		check := func(label string, x, y int) {
			t.Helper()
			if got := tt.Image().RGBAAt(x, y); got != bg {
				t.Errorf("dark=%t: %s background %v, workspace %v", dark, label, got, bg)
			}
		}
		check("sidebar", 5, 5)
		check("detail", 1000, 5)
		tt.SetSize(760, 530)
		tt.Frame()
		check("narrow list", 5, 5)
		if err := tt.Click("Chat"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		check("narrow detail", 5, 5)
	}
}
func TestSettingsNavigationFeedback(t *testing.T) {
	for _, tc := range []struct {
		name    string
		reduced bool
	}{{"animated", false}, {"reduced", true}} {
		t.Run(tc.name, func(t *testing.T) {
			state := shell.New()
			slots := shell.DefaultSlots(state)
			slots.Settings = settings.New(nil, nil)
			tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 1160, 760)
			tt.SetLocale("en")
			tt.SetPreferences(ui.Preferences{ReduceMotion: tc.reduced})
			tt.Frame()
			button := func(label string) ui.AccessInfo {
				t.Helper()
				b, ok := tt.AccessByRole(ui.RoleButton, label)
				if !ok {
					t.Fatalf("missing navigation item %s", label)
				}
				return b
			}
			rail := button("Chat").Bounds
			x, y := int(rail.X+6), int(rail.Y+rail.H/2)
			active := tt.Image().RGBAAt(x, y)
			entry := button("Settings").Bounds
			tt.Move(entry.X+6, entry.Y+entry.H/2)
			tt.Advance(250 * time.Millisecond)
			if got := tt.Image().RGBAAt(int(entry.X+6), int(entry.Y+entry.H/2)); got != active {
				t.Errorf("settings launcher hover %v, active rail fill %v", got, active)
			}
			if err := tt.Click("Settings"); err != nil {
				t.Fatal(err)
			}
			tt.Move(2, 2)
			tt.Advance(250 * time.Millisecond)
			selected := button("General").Bounds
			first, second := button("Providers").Bounds, button("Models").Bounds
			x = int(first.X + 7)
			mid := func(r ui.Rect) int { return int(r.Y + r.H/2) }
			firstY, secondY := mid(first), mid(second)
			gap := (firstY + secondY) / 2
			rest := tt.Image()
			if got := rest.RGBAAt(x, mid(selected)); got != active {
				t.Errorf("settings selected fill %v, active rail fill %v", got, active)
			}
			tt.Move(float32(x), float32(firstY))
			tt.Advance(250 * time.Millisecond)
			if tt.Image().RGBAAt(x, firstY) != active {
				t.Error("settings hover does not match the rail")
			}
			tt.Move(float32(x), float32(secondY))
			tt.Advance(70 * time.Millisecond)
			if crossing := tt.Image().RGBAAt(x, gap) != rest.RGBAAt(x, gap); crossing == tc.reduced {
				t.Errorf("hover highlight crossing gap = %t, reduced motion = %t", crossing, tc.reduced)
			}
			tt.Advance(250 * time.Millisecond)
			if !button("General").Checked || button("Models").Checked {
				t.Fatal("hover changed selection")
			}
			if tt.Image().RGBAAt(x, secondY) != active {
				t.Error("highlight did not settle on hovered row")
			}
			tt.ClickAt(float32(x), float32(firstY))
			tt.Move(2, 2)
			tt.Advance(300 * time.Millisecond)
			if row := button("Providers"); !row.Checked || row.Bounds != first || button("General").Checked {
				t.Fatal("selection moved the target or missed the click")
			}
			if tt.Image().RGBAAt(x, firstY) != active || tt.Image().RGBAAt(x, secondY) != rest.RGBAAt(x, secondY) || tt.FramePending() {
				t.Error("highlight did not settle after leaving the menu")
			}
		})
	}
}
