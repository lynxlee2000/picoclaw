package shell

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
)

func mobileDockHeight(t *ui.Theme) float32 {
	return theme.CircleSize + t.Space(7)
}

func mobileDockVisible(t *ui.Theme, s *State, contentHeight float32) bool {
	return s.Tab != store.TabChat || contentHeight >= t.Rem(30)+mobileDockHeight(t)
}

func mobileView(c *ui.Context, p theme.Palette, s *State, slots Slots) {
	t, l := c.Theme(), locales.In(c.Locale())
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
		})
		if mobileDockVisible(t, s, contentHeight) {
			ui.Row(c).FillWidth().Justify(ui.Center).Padding(t.Space(1.5), t.Space(3), t.Space(3)).Children(func() {
				mobileDock(c, p, s)
			})
		}
	})
	mobile.Drawer(c, &s.DrawerOpen, mobile.DrawerOptions{Width: theme.LeftWidth}, func() {
		if slots.Left != nil {
			slots.Left(c, p, true)
		}
	})
	wasOpen := s.SheetOpen
	if slots.Right != nil {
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

func mobileDock(c *ui.Context, p theme.Palette, s *State) {
	t := c.Theme()
	ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1)).Padding(t.Space(1.25)).Radius(theme.PillRadius).
		Material(glass.Glass{}).Background(theme.Tint(p.Surface, 0.82)).Border(1, p.LineStrong).
		Shadow(0, 4, 14, 0, p.Shadow).Children(func() {
		for _, tab := range navTabs(c) {
			active := s.Tab == tab.id
			btn := ui.ButtonBase(c.Key(tab.id)).Label(tab.label).Center().Radius(theme.PillRadius).
				Size(t.Space(20), theme.CircleSize).AccessSelected(active)
			if active {
				btn.Background(p.Surface2).Border(1, p.Line)
			}
			btn.Children(func() {
				ui.Column(c).Center().Gap(t.Space(0.5)).Children(func() {
					icons.Draw(c, tab.icon, t.Space(4.5), p.Text)
					ui.Text(c, tab.compact).SingleLine().FontSize(t.Rem(0.72)).Bold().TextColor(p.TextMuted)
				})
			})
			if btn.Clicked() {
				s.Tab = tab.id
			}
		}
	})
}
