package shell

import (
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/navigation"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
)

func desktopView(c *ui.Context, p theme.Palette, s *State, slots Slots) {
	bar := c.TitleBar()
	dividerTop := float32(0)
	if bar.Left > theme.RailWidth {
		dividerTop = desktopTopBandHeight(bar)
	}
	ui.Row(c).Fill().Children(func() {
		desktopRail(c, p, s)
		ui.Column(c).Width(1).FillHeight().Background(p.Bg).Padding(dividerTop, 0, 0, 0).DragWindow().Children(func() {
			ui.Box(c).Grow(1).FillWidth().Background(p.Line)
		})
		ui.Box(c).Grow(1).MinWidth(0).FillHeight().Children(func() {
			left := func() {
				ui.Box(c).Fill().BorderWidth(0, 1, 0, 0).BorderColor(p.Line).Children(func() {
					if slots.Left != nil {
						slots.Left(c, p, false)
					}
				})
			}
			content := func() {
				if slots.Content != nil {
					slots.Content(c, p, false)
				}
			}
			right := func() {
				ui.Box(c).Fill().BorderWidth(0, 0, 0, 1).BorderColor(p.Line).Children(func() {
					if slots.Right != nil {
						slots.Right(c, p, false)
					}
				})
			}
			ui.Split(c, &s.LeftWidth, left, func() {
				if slots.Right == nil || !s.RightOpen {
					content()
					return
				}
				ui.Split(c, &s.RightWidth, content, right).SplitSecond().SplitLimits(ui.SplitLimits{FirstMin: 240, SecondMin: 380}).Fill()
			}).Fill()
		})
	})
}

func desktopRail(c *ui.Context, p theme.Palette, s *State) {
	t := c.Theme()
	topClear := max(navigation.WindowInset(c), t.Space(4))

	navigation.Group(c.Key("rail-buttons"), p, func(style navigation.Style) {
		button := func(tab tabItem) ui.Element {
			selected := s.Tab == tab.id
			btn := ui.ButtonBase(c.Key(tab.id)).Size(theme.RailBtnSize, theme.RailBtnSize).
				Center().AccessSelected(selected).Label(tab.label).Tooltip(tab.label)
			ink := style(btn, selected)
			btn.Children(func() { navigation.DrawIcon(c, btn, tab.icon, ink) })
			return btn
		}

		// Equal spacers keep the main destinations centered. The settings
		// entry stays at the bottom and participates in the same highlight.
		ui.Box(c).Grow(1).FillWidth().MinHeight(topClear)
		ui.Column(c).AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
			for _, tab := range navTabs(c) {
				if button(tab).Clicked() {
					s.Tab = tab.id
					s.DrawerOpen = false
				}
			}
		})
		ui.Column(c).Grow(1).FillWidth().MinHeight(topClear).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			if s.activeSettings == nil {
				return
			}
			entry := tabItem{id: store.TabSettings, icon: "settings", label: locales.In(c.Locale()).Settings()}
			if button(entry).MarginBottom(t.Space(4)).Clicked() {
				s.enterSettings(s.activeSettings)
			}
		})
	}).Width(theme.RailWidth).FillHeight().AlignItems(ui.Center).DragWindow()
}

func desktopTopBandHeight(bar ui.TitleBar) float32 {
	return max(bar.Height, float32(theme.TopBarHeight))
}
