package modelpicker

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (s *State) renderMobileSheet(c *ui.Context, o Options) {
	if !s.Open {
		s.securityOpen = false
		s.mobileMenu = mobileMenuNone
	}
	s.sheet.Kick(c, s.Open)

	t := c.Theme()
	p := o.Palette
	if p.Surface == (ui.Color{}) {
		_, p = theme.Build(t.Dark)
	}
	detent := float32(0.76)
	if !o.Features.ThinkingPanel && !o.Features.SecurityFooter {
		detent = 0.62
	}
	bg := p.Surface
	mobile.Sheet(c, &s.Open, mobile.SheetOptions{
		Detents:    []float32{detent},
		Background: &bg,
		Label:      fallback(o.Labels.TriggerLabel, "Models"),
	}, func() {
		eligible := eligibleModels(o.Models, o.Purpose, o.ExcludeIDs)
		providers := activeProviders(o.Accounts, eligible)
		s.normalizeFilter(o, providers)
		filtered := filterModels(eligible, s.providerFilter, s.query, o.Favorites)
		selected := findModel(eligible, o.SelectedModelID)
		if selected == nil {
			selected = findModel(o.Models, o.SelectedModelID)
		}
		_, _, bottomInset, _ := c.SafeArea()
		// Focusing a non-text sheet container on open cleanly dismisses the iOS
		// software keyboard and any lingering editor Cut/Copy/Paste callout.
		ui.Box(c.Key("mp-sheet-root")).Fill().Focusable().AutoFocus().Children(func() {
			s.renderMobileLayout(c, p, o, providers, filtered, selected, bottomInset)
			if s.mobileMenu != mobileMenuNone {
				s.renderMobileFloatingMenu(c, p, o, selected, bottomInset)
			}
		})
	})
}

func (s *State) renderMobileLayout(
	c *ui.Context,
	p theme.Palette,
	o Options,
	providers []protocol.AccountView,
	filtered []protocol.ModelView,
	selected *protocol.ModelView,
	bottomInset float32,
) {
	t := c.Theme()
	ui.Column(c.Key("mp-mobile-col")).Fill().MinHeight(0).Children(func() {
		// Upper two-column workspace: left vertical provider rail + right models & options.
		ui.Row(c.Key("mp-mobile-split")).FillWidth().Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			if o.Features.ProviderRail {
				s.renderMobileRail(c, p, o, providers)
			}
			s.renderMobileContent(c, p, o, providers, filtered, selected)
		})

		// Bottom thumb-zone search pill.
		if o.Features.Search {
			padBottom := max(t.Space(3), bottomInset+t.Space(1.5))
			ui.Box(c.Key("mp-mobile-search-bar")).FillWidth().
				Padding(t.Space(2), t.Space(3.5), padBottom, t.Space(3.5)).Children(func() {
				ui.Box(c.Key("mp-mobile-search-pill")).FillWidth().Height(t.Space(11)).
					Background(p.Surface2).Border(1, p.Line).Radius(t.Space(5.5)).
					PaddingX(t.Space(2)).AlignItems(ui.Center).Children(func() {
					ui.SearchField(c.Key("mp-mobile-search"), &s.query).
						Bind(&s.searchHandle).
						Label(fallback(o.Labels.Placeholder, "Search models...")).
						Placeholder(fallback(o.Labels.Placeholder, "Search models...")).
						FillWidth().Height(t.Space(9.5)).
						Background(ui.Transparent).Border(0, ui.Transparent)
				})
			})
		} else if bottomInset > 0 {
			ui.Box(c).Height(bottomInset)
		}
	})
}

