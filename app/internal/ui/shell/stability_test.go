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

func TestDesktopSidebarAndStageDoNotRemountContent(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		name := "animated"
		if reduced {
			name = "reduced"
		}
		t.Run(name, func(t *testing.T) {
			state := shell.New()
			slots := shell.DefaultSlots(state)
			stage := &testStage{}
			slots.Stage = stage

			unmounts := 0
			slots.Content = func(c *ui.Context, _ theme.Palette, _ bool) {
				ui.Box(c.Key("chat-content")).Fill().OnUnmount(func() {
					unmounts++
				}).Children(func() {
					ui.Text(c, "Chat Body")
				})
			}

			tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 1160, 760)
			tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 66, Bottom: 26})
			tt.SetLocale("en")
			tt.SetPreferences(ui.Preferences{ReduceMotion: reduced})
			tt.Frame()

			// Collapse left sidebar via Cmd+B across animation and settled state.
			tt.Key(ui.Cmd, ui.KeyB)
			tt.Frame()
			tt.Advance(60 * time.Millisecond)
			tt.Advance(500 * time.Millisecond)
			if !state.LeftCollapsed {
				t.Fatal("Cmd+B did not collapse sidebar")
			}
			if unmounts != 0 {
				t.Fatalf("collapsing sidebar remounted content %d times, want 0", unmounts)
			}

			// Re-expand left sidebar via Cmd+B across animation and settled state.
			tt.Key(ui.Cmd, ui.KeyB)
			tt.Frame()
			tt.Advance(60 * time.Millisecond)
			tt.Advance(500 * time.Millisecond)
			if state.LeftCollapsed {
				t.Fatal("Cmd+B did not expand sidebar")
			}
			if unmounts != 0 {
				t.Fatalf("expanding sidebar remounted content %d times, want 0", unmounts)
			}

			// Open Stage right pane -> animating -> settled.
			stage.id = "canvas-1"
			tt.Frame()
			tt.Advance(60 * time.Millisecond)
			tt.Advance(500 * time.Millisecond)
			if !state.RightOpen {
				t.Fatal("expected Stage split pane to open")
			}
			if unmounts != 0 {
				t.Fatalf("opening Stage remounted content %d times, want 0", unmounts)
			}

			// Close Stage right pane -> animating -> settled.
			stage.id = ""
			tt.Frame()
			tt.Advance(60 * time.Millisecond)
			tt.Advance(500 * time.Millisecond)
			if state.RightOpen {
				t.Fatal("expected Stage split pane to close")
			}
			if unmounts != 0 {
				t.Fatalf("closing Stage remounted content %d times, want 0", unmounts)
			}
		})
	}
}

type suspendTrackingStage struct {
	testStage
	suspends int
}

func (s *suspendTrackingStage) Suspend() { s.suspends++ }

func TestStageIsolatedToChatTab(t *testing.T) {
	state := shell.New()
	slots := shell.DefaultSlots(state)
	stage := &suspendTrackingStage{testStage: testStage{id: "canvas-1"}}
	slots.Stage = stage

	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 1160, 760)
	tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 66, Bottom: 26})
	tt.SetLocale("en")
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if !state.RightOpen || !tt.HasText("Expand stage") {
		t.Fatalf("expected Stage open in TabChat: right=%v texts=%v", state.RightOpen, tt.Texts())
	}

	// Expand Stage to fullscreen, then switch to Feed via Cmd+2.
	if err := tt.Click("Expand stage"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Expanded") {
		t.Fatal("expected fullscreen Stage in TabChat")
	}

	state.SelectTab(store.TabFeed)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if state.RightOpen || state.SheetOpen || tt.HasText("Expanded") || tt.HasText("Expand stage") {
		t.Fatalf("Stage must not cover TabFeed: right=%v sheet=%v texts=%v", state.RightOpen, state.SheetOpen, tt.Texts())
	}
	if !tt.HasText("Feed") || stage.suspends == 0 {
		t.Fatalf("expected Feed visible and Stage suspended: suspends=%d texts=%v", stage.suspends, tt.Texts())
	}

	// Switching back to Chat restores the Stage without having closed it.
	state.SelectTab(store.TabChat)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if !state.RightOpen || !tt.HasText("Expand stage") {
		t.Fatalf("expected Stage to resume in TabChat: right=%v texts=%v", state.RightOpen, tt.Texts())
	}
}

type writingSettingsStub struct {
	writing bool
	modal   bool
	closed  int
}

