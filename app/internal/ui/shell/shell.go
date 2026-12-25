// Package shell provides the minimal structural layout for desktop and mobile
// without locking in page contents.
package shell

import (
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/ui/navigation"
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
type Onboarding interface {
	Active() bool
	View(*ui.Context, theme.Palette, bool)
}

// Settings decouples the shell skeleton from the concrete settings package.
type Settings interface {
	AppearancePrefs() (appearance string, accent int)
	Open()
	Close()
	OpenPageByID(page int, detail bool, dir int)
	SelectPageByID(page int, dir int)
	CloseDetail()
	ShowModels()
	GeneralPageID() int
	ModelsPageID() int
	ModalOpen() bool
	Writing() bool
	SidebarCollapsed() bool
	ToggleSidebar()
	DeferCloseEnabled() bool
	SetDeferClose(bool)
	SetOnThemeChange(func(ui.Point))
	SetOnExitOrigin(func(ui.Point))
	SetExternalNav(onVisit func(int), canBack, canForward func() bool, back, forward func())
	RenderNativeList(c *ui.Context, p theme.Palette, close func())
	Render(c *ui.Context, p theme.Palette, narrow, nativeNav bool, close func())
}

type Slots struct {
	NativeSettingsList bool
	Onboarding         Onboarding
	Settings           Settings
	AppearancePrefs    func() (string, int)
	BeforeSettings     func()
	CloseSettings      func()
	NewChat            func() bool

	Stage   Stage
	Left    func(c *ui.Context, p theme.Palette, narrow bool)
	Content func(c *ui.Context, p theme.Palette, narrow bool)
	Right   func(c *ui.Context, p theme.Palette, narrow bool)
}

type navEntry struct {
	tab    store.NavTab
	page   int
	detail bool
}

// State holds only shell-level layout and navigation state.
type State struct {
	previous       store.NavTab
	activeSettings Settings
	boundSettings  Settings
	boundNativeNav bool
	beforeSettings func()
	history        []navEntry
	historyIdx     int
	navDir         int
	navSeq         uint64
	workspaceSeq   uint64
	underTab       store.NavTab
	underTabActive bool

	openSettings    func() // Set when UIKit owns the navigation bars and stack.
	OnNavChange     func() // Optional host hook invoked when navigation history or tab changes.
	drawer          drawerMotion
	drawerProgress  float32
	swiping         bool
	swipeProgress   float32
	stageID         string
	full, wasNarrow bool
	Tab             store.NavTab
	LeftWidth       float32
	LeftCollapsed   bool
	RightWidth      float32
	RightOpen       bool
	DrawerOpen      bool
	SheetOpen       bool
	ThemeMode       theme.Mode
	Language        string

	// Radial reveal transition state for settings entry/exit and theme changes.
	lastTabReady        bool
	lastTab             store.NavTab
	settingsBtnOrigin   ui.Point
	exitBtnOrigin       ui.Point
	themeOrigin         ui.Point
	themeOriginSet      bool
	settingsEnterReveal motion.LiveRadialReveal
	snapshotReveal      motion.SnapshotReveal
	exitingSettings     bool
	pendingClose        bool
	themeInitialized    bool
	displayDark         bool
	displayAccent       int
	captureDark         bool
	captureAccent       int
}

// New returns a State initialized with default proportions.
func New() *State {
	return &State{
		Tab:        store.TabChat,
		LeftWidth:  theme.LeftWidth,
		RightWidth: theme.RightWidth,
		RightOpen:  false,
		history:    []navEntry{{tab: store.TabChat}},
		historyIdx: 0,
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

func (s *State) displayTab() store.NavTab {
	if s.underTabActive {
		return s.underTab
	}
	return s.Tab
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
	var appearance string
	hasAppearance := false
	if slots.AppearancePrefs != nil {
		appearance, accent = slots.AppearancePrefs()
		hasAppearance = true
	} else if slots.Settings != nil {
		appearance, accent = slots.Settings.AppearancePrefs()
		hasAppearance = true
	}
	if hasAppearance {
		switch appearance {
		case "light":
			dark = false
		case "dark":
			dark = true
		case "system":
			dark = c.Theme().Dark
		}
	}
	t, p := theme.BuildAccent(dark, accent)
	w, h := c.Size()
	narrow := s.openSettings != nil || Mobile || (w > 0 && w < theme.NarrowWidth)
	s.wasNarrow = narrow
	s.syncHistory()

	// Advance any active snapshot reveal (settings exit or theme/accent switch).
	if s.snapshotReveal.Step(c) {
		if s.exitingSettings {
			s.exitingSettings = false
			if s.pendingClose && slots.Settings != nil {
				s.pendingClose = false
				slots.Settings.Close()
			}
		}
		s.displayDark, s.displayAccent = dark, accent
	}

	canRadial := s.openSettings == nil && !slots.NativeSettingsList && s.stageID == "" && !c.Preferences().ReduceMotion && !c.Instant()

	// Detect Settings entry/exit transitions.
	if s.lastTabReady && s.Tab != s.lastTab {
		if s.Tab == store.TabSettings && slots.Settings != nil {
			s.exitingSettings = false
			s.pendingClose = false
			s.snapshotReveal.Reset()
			if canRadial {
				origin := s.settingsBtnOrigin
				if origin == (ui.Point{}) {
					origin = ui.Point{X: min(float32(theme.LeftWidth)/2, w/2), Y: max(0, h-36)}
				}
				s.settingsEnterReveal.StartWithRim(origin, motion.RevealEnterDuration, p.Brand.Alpha(.28))
			} else {
				s.settingsEnterReveal.Reset()
			}
		} else if s.lastTab == store.TabSettings && slots.Settings != nil {
			s.settingsEnterReveal.Reset()
			if canRadial && !s.exitingSettings {
				origin := s.exitBtnOrigin
				if origin == (ui.Point{}) {
					origin = s.settingsBtnOrigin
				}
				if origin == (ui.Point{}) {
					origin = ui.Point{X: min(float32(theme.LeftWidth)/2, w/2), Y: max(0, h-36)}
				}
				s.exitingSettings = true
				s.captureDark, s.captureAccent = dark, accent
				s.snapshotReveal.BeginCaptureWithRim(origin, motion.RevealShrinkDisc, motion.RevealExitDuration, p.Brand.Alpha(.28))
			} else if s.pendingClose {
				s.pendingClose = false
				slots.Settings.Close()
			}
		}
	}
	s.lastTab = s.Tab
	s.lastTabReady = true

	// Detect Light/Dark/System or Accent theme changes triggered from UI controls.
	if !s.themeInitialized {
		s.themeInitialized = true
		s.displayDark, s.displayAccent = dark, accent
	} else if !s.snapshotReveal.Capturing() && (dark != s.displayDark || accent != s.displayAccent) {
		if canRadial && s.themeOriginSet && !s.settingsEnterReveal.Active() && !s.exitingSettings {
			origin := s.themeOrigin
			s.themeOrigin = ui.Point{}
			s.themeOriginSet = false
			s.captureDark, s.captureAccent = s.displayDark, s.displayAccent
			s.snapshotReveal.BeginCaptureWithRim(origin, motion.RevealExpandHole, motion.ThemeRevealDuration, p.Brand.Alpha(.26))
		} else {
			s.displayDark, s.displayAccent = dark, accent
			s.themeOrigin = ui.Point{}
			s.themeOriginSet = false
		}
	} else if !s.snapshotReveal.Capturing() && s.themeOriginSet {
		// Theme click resulted in no effective palette change (e.g. System already matched Dark).
		s.themeOrigin = ui.Point{}
		s.themeOriginSet = false
	}

	// During the 1-frame snapshot capture, paint with the outgoing theme so the
	// snapshot holds the exact previous appearance without flickering, and request
	// the next frame immediately so the reveal starts on the very next VSync.
	if s.snapshotReveal.Capturing() {
		t, p = theme.BuildAccent(s.captureDark, s.captureAccent)
		c.AnimationFrame()
	}

	if slots.Settings != nil {
		deferClose := s.openSettings == nil && !slots.NativeSettingsList
		slots.Settings.SetDeferClose(deferClose)
		nativeNav := s.openSettings != nil
		if s.boundSettings != slots.Settings || s.boundNativeNav != nativeNav {
			s.boundSettings = slots.Settings
			s.boundNativeNav = nativeNav
			slots.Settings.SetOnThemeChange(func(origin ui.Point) {
				s.themeOrigin = origin
				s.themeOriginSet = true
			})
			slots.Settings.SetOnExitOrigin(func(origin ui.Point) {
				s.exitBtnOrigin = origin
			})
			if !nativeNav && !Mobile {
				slots.Settings.SetExternalNav(
					func(page int) {
						s.pushHistory(navEntry{tab: store.TabSettings, page: page, detail: true})
					},
					s.canGoBack,
					s.canGoForward,
					func() { s.applyHistory(-1) },
					func() { s.applyHistory(1) },
				)
			} else {
				slots.Settings.SetExternalNav(nil, nil, nil, nil, nil)
			}
		}
	}

	renderSettings := func(c *ui.Context, p theme.Palette, interactive bool) {
		closeSettings := func() {
			if slots.CloseSettings != nil {
				slots.CloseSettings()
				return
			}
			target := s.previous
			if target == store.TabSettings {
				target = store.TabChat
			}
			s.pendingClose = true
			s.selectTab(target)
		}
		if slots.NativeSettingsList {
			slots.Settings.RenderNativeList(c, p, closeSettings)
		} else {
			slots.Settings.Render(c, p, narrow, s.openSettings != nil, closeSettings)
		}
		if interactive && !Mobile && s.openSettings == nil && !slots.Settings.ModalOpen() {
			s.handleSettingsShortcuts(c, slots)
		}
	}

	root := ui.Themed(c, t).Fill()
	if fx := s.snapshotReveal.CaptureEffect(); fx != nil {
		root.Effect(fx)
	}

	if slots.Onboarding != nil && slots.Onboarding.Active() {
		if hooked, ok := slots.Onboarding.(interface{ SetOnThemeChange(func(ui.Point)) }); ok {
			hooked.SetOnThemeChange(func(origin ui.Point) {
				s.themeOrigin = origin
				s.themeOriginSet = true
			})
		}
		root.Children(func() {
			slots.Onboarding.View(c, p, narrow)
			toastViewport(c, p, s, narrow)
			s.snapshotReveal.Overlay(c)
		})
		return
	}

	// While capturing the outgoing Settings screen before shrinking it away,
	// render Settings for that single paint frame.
	if s.exitingSettings && s.snapshotReveal.Capturing() && slots.Settings != nil {
		root.Children(func() {
			renderSettings(c, p, false)
			toastViewport(c, p, s, narrow)
		})
		return
	}

	if s.Tab == store.TabSettings && slots.Settings != nil {
		enterFx := s.settingsEnterReveal.Effect(c)
		root.Children(func() {
			if enterFx != nil {
				underTab := s.previous
				if underTab == store.TabSettings {
					underTab = store.TabChat
				}
				s.underTab = underTab
				s.underTabActive = true
				ui.Box(c.Key("workspace-layer")).Fill().
					IgnoreInput(true).AccessHidden(true).Cache().Children(func() {
					if narrow {
						mobileView(c, p, s, slots)
					} else {
						desktopView(c, p, s, slots)
					}
				})
				s.underTabActive = false
			}
			host := ui.Box(c.Key("settings-host")).Fill().Background(p.Bg)
			if enterFx != nil {
				host.Absolute().Top(0).Left(0).Right(0).Bottom(0).Effect(enterFx)
			}
			host.Children(func() {
				renderSettings(c, p, true)
			})
			toastViewport(c, p, s, narrow)
			s.snapshotReveal.Overlay(c)
		})
		return
	}
	var fullscreen func()
	if stage := slots.Stage; stage != nil {
		id := ""
		if s.Tab == store.TabChat {
			id = stage.ActiveID()
		}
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
		ui.Box(c.Key("workspace-layer")).Fill().Children(func() {
			if narrow {
				mobileView(c, p, s, slots)
			} else {
				desktopView(c, p, s, slots)
			}
		})
		if !Mobile && s.openSettings == nil {
			s.handleWorkspaceShortcuts(c, slots)
		}
		toastViewport(c, p, s, narrow)
		s.snapshotReveal.Overlay(c)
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
	var newChat func() bool
	if creator, ok := chat.(interface{ NewChat() bool }); ok {
		newChat = creator.NewChat
	}
	return Slots{
		NewChat: newChat,
		Left: func(c *ui.Context, p theme.Palette, narrow bool) {
			t, l := c.Theme(), locales.In(c.Locale())
			tab := s.displayTab()
			sidebar := func() {
				if tab == store.TabChat && chat != nil {
					if chat.Sidebar(c, p, narrow) {
						s.DrawerOpen = false
					}
					return
				}
				slotPlaceholder(c, p, l.LeftTitle(), l.LeftHint()).MarginX(t.Space(3))
			}
			if !narrow {
				ui.Column(c).Fill().PaddingBottom(t.Space(1)).Children(sidebar)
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
					active := tab == store.TabSettings
					btn := ui.ButtonBase(c.Key("mobile-settings")).FillWidth().MinHeight(theme.CircleSize).
						PaddingX(t.Space(3)).AccessSelected(active).Label(l.Settings())
					navigation.ShortcutSettings.Decorate(btn, l.Settings(), !Mobile && s.openSettings == nil)
					iconColor := style(btn, active)
					btn.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2.5)).Children(func() {
							navigation.DrawIcon(c, btn, "settings", iconColor)
							ui.Text(c, l.Settings()).FontSize(t.Rem(0.95)).TextColor(iconColor)
						})
					})
					if pt, ok := motion.BoundsCenter(btn.LayoutBounds()); ok {
						s.settingsBtnOrigin = pt
					}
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
			tab := s.displayTab()
			title := l.Chat()
			switch tab {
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
				if tab == store.TabChat && chat != nil {
					content.Children(func() { chat.View(c, p, narrow) })
					return
				}
				content.PaddingX(t.Space(4)).Children(func() {
					if s.openSettings != nil && (tab == store.TabFeed || tab == store.TabExplore) {
						if tab == store.TabExplore {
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
			bar := c.TitleBar()
			if bar.Height > 0 {
				topBand := desktopTopBandHeight(bar)
				rightPad := max(t.Space(3), bar.Right+t.Space(2))
				ui.Column(c).Fill().Background(p.Bg).Children(func() {
					ui.Row(c).FillWidth().Height(topBand).AlignItems(ui.Center).
						Padding(0, rightPad, 0, navigation.TitleBarLeftPad(c, bar)).Gap(t.Space(2)).DragWindow().Children(func() {
						s.renderTitleBarNav(c, p, true, true)
						headerTitle := title
						if tab == store.TabChat && chat != nil {
							headerTitle = chat.Title(l)
						}
						if headerTitle != "" {
							ui.Text(c, headerTitle).Bold().FontSize(t.Rem(1.0)).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
						}
					})
					body()
				})
				return
			}
			ui.Column(c).Fill().Background(p.Bg).PaddingY(t.Space(3)).Gap(t.Space(3)).Children(func() {
				ui.Row(c).FillWidth().PaddingX(t.Space(4)).AlignItems(ui.Center).Children(func() {
					if navigation.CircleIconButton(c, p, "menu", l.OpenMenu()).Clicked() {
						s.DrawerOpen = true
					}
					if tab == store.TabChat && chat != nil {
						ui.Row(c).Grow(1).MinWidth(0).Center().Padding(0, t.Space(2)).Children(func() {
							ui.Text(c, chat.Title(l)).Bold().SingleLine().Ellipsis("…")
						})
					} else if tab == store.TabSettings {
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

func (s *State) syncHistory() {
	if len(s.history) == 0 || s.historyIdx < 0 || s.historyIdx >= len(s.history) {
		s.history = []navEntry{{tab: s.Tab}}
		s.historyIdx = 0
		return
	}
	if s.history[s.historyIdx].tab != s.Tab {
		s.pushHistory(navEntry{tab: s.Tab})
	}
}

func (s *State) pushHistory(entry navEntry) {
	if len(s.history) == 0 || s.historyIdx < 0 || s.historyIdx >= len(s.history) {
		s.history = []navEntry{entry}
		s.historyIdx = 0
		return
	}
	if s.history[s.historyIdx] == entry {
		return
	}
	s.history = append(s.history[:s.historyIdx+1], entry)
	s.historyIdx = len(s.history) - 1
	s.notifyNavChange()
}

func (s *State) notifyNavChange() {
	if s.OnNavChange != nil {
		s.OnNavChange()
	}
}

func (s *State) selectTab(tab store.NavTab) {
	s.syncHistory()
	if s.Tab != tab {
		s.navDir = 0
		s.navSeq++
		if s.Tab != store.TabSettings && tab != store.TabSettings {
			s.workspaceSeq++
		}
	}
	s.Tab = tab
	s.DrawerOpen = false
	s.pushHistory(navEntry{tab: tab})
}

// SelectTab switches to tab, exiting settings cleanly unless a settings modal
// or write is active. It reports whether the switch succeeded.
func (s *State) SelectTab(tab store.NavTab) bool {
	if tab == store.TabSettings {
		s.OpenSettings()
		return s.Tab == store.TabSettings
	}
	if s.Tab == store.TabSettings && s.activeSettings != nil {
		if s.activeSettings.ModalOpen() || s.activeSettings.Writing() {
			return false
		}
		if s.activeSettings.DeferCloseEnabled() {
			s.pendingClose = true
		} else {
			s.activeSettings.Close()
		}
	}
	s.selectTab(tab)
	return true
}

// OpenSettings enters settings unless already open or unavailable.
func (s *State) OpenSettings() {
	if s.activeSettings == nil || s.Tab == store.TabSettings {
		return
	}
	s.enterSettings(s.activeSettings)
}

// CanGoBack reports whether history back navigation is currently available.
func (s *State) CanGoBack() bool {
	return s.canGoBack()
}

// CanGoForward reports whether history forward navigation is currently available.
func (s *State) CanGoForward() bool {
	return s.canGoForward()
}

// GoBack steps one entry backward in unified navigation history.
func (s *State) GoBack() {
	if s.Tab == store.TabSettings && s.activeSettings != nil && s.activeSettings.ModalOpen() {
		return
	}
	s.applyHistory(-1)
}

// GoForward steps one entry forward in unified navigation history.
func (s *State) GoForward() {
	if s.Tab == store.TabSettings && s.activeSettings != nil && s.activeSettings.ModalOpen() {
		return
	}
	s.applyHistory(1)
}

// ToggleSidebar collapses or expands the active sidebar (or narrow drawer).
func (s *State) ToggleSidebar(hasLeft bool) {
	if s.Tab == store.TabSettings && s.activeSettings != nil {
		if !s.activeSettings.ModalOpen() {
			s.activeSettings.ToggleSidebar()
		}
		return
	}
	if !hasLeft {
		return
	}
	if s.wasNarrow {
		s.DrawerOpen = !s.DrawerOpen
		return
	}
	s.LeftCollapsed = !s.LeftCollapsed
}

func (s *State) handleWorkspaceShortcuts(c *ui.Context, slots Slots) {
	switch {
	case navigation.ShortcutSettings.Pressed(c):
		s.OpenSettings()
	case navigation.ShortcutBack.Pressed(c):
		s.GoBack()
	case navigation.ShortcutForward.Pressed(c):
		s.GoForward()
	case navigation.ShortcutToggleSidebar.Pressed(c):
		s.ToggleSidebar(slots.Left != nil || !s.wasNarrow)
	case navigation.ShortcutChat.Pressed(c):
		s.SelectTab(store.TabChat)
	case navigation.ShortcutFeed.Pressed(c):
		s.SelectTab(store.TabFeed)
	case navigation.ShortcutExplore.Pressed(c):
		s.SelectTab(store.TabExplore)
	case slots.NewChat != nil && navigation.ShortcutNewChat.Pressed(c):
		if s.SelectTab(store.TabChat) {
			slots.NewChat()
		}
	}
}

func (s *State) handleSettingsShortcuts(c *ui.Context, slots Slots) {
	switch {
	case navigation.ShortcutSettings.Pressed(c):
		// Already in settings; consume cleanly.
	case navigation.ShortcutChat.Pressed(c):
		s.SelectTab(store.TabChat)
	case navigation.ShortcutFeed.Pressed(c):
		s.SelectTab(store.TabFeed)
	case navigation.ShortcutExplore.Pressed(c):
		s.SelectTab(store.TabExplore)
	case slots.NewChat != nil && navigation.ShortcutNewChat.Pressed(c):
		if s.SelectTab(store.TabChat) {
			slots.NewChat()
		}
	}
}

func (s *State) canGoBack() bool {
	return s.historyIdx > 0
}

func (s *State) canGoForward() bool {
	return s.historyIdx >= 0 && s.historyIdx+1 < len(s.history)
}

func (s *State) applyHistory(delta int) {
	nextIdx := s.historyIdx + delta
	if nextIdx < 0 || nextIdx >= len(s.history) {
		return
	}
	target := s.history[nextIdx]
	v := s.activeSettings
	if s.Tab == store.TabSettings && target.tab != store.TabSettings && v != nil && v.Writing() {
		return
	}
	dir := 1
	if delta < 0 {
		dir = -1
	}
	if target.tab == store.TabSettings {
		if v == nil {
			return
		}
		s.historyIdx = nextIdx
		s.DrawerOpen = false
		if s.Tab != store.TabSettings {
			if s.beforeSettings != nil {
				s.beforeSettings()
			}
			s.previous = s.Tab
			s.Tab = store.TabSettings
			s.navDir = dir
			s.navSeq++
			v.OpenPageByID(target.page, target.detail, dir)
		} else if target.detail {
			v.SelectPageByID(target.page, dir)
		} else {
			v.CloseDetail()
		}
		s.notifyNavChange()
		return
	}
	s.historyIdx = nextIdx
	s.DrawerOpen = false
	if s.Tab == store.TabSettings && v != nil {
		if v.DeferCloseEnabled() {
			s.pendingClose = true
		} else {
			v.Close()
		}
	}
	if s.Tab != target.tab {
		s.navDir = dir
		s.navSeq++
		if s.Tab != store.TabSettings && target.tab != store.TabSettings {
			s.workspaceSeq++
		}
	}
	s.Tab = target.tab
	s.notifyNavChange()
}

func (s *State) enterSettings(v Settings) {
	s.syncHistory()
	if s.beforeSettings != nil {
		s.beforeSettings()
	}
	s.previous = s.Tab
	s.DrawerOpen = false
	if s.Tab != store.TabSettings {
		s.navDir = 0
		s.navSeq++
	}
	s.Tab = store.TabSettings
	page := 0
	if v != nil {
		v.Open()
		page = v.GeneralPageID()
	}
	s.pushHistory(navEntry{tab: store.TabSettings, page: page, detail: !s.wasNarrow})
}

func (s *State) ConfigureModels() {
	if s.activeSettings == nil {
		return
	}
	if s.openSettings != nil {
		s.openSettings()
		s.activeSettings.ShowModels()
		return
	}
	s.syncHistory()
	if s.beforeSettings != nil {
		s.beforeSettings()
	}
	s.previous = s.Tab
	s.DrawerOpen = false
	if s.Tab != store.TabSettings {
		s.navDir = 0
		s.navSeq++
	}
	s.Tab = store.TabSettings
	modelsPage := s.activeSettings.ModelsPageID()
	s.activeSettings.OpenPageByID(modelsPage, true, 0)
	s.pushHistory(navEntry{tab: store.TabSettings, page: modelsPage, detail: true})
}