func (s *State) renderMobileRail(c *ui.Context, p theme.Palette, o Options, providers []protocol.AccountView) {
	t := c.Theme()
	railW := t.Space(14)
	activeTileBg := p.Surface2
	if t.Dark {
		activeTileBg = ui.RGBA(255, 255, 255, 0.10)
	}
	tileBtn := func(key, tooltip string, active bool, draw func(), onClick func()) {
		btn := ui.ButtonBase(c.Key(key)).
			Label(tooltip).Tooltip(tooltip).AccessSelected(active).
			Size(t.Space(10.5), t.Space(10.5)).Radius(t.Space(3)).Center().
			Background(ui.Transparent).
			Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
		if active {
			btn.Background(activeTileBg)
		}
		btn.Children(draw)
		if btn.Clicked() {
			s.mobileMenu = mobileMenuNone
			onClick()
		}
	}

	ui.Column(c.Key("mp-mobile-rail")).Width(railW).Shrink(0).MinHeight(0).
		BorderWidth(0, 1, 0, 0).BorderColor(p.Line).
		Padding(t.Space(1.5), 0, t.Space(2), 0).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
		ui.Scroll(c.Key("mp-mobile-rail-scroll")).Grow(1).MinHeight(0).FillWidth().Scrollbars(false).Children(func() {
			ui.Column(c).FillWidth().Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
				if o.Features.Favorites {
					active := s.providerFilter == providerFilterFavorites
					tileBtn("mrail-fav", fallback(o.Labels.Favorites, "Favorites"), active, func() {
						icon := "star"
						ink := p.TextMuted
						if active {
							icon = "star-filled"
							ink = p.Text
						}
						icons.Draw(c, icon, t.Space(5), ink)
					}, func() {
						s.providerFilter = providerFilterFavorites
						s.expanded = false
					})
				}
				allActive := s.providerFilter == providerFilterAll
				tileBtn("mrail-all", fallback(o.Labels.AllProviders, "All providers"), allActive, func() {
					ink := p.TextMuted
					if allActive {
						ink = p.Text
					}
					icons.Draw(c, "grid", t.Space(4.75), ink)
				}, func() {
					s.providerFilter = providerFilterAll
					s.expanded = false
				})
				for _, a := range providers {
					acc := a
					active := s.providerFilter == acc.ID
					tileBtn("mrail-"+acc.ID, acc.Name, active, func() {
						drawProviderIcon(c, p, acc.APIBase, acc.Protocol, acc.Name, t.Space(5.75))
					}, func() {
						s.providerFilter = acc.ID
						s.expanded = false
					})
				}
			})
		})
		if o.OnAddProvider != nil {
			tileBtn("mrail-add", fallback(o.Labels.AddProvider, "Add provider"), false, func() {
				icons.Draw(c, "plus", t.Space(4.75), p.TextMuted)
			}, func() {
				s.Open = false
				o.OnAddProvider()
			})
		}
	})
}

func (s *State) renderMobileContent(
	c *ui.Context,
	p theme.Palette,
	o Options,
	providers []protocol.AccountView,
	filtered []protocol.ModelView,
	selected *protocol.ModelView,
) {
	t := c.Theme()
	showProviderSub := len(providers) > 1 && (s.providerFilter == providerFilterAll || s.providerFilter == providerFilterFavorites || strings.TrimSpace(s.query) != "")

	ui.Column(c.Key("mp-mobile-right")).Grow(1).MinWidth(0).MinHeight(0).Clip().Children(func() {
		// Section header (e.g. "★ 收藏", "全部供应商", or provider name).
		s.renderMobileSectionHeader(c, p, o, providers)

		// Scrollable model list.
		if len(filtered) == 0 {
			emptyText := fallback(o.Labels.NoModels, "No matching models")
			if s.providerFilter == providerFilterFavorites && strings.TrimSpace(s.query) == "" {
				emptyText = fallback(o.Labels.NoFavorites, "No favorite models yet")
			}
			ui.Column(c).FillWidth().Grow(1).MinHeight(0).Center().Padding(t.Space(4)).Gap(t.Space(2)).Children(func() {
				icons.Draw(c, "cube", t.Space(6), p.TextMuted)
				ui.Text(c, emptyText).TextColor(p.TextMuted).FontSize(t.Rem(.88)).TextAlign(ui.Center)
			})
		} else {
			s.list.Key = func(i int) any { return filtered[i].ID }
			ui.List(c.Key("mp-mobile-list"), &s.list, len(filtered), func(i int) {
				s.renderMobileModelRow(c, p, o, filtered[i], showProviderSub)
			}).Label(fallback(o.Labels.TriggerLabel, "Models")).FillWidth().Grow(1).MinHeight(0).Padding(0, t.Space(2.5))
		}

		// Inset-grouped "选项" card (Thinking Level + Permissions).
		var choices []string
		if o.Features.ThinkingPanel && selected != nil {
			choices = thinkingChoices(*selected)
		}
		if len(choices) > 0 || o.Features.SecurityFooter {
			s.renderMobileOptionsCard(c, p, o, choices)
		}

		if s.showClearFooter(o) {
			s.renderClearFooter(c, p, o, selected, true)
		}
	})
}

