package navigation

import (
	"runtime"

	"github.com/egoist/mygo/ui"
)

// KeyCombo pairs modifiers with a key for alternate shortcut bindings.
type KeyCombo struct {
	Mods ui.Modifiers
	Key  ui.Key
}

// Shortcut describes a keyboard shortcut binding shared by buttons,
// window-level handlers, tooltips, accessibility metadata, and native menus.
type Shortcut struct {
	Mods        ui.Modifiers
	Key         ui.Key
	Alt         []KeyCombo
	Accelerator string
	Repeatable  bool
}

var (
	// ShortcutSettings opens application settings (Cmd+, on macOS, Ctrl+, elsewhere).
	ShortcutSettings = Shortcut{
		Mods:        ui.Cmd,
		Key:         ui.KeyComma,
		Accelerator: "CmdOrCtrl+,",
	}
	// ShortcutBack navigates backward in history.
	ShortcutBack = Shortcut{
		Mods:        ui.Cmd,
		Key:         ui.KeyBracketLeft,
		Alt:         historyBackAlternates(),
		Accelerator: "CmdOrCtrl+[",
	}
	// ShortcutForward navigates forward in history.
	ShortcutForward = Shortcut{
		Mods:        ui.Cmd,
		Key:         ui.KeyBracketRight,
		Alt:         historyForwardAlternates(),
		Accelerator: "CmdOrCtrl+]",
	}
	// ShortcutToggleSidebar collapses or expands the sidebar.
	ShortcutToggleSidebar = Shortcut{
		Mods:        ui.Cmd,
		Key:         ui.KeyB,
		Accelerator: "CmdOrCtrl+B",
	}
	// ShortcutChat switches to the Chat destination.
	ShortcutChat = Shortcut{
		Mods:        ui.Cmd,
		Key:         ui.Key1,
		Accelerator: "CmdOrCtrl+1",
	}
	// ShortcutFeed switches to the Feed destination.
	ShortcutFeed = Shortcut{
		Mods:        ui.Cmd,
		Key:         ui.Key2,
		Accelerator: "CmdOrCtrl+2",
	}
	// ShortcutExplore switches to the Explore destination.
	ShortcutExplore = Shortcut{
		Mods:        ui.Cmd,
		Key:         ui.Key3,
		Accelerator: "CmdOrCtrl+3",
	}
	// ShortcutNewChat starts a new chat conversation.
	ShortcutNewChat = Shortcut{
		Mods:        ui.Cmd,
		Key:         ui.KeyN,
		Accelerator: "CmdOrCtrl+N",
	}
	// ShortcutSearch focuses the active view's search field.
	ShortcutSearch = Shortcut{
		Mods: ui.Cmd,
		Key:  ui.KeyF,
	}

	// FavoriteModelShortcuts switches to pinned favorite models 1..4 without
	// colliding with Cmd+1..3 workspace tab shortcuts.
	FavoriteModelShortcuts = [4]Shortcut{
		{Mods: ui.Cmd | ui.Shift, Key: ui.Key1, Accelerator: "CmdOrCtrl+Shift+1"},
		{Mods: ui.Cmd | ui.Shift, Key: ui.Key2, Accelerator: "CmdOrCtrl+Shift+2"},
		{Mods: ui.Cmd | ui.Shift, Key: ui.Key3, Accelerator: "CmdOrCtrl+Shift+3"},
		{Mods: ui.Cmd | ui.Shift, Key: ui.Key4, Accelerator: "CmdOrCtrl+Shift+4"},
	}
)

func historyBackAlternates() []KeyCombo {
	if runtime.GOOS == "darwin" {
		return []KeyCombo{{Key: ui.KeyBack}}
	}
	return []KeyCombo{{Key: ui.KeyBack}, {Mods: ui.Alt, Key: ui.KeyLeft}}
}

func historyForwardAlternates() []KeyCombo {
	if runtime.GOOS == "darwin" {
		return []KeyCombo{{Key: ui.KeyForward}}
	}
	return []KeyCombo{{Key: ui.KeyForward}, {Mods: ui.Alt, Key: ui.KeyRight}}
}

// Text returns the platform-formatted shortcut label (e.g. "⌘," or "Ctrl+,").
func (s Shortcut) Text() string {
	if s.Key == ui.KeyUnknown {
		return ""
	}
	return ui.ShortcutText(s.Mods, s.Key)
}

// Tooltip formats a button tooltip with its shortcut hint appended when present.
func (s Shortcut) Tooltip(label string) string {
	if text := s.Text(); text != "" {
		return label + "  " + text
	}
	return label
}

// Decorate attaches accessibility shortcut metadata and a shortcut-aware tooltip
// to el while keeping label as the accessible description so screen readers do
// not read the key twice.
func (s Shortcut) Decorate(el ui.Element, label string, desktop bool) ui.Element {
	if !desktop || s.Key == ui.KeyUnknown {
		return el.Tooltip(label)
	}
	el.KeyShortcuts(s.Mods, s.Key)
	for _, alt := range s.Alt {
		if alt.Key != ui.KeyUnknown && alt.Key != ui.KeyBack && alt.Key != ui.KeyForward {
			el.KeyShortcuts(alt.Mods, alt.Key)
		}
	}
	if text := s.Text(); text != "" {
		return el.Description(label).Tooltip(label + "  " + text)
	}
	return el.Tooltip(label)
}

// Pressed reports whether the primary shortcut or any alternate key combo was
// triggered in the window on this build pass.
func (s Shortcut) Pressed(c *ui.Context) bool {
	if s.Key == ui.KeyUnknown {
		return false
	}
	if s.match(c, s.Mods, s.Key) {
		return true
	}
	for _, alt := range s.Alt {
		if s.match(c, alt.Mods, alt.Key) {
			return true
		}
	}
	return false
}

func (s Shortcut) match(c *ui.Context, mods ui.Modifiers, key ui.Key) bool {
	if !c.Shortcut(mods, key) {
		return false
	}
	return s.Repeatable || !c.ShortcutRepeated()
}
