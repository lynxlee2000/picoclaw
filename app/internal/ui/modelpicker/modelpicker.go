// Package modelpicker provides a reusable, feature-gated native model selector
// popover for both the chat composer (full 3-column layout with provider rail,
// favorites, search, thinking level, and global security policy) and settings
// pages (compact 2-column layout with provider rail and searchable model list).
//
// Checked against MyGo v0.11.1 (ui.Select, ui.Combobox, ui.Popover,
// ui.SearchField, ui.List): MyGo has no multi-pane provider+model+thinking
// composite picker, so this wrapper composes ui.PopoverBase, ui.SearchField,
// ui.List, ui.ButtonBase, ui.Badge, and ui.Divider directly.
package modelpicker

import (
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/ui/navigation"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

const (
	providerFilterAll       = "__all__"
	providerFilterFavorites = "__favorites__"
	defaultCollapsedCount   = 5
)

// Features toggles optional sections so the same component works across the
// chat composer and every settings model selector without dead chrome.
type Features struct {
	ProviderRail   bool // Left provider icon rail (+ optional Favorites & Add Provider).
	Favorites      bool // Favorites filter, per-row star toggle, and ⌘1..⌘4 badges.
	Search         bool // Search input above the model list.
	ThinkingPanel  bool // Right-hand thinking-level column (auto-omitted when false).
	SecurityFooter bool // Bottom-right global security policy switcher.
	AllowClear     bool // Show a clear / unset option at the top (for optional settings).
	CollapseExtra  bool // Fold models beyond the first few behind a "Show more" toggle.
}

// ChatFeatures enables every panel for the interactive chat composer.
func ChatFeatures() Features {
	return Features{
		ProviderRail:   true,
		Favorites:      true,
		Search:         true,
		ThinkingPanel:  true,
		SecurityFooter: true,
		CollapseExtra:  true,
	}
}

// SettingsFeatures enables the compact two-column picker for settings forms.
func SettingsFeatures(allowClear bool) Features {
	return Features{
		ProviderRail: true,
		Search:       true,
		AllowClear:   allowClear,
	}
}

// Labels holds localized strings supplied by the caller.
type Labels struct {
	TriggerLabel        string
	Placeholder         string
	AllProviders        string
	Favorites           string
	AddProvider         string
	ShowMore            string
	ShowLess            string
	NoModels            string
	NoFavorites         string
	ClearOption         string
	ClearAction         string
	OptionsTitle        string
	ThinkingTitle       string
	ThinkingAuto        string
	ThinkingUnsupported string
	ThinkingChoices     map[string]string
	SecurityTitle       string
	SecurityReadOnly    string
	SecurityReadOnlySub string
	SecurityDefault     string
	SecurityDefaultSub  string
	SecurityFull        string
	SecurityFullSub     string
	FavoriteToggle      string
}

// Options configures one render pass of the picker.
type Options struct {
	Features             Features
	Labels               Labels
	Palette              theme.Palette
	Accounts             []protocol.AccountView
	Models               []protocol.ModelView
	Purpose              string   // Filter by m.Eligible containing Purpose (empty allows all enabled).
	ExcludeIDs           []string // Model IDs omitted from the list (e.g. existing fallbacks).
	SelectedModelID      string   // Active model ID (effective model in chat, or bound model in settings).
	SelectedThinking     string   // Active thinking level override ("" = Auto/model default).
	EffectiveThinking    string   // Model's own default thinking level when SelectedThinking == "".
	SecurityPolicy       string   // Effective global security policy (read_only / default / full_access).
	CanManageSecurity    bool     // Whether the user may change the global security policy.
	Favorites            []string // Ordered favorite model IDs for the star filter and ⌘1..⌘4.
	Disabled             bool
	Compact              bool // Mobile / narrow layout.
	CloseOnModelSelect   bool // Close popover after choosing a model (default true in settings, optional in chat).
	BorderlessTrigger    bool // Ghost trigger without an outer border or resting fill (for inline toolbars/composers).
	TriggerWidth         float32
	TriggerPrefix        string // Optional fallback text when SelectedModelID is empty.
	OnSelectModel        func(modelID string)
	OnSelectThinking     func(level string)
	OnSelectSecurity     func(policy string)
	OnToggleFavorite     func(modelID string)
	OnAddProvider        func()
}

type mobileMenuKind uint8

const (
	mobileMenuNone mobileMenuKind = iota
	mobileMenuThinking
	mobileMenuSecurity
)

// State owns transient popover UI state across frames.
type State struct {
	Open           bool
	providerFilter string
	query          string
	expanded       bool
	securityOpen   bool
	mobileMenu     mobileMenuKind
	focusedIdx     int
	keyboardNav    bool
	sheet          motion.SheetTransition
	list           ui.ListState
	searchHandle   ui.Handle
}

// ModelTitle returns the preferred display name for a registered model.
func ModelTitle(m protocol.ModelView) string {
	if m.Name != "" && m.Name != m.UpstreamID {
		return m.Name
	}
	if m.Metadata.Name != "" {
		return m.Metadata.Name
	}
	return m.UpstreamID
}

// ThinkingLabel returns a localized label for a thinking level value.
func ThinkingLabel(labels Labels, value string) string {
	if value == "" {
		if labels.ThinkingAuto != "" {
			return labels.ThinkingAuto
		}
		return "Auto"
	}
	if labels.ThinkingChoices != nil {
		if l := labels.ThinkingChoices[value]; l != "" {
			return l
		}
	}
	switch value {
	case "off", "none":
		return "Off"
	case "low":
		return "Low"
	case "medium":
		return "Medium"
	case "high":
		return "High"
	case "xhigh":
		return "Extra"
	case "adaptive":
		return "Adaptive"
	default:
		return value
	}
}

// SecurityLabel returns the localized label and icon glyph for a security policy.
func SecurityLabel(labels Labels, policy string) (label, subtitle, icon string) {
	switch policy {
	case protocol.SecurityPolicyReadOnly:
		return fallback(labels.SecurityReadOnly, "Read-only"), fallback(labels.SecurityReadOnlySub, "Inspect and plan only"), "eye"
	case protocol.SecurityPolicyFullAccess:
		return fallback(labels.SecurityFull, "Full access"), fallback(labels.SecurityFullSub, "No workspace or approval limits"), "shield-off"
	default:
		return fallback(labels.SecurityDefault, "Default guard"), fallback(labels.SecurityDefaultSub, "Workspace guard + unknown command approval"), "shield"
	}
}

func fallback(v, def string) string {
	if v != "" {
		return v
	}
	return def
}

// View renders the trigger button and its anchored popover panel.
func (s *State) View(c *ui.Context, o Options) ui.Element {
	anchor := s.renderTrigger(c, o)
	s.Popover(c, anchor, o)
	return anchor
}

// Popover renders only the anchored popover panel (on desktop) or a native
// bottom sheet (on phones / narrow screens) for a custom trigger element.
func (s *State) Popover(c *ui.Context, anchor ui.Element, o Options) {
	if o.Disabled {
		s.Open = false
	}
	t := c.Theme()
	winW, winH := c.Size()
	compact := o.Compact || (winW > 0 && winW < t.Rem(34))

	if compact {
		s.renderMobileSheet(c, o)
		return
	}
	if !s.Open {
		s.securityOpen = false
		return
	}
	p := o.Palette
	if p.Surface == (ui.Color{}) {
		_, p = theme.Build(t.Dark)
	}
	eligible := eligibleModels(o.Models, o.Purpose, o.ExcludeIDs)
	providers := activeProviders(o.Accounts, eligible)
	s.normalizeFilter(o, providers)
	filtered := filterModels(eligible, s.providerFilter, s.query, o.Favorites)
	selected := findModel(eligible, o.SelectedModelID)
	if selected == nil {
		selected = findModel(o.Models, o.SelectedModelID)
	}
	shortcutMap := shortcutLabels(o.Favorites, eligible, o.Features.Favorites)

	topInset, _, bottomInset, _ := c.SafeArea()

	ui.PopoverBase(c, anchor, &s.Open, func(panel ui.Element) {
		panelW := s.panelWidth(t, o, winW)
		panelMaxH := t.Rem(25)
		if availH := winH - topInset - bottomInset - t.Space(20); availH > 0 {
			panelMaxH = min(panelMaxH, max(t.Rem(14), availH))
		}
		shadowAlpha := float32(0.18)
		if t.Dark {
			shadowAlpha = 0.45
		}
		panel.Focusable().
			Margin(t.Space(1.5), 0, t.Space(1.5), 0).
			Width(panelW).MaxHeight(panelMaxH).
			Background(p.Surface).
			Border(1, p.LineStrong).
			Radius(t.Radius + t.Space(1.5)).
			Shadow(0, 10, 28, 0, ui.RGBA(0, 0, 0, shadowAlpha)).
			Clip().
			Transition(motion.PopoverTransition)
		if !o.Features.Search {
			panel.AutoFocus()
		}

		canCollapse := o.Features.CollapseExtra && strings.TrimSpace(s.query) == "" && len(filtered) > defaultCollapsedCount
		visibleLen := len(filtered)
		if canCollapse && !s.expanded {
			visibleLen = defaultCollapsedCount
		}
		if visibleLen == 0 {
			s.focusedIdx = 0
		} else if s.focusedIdx < 0 || s.focusedIdx >= visibleLen {
			s.focusedIdx = 0
		}

		if !s.securityOpen && visibleLen > 0 {
			switch {
			case panel.Shortcut(0, ui.KeyDown):
				s.keyboardNav = true
				if canCollapse && !s.expanded && s.focusedIdx+1 >= visibleLen {
					s.expanded = true
					visibleLen = len(filtered)
				}
				s.focusedIdx = (s.focusedIdx + 1) % visibleLen
				s.list.ScrollIntoView(s.focusedIdx)
			case panel.Shortcut(0, ui.KeyUp):
				s.keyboardNav = true
				if canCollapse && !s.expanded && s.focusedIdx == 0 {
					s.expanded = true
					visibleLen = len(filtered)
				}
				s.focusedIdx = (s.focusedIdx + visibleLen - 1) % visibleLen
				s.list.ScrollIntoView(s.focusedIdx)
			}
		}

		searchSubmitted := s.renderDesktopBody(c, p, o, providers, filtered, selected, shortcutMap, panelMaxH)

		if !s.securityOpen && visibleLen > 0 {
			if searchSubmitted || (panel.Focused() && panel.Shortcut(0, ui.KeyEnter)) {
				if s.focusedIdx >= 0 && s.focusedIdx < len(filtered) && o.OnSelectModel != nil {
					o.OnSelectModel(filtered[s.focusedIdx].ID)
					if o.CloseOnModelSelect {
						s.Open = false
					}
				}
			}
		}
	})
}

func (s *State) panelWidth(t *ui.Theme, o Options, winW float32) float32 {
	var w float32
	if o.Features.ProviderRail {
		w += t.Space(11)
	}
	w += t.Rem(19.5) // Middle searchable model list column.
	if o.Features.ThinkingPanel || o.Features.SecurityFooter {
		w += t.Rem(10.5) // Compact thinking-level column.
	}
	if winW > 0 {
		w = min(w, max(t.Rem(18), winW-t.Space(8)))
	}
	return w
}

func (s *State) renderTrigger(c *ui.Context, o Options) ui.Element {
	t := c.Theme()
	p := o.Palette
	if p.Surface == (ui.Color{}) {
		_, p = theme.Build(t.Dark)
	}
	selected := findModel(o.Models, o.SelectedModelID)
	placeholder := fallback(o.TriggerPrefix, fallback(o.Labels.ClearOption, "Select model"))
	label := placeholder
	if selected != nil {
		label = ModelTitle(*selected)
	}
	triggerH := t.Space(8.5)
	if o.Compact {
		triggerH = t.Space(10)
	}
	trigger := ui.ButtonBase(c.Key("model-picker-trigger")).
		Role(ui.RolePopUpButton).
		Label(fallback(o.Labels.TriggerLabel, label)).
		Disabled(o.Disabled).
		AlignItems(ui.Center).
		Gap(t.Space(1.75)).
		Height(triggerH).
		PaddingX(t.Space(2.5)).
		Radius(t.Space(2.25)).
		Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
	if o.BorderlessTrigger {
		// KeepFocus prevents FingerDown on iOS FloatingComposer from blurring
		// the text editor and unmounting/collapsing the action row mid-tap.
		trigger.KeepFocus().Background(ui.Transparent).PaddingX(t.Space(2))
	} else {
		trigger.Background(p.Surface2).Border(1, p.Line)
	}
	if o.TriggerWidth > 0 {
		trigger.Width(o.TriggerWidth)
	} else {
		trigger.MaxWidth(t.Rem(18))
	}
	if s.Open {
		if o.BorderlessTrigger {
			trigger.Background(p.Brand.Alpha(.10))
		} else {
			trigger.BorderColor(p.Brand.Alpha(.65)).Background(p.Brand.Alpha(.08))
		}
	} else if trigger.Hovered() && !o.Disabled {
		trigger.Background(t.SurfaceHover)
	}
	chevTarget := float32(0)
	if s.Open {
		chevTarget = 180
	}
	chevAngle := trigger.AnimateTo("chev-open", chevTarget, ui.Snappy)
	trigger.Children(func() {
		if selected != nil {
			drawModelMark(c, p, *selected, t.Space(4.25))
			ui.Text(c, label).MinWidth(0).Shrink(1).SingleLine().FontSize(t.Rem(.88)).FontWeight(550).TextColor(p.Text)
		} else {
			ui.Text(c, label).MinWidth(0).Shrink(1).SingleLine().FontSize(t.Rem(.88)).TextColor(p.TextMuted)
		}
		if o.Features.ThinkingPanel && selected != nil && len(thinkingChoices(*selected)) > 0 {
			activeThink := o.SelectedThinking
			if activeThink == "" {
				activeThink = o.EffectiveThinking
			}
			if activeThink != "" && activeThink != "off" {
				ui.Badge(c, ThinkingLabel(o.Labels, activeThink)).
					Padding(t.Space(.4), t.Space(1.5)).Radius(t.Space(1.25)).
					Background(p.Brand.Alpha(.12)).TextColor(p.Brand).FontSize(t.Rem(.76))
			}
		}
		if o.TriggerWidth > 0 {
			ui.Spacer(c)
		}
		icons.Draw(c, "chev-down", t.Space(3.5), p.TextMuted).Shrink(0).Rotate(chevAngle)
	})
	if trigger.Clicked() {
		s.Open = !s.Open
		if s.Open {
			s.securityOpen = false
			s.focusedIdx = 0
			s.keyboardNav = false
		}
	}
	return trigger
}

func (s *State) showClearFooter(o Options) bool {
	return o.Features.AllowClear && o.SelectedModelID != "" && !o.Disabled && o.OnSelectModel != nil
}

func (s *State) renderClearFooter(c *ui.Context, p theme.Palette, o Options, selected *protocol.ModelView, compact bool) {
	t := c.Theme()
	ui.Divider(c)
	barH := t.Space(9.5)
	if compact {
		barH = t.Space(11)
	}
	actionText := fallback(o.Labels.ClearAction, "Clear selection")
	ui.Row(c.Key("mp-clear-footer")).FillWidth().Height(barH).
		PaddingX(t.Space(3)).Gap(t.Space(2)).AlignItems(ui.Center).
		Background(p.Surface2.Alpha(.45)).Children(func() {
		if selected != nil {
			drawModelMark(c, p, *selected, t.Space(3.75))
			ui.Text(c, ModelTitle(*selected)).Grow(1).MinWidth(0).SingleLine().FontSize(t.Rem(.82)).TextColor(p.TextMuted)
		} else {
			ui.Spacer(c)
		}
		btnH := t.Space(7)
		if compact {
			btnH = t.Space(8.5)
		}
		btn := ui.ButtonBase(c.Key("mp-clear-action")).Label(actionText).
			Height(btnH).PaddingX(t.Space(2.25)).Radius(t.Space(1.5)).
			AlignItems(ui.Center).Gap(t.Space(1.25))
		if btn.Hovered() {
			btn.Background(t.Danger.Alpha(.10))
		}
		btn.Children(func() {
			ink := p.TextMuted
			if btn.Hovered() {
				ink = t.Danger
			}
			icons.Draw(c, "x", t.Space(3.25), ink).Shrink(0)
			ui.Text(c, actionText).FontSize(t.Rem(.82)).FontWeight(520).TextColor(ink).SingleLine()
		})
		if btn.Clicked() {
			s.Open = false
			o.OnSelectModel("")
		}
	})
}

func (s *State) renderDesktopBody(
	c *ui.Context,
	p theme.Palette,
	o Options,
	providers []protocol.AccountView,
	filtered []protocol.ModelView,
	selected *protocol.ModelView,
	shortcuts map[string]string,
	panelMaxH float32,
) (searchSubmitted bool) {
	t := c.Theme()
	var minH float32
	if o.Features.ThinkingPanel || o.Features.SecurityFooter {
		minH = t.Rem(18.5)
	}
	maxBodyH := panelMaxH
	if s.showClearFooter(o) {
		maxBodyH = max(t.Rem(10), panelMaxH-t.Space(10))
	}
	ui.Column(c.Key("mp-desktop-col")).FillWidth().MaxHeight(panelMaxH).Children(func() {
		root := ui.Box(c.Key("mp-desktop-root")).FillWidth().MaxHeight(maxBodyH)
		if minH > 0 {
			root.MinHeight(min(minH, maxBodyH))
		}
		root.Children(func() {
			body := ui.Row(c.Key("mp-body")).FillWidth().MaxHeight(maxBodyH).AlignItems(ui.Stretch)
			if minH > 0 {
				body.MinHeight(min(minH, maxBodyH))
			}
			body.Children(func() {
				if o.Features.ProviderRail {
					s.renderProviderRail(c, p, o, providers, maxBodyH)
				}
				searchSubmitted = s.renderModelColumn(c, p, o, filtered, shortcuts, len(providers) > 1)
				if o.Features.ThinkingPanel || o.Features.SecurityFooter {
					s.renderRightColumn(c, p, o, selected, maxBodyH)
				}
			})
			if o.Features.SecurityFooter && s.securityOpen {
				s.renderFloatingSecurityCard(c, p, o)
			}
		})
		if s.showClearFooter(o) {
			s.renderClearFooter(c, p, o, selected, false)
		}
	})
	return searchSubmitted
}

// renderProviderRail draws the left vertical icon rail (favorites, all,
// configured providers with right-edge active indicator bar, and bottom "+").
func (s *State) renderProviderRail(c *ui.Context, p theme.Palette, o Options, providers []protocol.AccountView, maxBodyH float32) {
	t := c.Theme()
	// Named fixed rail width so icon marks stay centered cleanly.
	railW := t.Space(11)
	ui.Column(c.Key("mp-rail")).Width(railW).Shrink(0).MinHeight(0).MaxHeight(maxBodyH).
		Background(p.Surface2.Alpha(.55)).
		BorderWidth(0, 1, 0, 0).BorderColor(p.Line).
		PaddingY(t.Space(2)).Gap(t.Space(1)).AlignItems(ui.Center).Children(func() {
		ui.Scroll(c.Key("mp-rail-scroll")).Grow(1).MinHeight(0).FillWidth().Scrollbars(false).Children(func() {
			ui.Column(c).FillWidth().Gap(t.Space(1)).AlignItems(ui.Center).Children(func() {
				if o.Features.Favorites {
					s.railIconButton(c.Key("rail-fav"), p, fallback(o.Labels.Favorites, "Favorites"), s.providerFilter == providerFilterFavorites, func() {
						icon := "star"
						ink := p.TextMuted
						if s.providerFilter == providerFilterFavorites {
							icon = "star-filled"
							ink = p.Text
						}
						icons.Draw(c, icon, t.Space(4.75), ink)
					}, func() {
						s.providerFilter = providerFilterFavorites
						s.expanded = false
						s.focusedIdx = 0
					})
				}
				s.railIconButton(c.Key("rail-all"), p, fallback(o.Labels.AllProviders, "All providers"), s.providerFilter == providerFilterAll, func() {
					ink := p.TextMuted
					if s.providerFilter == providerFilterAll {
						ink = p.Text
					}
					icons.Draw(c, "grid", t.Space(4.5), ink)
				}, func() {
					s.providerFilter = providerFilterAll
					s.expanded = false
					s.focusedIdx = 0
				})
				if len(providers) > 0 {
					ui.Divider(c).MarginX(t.Space(2.5)).MarginY(t.Space(1))
				}
				for _, a := range providers {
					acc := a
					active := s.providerFilter == acc.ID
					s.railIconButton(c.Key("rail-"+acc.ID), p, acc.Name, active, func() {
						drawProviderIcon(c, p, acc.APIBase, acc.Protocol, acc.Name, t.Space(5.5))
					}, func() {
						s.providerFilter = acc.ID
						s.expanded = false
						s.focusedIdx = 0
					})
				}
			})
		})
		if o.OnAddProvider != nil {
			add := ui.ButtonBase(c.Key("rail-add")).
				Label(fallback(o.Labels.AddProvider, "Add provider")).
				Tooltip(fallback(o.Labels.AddProvider, "Add provider")).
				Size(t.Space(8.5), t.Space(8.5)).Shrink(0).Radius(t.Space(2)).Center()
			if add.Hovered() {
				add.Background(t.SurfaceHover)
			}
			add.Children(func() {
				icons.Draw(c, "plus", t.Space(4.5), p.TextMuted)
			})
			if add.Clicked() {
				s.Open = false
				o.OnAddProvider()
			}
		}
	})
}

type railIndicatorMatch struct{ state *State }

func (s *State) railIconButton(c *ui.Context, p theme.Palette, tooltip string, active bool, draw func(), onClick func()) {
	t := c.Theme()
	row := ui.Row(c).FillWidth().Height(t.Space(9.5)).AlignItems(ui.Center).Justify(ui.Center)
	row.Children(func() {
		btn := ui.ButtonBase(c.Key("btn")).
			Label(tooltip).Tooltip(tooltip).AccessSelected(active).
			Size(t.Space(8.5), t.Space(8.5)).Radius(t.Space(2)).Center().
			Background(ui.Transparent).
			Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
		if active {
			btn.Background(p.Brand.Alpha(.14))
		} else if btn.Hovered() {
			btn.Background(t.SurfaceHover)
		}
		btn.Children(func() {
			face := ui.Box(c).Center()
			motion.PressScale(btn, face, 0.88)
			face.Children(draw)
		})
		if btn.Clicked() {
			onClick()
		}
		if active {
			// Crisp vertical accent bar that glides between providers via shared Match identity.
			ui.Box(c.Key("bar")).Absolute().Right(0).Top(t.Space(1.75)).Bottom(t.Space(1.75)).
				Width(t.Space(.75)).Radius(t.Space(.5)).Background(p.Brand).PassThrough().
				Transition(ui.ElementTransition{Animation: &ui.Snappy, Match: railIndicatorMatch{s}})
		}
	})
}

func (s *State) renderModelColumn(
	c *ui.Context,
	p theme.Palette,
	o Options,
	filtered []protocol.ModelView,
	shortcuts map[string]string,
	multiProvider bool,
) (submitted bool) {
	t := c.Theme()
	showProviderSuffix := multiProvider && (s.providerFilter == providerFilterAll || s.providerFilter == providerFilterFavorites || strings.TrimSpace(s.query) != "")
	col := ui.Column(c.Key("mp-models")).Grow(1).MinWidth(0)
	col.Children(func() {
		if o.Features.Search {
			ui.Box(c.Key("mp-search-wrap")).FillWidth().
				Padding(t.Space(2), t.Space(2.5)).
				BorderWidth(0, 0, 1, 0).BorderColor(p.Line).Children(func() {
				sf := ui.SearchField(c.Key("mp-search"), &s.query).
					Bind(&s.searchHandle).
					AutoFocus().
					Label(fallback(o.Labels.Placeholder, "Search models...")).
					Placeholder(fallback(o.Labels.Placeholder, "Search models...")).
					FillWidth().Height(t.Space(8.5)).
					Background(ui.Transparent).Border(0, ui.Transparent)
				if sf.Changed() {
					s.focusedIdx = 0
				}
				if sf.Submitted() {
					submitted = true
				}
			})
		}

		if len(filtered) == 0 {
			emptyText := fallback(o.Labels.NoModels, "No matching models")
			if s.providerFilter == providerFilterFavorites && strings.TrimSpace(s.query) == "" {
				emptyText = fallback(o.Labels.NoFavorites, "No favorite models yet")
			}
			ui.Column(c).FillWidth().Padding(t.Space(6), t.Space(4)).Center().Gap(t.Space(2)).Children(func() {
				icons.Draw(c, "cube", t.Space(6), p.TextMuted)
				ui.Text(c, emptyText).TextColor(p.TextMuted).FontSize(t.Rem(.88)).TextAlign(ui.Center)
			})
			return
		}

		visible := filtered
		canCollapse := o.Features.CollapseExtra && strings.TrimSpace(s.query) == "" && len(filtered) > defaultCollapsedCount
		if canCollapse && !s.expanded {
			visible = filtered[:defaultCollapsedCount]
		}

		rowH := t.Space(9.5)
		maxListH := t.Rem(16.5)
		s.list.Key = func(i int) any { return visible[i].ID }
		ui.List(c.Key("mp-list"), &s.list, len(visible), func(i int) {
			m := visible[i]
			s.renderModelRow(c, p, o, m, i, shortcuts[m.ID], showProviderSuffix)
		}).Label(fallback(o.Labels.TriggerLabel, "Models")).FillWidth().Padding(t.Space(1), t.Space(1.5)).
			Height(min(float32(len(visible))*rowH+t.Space(2), maxListH))

		if canCollapse {
			toggleText := fallback(o.Labels.ShowMore, "Show more")
			if s.expanded {
				toggleText = fallback(o.Labels.ShowLess, "Show less")
			}
			more := ui.ButtonBase(c.Key("mp-show-more")).Label(toggleText).
				FillWidth().Height(t.Space(8.5)).PaddingX(t.Space(3.5)).
				AlignItems(ui.Center).Justify(ui.Start)
			if more.Hovered() {
				more.Background(t.SurfaceHover)
			}
			more.Children(func() {
				ui.Text(c, toggleText).FontSize(t.Rem(.86)).TextColor(p.TextMuted)
			})
			if more.Clicked() {
				s.expanded = !s.expanded
			}
		}
	})
	return submitted
}

func (s *State) renderModelRow(c *ui.Context, p theme.Palette, o Options, m protocol.ModelView, idx int, shortcut string, showProvider bool) {
	t := c.Theme()
	title := ModelTitle(m)
	selected := m.ID == o.SelectedModelID
	favorited := slices.Contains(o.Favorites, m.ID)

	row := ui.Row(c.Key("m-"+m.ID)).FillWidth().Height(t.Space(9)).
		Radius(t.Space(1.75)).AlignItems(ui.Center).PaddingX(t.Space(2)).Gap(t.Space(1.5)).
		Background(ui.Transparent).
		Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
	if selected {
		row.Background(p.Brand.Alpha(.12))
	} else if idx == s.focusedIdx && (s.keyboardNav || s.query != "") {
		row.Background(t.SurfaceHover)
	} else if row.Hovered() {
		row.Background(t.SurfaceHover)
	}
	row.Children(func() {
		pick := ui.ButtonBase(c.Key("pick")).Label(title).AccessSelected(selected).
			Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Center).Justify(ui.Start).Gap(t.Space(2))
		pick.Children(func() {
			drawModelMark(c, p, m, t.Space(4.75))
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
				ui.Text(c, title).MinWidth(0).Shrink(1).SingleLine().FontSize(t.Rem(.9)).FontWeight(520).TextColor(p.Text).Tooltip(m.ProviderName + " · " + m.UpstreamID)
				if selected {
					icons.Draw(c.Key("selected-check"), "check", t.Space(3.75), p.TextMuted).Shrink(0).
						Transition(motion.BadgePopTransition)
				} else if showProvider && m.ProviderName != "" {
					ui.Text(c, m.ProviderName).SingleLine().FontSize(t.Rem(.8)).TextColor(p.TextMuted.Alpha(.75)).MaxWidth(t.Rem(5.5))
				}
			})
		})
		if pick.Clicked() {
			s.focusedIdx = idx
			s.keyboardNav = false
			if o.OnSelectModel != nil {
				o.OnSelectModel(m.ID)
			}
			if o.CloseOnModelSelect {
				s.Open = false
			}
		}

		if o.Features.Favorites && o.OnToggleFavorite != nil {
			starIcon := "star"
			starColor := p.TextMuted.Alpha(.45)
			if favorited {
				starIcon = "star-filled"
				starColor = ui.Hex("#e6a82e")
			}
			favBtn := ui.ButtonBase(c.Key("fav")).
				Label(fallback(o.Labels.FavoriteToggle, "Toggle favorite") + " " + title).
				Size(t.Space(6), t.Space(6)).Radius(t.Space(1.5)).Center().
				Background(ui.Transparent).
				Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
			if favBtn.Hovered() {
				favBtn.Background(p.Surface2)
				if !favorited {
					starColor = ui.Hex("#e6a82e").Alpha(.75)
				}
			}
			if favorited || row.Hovered() || favBtn.Hovered() {
				favBtn.Children(func() {
					star := icons.Draw(c, starIcon, t.Space(3.5), starColor).ContentTransition(motion.IconSwapTransition)
					motion.PressScale(favBtn, star, 0.82)
				})
			}
			if favBtn.Clicked() {
				o.OnToggleFavorite(m.ID)
			}
		}

		if shortcut != "" {
			ui.Badge(c, shortcut).
				Padding(t.Space(.35), t.Space(1.4)).Radius(t.Space(1.25)).
				Background(p.Surface2).Border(1, p.Line).
				TextColor(p.TextMuted).FontSize(t.Rem(.75))
		}
	})
}