func (s *State) renderMobileSectionHeader(c *ui.Context, p theme.Palette, o Options, providers []protocol.AccountView) {
	t := c.Theme()
	title := fallback(o.Labels.AllProviders, "All providers")
	icon := "grid"
	switch s.providerFilter {
	case providerFilterFavorites:
		title = fallback(o.Labels.Favorites, "Favorites")
		icon = "star-filled"
	case providerFilterAll, "":
	default:
		for _, a := range providers {
			if a.ID == s.providerFilter {
				title = a.Name
				icon = ""
				break
			}
		}
	}
	ui.Row(c.Key("mp-mobile-sec-head")).FillWidth().Padding(t.Space(1.75), t.Space(3.5), t.Space(1.25), t.Space(3.5)).
		AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
		if icon != "" {
			icons.Draw(c, icon, t.Space(3.5), p.TextMuted).Shrink(0)
		}
		ui.Text(c, title).FontSize(t.Rem(.82)).FontWeight(500).TextColor(p.TextMuted).SingleLine()
	})
}

func (s *State) renderMobileModelRow(c *ui.Context, p theme.Palette, o Options, m protocol.ModelView, showProvider bool) {
	t := c.Theme()
	title := ModelTitle(m)
	selected := m.ID == o.SelectedModelID
	favorited := slices.Contains(o.Favorites, m.ID)

	rowBg := ui.Transparent
	if selected {
		if t.Dark {
			rowBg = ui.RGBA(255, 255, 255, 0.08)
		} else {
			rowBg = p.Brand.Alpha(.10)
		}
	}
	row := ui.Row(c.Key("mm-"+m.ID)).FillWidth().MinHeight(t.Space(12)).
		Radius(t.Space(3)).AlignItems(ui.Center).Padding(t.Space(1.75), t.Space(2.5)).Gap(t.Space(1.5)).
		Background(rowBg).
		Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})

	row.Children(func() {
		pick := ui.ButtonBase(c.Key("pick")).Label(title).AccessSelected(selected).
			Grow(1).MinWidth(0).MinHeight(t.Space(9)).AlignItems(ui.Center).Justify(ui.Start).Gap(t.Space(2.5))
		pick.Children(func() {
			drawModelMark(c, p, m, t.Space(5.5))
			ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
				ui.Text(c, title).MinWidth(0).SingleLine().FontSize(t.Rem(.94)).FontWeight(560).TextColor(p.Text)
				if showProvider && m.ProviderName != "" {
					ui.Text(c, m.ProviderName).MinWidth(0).SingleLine().FontSize(t.Rem(.78)).TextColor(p.TextMuted)
				}
			})
			if selected {
				icons.Draw(c.Key("mcheck"), "check", t.Space(4.25), p.Text).Shrink(0)
			}
		})
		if pick.Clicked() {
			s.mobileMenu = mobileMenuNone
			if o.OnSelectModel != nil {
				o.OnSelectModel(m.ID)
			}
			if o.CloseOnModelSelect {
				s.Open = false
			}
		}

		if o.Features.Favorites && o.OnToggleFavorite != nil {
			starIcon := "star"
			starColor := p.TextMuted.Alpha(.55)
			if favorited {
				starIcon = "star-filled"
				starColor = p.Text
			}
			favBtn := ui.ButtonBase(c.Key("fav")).
				Label(fallback(o.Labels.FavoriteToggle, "Toggle favorite") + " " + title).
				Size(t.Space(8.5), t.Space(8.5)).Radius(t.Space(2)).Center()
			favBtn.Children(func() {
				icons.Draw(c, starIcon, t.Space(4.25), starColor)
			})
			if favBtn.Clicked() {
				o.OnToggleFavorite(m.ID)
			}
		}
	})
}

