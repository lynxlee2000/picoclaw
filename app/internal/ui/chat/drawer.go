package chat

import (
	"strings"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/iosnav"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/navigation"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
)

type drawerSearch struct {
	active bool
	query  string
}

// Drawer shares the conversation list and actions across the three iOS roots.
func (p *Pane) Drawer(c *ui.Context, palette theme.Palette, progress float32, navigate func(store.NavTab)) {
	t, l := c.Theme(), locales.In(c.Locale())
	drawer := ui.Column(c.Key("chat-drawer")).Fill().Padding(12, 0, 14)
	search := ui.Local(drawer, p, func() drawerSearch { return drawerSearch{} })
	gateway, selected, sessions := p.sidebarData()
	fg := palette.Text
	blue := ui.RGB(0, 161, 244)
	if search.active {
		_, _, covered, _ := c.SafeArea()
		_, bottom := iosnav.DrawerInsets(0, covered)
		drawer.PaddingBottom(14 + max(0, covered-bottom))
		if drawer.OverlayShortcut(0, ui.KeyEscape) {
			*search = drawerSearch{}
		}
	}
	drawer.Children(func() {
		if search.active {
			ui.Row(c.Key("search-row")).FillWidth().PaddingX(16).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.SearchField(c.Key("chat-search"), &search.query).Label(l.DrawerSearch()).AutoFocus().Grow(1).MinWidth(0).MinHeight(44).Radius(22)
				cancel := ui.ButtonBase(c.Key("cancel-search")).Label(l.ChatCancel()).MinWidth(48).MinHeight(44).Shrink(0).Center()
				cancel.Children(func() { ui.Text(c, l.ChatCancel()).FontSize(t.Rem(1.05)).TextColor(fg) })
				if cancel.Clicked() {
					*search = drawerSearch{}
					c.AnimationFrame()
				}
			})
		}
		ui.Scroll(c.Key("drawer-list")).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(6, 46, 28, 28).Children(func() {
				if !search.active {
					for _, item := range navigation.Destinations(l) {
						b := ui.ButtonBase(c.Key(item.Tab)).Label(item.Label).MinHeight(56).AlignSelf(ui.Start)
						b.Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
								icons.Draw(c, item.Icon, 25, fg)
								ui.Text(c, item.Label).TextColor(fg).FontSize(t.Rem(1.42)).FontWeight(600)
							})
						})
						if b.Clicked() {
							if item.Tab == store.TabChat && gateway != "" && selected != store.MainChatID && !p.connecting {
								if !p.selectChat(gateway, store.MainChatID, sessions) {
									continue
								}
							}
							navigate(item.Tab)
						}
					}
				}
				if len(sessions) > 0 || search.active {
					ui.Text(c, l.ChatTab()).FontSize(t.Rem(1.05)).FontWeight(600).TextColor(fg).MarginTop(34).MarginBottom(12)
				}
				query := strings.ToLower(strings.TrimSpace(search.query))
				matches := 0
				for _, session := range sessions {
					label := chatTitle(l, session)
					if query != "" && !strings.Contains(strings.ToLower(label), query) {
						continue
					}
					matches++
					b := ui.ButtonBase(c.Key(session.ChatID)).Label(label).MinHeight(48).AlignSelf(ui.Start).MaxWidthPercent(100).Disabled(p.connecting)
					b.Children(func() { ui.Text(c, label).FontSize(t.Rem(1.12)).TextColor(fg).SingleLine().Ellipsis("…").MinWidth(0) })
					if b.Clicked() && (selected == session.ChatID || p.selectChat(gateway, session.ChatID, sessions)) {
						navigate(store.TabChat)
					}
				}
				if search.active && matches == 0 {
					ui.Text(c, l.DrawerNoResults()).TextColor(t.TextMuted)
				}
			})
		})
		if search.active {
			return
		}
		// Crossfade the drawer actions before they pass over the tab bar.
		reveal := min(1, max(0, (progress-.32)/.58))
		ui.Row(c).FillWidth().AlignItems(ui.Center).PaddingX(28).Opacity(reveal * reveal * (3 - 2*reveal)).Children(func() {
			create := ui.ButtonBase(c.Key("new")).Label(l.ChatNew()).MinHeight(48).PaddingX(19).Radius(24).Background(blue).Disabled(gateway == "" || p.connecting)
			create.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(9).Children(func() {
					icons.Draw(c, "compose", 21, ui.RGB(255, 255, 255))
					ui.Text(c, l.DrawerNew()).FontSize(t.Rem(1.08)).Bold().TextColor(ui.RGB(255, 255, 255))
				})
			})
			if create.Clicked() && p.createChat(gateway, selected, sessions) {
				navigate(store.TabChat)
			}
			ui.Spacer(c)
			ui.Row(c).Radius(24).Material(glass.Glass{}).Background(t.Surface.Alpha(.65)).Border(1, t.Border).PaddingX(5).Children(func() {
				button := func(icon, label string) bool {
					b := ui.ButtonBase(c.Key(icon)).Size(48, 46).Center().Label(label)
					b.Children(func() { icons.Draw(c, icon, 22, fg) })
					return b.Clicked()
				}
				if button("search", l.DrawerSearch()) {
					search.active = true
					search.query = ""
				}
				if button("settings", l.Settings()) {
					navigate(store.TabSettings)
				}
			})
		})
	})
}