func (s *State) renderRightColumn(c *ui.Context, p theme.Palette, o Options, selected *protocol.ModelView, maxBodyH float32) {
	t := c.Theme()
	// Slim right-hand column for thinking level + bottom-right security trigger.
	rightW := t.Rem(10.5)
	ui.Column(c.Key("mp-right")).Width(rightW).Shrink(0).MinHeight(0).MaxHeight(maxBodyH).
		BorderWidth(0, 0, 0, 1).BorderColor(p.Line).Children(func() {
		if o.Features.ThinkingPanel {
			s.renderThinkingSection(c, p, o, selected)
		} else {
			ui.Spacer(c)
		}
		if o.Features.SecurityFooter {
			ui.Box(c.Key("mp-sec-wrap")).FillWidth().Shrink(0).Padding(t.Space(1.75), t.Space(2)).Children(func() {
				s.renderSecurityTrigger(c, p, o)
			})
		}
	})
}

func (s *State) renderThinkingSection(c *ui.Context, p theme.Palette, o Options, selected *protocol.ModelView) {
	t := c.Theme()
	ui.Row(c.Key("mp-think-head")).FillWidth().Height(t.Space(12)).Shrink(0).
		PaddingX(t.Space(2.5)).Gap(t.Space(1.5)).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Line).Children(func() {
		ui.Text(c, fallback(o.Labels.ThinkingTitle, "Thinking Level")).
			FontSize(t.Rem(.82)).FontWeight(500).TextColor(p.TextMuted).Grow(1).MinWidth(0).SingleLine()
		if selected != nil {
			badge := shortModelTag(*selected)
			ui.Text(c, badge).FontSize(t.Rem(.8)).TextColor(p.TextMuted).MaxWidth(t.Rem(4)).SingleLine()
		}
	})

	var choices []string
	if selected != nil {
		choices = thinkingChoices(*selected)
	}
	if len(choices) == 0 {
		ui.Box(c).FillWidth().Grow(1).MinHeight(0).Padding(t.Space(3), t.Space(2.5)).Children(func() {
			ui.Text(c, fallback(o.Labels.ThinkingUnsupported, "Thinking level unavailable")).
				FontSize(t.Rem(.82)).TextColor(p.TextMuted).LineHeight(1.45)
		})
		return
	}

	allChoices := make([]string, 0, len(choices)+1)
	allChoices = append(allChoices, "")
	allChoices = append(allChoices, choices...)

	ui.Scroll(c.Key("mp-think-scroll")).Grow(1).MinHeight(0).FillWidth().Scrollbars(false).Children(func() {
		ui.Column(c.Key("mp-think-list")).FillWidth().Padding(t.Space(1.25), t.Space(1.5)).Gap(t.Space(.5)).Children(func() {
			for _, choice := range allChoices {
				val := choice
				key := "think-auto"
				if val != "" {
					key = "think-" + val
				}
				label := ThinkingLabel(o.Labels, val)
				isSelected := o.SelectedThinking == val
				row := ui.ButtonBase(c.Key(key)).Label(label).AccessSelected(isSelected).
					FillWidth().Height(t.Space(8.25)).PaddingX(t.Space(2)).
					Radius(t.Space(1.5)).AlignItems(ui.Center).Justify(ui.Start).
					Background(ui.Transparent).
					Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
				if isSelected {
					row.Background(p.Brand.Alpha(.10))
				} else if row.Hovered() {
					row.Background(t.SurfaceHover)
				}
				row.Children(func() {
					ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().FontSize(t.Rem(.88)).TextColor(p.Text)
					if isSelected {
						icons.Draw(c.Key("think-check"), "check", t.Space(3.75), p.Text).Shrink(0).
							Transition(motion.BadgePopTransition)
					}
				})
				if row.Clicked() && o.OnSelectThinking != nil {
					o.OnSelectThinking(val)
				}
			}
		})
	})
}

