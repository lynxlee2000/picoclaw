package settings

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/ui/navigation"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
)

type navGroup struct {
	title string
	pages []Page
}

// navGroups defines the shared layered hierarchy used by both mobile inset
// cards and the desktop sidebar. About is placed on the dedicated info button.
var navGroups = []navGroup{
	{title: "GroupConnection", pages: []Page{Devices}},
	{title: "GroupModels", pages: []Page{Accounts, Models}},
	{title: "GroupCapabilities", pages: []Page{Tools, Skills, Voice}},
	{title: "GroupPreferences", pages: []Page{General, Chat}},
}

func (v *View) ShowAbout() { v.show(About) }

func (v *View) pageSubtitle(page Page) string {
	switch page {
	case Accounts:
		return v.t("AccountsSubtitle")
	case Models:
		return v.t("ModelsSubtitle")
	case Tools:
		return v.t("ToolsSubtitle")
	default:
		return ""
	}
}

func (v *View) pageSummary(c *ui.Context, page Page) (string, *ui.Color) {
	t, p := c.Theme(), v.palette
	switch page {
	case Devices:
		if v.gateway.Connection.Available() {
			name := strings.TrimSpace(v.gateway.GatewayName)
			if name == "" {
				name = v.t("Online")
			}
			dot := t.Success
			if !v.gateway.Connected {
				dot = p.TextMuted
			}
			return name, &dot
		}
		dot := p.TextMuted.Alpha(.45)
		return v.t("Disconnected"), &dot
	case Models:
		if snap, ok := v.recent["models"]; ok && snap.data.Default != "" {
			for _, m := range snap.data.Models {
				if m.ID == snap.data.Default {
					if m.Name != "" {
						return m.Name, nil
					}
					return m.ID, nil
				}
			}
		}
	case Voice:
		switch v.voiceMode {
		case "auto":
			return v.t("Auto"), nil
		case "local":
			return v.t("Local"), nil
		case "cloud":
			return v.t("Cloud"), nil
		}
	case General:
		switch v.Prefs.Value.Appearance {
		case "light":
			return v.t("Light"), nil
		case "dark":
			return v.t("Dark"), nil
		default:
			return v.t("System"), nil
		}
	}
	return "", nil
}

func (v *View) openQuickAddDevice() {
	v.show(Devices)
	if v.store == nil {
		return
	}
	if v.store.LocalAvailable() {
		if v.gateway.Connection.Available() {
			v.openPairQR()
		}
		return
	}
	v.openPairRemoteModal()
}

func (v *View) aboutCircleButton(c *ui.Context) {
	p := v.palette
	label := v.t("About")
	btn := navigation.CircleIconButton(c.Key("about"), p, "info", label)
	if btn.Clicked() {
		c.CloseToast(feedbackToast)
		v.show(About)
	}
}

func (v *View) aboutCompactButton(c *ui.Context, size float32, radius float32) {
	p := v.palette
	label := v.t("About")
	active := !v.narrow && v.page == About
	btn := ui.ButtonBase(c.Key("about")).Size(size, size).Shrink(0).Radius(radius).
		Center().Cursor(ui.CursorPointer).Label(label).Tooltip(label).AccessSelected(active).
		Border(1, ui.Transparent).Background(ui.Transparent).
		Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
	ink := p.TextMuted
	if active {
		btn.Background(p.Surface2).BorderColor(p.LineStrong).Shadow(0, 1, 3, 0, p.Shadow)
		ink = p.Text
	} else if btn.Hovered() || btn.Pressed() {
		btn.Background(p.Surface2)
		ink = p.Text
	}
	btn.Children(func() {
		navigation.DrawIcon(c, btn, "info", ink).Size(c.Theme().Space(4.75), c.Theme().Space(4.75))
	})
	if btn.Clicked() {
		c.CloseToast(feedbackToast)
		v.show(About)
	}
}

func (v *View) navigation(c *ui.Context, back, forward, exit func(), showInlineChrome bool) ui.Element {
	if v.narrow {
		return v.mobileNavigation(c, back, forward, exit, showInlineChrome)
	}
	return v.desktopNavigation(c, back, forward, exit, showInlineChrome)
}

