package chat

import (
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"testing"
	"time"
)

func TestDrawerBlankSpaceAndActions(t *testing.T) {
	p := &Pane{sidebarReady: true, sidebarGateway: "demo", sidebarSelected: store.MainChatID, sidebarSessions: []protocol.SessionSummary{{ChatID: "a", Title: "Test chat"}}}
	s := shell.New()
	s.UseNativeNavigation(func() {})
	var selected []store.NavTab
	slots := shell.DefaultSlots(s)
	slots.Left = func(c *ui.Context, pal theme.Palette, _ bool) {
		p.Drawer(c, pal, s.DrawerProgress(), func(tab store.NavTab) { selected = append(selected, tab); s.DrawerOpen = false })
	}
	tt := ui.NewTester(func(c *ui.Context) { shell.View(c, s, slots) }, 390, 844)
	tt.SetLocale("en")
	tt.UsePointer(ui.PointerTouch, 1)
	tt.Frame()
	open := func() { s.DrawerOpen = true; tt.Frame(); tt.Advance(time.Second) }
	tap := func(x, y float32) { tt.FingerDown(x, y); tt.FingerUp(x, y); tt.Frame() }
	for _, pos := range [][2]float32{{370, 400}, {280, 75}, {260, 530}} {
		open()
		tap(pos[0], pos[1])
		if s.DrawerOpen || len(selected) > 0 {
			t.Fatalf("blank tap %v open=%v actions=%v", pos, s.DrawerOpen, selected)
		}
		tt.Advance(time.Second)
	}
	open()
	if err := tt.Click("Search chats"); err != nil {
		t.Fatal(err)
	}
	if !s.DrawerOpen {
		t.Fatal("search dismissed the drawer")
	}
	tt.Type("other")
	if !tt.HasText("No matching chats") {
		t.Fatalf("search: %v", tt.Texts())
	}
	cancel, ok := tt.AccessByRole(ui.RoleButton, "Cancel")
	if !ok || cancel.Bounds.X+cancel.Bounds.W > 390 || cancel.Bounds.W < 44 {
		t.Fatalf("cancel bounds %+v", cancel.Bounds)
	}
	tap(cancel.Bounds.X+cancel.Bounds.W-3, cancel.Bounds.Y+22)
	if !s.DrawerOpen || !tt.HasText("Main chat") || !tt.HasText("Test chat") {
		t.Fatalf("cancel: open=%v texts=%v", s.DrawerOpen, tt.Texts())
	}
	if err := tt.Click("Search chats"); err != nil {
		t.Fatal(err)
	}
	tt.Type("other")
	// MyGo's search field consumes the first Escape to clear its text.
	tt.Key(0, ui.KeyEscape)
	if !tt.HasText("Test chat") || !tt.HasText("Cancel") {
		t.Fatalf("clear: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !s.DrawerOpen || !tt.HasText("Main chat") {
		t.Fatalf("escape: open=%v texts=%v", s.DrawerOpen, tt.Texts())
	}
	if err := tt.Click("Search chats"); err != nil {
		t.Fatal(err)
	}
	tt.Type("other")
	tap(370, 350)
	tt.Advance(time.Second)
	open()
	if !tt.HasText("Main chat") || !tt.HasText("Test chat") {
		t.Fatalf("stale search after reopen %v", tt.Texts())
	}
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	if len(selected) != 1 || selected[0] != store.TabSettings {
		t.Fatalf("actions %v", selected)
	}
}