func (s *State) renderFloatingSecurityCard(c *ui.Context, p theme.Palette, o Options) {
	t := c.Theme()
	// Transparent backdrop inside the popover closes only the floating security
	// card on outside clicks while keeping the model picker popover open.
	if ui.ButtonBase(c.Key("mp-sec-backdrop")).
		Absolute().Left(0).Top(0).Right(0).Bottom(0).ZIndex(9).
		Background(ui.Transparent).Clicked() {
		s.securityOpen = false
		return
	}
	shadowAlpha := float32(0.18)
	if t.Dark {
		shadowAlpha = 0.5
	}
	// Floating card anchored above the bottom-right security trigger so the
	// right column stays slim while the segmented icon bar has breathing room.
	cardW := t.Rem(16.5)
	card := ui.Column(c.Key("mp-sec-floating")).
		Absolute().Right(t.Space(2)).Bottom(t.Space(10.5)).ZIndex(10).
		Focusable().AutoFocus().
		Width(cardW).
		Background(p.Surface).Border(1, p.LineStrong).Radius(t.Radius + t.Space(1)).
		Shadow(0, 8, 22, 0, ui.RGBA(0, 0, 0, shadowAlpha)).
		Padding(t.Space(3), t.Space(3.25)).Gap(t.Space(2.5)).
		Transition(motion.PopoverTransition)
	if card.Shortcut(0, ui.KeyEscape) || card.OverlayShortcut(0, ui.KeyEscape) {
		s.securityOpen = false
		return
	}
	card.Children(func() {
		s.renderSecurityCardContent(c, p, o)
	})
}

