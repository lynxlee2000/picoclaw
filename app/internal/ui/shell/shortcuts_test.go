package shell_test

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/navigation"
	"github.com/sipeed/picoclaw/app/internal/ui/settings"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
)

func TestDesktopNavigationShortcutsAndAccessibility(t *testing.T) {
	state := shell.New()
	slots := shell.DefaultSlots(state)
	slots.Settings = settings.New(nil, nil)
	newChatCalls := 0
	slots.NewChat = func() bool {
		newChatCalls++
		return true
	}
	navEvents := 0
	state.OnNavChange = func() { navEvents++ }

	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 1160, 760)
	tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 66, Bottom: 26})
	tt.SetLocale("en")
	tt.Frame()

	assertShortcut := func(label string, sc navigation.Shortcut) {
		t.Helper()
		info, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok {
			t.Fatalf("missing button %q", label)
		}
		want := sc.Text()
		if !strings.Contains(info.KeyShortcuts, want) {
			t.Fatalf("button %q KeyShortcuts = %q, want substring %q", label, info.KeyShortcuts, want)
		}
	}

	assertShortcut("Chat", navigation.ShortcutChat)
	assertShortcut("Feed", navigation.ShortcutFeed)
	assertShortcut("Explore & Capabilities", navigation.ShortcutExplore)
	assertShortcut("Settings", navigation.ShortcutSettings)
	assertShortcut("Hide sidebar", navigation.ShortcutToggleSidebar)
	assertShortcut("Back", navigation.ShortcutBack)
	assertShortcut("Forward", navigation.ShortcutForward)

	// Cmd+2 / Cmd+3 / Cmd+1 switch primary destinations.
	tt.Key(ui.Cmd, ui.Key2)
	tt.Frame()
	if state.Tab != store.TabFeed || !state.CanGoBack() {
		t.Fatalf("Cmd+2 did not open Feed: tab=%v canBack=%v", state.Tab, state.CanGoBack())
	}

	tt.Key(ui.Cmd, ui.Key3)
	tt.Frame()
	if state.Tab != store.TabExplore {
		t.Fatalf("Cmd+3 did not open Explore: tab=%v", state.Tab)
	}

	// Mouse/media Back and Forward keys step through unified history.
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if state.Tab != store.TabFeed {
		t.Fatalf("KeyBack did not return to Feed: tab=%v", state.Tab)
	}
	tt.Key(0, ui.KeyForward)
	tt.Frame()
	if state.Tab != store.TabExplore {
		t.Fatalf("KeyForward did not advance to Explore: tab=%v", state.Tab)
	}

	// Cmd+, opens Settings; pressing it again stays in Settings without pushing duplicate history.
	beforeEvents := navEvents
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Frame()
	if state.Tab != store.TabSettings || !tt.HasText("Appearance") {
		t.Fatalf("Cmd+, did not open Settings: tab=%v", state.Tab)
	}
	afterOpen := navEvents
	if afterOpen <= beforeEvents {
		t.Fatalf("expected OnNavChange on Cmd+, open: before=%d after=%d", beforeEvents, afterOpen)
	}
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Frame()
	if state.Tab != store.TabSettings || navEvents != afterOpen {
		t.Fatalf("repeat Cmd+, in Settings should not push history: tab=%v events=%d want=%d", state.Tab, navEvents, afterOpen)
	}

	// Cmd+F focuses Settings search and expands a collapsed settings sidebar.
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if tt.HasText("Voice input") {
		t.Fatal("Cmd+B did not collapse settings sidebar")
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if !tt.HasText("Voice input") {
		t.Fatal("Cmd+F did not re-expand settings sidebar")
	}
	tt.Type("lang")
	tt.Frame()
	if !tt.HasText("General") || tt.HasText("Voice input") {
		t.Fatalf("Cmd+F did not focus settings search field: %v", tt.Texts())
	}

	// Cmd+1 exits Settings straight to Chat.
	tt.Key(ui.Cmd, ui.Key1)
	tt.Frame()
	if state.Tab != store.TabChat {
		t.Fatalf("Cmd+1 from Settings did not return to Chat: tab=%v", state.Tab)
	}

	// Cmd+N works even when the workspace sidebar is collapsed, and from another tab.
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if !state.LeftCollapsed {
		t.Fatal("expected workspace sidebar collapsed before Cmd+N")
	}
	tt.Key(ui.Cmd, ui.KeyN)
	tt.Frame()
	if newChatCalls != 1 || state.Tab != store.TabChat {
		t.Fatalf("Cmd+N with collapsed sidebar: calls=%d tab=%v", newChatCalls, state.Tab)
	}

	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyN)
	tt.Frame()
	if newChatCalls != 2 || state.Tab != store.TabChat {
		t.Fatalf("Cmd+N from Settings: calls=%d tab=%v", newChatCalls, state.Tab)
	}

	// Narrow desktop window also supports Cmd+, and Cmd+B (drawer toggle).
	tt.SetSize(760, 530)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	if !state.DrawerOpen {
		t.Fatal("Cmd+B in narrow desktop window did not open drawer")
	}
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Frame()
	if state.Tab != store.TabSettings || state.DrawerOpen {
		t.Fatalf("Cmd+, in narrow desktop window did not open Settings cleanly: tab=%v drawer=%v", state.Tab, state.DrawerOpen)
	}
	tt.Advance(500 * time.Millisecond)
	if tt.FramePending() {
		t.Fatal("narrow desktop shortcut transitions did not settle")
	}
}
