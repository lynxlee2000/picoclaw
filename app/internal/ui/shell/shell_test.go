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

	// Verify desktop left nav buttons are compact icon-only squares (no text nodes for inactive tabs),
	// accessible by label, aligned in a single slim 52px vertical column, and vertically centered.
	assertNoTextNode := func(name string) {
		t.Helper()
		for _, a := range tt.AccessAll() {
			if a.Name == name && a.Role != ui.RoleButton {
				t.Fatalf("unexpected non-button text node %q (role=%v)", name, a.Role)
			}
		}
	}
	assertNoTextNode("Feed")
	assertNoTextNode("Explore & Capabilities")

	// Theme and language toggles must not appear in the shell chrome.
	for _, removed := range []string{"Dark", "Light", "EN", "中文"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, removed); ok {
			t.Fatalf("unexpected utility button %q still rendered in shell", removed)
		}
	}

	chatBtn, ok := tt.AccessByRole(ui.RoleButton, "Chat")
	if !ok || !chatBtn.Checked {
		t.Fatalf("missing or unselected Chat rail button: %+v, ok=%v", chatBtn, ok)
	}
	feedBtn, ok := tt.AccessByRole(ui.RoleButton, "Feed")
	if !ok {
		t.Fatal("missing Feed rail button")
	}
	exploreBtn, ok := tt.AccessByRole(ui.RoleButton, "Explore & Capabilities")
	if !ok {
		t.Fatal("missing Explore & Capabilities rail button")
	}
	for _, b := range []ui.AccessInfo{chatBtn, feedBtn, exploreBtn} {
		if math.Abs(float64(b.Bounds.W-theme.RailBtnSize)) > 0.5 ||
			math.Abs(float64(b.Bounds.H-theme.RailBtnSize)) > 0.5 {
			t.Fatalf("rail button %q not square icon-only %dx%d: %+v", b.Name, theme.RailBtnSize, theme.RailBtnSize, b.Bounds)
		}
	}
	if math.Abs(float64(chatBtn.Bounds.X-feedBtn.Bounds.X)) > 0.5 ||
		math.Abs(float64(feedBtn.Bounds.X-exploreBtn.Bounds.X)) > 0.5 {
		t.Fatalf("rail buttons not aligned in a single vertical column: chat=%+v feed=%+v explore=%+v",
			chatBtn.Bounds, feedBtn.Bounds, exploreBtn.Bounds)
	}
	if !(chatBtn.Bounds.Y < feedBtn.Bounds.Y && feedBtn.Bounds.Y < exploreBtn.Bounds.Y) {
		t.Fatalf("rail buttons not stacked vertically in order: chat=%+v feed=%+v explore=%+v",
			chatBtn.Bounds, feedBtn.Bounds, exploreBtn.Bounds)
	}
	railCenterX := chatBtn.Bounds.X + chatBtn.Bounds.W/2
	if math.Abs(float64(railCenterX-theme.RailWidth/2)) > 0.5 {
		t.Fatalf("rail did not stay slim at %dpx: centerX=%.1f", theme.RailWidth, railCenterX)
	}
	groupCenterY := (chatBtn.Bounds.Y + exploreBtn.Bounds.Y + exploreBtn.Bounds.H) / 2
	if math.Abs(float64(groupCenterY-380)) > 2 {
		t.Fatalf("rail buttons not vertically centered: centerY=%.1f want=380", groupCenterY)
	}
	if chatBtn.Bounds.Y <= 26 {
		t.Fatalf("rail button overlaps macOS traffic lights: %+v", chatBtn.Bounds)
	}

	// Clicking icon-only rail buttons switches tabs.
	if err := tt.Click("Feed"); err != nil {
		t.Fatalf("click Feed rail button: %v", err)
	}
	if state.Tab != store.TabFeed {
		t.Fatalf("state.Tab = %v, want TabFeed", state.Tab)
	}
	if !tt.HasText("Feed") {
		t.Fatal("content slot did not switch to Feed")
	}

	// Switch locale to zh-Hans and verify localized rail labels and slots.
	tt.SetLocale("zh-Hans")
	tt.Frame()
	for _, want := range []string{"对话", "动态", "探索与能力"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, want); !ok {
			t.Fatalf("missing zh-Hans rail button %q", want)
		}
	}
	assertNoTextNode("对话")
	assertNoTextNode("探索与能力")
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
	mob.Advance(time.Second)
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
	leftEdge := float32(theme.RailWidth + 1 + theme.LeftWidth)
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

func (s *testStage) ActiveID() string         { return s.id }
func (s *testStage) ConsumeStageRequest(bool) { s.consumed = true }
func (s *testStage) Suspend()                 {}
func (s *testStage) Close()                   { s.id = "" }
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