func (s *State) renderSecurityCardContent(c *ui.Context, p theme.Palette, o Options) {
	t := c.Theme()
	ui.Text(c, fallback(o.Labels.SecurityTitle, "Permissions")).
		FontSize(t.Rem(.8)).FontWeight(500).TextColor(p.TextMuted)
	s.renderSecuritySegments(c, p, o, true)
}

func (s *State) renderSecuritySegments(c *ui.Context, p theme.Palette, o Options, fixedDescHeight bool) {
	t := c.Theme()
	policy := o.SecurityPolicy
	if policy == "" {
		policy = protocol.SecurityPolicyDefault
	}
	policies := []string{
		protocol.SecurityPolicyReadOnly,
		protocol.SecurityPolicyDefault,
		protocol.SecurityPolicyFullAccess,
	}

	previewPolicy := policy
	segBg := p.Surface2
	activeBg := t.SurfaceHover
	if t.Dark {
		activeBg = ui.RGBA(255, 255, 255, 0.14)
	} else {
		activeBg = p.Surface
	}
	type securityPillMatch struct{ state *State }
	ui.Row(c.Key("mp-sec-seg")).FillWidth().Height(t.Space(9)).
		Background(segBg).Border(1, p.Line).Radius(t.Space(2)).
		Padding(t.Space(.75)).Gap(t.Space(.5)).AlignItems(ui.Stretch).Children(func() {
		for _, candidate := range policies {
			pol := candidate
			lbl, _, glyph := SecurityLabel(o.Labels, pol)
			active := pol == policy
			btn := ui.ButtonBase(c.Key("sec-"+pol)).Label(lbl).Tooltip(lbl).AccessSelected(active).
				Disabled(!o.CanManageSecurity).
				Grow(1).Basis(0).FillHeight().Radius(t.Space(1.5)).Center().
				Background(ui.Transparent).
				Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
			if !active && btn.Hovered() && o.CanManageSecurity {
				btn.Background(t.SurfaceHover.Alpha(.6))
			}
			if btn.Hovered() {
				previewPolicy = pol
			}
			btn.Children(func() {
				if active {
					pill := ui.Box(c.Key("sec-active-pill")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
						Radius(t.Space(1.5)).Background(activeBg).ZIndex(-1).PassThrough().
						Transition(ui.ElementTransition{Animation: &ui.Snappy, Match: securityPillMatch{s}})
					if !t.Dark {
						pill.Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.10))
					}
				}
				ink := p.TextMuted
				if active {
					ink = p.Text
				}
				icon := icons.Draw(c, glyph, t.Space(4.25), ink)
				if o.CanManageSecurity {
					motion.PressScale(btn, icon, 0.86)
				}
			})
			if btn.Clicked() {
				if pol != policy && o.OnSelectSecurity != nil {
					o.OnSelectSecurity(pol)
				}
			}
		}
	})

	title, desc, _ := SecurityLabel(o.Labels, previewPolicy)
	ui.Column(c.Key("mp-sec-desc")).FillWidth().Gap(t.Space(1)).Children(func() {
		if fixedDescHeight {
			ui.Text(c, title).FontSize(t.Rem(.92)).FontWeight(600).TextColor(p.Text).
				ContentTransition(motion.IconSwapTransition)
			// Fixed 2-line description area keeps the bottom-anchored floating card
			// from jumping vertically as the pointer moves across segments.
			ui.Text(c, desc).FontSize(t.Rem(.82)).TextColor(p.TextMuted).LineHeight(1.4).MinHeight(t.Rem(2.5)).
				ContentTransition(motion.IconSwapTransition)
		} else {
			ui.Text(c, desc).FontSize(t.Rem(.82)).TextColor(p.TextMuted).LineHeight(1.4).
				ContentTransition(motion.IconSwapTransition)
		}
	})
}