func (v *View) searchField(c *ui.Context, marginTop, marginBottom float32, radius float32) {
	t, p := c.Theme(), v.palette
	ui.Box(c).FillWidth().PaddingX(t.Space(.75)).Margin(marginTop, 0, marginBottom).Children(func() {
		search := ui.SearchField(c.Key("settings-search"), &v.query).Bind(&v.search).Label(v.t("Search")).
			KeyShortcuts(0, ui.KeySlash).KeyShortcuts(navigation.ShortcutSearch.Mods, navigation.ShortcutSearch.Key).
			Placeholder(v.t("Search")).
			FillWidth().Height(t.Space(10.5)).Radius(radius).PaddingX(t.Space(2.75))
		if v.pendingFocusSearch && (v.narrow || !v.sidebarCollapsed) {
			v.pendingFocusSearch = false
			v.search.SelectAll(c)
		}
		if !v.native && !v.narrow && v.query == "" && !search.Focused() {
			ui.Text(c, "/").FontSize(t.Rem(.8)).TextColor(p.TextMuted).SingleLine().IgnoreInput(true).AccessHidden(true).
				Absolute().Right(t.Space(3.5)).Top(t.Space(2.75)).Border(1, p.Line).Radius(t.Space(1)).Padding(1, t.Space(1.25))
		}
		if !search.Focused() && !v.filterInput.Focused(c) && !v.idleHandle.Focused(c) && !v.mcpCallbackHandle.Focused(c) && !c.FocusTakesText() && !v.ModalOpen() && c.Shortcut(0, ui.KeySlash) {
			v.search.Focus(c)
		}
	})
}

