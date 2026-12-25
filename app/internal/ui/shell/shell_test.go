package shell_test

import (
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
)

func TestSkeletonDesktopAndNarrow(t *testing.T) {
	state := shell.New()
	view := func(c *ui.Context) { shell.View(c, state, shell.DefaultSlots(state)) }

	tt := ui.NewTester(view, 1160, 760)
	tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 66, Bottom: 26})
	tt.Frame()
	if tt.FramePending() {
		t.Fatal("idle desktop skeleton requested extra frames")
	}

	// Verify desktop unified sidebar renders full-width primary destination rows
	// stacked cleanly at the top of the 248px sidebar below the title bar.
	// Theme and language toggles must not appear in the shell chrome.
	for _, removed := range []string{"Dark", "Light", "EN", "中文"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, removed); ok {
			t.Fatalf("unexpected utility button %q still rendered in shell", removed)
		}
	}

	chatBtn, ok := tt.AccessByRole(ui.RoleButton, "Chat")
	if !ok || !chatBtn.Checked {
		t.Fatalf("missing or unselected Chat sidebar button: %+v, ok=%v", chatBtn, ok)
	}
	feedBtn, ok := tt.AccessByRole(ui.RoleButton, "Feed")
	if !ok {
		t.Fatal("missing Feed sidebar button")
	}
	exploreBtn, ok := tt.AccessByRole(ui.RoleButton, "Explore & Capabilities")
	if !ok {
		t.Fatal("missing Explore & Capabilities sidebar button")
	}
	for _, b := range []ui.AccessInfo{chatBtn, feedBtn, exploreBtn} {
		if b.Bounds.W < 180 || b.Bounds.X+b.Bounds.W > theme.LeftWidth || b.Bounds.H < 40 {
			t.Fatalf("sidebar nav button %q has unexpected bounds inside %dpx sidebar: %+v", b.Name, theme.LeftWidth, b.Bounds)
		}
	}
	if math.Abs(float64(chatBtn.Bounds.X-feedBtn.Bounds.X)) > 0.5 ||
		math.Abs(float64(feedBtn.Bounds.X-exploreBtn.Bounds.X)) > 0.5 ||
		math.Abs(float64(chatBtn.Bounds.W-feedBtn.Bounds.W)) > 0.5 {
		t.Fatalf("sidebar nav buttons not aligned vertically: chat=%+v feed=%+v explore=%+v",
			chatBtn.Bounds, feedBtn.Bounds, exploreBtn.Bounds)
	}
	if !(chatBtn.Bounds.Y < feedBtn.Bounds.Y && feedBtn.Bounds.Y < exploreBtn.Bounds.Y) {
		t.Fatalf("sidebar nav buttons not stacked vertically in order: chat=%+v feed=%+v explore=%+v",
			chatBtn.Bounds, feedBtn.Bounds, exploreBtn.Bounds)
	}
	if chatBtn.Bounds.Y < theme.TopBarHeight {
		t.Fatalf("sidebar nav button overlaps title bar: %+v", chatBtn.Bounds)
	}

	// Clicking sidebar nav buttons switches tabs.
	if err := tt.Click("Feed"); err != nil {
		t.Fatalf("click Feed sidebar button: %v", err)
	}
	if state.Tab != store.TabFeed {
		t.Fatalf("state.Tab = %v, want TabFeed", state.Tab)
	}
	if !tt.HasText("Feed") {
		t.Fatal("content slot did not switch to Feed")
	}

	// Switch locale to zh-Hans and verify localized sidebar labels and slots.
	tt.SetLocale("zh-Hans")
	tt.Frame()
	for _, want := range []string{"对话", "动态", "探索与能力"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, want); !ok {
			t.Fatalf("missing zh-Hans sidebar button %q", want)
		}
	}
	if tt.HasText("舞台") {
		t.Fatal("right sidebar placeholder should not render")
	}

	// Switch to Explore tab and verify minimum desktop/narrow window settles without pending frames.
	if err := tt.Click("探索与能力"); err != nil {
		t.Fatalf("click Explore rail button: %v", err)
	}
	if state.Tab != store.TabExplore {
		t.Fatalf("state.Tab = %v, want TabExplore", state.Tab)
	}

	minT := ui.NewTester(view, 760, 530)
	minT.Frame()
	if minT.FramePending() {
		t.Fatal("minimum window skeleton requested extra frames")
	}

	// Verify narrow/mobile shell keeps floating 3-tab dock cleanly without removed utility buttons.
	state.Tab = store.TabChat
	state.ThemeMode = theme.ModeLight
	state.DrawerOpen = false
	mob := ui.NewTester(view, 390, 844)
	mob.SetLocale("en")
	mob.Frame()
	if mob.FramePending() {
		t.Fatal("idle mobile skeleton requested extra frames")
	}
	if _, ok := mob.Find("Explore"); !ok {
		t.Fatal("mobile dock missing compact Explore tab")
	}
	state.DrawerOpen = true
	mob.Frame()
	mob.Advance(2 * time.Second)
	if mob.FramePending() {
		t.Fatal("settled mobile drawer requested extra frames")
	}
	for _, removed := range []string{"Dark", "Light", "EN", "中文"} {
		if _, ok := mob.AccessByRole(ui.RoleButton, removed); ok {
			t.Fatalf("unexpected utility button %q still rendered in mobile shell", removed)
		}
	}
}