func (s *State) renderSecurityTrigger(c *ui.Context, p theme.Palette, o Options) {
	t := c.Theme()
	policy := o.SecurityPolicy
	if policy == "" {
		policy = protocol.SecurityPolicyDefault
	}
	curLabel, _, curIcon := SecurityLabel(o.Labels, policy)

	ui.Row(c.Key("mp-sec-row")).FillWidth().Justify(ui.End).Children(func() {
		btn := ui.ButtonBase(c.Key("mp-sec-trigger")).
			Label(fallback(o.Labels.SecurityTitle, "Permissions") + ": " + curLabel).
			Height(t.Space(7.5)).PaddingX(t.Space(2)).Radius(t.Space(1.75)).
			AlignItems(ui.Center).Gap(t.Space(1.5))
		if s.securityOpen {
			btn.Background(p.Surface2).Border(1, p.Line)
		} else if btn.Hovered() {
			btn.Background(t.SurfaceHover)
		}
		btn.Children(func() {
			ink := p.TextMuted
			if s.securityOpen {
				ink = p.Text
			}
			icons.Draw(c, curIcon, t.Space(3.75), ink).Shrink(0)
			ui.Text(c, curLabel).FontSize(t.Rem(.82)).TextColor(ink).SingleLine()
			rot := float32(180)
			if s.securityOpen {
				rot = 0
			}
			icons.Draw(c, "chev-down", t.Space(3), ink).Rotate(rot).Shrink(0)
		})
		if btn.Clicked() {
			s.securityOpen = !s.securityOpen
		}
	})
}