func (v *View) mobileNavigation(c *ui.Context, back, forward, exit func(), showInlineChrome bool) ui.Element {
	p, t := v.palette, c.Theme()
	_, height := c.Size()
	short := !v.native && height < t.Space(150)
	spacious := v.native || height >= t.Space(175)
	searching := strings.TrimSpace(v.query) != ""
	navPad := t.Space(4)

	cardGap := t.Space(4)
	cardRadius := t.Space(5)
	rowMinH := t.Space(12.5)
	rowPadY := t.Space(3)
	if !spacious {
		cardGap = t.Space(3.25)
		cardRadius = t.Space(4.25)
		rowMinH = t.Space(11)
		rowPadY = t.Space(2.25)
	}
	if short {
		cardGap = t.Space(2.5)
		cardRadius = t.Space(3.75)
		rowMinH = t.Space(9.25)
		rowPadY = t.Space(1.75)
	}

	navCard := func(key string, rows func()) {
		ui.Column(c.Key(key)).FillWidth().Shrink(0).Background(p.Surface).Border(1, p.Line).
			Radius(cardRadius).Shadow(0, 2, 10, -2, p.Shadow.Alpha(.22)).Clip().Children(rows)
	}
	insetDivider := func(leftInset float32) {
		ui.Divider(c).Background(p.Line).Margin(0, t.Space(4), 0, leftInset)
	}

	renderPageRow := func(page Page, first, featured bool) {
		item := pages[page]
		label := v.t(item.label)
		subtitle := ""
		if spacious {
			subtitle = v.pageSubtitle(page)
		}
		summary, dot := v.pageSummary(c, page)
		if !first {
			inset := t.Space(12.25)
			if featured {
				inset = t.Space(15.75)
			}
			insetDivider(inset)
		}
		b := ui.ButtonBase(c.Key(page)).FillWidth().MinHeight(rowMinH).
			Padding(rowPadY, t.Space(4)).Gap(t.Space(3.25)).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Label(label).Description(subtitle).Background(ui.Transparent).
			Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
		if b.Hovered() || b.Pressed() {
			b.Background(p.Surface2)
		}
		b.Children(func() {
			if featured {
				badgeBg := p.Surface2
				iconInk := p.Text
				if v.gateway.Connection.Available() {
					badgeBg = p.Brand.Alpha(.13)
					iconInk = p.Brand
				}
				badge := ui.Box(c).Size(t.Space(8.5), t.Space(8.5)).Shrink(0).Radius(theme.PillRadius).Center().Background(badgeBg)
				motion.PressScale(b, badge, 0.9)
				badge.Children(func() {
					icons.Draw(c, item.icon, t.Space(4.5), iconInk)
				})
			} else {
				navigation.DrawIcon(c, b, item.icon, p.Text).Size(t.Space(5), t.Space(5))
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
				ui.Text(c, label).FontSize(t.Rem(.98)).FontWeight(500).TextColor(p.Text).SingleLine().Ellipsis("…")
				if subtitle != "" {
					ui.Text(c, subtitle).FontSize(t.Rem(.8)).TextColor(p.TextMuted).SingleLine().Ellipsis("…")
				}
			})
			ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.75)).Shrink(0).Children(func() {
				if dot != nil {
					ui.Box(c).Size(t.Space(1.75), t.Space(1.75)).Shrink(0).Radius(theme.PillRadius).Background(*dot)
				}
				if summary != "" {
					ui.Text(c, summary).FontSize(t.Rem(.88)).TextColor(p.TextMuted).SingleLine().Ellipsis("…").MaxWidth(t.Space(34))
				}
				icons.Draw(c, "chev-r", t.Space(4), p.TextMuted.Alpha(.65))
			})
		})
		if b.Clicked() {
			c.CloseToast(feedbackToast)
			v.show(page)
		}
	}

	renderQuickAddDeviceRow := func() {
		insetDivider(t.Space(15.75))
		label := v.t("AddDevice")
		b := ui.ButtonBase(c.Key("quick-add-device")).FillWidth().MinHeight(rowMinH).
			Padding(rowPadY, t.Space(4)).Gap(t.Space(3.25)).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Label(label).Background(ui.Transparent).
			Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
		if b.Hovered() || b.Pressed() {
			b.Background(p.Surface2)
		}
		b.Children(func() {
			slot := ui.Box(c).Size(t.Space(8.5), t.Space(8.5)).Shrink(0).Center()
			motion.PressScale(b, slot, 0.88)
			slot.Children(func() {
				icons.Draw(c, "plus", t.Space(5), p.Text)
			})
			ui.Text(c, label).FontSize(t.Rem(.98)).FontWeight(500).TextColor(p.Text).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
		})
		if b.Clicked() {
			c.CloseToast(feedbackToast)
			v.openQuickAddDevice()
		}
	}

	renderCards := func() {
		found := false
		ui.Column(c.Key("settings-cards")).FillWidth().Gap(cardGap).Children(func() {
			for _, group := range navGroups {
				var matched []Page
				for _, page := range group.pages {
					if v.matchesPage(page) {
						matched = append(matched, page)
					}
				}
				if len(matched) == 0 {
					continue
				}
				found = true
				isConnection := group.title == "GroupConnection"
				ui.Column(c.Key(group.title)).FillWidth().Gap(t.Space(2)).Children(func() {
					navCard(group.title+"-card", func() {
						for i, page := range matched {
							featured := isConnection && spacious && page == Devices
							renderPageRow(page, i == 0, featured)
						}
						if isConnection && spacious && !searching {
							renderQuickAddDeviceRow()
						}
					})
					if isConnection && spacious && !searching && !v.gateway.Connection.Available() {
						ui.Text(c, v.t("DevicesOfflineCaption")).FontSize(t.Rem(.8)).LineHeight(1.45).
							TextColor(p.TextMuted).FillWidth().PaddingX(t.Space(4))
					}
				})
			}
			// Include About in search results so searching "Version" / "About" finds it.
			if searching && v.matchesPage(About) {
				found = true
				navCard("about-search-card", func() {
					renderPageRow(About, true, false)
				})
			}
			if !found {
				ui.Box(c).FillWidth().Padding(t.Space(6), t.Space(4)).Children(func() {
					v.hint(c, v.t("NoMatch"))
				})
			}
		})
	}

	nav := ui.Column(c.Key("settings-nav")).FillHeight().FillWidth()
	nav.Children(func() {
		if v.native {
			safeTop, _, safeBottom, _ := c.SafeArea()
			scroll := ui.Scroll(c.Key("pages")).TrackScroll(&v.navScroll).FillWidth().Grow(1).MinHeight(0).
				Padding(safeTop+t.Space(1), navPad, max(t.Space(8), safeBottom+t.Space(4))).Children(func() {
				v.searchField(c, 0, t.Space(3.5), t.Space(3))
				renderCards()
			})
			v.extendUnderTopChrome(c, scroll, "settings-nav-top-blur")
			return
		}
		bar := c.TitleBar()
		desktopChrome := bar.Height > 0
		if desktopChrome {
			if !showInlineChrome {
				ui.Box(c).FillWidth().Height(navigation.TitleBarBand(bar)).DragWindow()
			} else {
				leftPad := navigation.TitleBarLeftPad(c, bar)
				rightPad := max(navPad, bar.Right+t.Space(2))
				barHeight := navigation.TitleBarBand(bar)
				ui.Box(c).FillWidth().Height(barHeight).DragWindow().Children(func() {
					ui.Row(c).Fill().AlignItems(ui.Center).Padding(0, rightPad, 0, leftPad).Children(func() {
						v.titleBarNavControls(c, false, back, forward)
						ui.Spacer(c)
						v.aboutCompactButton(c, t.Space(7.5), t.Space(2))
					})
					ui.Row(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().PassThrough().Children(func() {
						ui.Text(c, locales.In(c.Locale()).Settings()).Bold().FontSize(t.Rem(1.02)).SingleLine().Ellipsis("…")
					})
				})
			}
		} else {
			safeTop, _, _, _ := c.SafeArea()
			ui.Row(c).FillWidth().AlignItems(ui.Center).
				Padding(max(t.Space(2), safeTop+t.Space(1)), navPad, t.Space(2)).Gap(t.Space(2)).DragWindow().Children(func() {
				btn := navigation.CircleIconButton(c.Key("back"), p, "x", v.t("Back"))
				if btn.Clicked() {
					if pt, ok := motion.BoundsCenter(btn.LayoutBounds()); ok && v.OnExitOrigin != nil {
						v.OnExitOrigin(pt)
					}
					back()
				}
				ui.Text(c, locales.In(c.Locale()).Settings()).Bold().FontSize(t.Rem(1.12)).
					TextAlign(ui.Center).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
				v.aboutCircleButton(c)
			})
		}

		searchTop, searchBottom := t.Space(1.5), t.Space(3.5)
		bottomPad := t.Space(6)
		if short {
			searchTop, searchBottom = t.Space(1), t.Space(2)
			bottomPad = t.Space(2)
		}
		_, _, safeBottom, _ := c.SafeArea()
		if !desktopChrome {
			bottomPad = max(bottomPad, safeBottom+t.Space(4))
		}
		ui.Column(c).FillWidth().Grow(1).MinHeight(0).PaddingX(navPad).Children(func() {
			v.searchField(c, searchTop, searchBottom, t.Space(3))
			ui.Scroll(c.Key("pages")).TrackScroll(&v.navScroll).FillWidth().Grow(1).MinHeight(0).PaddingBottom(bottomPad).Children(renderCards)
		})
		if desktopChrome {
			v.navFooter(c, navPad, short, false, exit)
		}
	})
	return nav
}