func TestDesktopRailHoverGlides(t *testing.T) {
	for _, tc := range []struct {
		name         string
		reduceMotion bool
	}{
		{name: "animated"},
		{name: "reduced motion", reduceMotion: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := shell.New()
			tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, shell.DefaultSlots(state)) }, 1160, 760)
			tt.SetLocale("en")
			tt.SetPreferences(ui.Preferences{ReduceMotion: tc.reduceMotion})
			tt.Frame()
			button := func(label string) ui.Rect {
				t.Helper()
				b, ok := tt.AccessByRole(ui.RoleButton, label)
				if !ok {
					t.Fatalf("missing %q rail button", label)
				}
				return b.Bounds
			}
			chat, feed, explore := button("Chat"), button("Feed"), button("Explore & Capabilities")
			x := int(feed.X + 5)
			chatY := int(chat.Y + chat.H/2)
			feedY := int(feed.Y + feed.H/2)
			exploreY := int(explore.Y + explore.H/2)
			gapY := (feedY + exploreY) / 2
			idle := tt.Image()

			tt.Move(float32(x), float32(feedY))
			tt.Advance(240 * time.Millisecond)
			if tt.Image().RGBAAt(x, feedY) == idle.RGBAAt(x, feedY) {
				t.Fatal("Feed did not get a hover background")
			}
			tt.Move(float32(x), float32(exploreY))
			tt.Advance(70 * time.Millisecond)
			crossing := tt.Image()
			if inGap := crossing.RGBAAt(x, gapY) != idle.RGBAAt(x, gapY); inGap == tc.reduceMotion {
				t.Fatalf("highlight painted between items = %v, reduce motion = %v", inGap, tc.reduceMotion)
			}
			if crossing.RGBAAt(x, chatY) != idle.RGBAAt(x, chatY) || state.Tab != store.TabChat {
				t.Fatal("hover changed the selected tab")
			}
			tt.Advance(220 * time.Millisecond)
			if tt.Image().RGBAAt(x, exploreY) == idle.RGBAAt(x, exploreY) {
				t.Fatal("highlight did not reach Explore")
			}
			tt.Move(1, 1)
			tt.Advance(240 * time.Millisecond)
			if tt.Image().RGBAAt(x, exploreY) != idle.RGBAAt(x, exploreY) || tt.FramePending() {
				t.Fatal("hover background did not fade out and settle after leaving the rail")
			}
		})
	}
}