func (s *State) renderMobileOptionsCard(c *ui.Context, p theme.Palette, o Options, choices []string) {
	t := c.Theme()
	cardBg := p.Surface2
	if t.Dark {
		cardBg = ui.RGBA(255, 255, 255, 0.06)
	}
	ui.Column(c.Key("mp-mobile-opts")).FillWidth().Padding(t.Space(2), t.Space(3), t.Space(1.5), t.Space(3)).Gap(t.Space(1.5)).Children(func() {
		ui.Text(c, fallback(o.Labels.OptionsTitle, "Options")).
			FontSize(t.Rem(.8)).FontWeight(500).TextColor(p.TextMuted).PaddingX(t.Space(1))

		ui.Column(c.Key("mp-mobile-opts-card")).FillWidth().
			Background(cardBg).Border(1, p.Line).Radius(t.Space(3.5)).Clip().Children(func() {
			hasThink := len(choices) > 0
			if hasThink {
				thinkVal := ThinkingLabel(o.Labels, o.SelectedThinking)
				if o.SelectedThinking == "" && o.EffectiveThinking != "" {
					thinkVal += " · " + ThinkingLabel(o.Labels, o.EffectiveThinking)
				}
				row := ui.ButtonBase(c.Key("mopt-think")).
					Label(fallback(o.Labels.ThinkingTitle, "Thinking Level") + ": " + thinkVal).
					FillWidth().Height(t.Space(11)).PaddingX(t.Space(3.5)).
					AlignItems(ui.Center).Gap(t.Space(2))
				row.Children(func() {
					ui.Text(c, fallback(o.Labels.ThinkingTitle, "Thinking Level")).
						FontSize(t.Rem(.92)).FontWeight(500).TextColor(p.Text).Grow(1).MinWidth(0).SingleLine()
					ui.Text(c, thinkVal).FontSize(t.Rem(.86)).TextColor(p.TextMuted).SingleLine()
					icons.Draw(c, "chev-down", t.Space(3.5), p.TextMuted).Shrink(0)
				})
				if row.Clicked() {
					if s.mobileMenu == mobileMenuThinking {
						s.mobileMenu = mobileMenuNone
					} else {
						s.mobileMenu = mobileMenuThinking
					}
				}
			}
			if hasThink && o.Features.SecurityFooter {
				ui.Divider(c).MarginX(t.Space(3.5))
			}
			if o.Features.SecurityFooter {
				policy := o.SecurityPolicy
				if policy == "" {
					policy = protocol.SecurityPolicyDefault
				}
				secVal, _, _ := SecurityLabel(o.Labels, policy)
				row := ui.ButtonBase(c.Key("mopt-sec")).
					Label(fallback(o.Labels.SecurityTitle, "Permissions") + ": " + secVal).
					FillWidth().Height(t.Space(11)).PaddingX(t.Space(3.5)).
					AlignItems(ui.Center).Gap(t.Space(2))
				row.Children(func() {
					ui.Text(c, fallback(o.Labels.SecurityTitle, "Permissions")).
						FontSize(t.Rem(.92)).FontWeight(500).TextColor(p.Text).Grow(1).MinWidth(0).SingleLine()
					ui.Text(c, secVal).FontSize(t.Rem(.86)).TextColor(p.TextMuted).SingleLine()
					icons.Draw(c, "chev-down", t.Space(3.5), p.TextMuted).Shrink(0)
				})
				if row.Clicked() {
					if s.mobileMenu == mobileMenuSecurity {
						s.mobileMenu = mobileMenuNone
					} else {
						s.mobileMenu = mobileMenuSecurity
					}
				}
			}
		})
	})
}