func (v *View) desktopNavigation(c *ui.Context, back, forward, exit func(), showInlineChrome bool) ui.Element {
	p, t := v.palette, c.Theme()
	navPad := t.Space(4.75)
	_, height := c.Size()
	short := height < t.Space(150)
	searching := strings.TrimSpace(v.query) != ""

	itemGap := t.Space(.5)
	itemMinH := t.Space(10)
	groupGap := t.Space(3)
	groupHeaderBottom := t.Space(1)
	if short {
		itemGap = t.Space(.25)
		itemMinH = t.Space(8.5)
		groupGap = t.Space(1.5)
		groupHeaderBottom = t.Space(.5)
	}

	pageList := func() {
		navigation.Group(c.Key("settings-pages"), p, func(style navigation.Style) {
			found := false
			groupIdx := 0
			renderRow := func(page Page) {
				item := pages[page]
				selected := v.page == page
				label := v.t(item.label)
				b := ui.ButtonBase(c.Key(page)).FillWidth().MinHeight(itemMinH).PaddingX(t.Space(3.5)).
					Gap(t.Space(3.25)).Label(label).AccessSelected(selected)
				ink := style(b, selected)
				b.Children(func() {
					navigation.DrawIcon(c, b, item.icon, ink).Size(t.Space(4.75), t.Space(4.75))
					text := ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
					if selected {
						text.FontWeight(600)
					}
					if page == Devices {
						dot := p.TextMuted.Alpha(.4)
						if v.gateway.Connection.Available() {
							dot = t.Success
							if !v.gateway.Connected {
								dot = p.TextMuted
							}
						}
						ui.Box(c).Size(t.Space(1.75), t.Space(1.75)).Shrink(0).Radius(theme.PillRadius).Background(dot)
					}
				})
				if b.Clicked() {
					c.CloseToast(feedbackToast)
					v.show(page)
				}
			}

			for _, group := range navGroups {
				var matched []Page
				for _, page := range group.pages {
					if v.matchesPage(page) {
						matched = append(matched, page)
					}
				}
				if len(matched) == 0 {
					continue
				}
				found = true
				header := ui.Text(c, v.t(group.title)).FontSize(t.Rem(.74)).FontWeight(600).
					TextColor(p.TextMuted.Alpha(.78)).PaddingLeft(t.Space(3.5)).MarginBottom(groupHeaderBottom)
				if groupIdx > 0 {
					header.MarginTop(groupGap)
				}
				groupIdx++
				for _, page := range matched {
					renderRow(page)
				}
			}
			if searching && v.matchesPage(About) {
				found = true
				if groupIdx > 0 {
					ui.Divider(c).Margin(groupGap, t.Space(2), groupHeaderBottom)
				}
				renderRow(About)
			}
			if !found {
				v.hint(c, v.t("NoMatch"))
			}
		}).FillWidth().Gap(itemGap)
	}

	nav := ui.Column(c.Key("settings-nav")).FillHeight().Width(theme.LeftWidth).BorderWidth(0, 1, 0, 0).BorderColor(p.Line)
	nav.Children(func() {
		bar := c.TitleBar()
		if !showInlineChrome {
			ui.Box(c).FillWidth().Height(navigation.TitleBarBand(bar)).DragWindow()
		} else {
			leftPad := navigation.TitleBarLeftPad(c, bar)
			ui.Row(c).FillWidth().Height(navigation.TitleBarBand(bar)).AlignItems(ui.Center).
				Padding(0, navPad, 0, leftPad).DragWindow().Children(func() {
				v.titleBarNavControls(c, true, back, forward)
			})
		}
		searchTop, searchBottom := t.Space(2), t.Space(3)
		if short {
			searchTop, searchBottom = t.Space(1), t.Space(2)
		}
		ui.Column(c).FillWidth().Grow(1).MinHeight(0).PaddingX(navPad).Children(func() {
			v.searchField(c, searchTop, searchBottom, t.Space(2.5))
			ui.Scroll(c.Key("pages")).TrackScroll(&v.navScroll).FillWidth().Grow(1).MinHeight(0).PaddingBottom(t.Space(2)).Children(pageList)
		})
		v.navFooter(c, navPad, short, true, exit)
	})
	return nav
}

