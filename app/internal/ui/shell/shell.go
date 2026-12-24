// Package shell provides the minimal structural layout for desktop and mobile
// without locking in page contents.
package shell

import (
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/navigation"
	"github.com/sipeed/picoclaw/app/internal/ui/settings"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
)

// Mobile selects the input idiom independently of window width or the
// availability of a local Gateway.
const Mobile = runtime.GOOS == "ios" || runtime.GOOS == "android"

var slotTitleFade = ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseInOut}

// Slots defines the three independent content regions of the application skeleton.
type Stage interface {
	ActiveID() string
	Suspend()
	Close()
	View(*ui.Context, theme.Palette, *bool, func())
}
type Slots struct {
	NativeSettingsList bool
	Settings           *settings.View
	BeforeSettings     func()
	CloseSettings      func()

	Stage   Stage
	Left    func(c *ui.Context, p theme.Palette, narrow bool)
	Content func(c *ui.Context, p theme.Palette, narrow bool)
	Right   func(c *ui.Context, p theme.Palette, narrow bool)
}

// State holds only shell-level layout and navigation state.
type State struct {
	previous       store.NavTab
	activeSettings *settings.View
	beforeSettings func()

	openSettings    func() // Set when UIKit owns the navigation bars and stack.
	drawer          drawerMotion
	drawerProgress  float32
	swiping         bool
	swipeProgress   float32
	stageID         string
	full, wasNarrow bool
	Tab             store.NavTab
	LeftWidth       float32
	RightWidth      float32
	RightOpen       bool
	DrawerOpen      bool
	SheetOpen       bool
	ThemeMode       theme.Mode
	Language        string
}

// New returns a State initialized with default proportions.
func New() *State {
	return &State{
		Tab:        store.TabChat,
		LeftWidth:  theme.LeftWidth,
		RightWidth: theme.RightWidth,
		RightOpen:  false,
	}
}

type tabItem struct {
	id      store.NavTab
	icon    string
	label   string
	compact string
}

func navTabs(c *ui.Context) []tabItem {
	l := locales.In(c.Locale())
	return []tabItem{
		{id: store.TabChat, icon: "chat", label: l.Chat(), compact: l.Chat()},
		{id: store.TabFeed, icon: "feed", label: l.Feed(), compact: l.Feed()},
		{id: store.TabExplore, icon: "grid", label: l.Explore(), compact: l.ExploreCompact()},
	}
}

func effectiveDark(c *ui.Context, s *State) bool {
	if s.ThemeMode == theme.ModeLight {
		return false
	}
	if s.ThemeMode == theme.ModeDark {
		return true
	}
	return c.Theme().Dark
}

// View renders the responsive shell (desktop rail + three-pane layout, or
// narrow/mobile shell) using the supplied region slots.
func View(c *ui.Context, s *State, slots Slots) {
	if s.LeftWidth <= 0 {
		s.LeftWidth = theme.LeftWidth
	}
	if s.RightWidth <= 0 {
		s.RightWidth = theme.RightWidth
	}
	s.activeSettings = slots.Settings
	s.beforeSettings = slots.BeforeSettings
	dark := effectiveDark(c, s)
	accent := 0
	if slots.Settings != nil {
		pref := slots.Settings.Prefs.Value
		accent = pref.Accent
		switch pref.Appearance {
		case "light":
			dark = false
		case "dark":
			dark = true
		case "system":
			dark = c.Theme().Dark
		}
	}
	t, p := theme.BuildAccent(dark, accent)
	w, _ := c.Size()
	narrow := s.openSettings != nil || Mobile || (w > 0 && w < theme.NarrowWidth)
	root := ui.Themed(c, t).Fill()
	if s.Tab == store.TabSettings && slots.Settings != nil {
		root.Children(func() {
			closeSettings := func() {
				if slots.CloseSettings != nil {
					slots.CloseSettings()
					return
				}
				s.Tab = s.previous
			}
			if slots.NativeSettingsList {
				slots.Settings.RenderNativeList(c, p, closeSettings)
			} else {
				slots.Settings.Render(c, p, narrow, s.openSettings != nil, closeSettings)
			}
			toastViewport(c, p, s, narrow)
		})
		return
	}
	var fullscreen func()
	if stage := slots.Stage; stage != nil {
		id := stage.ActiveID()
		if id != "" {
			if s.stageID != id {
				s.full = false
			}
			if !narrow && s.RightWidth == theme.RightWidth {
				s.RightWidth = max(380, w*.46)
			}
			s.RightOpen, s.SheetOpen = !s.full && !narrow, !s.full && narrow
			closeStage := func() { stage.Close(); s.full, s.RightOpen, s.SheetOpen = false, false, false; s.stageID = "" }
			if !s.full {
				slots.Right = func(c *ui.Context, p theme.Palette, _ bool) { stage.View(c, p, &s.full, closeStage) }
			} else {
				fullscreen = func() {
					top := float32(0)
					if !narrow {
						top = desktopTopBandHeight(c.TitleBar())
					} else {
						top, _, _, _ = c.SafeArea()
					}
					ui.Column(c).Fill().Background(p.Surface).PaddingTop(top).ContentTransition(ui.ContentTransition{Animation: &slotTitleFade}).Children(func() {
						stage.View(c, p, &s.full, closeStage)
					})
				}
			}
		} else {
			if s.stageID != "" {
				s.RightOpen, s.SheetOpen = false, false
			}
			stage.Suspend()
			s.full = false
		}
		s.stageID, s.wasNarrow = id, narrow
	}
	// A sheet or full-screen Stage can interrupt UIKit before the pan ends.
	if s.openSettings != nil && (s.SheetOpen || s.full) {
		s.ResetDrawer()
	}
	root.Children(func() {
		if fullscreen != nil {
			fullscreen()
			toastViewport(c, p, s, narrow)
			return
		}
		if narrow {
			mobileView(c, p, s, slots)
		} else {
			desktopView(c, p, s, slots)
		}
		toastViewport(c, p, s, narrow)
	})
}