func TestTabTitleCrossfades(t *testing.T) {
	state := shell.New()
	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, shell.DefaultSlots(state)) }, 1160, 760)
	tt.SetLocale("en")
	tt.Frame()
	state.Tab = store.TabFeed
	tt.Frame()
	if !tt.HasText("Feed") || !tt.FramePending() {
		t.Fatal("changing tabs did not expose the new title and start a crossfade")
	}
	tt.Advance(200 * time.Millisecond)
	if tt.FramePending() {
		t.Fatal("title crossfade did not settle")
	}
}

func TestRenderSkeletonSnapshots(t *testing.T) {
	dir := os.Getenv("PICOBOT_SNAPSHOT_DIR")
	if dir == "" {
		t.Skip("PICOBOT_SNAPSHOT_DIR not set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(name string, width, height int, dark bool, desktop bool) {
		t.Helper()
		state := shell.New()
		if dark {
			state.ThemeMode = theme.ModeDark
		} else {
			state.ThemeMode = theme.ModeLight
		}
		tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, shell.DefaultSlots(state)) }, width, height)
		if desktop {
			tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 66, Bottom: 26})
		}
		tt.SetLocale("zh-Hans")
		tt.SetDark(dark)
		tt.Frame()
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	save("skeleton_desktop_light.png", 1160, 760, false, true)
	save("skeleton_desktop_dark.png", 1160, 760, true, true)
	save("skeleton_mobile_light.png", 390, 844, false, false)
}

func TestToastViewportPlacementAndDismiss(t *testing.T) {
	state := shell.New()
	pending := ""
	slots := shell.DefaultSlots(state)
	baseContent := slots.Content
	slots.Content = func(c *ui.Context, p theme.Palette, narrow bool) {
		baseContent(c, p, narrow)
		if pending != "" {
			c.Toast(pending)
			pending = ""
		}
	}

	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 1160, 760)
	tt.SetLocale("zh-Hans")
	tt.SetDark(true)
	tt.Frame()

	pending = "未识别到语音。"
	tt.Frame()
	tt.Advance(250 * time.Millisecond)

	b, ok := tt.Find("未识别到语音。")
	if !ok || b.W <= 0 || b.H <= 0 {
		t.Fatalf("missing styled toast: %+v %q", b, tt.Texts())
	}
	leftEdge := float32(theme.LeftWidth)
	rightEdge := float32(1160)
	wantCenter := (leftEdge + rightEdge) / 2
	gotCenter := b.X + b.W/2
	if math.Abs(float64(gotCenter-wantCenter)) > 6 {
		t.Fatalf("desktop toast center=%.1f want=%.1f (bounds=%+v)", gotCenter, wantCenter, b)
	}
	if b.Y < theme.TopBarHeight || b.Y+b.H > 140 {
		t.Fatalf("desktop toast should sit cleanly below the top bar: %+v", b)
	}

	if dir := os.Getenv("PICOBOT_SNAPSHOT_DIR"); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		save := func(name string) {
			f, err := os.Create(filepath.Join(dir, name))
			if err == nil {
				_ = png.Encode(f, tt.Image())
				_ = f.Close()
			}
		}
		save("toast-desktop-dark.png")
		tt.SetDark(false)
		tt.Frame()
		save("toast-desktop-light.png")
		tt.SetDark(true)
		tt.Frame()
	}

	// After the 4s lifetime plus 200ms exit transition, the toast dismisses and settles.
	tt.Advance(5 * time.Second)
	if tt.HasText("未识别到语音。") {
		t.Fatalf("toast did not auto-dismiss: %q", tt.Texts())
	}
	if tt.FramePending() {
		t.Fatal("toast viewport did not settle after dismiss")
	}
}

type testStage struct {
	id       string
	consumed bool
}

func (s *testStage) ActiveID() string { s.consumed = true; return s.id }

