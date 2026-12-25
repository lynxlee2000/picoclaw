package shell

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
	"github.com/sipeed/picoclaw/app/internal/iosnav"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/ui/navigation"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
)

// UseNativeNavigation delegates the mobile bars and settings route to the host.
func (s *State) UseNativeNavigation(openSettings func()) {
	s.openSettings = openSettings
}

type (
	mobileDrawerKickKey struct{}
	mobileSheetKickKey  struct{}
)

func kickMobileTransition(c *ui.Context, key any, open bool) {
	st := ui.Local(c.Root(), key, func() motion.SheetTransition { return motion.SheetTransition{} })
	st.Kick(c, open)
}

func mobileDockHeight(t *ui.Theme) float32 {
	return theme.CircleSize + t.Space(7)
}

func mobileDockVisible(t *ui.Theme, s *State, contentHeight float32) bool {
	return s.displayTab() != store.TabChat || contentHeight >= t.Rem(30)+mobileDockHeight(t)
}

func mobileView(c *ui.Context, p theme.Palette, s *State, slots Slots) {
	t, l := c.Theme(), locales.In(c.Locale())
	tab := s.displayTab()
	// Keep navigation available on tall tablets and with hardware keyboards.
	// Reserve room for the composer and its picker in a short viewport.
	_, height := c.Size()
	top, _, bottom, _ := c.SafeArea()
	contentHeight := height - top - bottom
	ui.Column(c).Fill().Children(func() {
		ui.Box(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			if slots.Content != nil {
				slots.Content(c, p, true)
			}
			// Paint above the scroll viewport, below drawers and sheets.
			// Only the button itself takes touches.
			if s.openSettings != nil && tab != store.TabSettings {
				menu := navigation.CircleIconButton(c, p, "menu", l.OpenMenu()).Absolute().Left(t.Space(4)).Top(t.Space(2)).
					Background(p.Surface.Alpha(.92))
				if menu.Clicked() {
					s.DrawerOpen = true
				}
			}
		})
		if s.openSettings == nil && mobileDockVisible(t, s, contentHeight) {
			ui.Row(c).FillWidth().Justify(ui.Center).Padding(t.Space(1.5), t.Space(3), t.Space(3)).Children(func() {
				mobileDock(c, p, s)
			})
		}
	})
	sidebar := func() {
		if slots.Left != nil {
			sidebarPalette := p
			if s.openSettings != nil {
				sidebarPalette.Bg = ui.Transparent
			}
			slots.Left(c, sidebarPalette, true)
		}
		if !Mobile && s.openSettings == nil && s.DrawerOpen {
			s.handleWorkspaceShortcuts(c, slots)
		}
	}
	if s.openSettings != nil {
		if tab != store.TabSettings && !s.SheetOpen {
			nativeBarDrawer(c, s, sidebar)
		}
	} else {
		kickMobileTransition(c, mobileDrawerKickKey{}, s.DrawerOpen)
		mobile.Drawer(c, &s.DrawerOpen, mobile.DrawerOptions{Width: theme.LeftWidth}, sidebar)
	}
	wasOpen := s.SheetOpen
	if slots.Right != nil {
		kickMobileTransition(c, mobileSheetKickKey{}, s.SheetOpen)
		mobile.Sheet(c, &s.SheetOpen, mobile.SheetOptions{
			Detents:    []float32{0.55, 0.9},
			Background: &p.Surface,
			Label:      l.RightTitle(),
		}, func() {
			slots.Right(c, p, true)
		})
	}
	if wasOpen && !s.SheetOpen && slots.Stage != nil {
		slots.Stage.Close()
		s.stageID = ""
	}
}

type dockPillMatch struct{ state *State }

func mobileDock(c *ui.Context, p theme.Palette, s *State) {
	t := c.Theme()
	currentTab := s.displayTab()
	ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1)).Padding(t.Space(1.25)).Radius(theme.PillRadius).
		Material(glass.Glass{}).Background(theme.Tint(p.Surface, 0.82)).Border(1, p.LineStrong).
		Shadow(0, 4, 14, 0, p.Shadow).Children(func() {
		for _, tab := range navTabs(c) {
			active := currentTab == tab.id
			btn := ui.ButtonBase(c.Key(tab.id)).Label(tab.label).Center().Radius(theme.PillRadius).
				Size(t.Space(20), theme.CircleSize).AccessSelected(active)
			btn.Children(func() {
				if active {
					ui.Box(c.Key("dock-active-pill")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
						Radius(theme.PillRadius).Background(p.Surface2).Border(1, p.Line).
						ZIndex(-1).PassThrough().
						Transition(ui.ElementTransition{Animation: &motion.DockIndicatorSpring, Match: dockPillMatch{s}})
				}
				face := ui.Column(c).Center().Gap(t.Space(0.5))
				motion.PressScale(btn, face, 0.9)
				face.Children(func() {
					icons.Draw(c, tab.icon, t.Space(4.5), p.Text)
					ui.Text(c, tab.compact).SingleLine().FontSize(t.Rem(0.72)).Bold().TextColor(p.TextMuted)
				})
			})
			if btn.Clicked() {
				s.selectTab(tab.id)
			}
		}
	})
}

