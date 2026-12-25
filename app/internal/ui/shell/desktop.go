package shell

import (
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/ui/navigation"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
)

type seamOvershootKey struct{}

func desktopView(c *ui.Context, p theme.Palette, s *State, slots Slots) {
	type tabTransitionKey struct {
		tab store.NavTab
		seq uint64
	}
	tab := s.displayTab()
	bar := c.TitleBar()
	topBand := desktopTopBandHeight(bar)
	winW, _ := c.Size()
	rootRow := ui.Row(c.Key("desktop-root")).Fill()
	targetOpen := float32(1)
	if s.LeftCollapsed {
		targetOpen = 0
	}
	sidebarOpen := rootRow.AnimateTo("left-sidebar-open", targetOpen, navigation.SidebarSpring)
	rightTarget := float32(0)
	if slots.Right != nil && s.RightOpen {
		rightTarget = 1
	}
	rightOpen := rootRow.AnimateTo("right-stage-open", rightTarget, motion.StageSpring)

	totalW := rootRow.LayoutBounds().W
	if totalW <= 0 {
		totalW = winW
	}
	const (
		leftMin  float32 = 210
		mainMin  float32 = 360
		stageMin float32 = 380
		chatMin  float32 = 240
	)
	shownLeft := max(s.LeftWidth, leftMin)
	if totalW > 0 {
		shownLeft = min(shownLeft, max(leftMin, totalW-mainMin))
	}
	leftActive := !s.LeftCollapsed && sidebarOpen >= 0.998
	leftShownW := float32(0)
	if sidebarOpen > 0.002 {
		leftShownW = shownLeft * sidebarOpen
		if leftActive {
			leftShownW = shownLeft
		}
	}
	mainTotalW := max(0, totalW-leftShownW)
	shownRight := max(s.RightWidth, stageMin)
	if mainTotalW > 0 {
		shownRight = min(shownRight, max(stageMin, mainTotalW-chatMin))
	}
	rightActive := slots.Right != nil && s.RightOpen && rightOpen >= 0.998

	rootRow.Children(func() {
		if sidebarOpen > 0.002 {
			ui.Box(c.Key("left-sidebar-clip")).Width(leftShownW).Shrink(0).FillHeight().Clip().Children(func() {
				inner := ui.Box(c.Key("left-sidebar-inner")).Width(shownLeft).FillHeight().IgnoreInput(s.LeftCollapsed)
				if !leftActive {
					inner.Translate(-(1-sidebarOpen)*shownLeft, 0).Opacity(sidebarOpen)
				}
				inner.Children(func() {
					desktopSidebar(c, p, s, slots, topBand)
				})
			})
			if leftActive {
				desktopResizeSeam(c.Key("left-split-seam"), &s.LeftWidth, shownLeft, totalW, leftMin, mainMin, 1)
			}
		}

		// Checked against MyGo v0.11.1 ui.Split (ui/split.go) and keyedID
		// (ui/context.go): swapping between ui.Split and ui.Row across collapsed,
		// animating, and expanded states changes mainPane/content()'s parent ID,
		// unmounting chat.View and firing OnUnmount (canceling voice recording
		// and resetting focus). Keeping one keyed Row + overlay resize seams
		// preserves a single stable ancestor chain across all three states.
		ui.Row(c.Key("desktop-main-pane")).Grow(1).MinWidth(0).FillHeight().Children(func() {
			ui.Box(c.Key("desktop-content-slot")).Grow(1).MinWidth(0).FillHeight().Children(func() {
				enterX := float32(0)
				if s.navDir > 0 {
					enterX = 18
				} else if s.navDir < 0 {
					enterX = -18
				}
				stage := ui.Box(c.Key("tab-stage")).Fill().Clip()
				if s.workspaceSeq > 0 {
					stage.ChildExit(ui.Motion{X: -enterX})
				}
				stage.Children(func() {
					box := ui.Box(c.Key(tabTransitionKey{tab, s.workspaceSeq})).Absolute().Top(0).Left(0).Right(0).Bottom(0)
					if s.workspaceSeq > 0 {
						box.Transition(ui.ElementTransition{
							Colors:    true,
							Animation: &navigation.NavSlide,
							Enter:     &ui.Motion{X: enterX, Opacity: 0},
							Exit:      &ui.Motion{X: -enterX, Opacity: 0},
						})
					}
					box.Children(func() {
						if slots.Content != nil {
							slots.Content(c, p, false)
						}
					})
				})
			})

			if slots.Right != nil && rightOpen > 0.002 {
				if rightActive {
					desktopResizeSeam(c.Key("right-split-seam"), &s.RightWidth, shownRight, mainTotalW, stageMin, chatMin, -1)
				}
				rightW := shownRight * rightOpen
				if rightActive {
					rightW = shownRight
				}
				ui.Box(c.Key("right-stage-clip")).Width(rightW).Shrink(0).FillHeight().Clip().Children(func() {
					inner := ui.Box(c.Key("right-stage-inner")).Width(shownRight).FillHeight().IgnoreInput(!s.RightOpen)
					if !rightActive {
						inner.Translate((1-rightOpen)*shownRight, 0).Opacity(rightOpen)
					}
					inner.Children(func() {
						ui.Box(c).Fill().BorderWidth(0, 0, 0, 1).BorderColor(p.Line).Children(func() {
							slots.Right(c, p, false)
						})
					})
				})
			}
		})
	})
	ui.Row(c.Key("desktop-titlebar-nav")).Absolute().Top(0).Left(navigation.TitleBarLeftPad(c, bar)).Height(topBand).AlignItems(ui.Center).Children(func() {
		s.renderTitleBarNav(c, p, true, false)
	})
}