func (s *testStage) Suspend() {}
func (s *testStage) Close()   { s.id = "" }
func (s *testStage) View(c *ui.Context, _ theme.Palette, full *bool, closeStage func()) {
	ui.Column(c).Fill().Children(func() {
		if ui.Button(c, "Expand stage").Clicked() {
			*full = !*full
		}
		if *full {
			ui.Text(c, "Expanded")
		}
		if ui.Button(c, "Dismiss stage").Clicked() {
			closeStage()
		}
	})
}
func TestStageSelection(t *testing.T) {
	for _, w := range []int{1160, 760, 390} {
		state := shell.New()
		state.RightOpen = false
		slots := shell.DefaultSlots(state)
		stub := &testStage{id: "canvas"}
		slots.Stage = stub
		tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, w, 530)
		if w == 390 {
			tt.UsePointer(ui.PointerTouch, 1)
			tt.SetInsets(24, 0, 80, 0)
		}
		tt.Frame()
		tt.Advance(time.Second)
		if !stub.consumed || state.RightOpen != (w >= 1024) || state.SheetOpen != (w < 1024) || tt.HasText("Expanded") {
			t.Fatal(w, state)
		}
		if err := tt.Click("Expand stage"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasText("Expanded") || state.RightOpen || state.SheetOpen {
			t.Fatalf("%d: expected direct fullscreen stage without sidebar, right=%v sheet=%v texts=%q", w, state.RightOpen, state.SheetOpen, tt.Texts())
		}
		if err := tt.Click("Expand stage"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		if tt.HasText("Expanded") || state.RightOpen != (w >= 1024) || state.SheetOpen != (w < 1024) {
			t.Fatal("failed to restore split/sheet", w)
		}
		if err := tt.Click("Dismiss stage"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if stub.id != "" || state.SheetOpen || state.RightOpen {
			t.Fatal("stage remained active")
		}
	}
}

func TestStageSheetOutsideTapCloses(t *testing.T) {
	state := shell.New()
	slots := shell.DefaultSlots(state)
	stub := &testStage{id: "canvas"}
	slots.Stage = stub
	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 390, 844)
	tt.Frame()
	tt.Advance(time.Second)
	tt.FingerDown(195, 55)
	tt.FingerUp(195, 55)
	tt.Frame()
	if stub.id != "" || state.SheetOpen {
		t.Fatal("outside tap left stage open")
	}
}

func TestNativeNavigationKeepsDrawerWithoutDuplicateBars(t *testing.T) {
	s := shell.New()
	opened := 0
	s.UseNativeNavigation(func() { opened++ })
	slots := shell.DefaultSlots(s)
	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, s, slots) }, 390, 844)
	tt.SetLocale("en")
	tt.Frame()
	if _, ok := tt.Find("Explore"); ok {
		t.Fatal("custom dock rendered under native tabs")
	}
	menu, ok := tt.AccessByRole(ui.RoleButton, locales.In("en").OpenMenu())
	if !ok || menu.Bounds.X > 24 {
		t.Fatalf("missing left menu: %+v", menu.Bounds)
	}
	tt.FingerDown(menu.Bounds.X+10, menu.Bounds.Y+10)
	tt.FingerUp(menu.Bounds.X+10, menu.Bounds.Y+10)
	tt.Frame()
	if !s.DrawerOpen {
		t.Fatal("left menu did not open drawer")
	}
	open := func() {
		s.DrawerOpen = true
		tt.Frame()
		tt.Advance(time.Second)
	}
	open()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if s.DrawerOpen {
		t.Fatal("Escape left drawer open")
	}
	tt.Advance(time.Second)
	open()
	button, ok := tt.AccessByRole(ui.RoleButton, locales.In("en").Settings())
	if !ok {
		t.Fatal("missing settings button")
	}
	b := button.Bounds
	tt.FingerDown(b.X+b.W/2, b.Y+b.H/2)
	tt.FingerUp(b.X+b.W/2, b.Y+b.H/2)
	tt.Frame()
	if opened != 1 || s.DrawerOpen || s.Tab != store.TabChat {
		t.Fatalf("settings pushes=%d drawer=%v tab=%v", opened, s.DrawerOpen, s.Tab)
	}
}