func (s *State) normalizeFilter(o Options, providers []protocol.AccountView) {
	if s.providerFilter == "" {
		if o.Features.Favorites && len(o.Favorites) > 0 {
			s.providerFilter = providerFilterFavorites
		} else {
			s.providerFilter = providerFilterAll
		}
	}
	if s.providerFilter == providerFilterFavorites && !o.Features.Favorites {
		s.providerFilter = providerFilterAll
	}
	if s.providerFilter != providerFilterAll && s.providerFilter != providerFilterFavorites {
		found := false
		for _, a := range providers {
			if a.ID == s.providerFilter {
				found = true
				break
			}
		}
		if !found {
			s.providerFilter = providerFilterAll
		}
	}
}

func eligibleModels(models []protocol.ModelView, purpose string, exclude []string) []protocol.ModelView {
	out := make([]protocol.ModelView, 0, len(models))
	for _, m := range models {
		if slices.Contains(exclude, m.ID) {
			continue
		}
		if purpose != "" {
			if !slices.Contains(m.Eligible, purpose) {
				continue
			}
		} else if !m.Enabled {
			continue
		}
		out = append(out, m)
	}
	return out
}

func activeProviders(accounts []protocol.AccountView, models []protocol.ModelView) []protocol.AccountView {
	hasModels := make(map[string]bool, len(accounts))
	for _, m := range models {
		hasModels[m.ProviderID] = true
	}
	out := make([]protocol.AccountView, 0, len(accounts))
	for _, a := range accounts {
		if hasModels[a.ID] {
			out = append(out, a)
		}
	}
	return out
}

