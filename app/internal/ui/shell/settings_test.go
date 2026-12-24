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
	slots.Settings = settings.New(nil, nil)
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
	if slots.Settings.Prefs.Value.Stream {
		t.Fatal("streaming unchanged")
	}
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	if state.Tab != store.TabChat {
		t.Fatalf("back: %v", state.Tab)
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
			first, second := button("Chat").Bounds, button("Providers").Bounds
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
			if !button("General").Checked || button("Providers").Checked {
				t.Fatal("hover changed selection")
			}
			if tt.Image().RGBAAt(x, secondY) != active {
				t.Error("highlight did not settle on hovered row")
			}
			tt.ClickAt(float32(x), float32(firstY))
			tt.Move(2, 2)
			tt.Advance(300 * time.Millisecond)
			if row := button("Chat"); !row.Checked || row.Bounds != first || button("General").Checked {
				t.Fatal("selection moved the target or missed the click")
			}
			if tt.Image().RGBAAt(x, firstY) != active || tt.Image().RGBAAt(x, secondY) != rest.RGBAAt(x, secondY) || tt.FramePending() {
				t.Error("highlight did not settle after leaving the menu")
			}
		})
	}
}