func (w *writingSettingsStub) AppearancePrefs() (string, int) { return "system", 0 }
func (w *writingSettingsStub) Open()                          {}
func (w *writingSettingsStub) Close()                         { w.closed++ }
func (w *writingSettingsStub) OpenPageByID(int, bool, int)    {}
func (w *writingSettingsStub) SelectPageByID(int, int)        {}
func (w *writingSettingsStub) CloseDetail()                   {}
func (w *writingSettingsStub) ShowModels()                    {}
func (w *writingSettingsStub) GeneralPageID() int             { return 0 }
func (w *writingSettingsStub) ModelsPageID() int              { return 1 }
func (w *writingSettingsStub) ModalOpen() bool                { return w.modal }
func (w *writingSettingsStub) Writing() bool                  { return w.writing }
func (w *writingSettingsStub) SidebarCollapsed() bool         { return false }
func (w *writingSettingsStub) ToggleSidebar()                 {}
func (w *writingSettingsStub) DeferCloseEnabled() bool        { return false }
func (w *writingSettingsStub) SetDeferClose(bool)             {}
func (w *writingSettingsStub) SetOnThemeChange(func(ui.Point)) {
}
func (w *writingSettingsStub) SetOnExitOrigin(func(ui.Point)) {}
func (w *writingSettingsStub) SetExternalNav(func(int), func() bool, func() bool, func(), func()) {
}
func (w *writingSettingsStub) RenderNativeList(*ui.Context, theme.Palette, func()) {}
func (w *writingSettingsStub) Render(c *ui.Context, p theme.Palette, _, _ bool, _ func()) {
	ui.Box(c).Fill().Background(p.Bg).Children(func() { ui.Text(c, "SettingsStub") })
}

func TestSelectTabBlockedWhileSettingsWriting(t *testing.T) {
	state := shell.New()
	slots := shell.DefaultSlots(state)
	stub := &writingSettingsStub{writing: true}
	slots.Settings = stub
	newChatCalls := 0
	slots.NewChat = func() bool {
		newChatCalls++
		return true
	}

	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 1160, 760)
	tt.SetLocale("en")
	tt.Frame()

	state.OpenSettings()
	tt.Frame()
	if state.Tab != store.TabSettings {
		t.Fatalf("expected TabSettings, got %v", state.Tab)
	}

	// Direct SelectTab and Cmd+N must both be blocked while Writing() is true.
	if state.SelectTab(store.TabChat) {
		t.Fatal("SelectTab should return false while Settings.Writing() is true")
	}
	tt.Key(ui.Cmd, ui.KeyN)
	tt.Frame()
	if state.Tab != store.TabSettings || newChatCalls != 0 || stub.closed != 0 {
		t.Fatalf("Cmd+N bypassed write lock: tab=%v newChat=%d closed=%d", state.Tab, newChatCalls, stub.closed)
	}

	// Once writing finishes, SelectTab returns true and Cmd+N runs NewChat.
	stub.writing = false
	tt.Key(ui.Cmd, ui.KeyN)
	tt.Frame()
	if state.Tab != store.TabChat || newChatCalls != 1 {
		t.Fatalf("Cmd+N after write completed failed: tab=%v newChat=%d", state.Tab, newChatCalls)
	}
}

func TestSettingsEnterRevealDoesNotDoubleUnmountWorkspace(t *testing.T) {
	state := shell.New()
	slots := shell.DefaultSlots(state)
	slots.Settings = settings.New(nil, nil)
	unmounts := 0
	slots.Content = func(c *ui.Context, _ theme.Palette, _ bool) {
		ui.Box(c.Key("chat-content")).Fill().OnUnmount(func() {
			unmounts++
		}).Children(func() {
			ui.Text(c, "Chat Body")
		})
	}

	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 1160, 760)
	tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 66, Bottom: 26})
	tt.SetLocale("en")
	tt.Frame()

	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// Mid-flight during radial enter reveal: workspace stays mounted under the same key.
	tt.Advance(100 * time.Millisecond)
	if unmounts != 0 {
		t.Fatalf("workspace remounted mid-enter reveal: unmounts=%d, want 0", unmounts)
	}
	// After reveal settles, workspace unmounts exactly once.
	tt.Advance(500 * time.Millisecond)
	if unmounts != 1 {
		t.Fatalf("expected exactly 1 workspace unmount after entering settings, got %d", unmounts)
	}
}

func TestAppearancePrefsAppliedWithoutSettingsSlot(t *testing.T) {
	state := shell.New()
	slots := shell.DefaultSlots(state)
	slots.Settings = nil
	appearance := "dark"
	slots.AppearancePrefs = func() (string, int) { return appearance, 2 }
	ob := &stubOnboarding{active: true}
	slots.Onboarding = ob

	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 800, 600)
	tt.SetDark(false)
	tt.Frame()
	darkPx := tt.Image().RGBAAt(10, 10)

	appearance = "light"
	tt.Frame()
	lightPx := tt.Image().RGBAAt(10, 10)
	if darkPx == lightPx {
		t.Fatalf("AppearancePrefs did not change theme without Settings slot: pixel stayed %v", darkPx)
	}
}