func TestNativeDrawerMotion(t *testing.T) {
	s := shell.New()
	s.UseNativeNavigation(func() {})
	slots := shell.DefaultSlots(s)
	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, s, slots) }, 390, 844)
	tt.SetLocale("en")
	tt.UsePointer(ui.PointerTouch, 1)
	tt.Frame()
	open := func() {
		s.DrawerOpen = true
		tt.Frame()
		tt.Advance(time.Second)
		b, ok := tt.Find("Settings")
		if !ok || b.W < 350 || b.Y+b.H >= 844 {
			t.Fatalf("drawer did not settle: %+v", b)
		}
	}
	checkClosed := func() {
		tt.Advance(time.Second)
		if _, ok := tt.Find("Settings"); s.DrawerOpen || ok {
			t.Fatal("drawer still present after dismissal")
		}
	}
	open()
	tt.FingerDown(375, 310)
	tt.FingerUp(375, 310)
	checkClosed()
	open()
	tt.FingerDown(265, 400)
	for i := 1; i <= 10; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(float32(265-i*25), 400)
	}
	tt.FingerUp(15, 400)
	checkClosed()
	open()
	s.DrawerOpen = false
	tt.Frame()
	tt.Advance(80 * time.Millisecond)
	open()
}

// The same horizontal edge should gain contrast from left to right across the
// screen. A uniform blur or a reversed mask breaks this ordering.
func TestDrawerProgressiveBlur(t *testing.T) {
	s := shell.New()
	s.UseNativeNavigation(func() {})
	slots := shell.Slots{Content: func(c *ui.Context, _ theme.Palette, _ bool) {
		ui.Column(c).Fill().Children(func() {
			ui.Box(c).FillWidth().Grow(1).Background(ui.RGB(0, 0, 0))
			ui.Box(c).FillWidth().Grow(1).Background(ui.RGB(255, 255, 255))
		})
	}}
	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, s, slots) }, 320, 200)
	tt.SetDark(true)
	tt.Frame()
	s.DrawerOpen = true
	tt.Frame()
	tt.Advance(time.Second)
	img := tt.Image()
	contrast := func(x int) int { return int(img.RGBAAt(x, 106).R) - int(img.RGBAAt(x, 93).R) }
	left, mid, right := contrast(48), contrast(160), contrast(272)
	if left >= mid || mid >= right {
		t.Fatalf("left-to-right contrast: %d, %d, %d", left, mid, right)
	}
}

func TestFloatingMenuDoesNotReserveHeader(t *testing.T) {
	state := shell.New()
	state.UseNativeNavigation(func() {})
	slots := shell.Slots{Content: func(c *ui.Context, p theme.Palette, narrow bool) {
		ui.Scroll(c).Fill().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				ui.Text(c, "first").Height(100)
				ui.Text(c, "second").Height(100)
				ui.Box(c).Height(1100)
			})
		})
	}}
	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 390, 844)
	tt.SetLocale("en")
	tt.UsePointer(ui.PointerTouch, 1)
	tt.Frame()
	menu := func() ui.Rect {
		item, ok := tt.AccessByRole(ui.RoleButton, locales.In("en").OpenMenu())
		if !ok {
			t.Fatal("missing menu")
		}
		return item.Bounds
	}
	start := menu()
	first, ok := tt.Find("first")
	if !ok || first.Y > start.Y {
		t.Fatalf("content begins below floating menu: %+v, %+v", first, start)
	}
	tt.Scroll(200, 240, 0, 100)
	tt.Advance(time.Second)
	second, ok := tt.Find("second")
	if !ok || second.Y > start.Y || menu() != start {
		t.Fatalf("scroll moved menu or left header gap: %+v %+v", second, menu())
	}
	tt.FingerDown(start.X+20, start.Y+20)
	tt.FingerUp(start.X+20, start.Y+20)
	tt.Frame()
	if !state.DrawerOpen {
		t.Fatal("menu missed tap after scroll")
	}
}