func desktopResizeSeam(c *ui.Context, size *float32, shown, total, minSelf, minOther, toward float32) {
	t := c.Theme()
	grip := t.Space(1.5)
	seam := ui.Box(c).Width(0).FillHeight().Shrink(0).ZIndex(5)
	seam.Children(func() {
		handle := ui.Box(c.Key("handle")).Absolute().Top(0).Bottom(0).Left(-grip / 2).Width(grip).
			Focusable().Role(ui.RoleSplitter).Cursor(ui.CursorResizeEW)
		dx, _, held := handle.Dragged()
		overshoot := ui.Local(handle, seamOvershootKey{}, func() float32 { return 0 })
		clamp := func(v float32) float32 {
			if total <= 0 {
				return max(v, minSelf)
			}
			return min(max(v, minSelf), max(minSelf, total-minOther))
		}
		if !held {
			*overshoot = 0
		} else if dx != 0 {
			want := shown + dx*toward + *overshoot
			clamped := clamp(want)
			*overshoot = want - clamped
			if clamped != *size {
				*size = clamped
			}
		}
		if handle.Shortcut(0, ui.KeyLeft) {
			if next := clamp(shown - toward*t.Space(2.5)); next != *size {
				*size = next
			}
		}
		if handle.Shortcut(0, ui.KeyRight) {
			if next := clamp(shown + toward*t.Space(2.5)); next != *size {
				*size = next
			}
		}
		handle.Draw(func(p *ui.Painter, r ui.Rect) {
			if held || handle.Hovered() || handle.FocusVisible() {
				p.Fill(ui.Rect{X: r.X + (r.W-1)/2, Y: r.Y, W: 1, H: r.H}, t.Accent, 0)
			}
		})
	})
}

func (s *State) renderTitleBarNav(c *ui.Context, p theme.Palette, showSidebarToggle, narrowDrawer bool) {
	l := locales.In(c.Locale())
	sidebarLabel := l.PrefHideSidebar()
	sidebarCollapsed := s.LeftCollapsed
	onToggle := func() { s.LeftCollapsed = !s.LeftCollapsed }
	if narrowDrawer {
		sidebarLabel = l.OpenMenu()
		sidebarCollapsed = s.DrawerOpen
		onToggle = func() { s.DrawerOpen = !s.DrawerOpen }
	} else if s.LeftCollapsed {
		sidebarLabel = l.PrefShowSidebar()
	}
	navigation.TitleBarNav(c, p, navigation.TitleBarControls{
		ShowSidebarToggle: showSidebarToggle,
		SidebarCollapsed:  sidebarCollapsed,
		SidebarLabel:      sidebarLabel,
		OnToggleSidebar:   onToggle,
		BackLabel:         l.PrefBack(),
		BackDisabled:      !s.canGoBack(),
		OnBack:            func() { s.applyHistory(-1) },
		ForwardLabel:      l.PrefForward(),
		ForwardDisabled:   !s.canGoForward(),
		OnForward:         func() { s.applyHistory(1) },
	})
}

