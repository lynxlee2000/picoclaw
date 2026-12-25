package shell_test

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/settings"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
)

func TestSettingsEnterAndExitRadialReveal(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		name := "animated"
		if reduced {
			name = "reduced"
		}
		t.Run(name, func(t *testing.T) {
			state := shell.New()
			slots := shell.DefaultSlots(state)
			slots.Settings = settings.New(nil, nil)
			// Paint a distinct color in the workspace content area so radial reveal
			// pixels inside vs outside the circle are unambiguous.
			slots.Content = func(c *ui.Context, _ theme.Palette, _ bool) {
				ui.Box(c).Fill().Background(ui.RGB(20, 120, 210))
			}

			tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 1160, 760)
			tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 66, Bottom: 26})
			tt.SetLocale("en")
			tt.SetPreferences(ui.Preferences{ReduceMotion: reduced})
			tt.Frame()

			workspaceColor := tt.Image().RGBAAt(1100, 100)
			if err := tt.Click("Settings"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if state.Tab != store.TabSettings {
				t.Fatalf("expected TabSettings immediately after click, got %v", state.Tab)
			}
			// Mid-flight: empty Settings background INSIDE the expanding circle must be
			// opaque Settings bg (never bleeding workspace through), while far top-right
			// corner still shows workspace when animated.
			tt.Advance(140 * time.Millisecond)
			midNear := tt.Image().RGBAAt(270, 720)
			midFar := tt.Image().RGBAAt(1100, 100)
			if midNear == workspaceColor {
				t.Fatalf("workspace bled through opaque Settings background inside reveal circle: got %v", midNear)
			}
			if !reduced && midFar != workspaceColor {
				t.Fatalf("expected far corner to still reveal workspace mid-enter: got %v want %v", midFar, workspaceColor)
			}
			if reduced && midFar == workspaceColor {
				t.Fatalf("ReduceMotion did not snap settings enter immediately")
			}

			tt.Advance(500 * time.Millisecond)
			settingsColor := tt.Image().RGBAAt(1100, 100)
			if settingsColor == workspaceColor {
				t.Fatalf("settings enter reveal did not complete: pixel still %v", settingsColor)
			}
			if tt.FramePending() {
				t.Fatal("settings enter reveal did not settle")
			}

			// Exit back to workspace: capture frame must immediately schedule the next
			// animation frame (no stalling on idle), and shrinking disc should expose
			// far top-right workspace first.
			if err := tt.Click("Back to Home"); err != nil {
				t.Fatal(err)
			}
			if !reduced && !tt.FramePending() {
				t.Fatal("settings exit capture frame did not schedule animation frame")
			}
			tt.Advance(140 * time.Millisecond)
			exitFar := tt.Image().RGBAAt(1100, 100)
			if exitFar != workspaceColor {
				t.Fatalf("expected far corner to reveal workspace during exit: got %v want %v", exitFar, workspaceColor)
			}
			tt.Advance(500 * time.Millisecond)
			if state.Tab != store.TabChat || tt.FramePending() {
				t.Fatalf("settings exit reveal did not settle: tab=%v pending=%v", state.Tab, tt.FramePending())
			}
		})
	}
}

func TestThemeAndAccentSwitchRadialReveal(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		name := "animated"
		if reduced {
			name = "reduced"
		}
		t.Run(name, func(t *testing.T) {
			state := shell.New()
			slots := shell.DefaultSlots(state)
			panel := settings.New(nil, nil)
			slots.Settings = panel
			state.Tab = store.TabSettings
			panel.Open()

			tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 1160, 760)
			tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 66, Bottom: 26})
			tt.SetLocale("en")
			tt.SetDark(false)
			tt.SetPreferences(ui.Preferences{ReduceMotion: reduced})
			tt.Frame()

			lightBg := tt.Image().RGBAAt(10, 740)
			darkBtn, ok := tt.AccessByRole(ui.RoleButton, "Dark")
			if !ok {
				t.Fatal("missing Dark theme button")
			}
			tt.ClickAt(darkBtn.Bounds.X+darkBtn.Bounds.W/2, darkBtn.Bounds.Y+darkBtn.Bounds.H/2)
			tt.Move(2, 2)
			if !reduced && !tt.FramePending() {
				t.Fatal("theme capture frame did not schedule animation frame")
			}
			tt.Frame() // complete capture -> reveal transition
			if panel.Prefs.Value.Appearance != "dark" {
				t.Fatalf("appearance pref = %q, want dark", panel.Prefs.Value.Appearance)
			}

			tt.Advance(60 * time.Millisecond)
			midCorner := tt.Image().RGBAAt(10, 740)
			if !reduced && midCorner != lightBg {
				t.Fatalf("expected far bottom-left corner to still hold light snapshot mid-theme-reveal: got %v want %v", midCorner, lightBg)
			}
			if reduced && midCorner == lightBg {
				t.Fatal("ReduceMotion did not snap theme switch immediately")
			}

			tt.Advance(500 * time.Millisecond)
			darkBg := tt.Image().RGBAAt(10, 740)
			if darkBg == lightBg {
				t.Fatalf("theme reveal did not settle to dark background: still %v", darkBg)
			}
			// Allow scroll/focus chrome timers to settle as well.
			tt.Advance(1200 * time.Millisecond)
			if tt.FramePending() {
				t.Fatal("theme reveal did not settle")
			}

			// Accent color switch also animates smoothly and settles cleanly.
			tealBtn, ok := tt.AccessByRole(ui.RoleButton, "Teal")
			if !ok {
				t.Fatal("missing Teal accent swatch")
			}
			tt.ClickAt(tealBtn.Bounds.X+tealBtn.Bounds.W/2, tealBtn.Bounds.Y+tealBtn.Bounds.H/2)
			tt.Move(2, 2)
			tt.Frame()
			if !reduced && !tt.FramePending() {
				t.Fatal("expected accent switch to animate")
			}
			tt.Advance(1600 * time.Millisecond)
			if tt.FramePending() {
				t.Fatal("accent reveal did not settle")
			}
		})
	}
}