func (s *State) renderMobileFloatingMenu(c *ui.Context, p theme.Palette, o Options, selected *protocol.ModelView, bottomInset float32) {
	t := c.Theme()
	// Transparent backdrop closes only the floating option menu, keeping the sheet open.
	if ui.ButtonBase(c.Key("mp-mmenu-backdrop")).
		Absolute().Left(0).Top(0).Right(0).Bottom(0).ZIndex(15).
		Background(ui.Transparent).Clicked() {
		s.mobileMenu = mobileMenuNone
		return
	}

	cardBg := p.Surface.Alpha(.94)
	shadowAlpha := float32(0.22)
	if t.Dark {
		cardBg = ui.RGBA(34, 34, 38, 0.92)
		shadowAlpha = 0.55
	}
	bottomOffset := max(t.Space(16), bottomInset+t.Space(15))
	cardW := t.Rem(17.5)
	if winW, _ := c.Size(); winW > 0 {
		cardW = min(cardW, winW-t.Space(12))
	}

	ui.Column(c.Key("mp-mmenu-card")).
		Absolute().Right(t.Space(3.5)).Bottom(bottomOffset).ZIndex(20).
		Width(cardW).
		Material(glass.Blur{Radius: 24}).
		Background(cardBg).
		Border(1, p.LineStrong).
		Radius(t.Space(4.5)).
		Shadow(0, 12, 32, 0, ui.RGBA(0, 0, 0, shadowAlpha)).
		Padding(t.Space(2), t.Space(2)).Gap(t.Space(.5)).
		Transition(motion.PopoverTransition).
		Children(func() {
			switch s.mobileMenu {
			case mobileMenuSecurity:
				policy := o.SecurityPolicy
				if policy == "" {
					policy = protocol.SecurityPolicyDefault
				}
				// Order mirrors the reference: Full access, Default guard, Read-only.
				for _, candidate := range []string{
					protocol.SecurityPolicyFullAccess,
					protocol.SecurityPolicyDefault,
					protocol.SecurityPolicyReadOnly,
				} {
					pol := candidate
					lbl, desc, _ := SecurityLabel(o.Labels, pol)
					active := pol == policy
					item := ui.ButtonBase(c.Key("msec-"+pol)).Label(lbl).AccessSelected(active).
						Disabled(!o.CanManageSecurity).
						FillWidth().Padding(t.Space(2.5), t.Space(2.5)).Radius(t.Space(3)).
						AlignItems(ui.Start).Justify(ui.Start).Gap(t.Space(2.25))
					if active {
						item.Background(p.Surface2.Alpha(.55))
					}
					item.Children(func() {
						ui.Box(c).Width(t.Space(4.5)).Height(t.Space(5)).Shrink(0).Center().Children(func() {
							if active {
								icons.Draw(c, "check", t.Space(4), p.Text)
							}
						})
						ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(.75)).Children(func() {
							ui.Text(c, lbl).FontSize(t.Rem(.96)).FontWeight(600).TextColor(p.Text)
							ui.Text(c, desc).FontSize(t.Rem(.82)).TextColor(p.TextMuted).LineHeight(1.38)
						})
					})
					if item.Clicked() {
						s.mobileMenu = mobileMenuNone
						if pol != policy && o.OnSelectSecurity != nil {
							o.OnSelectSecurity(pol)
						}
					}
				}

			case mobileMenuThinking:
				var choices []string
				if selected != nil {
					choices = thinkingChoices(*selected)
				}
				allChoices := make([]string, 0, len(choices)+1)
				allChoices = append(allChoices, "")
				allChoices = append(allChoices, choices...)
				for _, choice := range allChoices {
					val := choice
					key := "mthink-auto"
					if val != "" {
						key = "mthink-" + val
					}
					lbl := ThinkingLabel(o.Labels, val)
					active := o.SelectedThinking == val
					item := ui.ButtonBase(c.Key(key)).Label(lbl).AccessSelected(active).
						FillWidth().Height(t.Space(10.5)).PaddingX(t.Space(2.5)).Radius(t.Space(3)).
						AlignItems(ui.Center).Justify(ui.Start).Gap(t.Space(2.25))
					if active {
						item.Background(p.Surface2.Alpha(.55))
					}
					item.Children(func() {
						ui.Box(c).Width(t.Space(4.5)).Shrink(0).Center().Children(func() {
							if active {
								icons.Draw(c, "check", t.Space(4), p.Text)
							}
						})
						ui.Text(c, lbl).FontSize(t.Rem(.95)).FontWeight(550).TextColor(p.Text).Grow(1).MinWidth(0).SingleLine()
					})
					if item.Clicked() {
						s.mobileMenu = mobileMenuNone
						if o.OnSelectThinking != nil {
							o.OnSelectThinking(val)
						}
					}
				}
			}
		})
}