type drawerMotion struct {
	offset                    ui.Point
	width                     float32
	mounted, opening, closing bool
}

// Cover the chat edge to edge. Only the controls need safe-area padding.
func nativeBarDrawer(c *ui.Context, s *State, content func()) {
	d := &s.drawer
	if !s.DrawerOpen && !s.swiping && !d.mounted {
		return
	}
	t := c.Theme()
	top, right, bottom, left := c.SafeArea()
	top, bottom = iosnav.DrawerInsets(top, bottom)
	w, _ := c.Size()
	if w <= 0 {
		return
	}
	hidden := -w
	// Draggable stores its snap target in points. A dismiss fling can
	// still be heading for the old edge when the window rotates.
	if d.width > 0 && d.offset.X == -d.width {
		d.offset.X = hidden
	}
	d.width = w
	if !d.mounted {
		d.mounted, d.opening = true, true
		d.offset.X = hidden
	}
	ui.Overlay(c, func() {
		back := ui.Box(c).Absolute().Top(0).Bottom(0).Left(0).Right(0).Modal()
		if back.Clicked() || back.OverlayShortcut(0, ui.KeyEscape) {
			s.DrawerOpen = false
		}
		if !s.swiping && !s.DrawerOpen && !d.opening {
			d.offset.X = hidden
			d.closing = true
		} else if d.closing {
			d.offset.X = 0
			d.closing = false
		}
		back.Children(func() {
			panel := ui.Column(c).Absolute().Top(0).Bottom(0).Left(0).Width(w).Padding(top, right, bottom, left).
				Clip().Role(ui.RoleDialog)
			bounds := ui.Rect{X: hidden, W: -hidden}
			fraction := s.swipeProgress
			if s.swiping {
				d.offset.X = hidden * (1 - fraction)
				panel.Left(d.offset.X)
				d.opening = true
			} else {
				panel.Draggable(&d.offset, ui.DraggableOptions{Axis: ui.Horizontal, Bounds: &bounds, Rigid: true, Snap: ui.Nearest(ui.Point{}, ui.Point{X: hidden})})
				fraction = min(1, max(0, 1-panel.DragOffset().X/hidden))
			}
			s.drawerProgress = fraction * fraction * (3 - 2*fraction)
			panel.Children(func() {
				content()
				// Keep the right edge available even above a scrolling list.
				if ui.ButtonBase(c.Key("dismiss-drawer")).Absolute().Top(top + 72).Right(0).Bottom(80 + bottom).Width(44).Label(locales.In(c.Locale()).CloseMenu()).Clicked() {
					s.DrawerOpen = false
				}
			})
			// Unclaimed taps on the panel dismiss it, including gaps between rows.
			if panel.Clicked() {
				s.DrawerOpen = false
			}
			// Blur behind the overlay rather than rasterizing the chat tree.
			// A rasterized subtree cannot preserve the UIKit glass cutout.
			if s.drawerProgress > 0 {
				// Keep the mask in screen coordinates. Its alpha varies only
				// the blur radius (18–4.5 pt at full travel), not the tint.
				back.Material(glass.Blur{
					Radius: 18 * s.drawerProgress,
					Mask: &ui.LinearGradient{
						Angle: 90, From: ui.RGB(0, 0, 0), To: ui.RGBA(0, 0, 0, .25),
					},
				})
			}
			panel.Opacity(min(1, fraction*1.6))
			scrim := ui.RGB(0, 0, 0)
			if !t.Dark {
				scrim = ui.RGB(255, 255, 255)
			}
			back.Background(scrim.Alpha(.58 * s.drawerProgress))
			if s.swiping {
				return
			}
			if d.opening {
				d.offset.X = hidden
				if s.DrawerOpen {
					d.offset.X = 0
				}
				d.opening = false
				c.AnimationFrame()
			} else if !panel.Dragging() && d.offset.X < 0 && fraction < .002 {
				s.DrawerOpen = false
				s.drawerProgress = 0
				*d = drawerMotion{}
				c.AnimationFrame()
			}
		})
	})
}

// DrawerProgress includes the closing animation, after the user dismissed the panel.
func (s *State) DrawerProgress() float32 { return s.drawerProgress }

// ResetDrawer cancels a gesture when another view takes over navigation.
func (s *State) ResetDrawer() {
	s.drawer = drawerMotion{}
	s.DrawerOpen, s.swiping = false, false
	s.drawerProgress, s.swipeProgress = 0, 0
}

// SwipeDrawer follows UIKit's horizontal pan, then lets the drawer spring
// from the last displayed offset to the chosen edge.
func (s *State) SwipeDrawer(progress float32, ended, commit bool) {
	if s.Tab != store.TabChat || s.SheetOpen || s.full || s.DrawerOpen || (ended && !s.swiping) {
		return
	}
	s.swiping = !ended
	s.swipeProgress = min(1, max(0, progress))
	if ended {
		s.DrawerOpen = commit
	}
}
