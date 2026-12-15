// Package shell provides the minimal structural layout for desktop and mobile
// without locking in page contents.
package shell

import (
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
)

// Mobile selects the input idiom independently of window width or the
// availability of a local Gateway.
const Mobile = runtime.GOOS == "ios" || runtime.GOOS == "android"

const iconPressScale = 0.88

var slotTitleFade = ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseInOut}

// Slots defines the three independent content regions of the application skeleton.
type Slots struct {
	Left    func(c *ui.Context, p theme.Palette, narrow bool)
	Content func(c *ui.Context, p theme.Palette, narrow bool)
	Right   func(c *ui.Context, p theme.Palette, narrow bool)
}

// State holds only shell-level layout and navigation state.
type State struct {
	Tab        store.NavTab
	LeftWidth  float32
	RightWidth float32
	RightOpen  bool
	DrawerOpen bool
	SheetOpen  bool
	ThemeMode  theme.Mode
	Language   string
}

// New returns a State initialized with default proportions.
func New() *State {
	return &State{
		Tab:        store.TabChat,
		LeftWidth:  theme.LeftWidth,
		RightWidth: theme.RightWidth,
		RightOpen:  true,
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
	t, p := theme.Build(effectiveDark(c, s))
	w, _ := c.Size()
	narrow := Mobile || (w > 0 && w < theme.NarrowWidth)
	ui.Themed(c, t).Fill().Background(p.Bg).Children(func() {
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
			ui.Column(c).Fill().Background(p.Bg).Padding(t.Space(4), 0, t.Space(3)).Gap(t.Space(3)).Children(func() {
				ui.Text(c, l.Brand()).FontSize(t.Rem(1.15)).Bold().TextColor(p.Text).PaddingX(t.Space(4))
				ui.Divider(c).MarginX(t.Space(3))
				sidebar()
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
					slotPlaceholder(c, p, title, l.ContentHint())
				})
			}
			if !narrow {
				bar := c.TitleBar()
				topBand := desktopTopBandHeight(bar)
				rightPad := t.Space(4)
				if !s.RightOpen && bar.Right > 0 {
					rightPad = bar.Right + t.Space(3)
				}
				ui.Column(c).Fill().Background(p.Bg).Children(func() {
					ui.Row(c).FillWidth().Height(topBand).Padding(0, rightPad, 0, t.Space(4)).
						AlignItems(ui.Center).DragWindow().Children(func() {
						ui.Spacer(c)
						if !s.RightOpen {
							if compactIconButton(c, p, "panel", l.ToggleRight()).Clicked() {
								s.RightOpen = true
							}
						}
					})
					body()
				})
				return
			}
			ui.Column(c).Fill().Background(p.Bg).PaddingY(t.Space(3)).Gap(t.Space(3)).Children(func() {
				ui.Row(c).FillWidth().PaddingX(t.Space(4)).AlignItems(ui.Center).Children(func() {
					if circleIconButton(c, p, "menu", l.OpenMenu()).Clicked() {
						s.DrawerOpen = true
					}
					if s.Tab == store.TabChat && chat != nil {
						ui.Row(c).Grow(1).MinWidth(0).Center().Padding(0, t.Space(2)).Children(func() {
							ui.Text(c, chat.Title(l)).Bold().SingleLine().Ellipsis("…")
						})
					} else {
						ui.Spacer(c)
					}
					if circleIconButton(c, p, "panel", l.ToggleRight()).Clicked() {
						s.SheetOpen = true
					}
				})
				body()
			})
		},
		Right: func(c *ui.Context, p theme.Palette, narrow bool) {
			t, l := c.Theme(), locales.In(c.Locale())
			if !narrow {
				bar := c.TitleBar()
				topBand := desktopTopBandHeight(bar)
				rightPad := t.Space(4)
				if bar.Right > 0 {
					rightPad = bar.Right + t.Space(3)
				}
				ui.Column(c).Fill().Background(p.Surface).Children(func() {
					ui.Row(c).FillWidth().Height(topBand).Padding(0, rightPad, 0, t.Space(3)).
						AlignItems(ui.Center).Gap(t.Space(2)).DragWindow().Children(func() {
						if compactIconButton(c, p, "chev-r", l.HideRight()).Clicked() {
							s.RightOpen = false
						}
						ui.Text(c, l.RightTitle()).FontSize(t.Rem(0.95)).Bold().TextColor(p.Text)
						ui.Spacer(c)
					})
					ui.Divider(c)
					ui.Column(c).Grow(1).FillWidth().Padding(t.Space(3), t.Space(4), t.Space(4), t.Space(4)).Children(func() {
						slotPlaceholder(c, p, l.RightTitle(), l.RightHint())
					})
				})
				return
			}
			ui.Column(c).Fill().Background(p.Surface).Padding(t.Space(3), t.Space(4)).Gap(t.Space(3)).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
					if circleIconButton(c, p, "x", l.HideRight()).Clicked() {
						s.SheetOpen = false
					}
					ui.Text(c, l.RightTitle()).FontSize(t.Rem(1.0)).Bold().TextColor(p.Text)
					ui.Spacer(c)
				})
				ui.Divider(c)
				slotPlaceholder(c, p, l.RightTitle(), l.RightHint())
			})
		},
	}
}

func circleIconButton(c *ui.Context, p theme.Palette, icon, label string) ui.Element {
	t := c.Theme()
	btn := ui.ButtonBase(c).Size(theme.CircleSize, theme.CircleSize).Radius(theme.PillRadius).
		Background(p.Surface).Border(1, p.LineStrong).Shadow(0, 1, 3, 0, p.Shadow).
		Center().Label(label).Tooltip(label)
	btn.Children(func() {
		motion.PressScale(btn, icons.Draw(c, icon, t.Space(4.5), p.Text), iconPressScale)
	})
	return btn
}

func compactIconButton(c *ui.Context, p theme.Palette, icon, label string) ui.Element {
	t := c.Theme()
	btn := ui.ButtonBase(c).Size(30, 30).Radius(theme.PillRadius).
		Background(p.Surface).Border(1, p.LineStrong).Shadow(0, 1, 2, 0, p.Shadow).
		Center().Label(label).Tooltip(label)
	btn.Children(func() {
		motion.PressScale(btn, icons.Draw(c, icon, t.Space(4), p.Text), iconPressScale)
	})
	return btn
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