func filterModels(models []protocol.ModelView, providerFilter, query string, favorites []string) []protocol.ModelView {
	needle := strings.ToLower(strings.TrimSpace(query))
	out := make([]protocol.ModelView, 0, len(models))
	for _, m := range models {
		if needle == "" {
			switch providerFilter {
			case providerFilterAll, "":
			case providerFilterFavorites:
				if !slices.Contains(favorites, m.ID) {
					continue
				}
			default:
				if m.ProviderID != providerFilter {
					continue
				}
			}
		} else {
			haystack := strings.ToLower(ModelTitle(m) + " " + m.UpstreamID + " " + m.ProviderName + " " + m.Protocol)
			if !strings.Contains(haystack, needle) {
				continue
			}
		}
		out = append(out, m)
	}
	if providerFilter == providerFilterFavorites && needle == "" {
		// Preserve the user's favorite ordering so ⌘1..⌘4 stay predictable.
		slices.SortStableFunc(out, func(a, b protocol.ModelView) int {
			return slices.Index(favorites, a.ID) - slices.Index(favorites, b.ID)
		})
	}
	return out
}

func findModel(models []protocol.ModelView, id string) *protocol.ModelView {
	if id == "" {
		return nil
	}
	for i := range models {
		if models[i].ID == id {
			return &models[i]
		}
	}
	return nil
}