// DefaultSlots returns clean structural placeholders for Left, Content, and Right
// so each region can be redesigned and swapped in independently.
func DefaultSlots(s *State) Slots {
	return WithChat(s, nil)
}

// Chat supplies the conversation and its navigation. A selection in the
// sidebar dismisses the mobile drawer.
type Chat interface {
	View(*ui.Context, theme.Palette, bool)
	Sidebar(*ui.Context, theme.Palette, bool) bool
	Title(locales.Messages) string
}

func WithChat(s *State, chat Chat) Slots {
	return Slots{
		Left: func(c *ui.Context, p theme.Palette, narrow bool) {
			t, l := c.Theme(), locales.In(c.Locale())
			sidebar := func() {
				if s.Tab == store.TabChat && chat != nil {
					if chat.Sidebar(c, p, narrow) {
						s.DrawerOpen = false
					}
					return
				}
				slotPlaceholder(c, p, l.LeftTitle(), l.LeftHint()).MarginX(t.Space(3))
			}
			if !narrow {
				topBand := desktopTopBandHeight(c.TitleBar())
				ui.Column(c).Fill().Background(p.Bg).Children(func() {
					ui.Box(c).FillWidth().Height(topBand).DragWindow()
					ui.Column(c).Grow(1).MinHeight(0).FillWidth().PaddingBottom(t.Space(3)).Children(sidebar)
				})
				return
			}
			drawer := ui.Column(c).Fill().Padding(t.Space(4), 0, t.Space(3)).Gap(t.Space(3))
			if s.openSettings == nil {
				drawer.Background(p.Bg)
			}
			drawer.Children(func() {
				if s.openSettings == nil {
					ui.Text(c, l.Brand()).FontSize(t.Rem(1.15)).Bold().TextColor(p.Text).PaddingX(t.Space(4))
					ui.Divider(c).MarginX(t.Space(3))
				}
				ui.Column(c).Grow(1).MinHeight(0).FillWidth().Children(sidebar)
				ui.Divider(c).MarginX(t.Space(3))
				navigation.Group(c.Key("drawer-settings"), p, func(style navigation.Style) {
					active := s.Tab == store.TabSettings
					btn := ui.ButtonBase(c.Key("mobile-settings")).FillWidth().MinHeight(theme.CircleSize).
						PaddingX(t.Space(3)).AccessSelected(active).Label(l.Settings())
					iconColor := style(btn, active)
					btn.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2.5)).Children(func() {
							navigation.DrawIcon(c, btn, "settings", iconColor)
							ui.Text(c, l.Settings()).FontSize(t.Rem(0.95)).TextColor(iconColor)
						})
					})
					if btn.Clicked() {
						s.DrawerOpen = false
						if s.openSettings != nil {
							s.openSettings()
						} else {
							s.enterSettings(s.activeSettings)
						}
					}
				}).FillWidth().PaddingX(t.Space(3))
			})
		},
		Content: func(c *ui.Context, p theme.Palette, narrow bool) {
			t, l := c.Theme(), locales.In(c.Locale())
			title := l.Chat()
			switch s.Tab {
			case store.TabFeed:
				title = l.Feed()
			case store.TabExplore:
				title = l.Explore()
			case store.TabSettings:
				title = l.Settings()
			}
			body := func() {
				content := ui.Column(c).Grow(1).MinHeight(0).FillWidth()
				if !narrow {
					content.PaddingBottom(t.Space(4))
				}
				if s.Tab == store.TabChat && chat != nil {
					content.Children(func() { chat.View(c, p, narrow) })
					return
				}
				content.PaddingX(t.Space(4)).Children(func() {
					if s.openSettings != nil && (s.Tab == store.TabFeed || s.Tab == store.TabExplore) {
						if s.Tab == store.TabExplore {
							title = l.ExploreCompact()
						}
						ui.Row(c).FillWidth().PaddingLeft(theme.CircleSize + t.Space(3)).PaddingTop(t.Space(2)).MinHeight(theme.CircleSize + t.Space(2)).AlignItems(ui.Center).Children(func() {
							ui.Text(c, title).FontSize(t.Rem(2.15)).Bold().TextColor(p.Text)
						})
						return
					}
					slotPlaceholder(c, p, title, l.ContentHint())
				})
			}
			if !narrow {
				bar := c.TitleBar()
				topBand := desktopTopBandHeight(bar)
				ui.Column(c).Fill().Background(p.Bg).Children(func() {
					ui.Box(c).FillWidth().Height(topBand).DragWindow()
					body()
				})
				return
			}
			if s.openSettings != nil {
				ui.Column(c).Fill().Background(p.Bg).Children(body)
				return
			}
			ui.Column(c).Fill().Background(p.Bg).PaddingY(t.Space(3)).Gap(t.Space(3)).Children(func() {
				ui.Row(c).FillWidth().PaddingX(t.Space(4)).AlignItems(ui.Center).Children(func() {
					if navigation.CircleIconButton(c, p, "menu", l.OpenMenu()).Clicked() {
						s.DrawerOpen = true
					}
					if s.Tab == store.TabChat && chat != nil {
						ui.Row(c).Grow(1).MinWidth(0).Center().Padding(0, t.Space(2)).Children(func() {
							ui.Text(c, chat.Title(l)).Bold().SingleLine().Ellipsis("…")
						})
					} else if s.Tab == store.TabSettings {
						ui.Row(c).Grow(1).MinWidth(0).Center().Padding(0, t.Space(2)).Children(func() {
							ui.Text(c, title).Bold().SingleLine().Ellipsis("…")
						})
					} else {
						ui.Spacer(c)
					}
					ui.Box(c).Size(theme.CircleSize, theme.CircleSize)
				})
				body()
			})
		},
	}
}

func slotPlaceholder(c *ui.Context, p theme.Palette, title, hint string) ui.Element {
	t := c.Theme()
	return ui.Column(c).Grow(1).AlignSelf(ui.Stretch).Center().Padding(t.Space(4)).Radius(t.Radius).
		Border(1, p.Line).BorderStyle(ui.BorderDashed).Gap(t.Space(1.5)).Children(func() {
		ui.Text(c, title).FontSize(t.Rem(1.05)).Bold().TextColor(p.Text).
			ContentTransition(ui.ContentTransition{Animation: &slotTitleFade})
		ui.Text(c, hint).FontSize(t.Rem(0.9)).TextColor(p.TextMuted)
	})
}

func (s *State) enterSettings(v *settings.View) {
	if s.beforeSettings != nil {
		s.beforeSettings()
	}
	s.previous = s.Tab
	s.DrawerOpen = false
	s.Tab = store.TabSettings
	if v != nil {
		v.Open()
	}
}

func (s *State) ConfigureModels() {
	if s.activeSettings == nil {
		return
	}
	if s.openSettings != nil {
		s.openSettings()
	} else {
		s.enterSettings(s.activeSettings)
	}
	s.activeSettings.ShowModels()
}