func tabShortcut(tab store.NavTab) navigation.Shortcut {
	switch tab {
	case store.TabChat:
		return navigation.ShortcutChat
	case store.TabFeed:
		return navigation.ShortcutFeed
	case store.TabExplore:
		return navigation.ShortcutExplore
	default:
		return navigation.Shortcut{}
	}
}

// desktopSidebar combines primary destination navigation, the active tab's
// contextual sidebar slot, and the Settings footer into a single unified
// sidebar that mirrors the Settings navigation column.
func desktopSidebar(c *ui.Context, p theme.Palette, s *State, slots Slots, topBand float32) {
	t := c.Theme()
	navPad := t.Space(3)
	currentTab := s.displayTab()
	ui.Column(c.Key("desktop-sidebar")).Fill().Background(p.Bg).BorderWidth(0, 1, 0, 0).BorderColor(p.Line).Children(func() {
		ui.Box(c).FillWidth().Height(topBand).DragWindow()
		ui.Column(c.Key("desktop-sidebar-nav")).FillWidth().Padding(t.Space(2), navPad, 0).Children(func() {
			navigation.Group(c.Key("desktop-nav"), p, func(style navigation.Style) {
				for _, tab := range navTabs(c) {
					selected := currentTab == tab.id
					btn := ui.ButtonBase(c.Key(tab.id)).FillWidth().MinHeight(t.Space(10.5)).PaddingX(t.Space(3)).
						Gap(t.Space(3)).AccessSelected(selected).Label(tab.label)
					tabShortcut(tab.id).Decorate(btn, tab.label, true)
					ink := style(btn, selected)
					btn.Children(func() {
						navigation.DrawIcon(c, btn, tab.icon, ink).Size(t.Space(5), t.Space(5))
						text := ui.Text(c, tab.label).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
						if selected {
							text.FontWeight(600)
						}
					})
					if btn.Clicked() {
						s.selectTab(tab.id)
					}
				}
			}).FillWidth().Gap(t.Space(.5))
		})
		ui.Divider(c).Margin(t.Space(2.5), navPad, t.Space(2))
		ui.Column(c.Key("desktop-sidebar-body")).Grow(1).MinHeight(0).FillWidth().Children(func() {
			if slots.Left != nil {
				slots.Left(c, p, false)
			}
		})
		if s.activeSettings != nil {
			ui.Column(c.Key("desktop-sidebar-footer")).FillWidth().Padding(t.Space(1.5), navPad, t.Space(3)).Gap(t.Space(2)).Children(func() {
				ui.Divider(c)
				navigation.Group(c.Key("desktop-settings"), p, func(style navigation.Style) {
					label := locales.In(c.Locale()).Settings()
					btn := ui.ButtonBase(c.Key(store.TabSettings)).FillWidth().MinHeight(t.Space(10.5)).PaddingX(t.Space(3)).
						Gap(t.Space(3)).AccessSelected(false).Label(label)
					navigation.ShortcutSettings.Decorate(btn, label, true)
					ink := style(btn, false)
					btn.Children(func() {
						navigation.DrawIcon(c, btn, "settings", ink).Size(t.Space(5), t.Space(5))
						ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
					})
					if pt, ok := motion.BoundsCenter(btn.LayoutBounds()); ok {
						s.settingsBtnOrigin = pt
					}
					if btn.Clicked() {
						s.enterSettings(s.activeSettings)
					}
				}).FillWidth()
			})
		}
	})
}

func desktopTopBandHeight(bar ui.TitleBar) float32 {
	return navigation.TitleBarBand(bar)
}