func (v *View) navFooter(c *ui.Context, navPad float32, short, showAboutButton bool, exit func()) {
	p, t := v.palette, c.Theme()
	footerTop, footerGap, footerBottom, footerBtnMinH := t.Space(1.5), t.Space(2), t.Space(3), t.Space(11)
	if short {
		footerTop, footerGap, footerBottom, footerBtnMinH = 0, t.Space(1.5), t.Space(2), t.Space(10)
	}
	_, _, safeBottom, _ := c.SafeArea()
	footerBottom = max(footerBottom, safeBottom)
	ui.Column(c.Key("settings-nav-footer")).FillWidth().Padding(footerTop, navPad, footerBottom).Gap(footerGap).Children(func() {
		ui.Divider(c)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
			navigation.Group(c.Key("settings-return"), p, func(style navigation.Style) {
				label := v.t("ReturnHome")
				btn := ui.ButtonBase(c.Key("return-home")).FillWidth().MinHeight(footerBtnMinH).PaddingX(t.Space(3.5)).
					Gap(t.Space(3.25)).Label(label).Disabled(v.writing)
				ink := style(btn, false)
				if v.writing {
					ink = p.TextMuted.Alpha(.45)
					btn.TextColor(ink)
				}
				btn.Children(func() {
					navigation.DrawIcon(c, btn, "arrow-left", ink).Size(t.Space(5), t.Space(5))
					ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
				})
				if pt, ok := motion.BoundsCenter(btn.LayoutBounds()); ok {
					v.returnOrigin = pt
				}
				if btn.Clicked() {
					if v.OnExitOrigin != nil && v.returnOrigin != (ui.Point{}) {
						v.OnExitOrigin(v.returnOrigin)
					}
					exit()
				}
			}).Grow(1).MinWidth(0)
			if showAboutButton {
				v.aboutCompactButton(c, footerBtnMinH, t.Space(2.5))
			}
		})
	})
}
