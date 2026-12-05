package shell

import (
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
)

func desktopView(c *ui.Context, p theme.Palette, s *State, slots Slots) {
	bar := c.TitleBar()
	dividerTop := float32(0)
	if bar.Left > theme.RailWidth {
		dividerTop = desktopTopBandHeight(bar)
	}
	ui.Row(c).Fill().Children(func() {
		desktopRail(c, p, s, bar)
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
				if !s.RightOpen {
					content()
					return
				}
				ui.Split(c, &s.RightWidth, content, right).SplitSecond().Fill()
			}).Fill()
		})
	})
}

func desktopRail(c *ui.Context, p theme.Palette, s *State, bar ui.TitleBar) {
	t := c.Theme()
	topClear := max(bar.Bottom+8, float32(16))

	ui.Column(c).Width(theme.RailWidth).FillHeight().AlignItems(ui.Center).Background(p.Bg).
		DragWindow().Children(func() {
		// Equal Grow(1) spacers keep the three icon buttons centered vertically.
		ui.Box(c).Grow(1).FillWidth().MinHeight(topClear)

		ui.Column(c).AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
			for _, tab := range navTabs(c) {
				active := s.Tab == tab.id
				btn := ui.ButtonBase(c.Key(tab.id)).Size(theme.RailBtnSize, theme.RailBtnSize).
					Radius(10).Center().AccessSelected(active).Label(tab.label).Tooltip(tab.label)
				iconColor := p.TextMuted
				if active {
					btn.Background(p.Surface2).Border(1, p.LineStrong).Shadow(0, 1, 3, 0, p.Shadow)
					iconColor = p.Text
				} else if btn.Hovered() {
					btn.Background(p.Surface2)
					iconColor = p.Text
				}
				btn.Children(func() {
					icons.Draw(c, tab.icon, t.Space(4.5), iconColor)
				})
				if btn.Clicked() {
					s.Tab = tab.id
					s.DrawerOpen = false
				}
			}
		})

		ui.Box(c).Grow(1).FillWidth().MinHeight(topClear)
	})
}

func desktopTopBandHeight(bar ui.TitleBar) float32 {
	return max(bar.Height, float32(theme.TopBarHeight))
}