func thinkingChoices(m protocol.ModelView) []string {
	if rule, ok := m.ParameterRules["thinking_level"]; ok && len(rule.Choices) > 0 {
		return rule.Choices
	}
	return nil
}

func shortModelTag(m protocol.ModelView) string {
	if m.Metadata.Family != "" {
		return m.Metadata.Family
	}
	if m.ProviderName != "" {
		return m.ProviderName
	}
	return ModelTitle(m)
}

func shortcutLabels(favorites []string, filtered []protocol.ModelView, enabled bool) map[string]string {
	if !enabled {
		return nil
	}
	out := make(map[string]string, len(navigation.FavoriteModelShortcuts))
	n := 0
	for _, id := range favorites {
		if n >= len(navigation.FavoriteModelShortcuts) {
			break
		}
		if findModel(filtered, id) != nil {
			out[id] = navigation.FavoriteModelShortcuts[n].Text()
			n++
		}
	}
	return out
}

func drawModelMark(c *ui.Context, p theme.Palette, m protocol.ModelView, size float32) {
	if mark := icons.ModelMark(m.Metadata.CanonicalID, m.UpstreamID, m.Metadata.Family); mark != nil {
		ui.Image(c, mark).Size(size, size).Shrink(0).TextColor(p.Text)
		return
	}
	drawProviderIcon(c, p, "", m.Protocol, m.ProviderName, size)
}

func drawProviderIcon(c *ui.Context, p theme.Palette, base, protocolName, fallbackName string, size float32) {
	_, endpointMark := icons.ProviderMark(base)
	var mark ui.ImageSource
	if endpointMark != nil {
		mark = endpointMark
	} else {
		_, mark = icons.ProtocolMark(protocolName)
	}
	if mark != nil {
		ui.Image(c, mark).Size(size, size).Shrink(0).TextColor(p.Text)
		return
	}
	initial := "?"
	for _, r := range strings.TrimSpace(fallbackName) {
		initial = string(unicode.ToUpper(r))
		break
	}
	ui.Box(c).Size(size, size).Shrink(0).Radius(size * .28).Center().Background(p.Surface2).Children(func() {
		ui.Text(c, initial).FontSize(size * .58).FontWeight(620).TextColor(p.Text)
	})
}