func TestChatSwipeOpensDrawer(t *testing.T) {
	for _, commit := range []bool{false, true} {
		s := shell.New()
		s.UseNativeNavigation(func() {})
		slots := shell.DefaultSlots(s)
		tt := ui.NewTester(func(c *ui.Context) { shell.View(c, s, slots) }, 390, 844)
		tt.Frame()
		s.SwipeDrawer(.5, false, false)
		tt.Frame()
		if math.Abs(float64(s.DrawerProgress()-.5)) > .01 {
			t.Fatalf("half swipe at %v", s.DrawerProgress())
		}
		s.SwipeDrawer(.5, true, commit)
		tt.Frame()
		tt.Advance(time.Second)
		if s.DrawerOpen != commit || (s.DrawerProgress() > .99) != commit {
			t.Fatalf("commit %v open %v progress %v", commit, s.DrawerOpen, s.DrawerProgress())
		}
	}
}

func TestNativeDrawerInterruptedBySheet(t *testing.T) {
	s := shell.New()
	s.UseNativeNavigation(func() {})
	slots := shell.DefaultSlots(s)
	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, s, slots) }, 390, 844)
	tt.Frame()
	s.SwipeDrawer(.5, false, false)
	tt.Frame()
	s.SheetOpen = true
	tt.Frame()
	s.SwipeDrawer(.7, true, true)
	s.SheetOpen = false
	tt.Frame()
	tt.Advance(time.Second)
	if s.DrawerOpen || s.DrawerProgress() != 0 {
		t.Fatalf("interrupted drawer still visible at %v", s.DrawerProgress())
	}
}

func TestNativeSettingsUsesStackNavigation(t *testing.T) {
	s := shell.New()
	s.Tab = store.TabSettings
	s.UseNativeNavigation(func() {})
	slots := shell.DefaultSlots(s)
	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, s, slots) }, 390, 844)
	tt.SetLocale("en")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, locales.In("en").OpenMenu()); ok {
		t.Fatal("pushed settings page exposes a duplicate drawer")
	}
}

func TestNativeDrawerRotationDuringDismissal(t *testing.T) {
	s := shell.New()
	s.UseNativeNavigation(func() {})
	slots := shell.DefaultSlots(s)
	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, s, slots) }, 390, 844)
	tt.UsePointer(ui.PointerTouch, 1)
	tt.Frame()
	s.DrawerOpen = true
	tt.Frame()
	tt.Advance(time.Second)
	tt.FingerDown(310, 400)
	for i := 1; i <= 10; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(float32(310-i*25), 400)
	}
	tt.FingerUp(60, 400)
	tt.SetSize(844, 390)
	tt.SetInsets(0, 47, 21, 47)
	tt.Frame()
	tt.Advance(time.Second)
	if s.DrawerOpen || s.DrawerProgress() != 0 {
		t.Fatalf("drawer stuck after rotation at %v", s.DrawerProgress())
	}
}

type stubOnboarding struct {
	active bool
}

func (o *stubOnboarding) Active() bool { return o.active }
func (o *stubOnboarding) View(c *ui.Context, p theme.Palette, _ bool) {
	ui.Column(c).Fill().Center().Children(func() {
		ui.Text(c, "Onboarding Active").TextColor(p.Text)
		if ui.PrimaryButton(c, "Done Onboarding").Clicked() {
			o.active = false
		}
	})
}

func TestShellRendersOnboardingWhenActive(t *testing.T) {
	s := shell.New()
	slots := shell.DefaultSlots(s)
	ob := &stubOnboarding{active: true}
	slots.Onboarding = ob
	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, s, slots) }, 1160, 760)
	tt.SetLocale("en")
	tt.Frame()

	if !tt.HasText("Onboarding Active") {
		t.Fatal("expected shell to render active onboarding view")
	}
	if err := tt.Click("Done Onboarding"); err != nil {
		t.Fatalf("click onboarding done: %v", err)
	}
	tt.Frame()
	if ob.active || tt.HasText("Onboarding Active") {
		t.Fatal("expected shell to return to workspace once onboarding finishes")
	}
}
