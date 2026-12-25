package settings

import (
	_ "embed"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
)

// Repeated cards and rows take their keys from the caller's stable IDs.
// A translated title or a display name can repeat under the same parent.
func (v *View) panel(c *ui.Context) ui.Element {
	t, p := c.Theme(), v.palette
	padding := t.Space(6.5)
	if v.compact {
		padding = t.Space(4)
	}
	return ui.Column(c).FillWidth().Shrink(0).Background(p.Surface).Border(1, p.Line).Radius(t.Space(4.25)).
		Shadow(0, 3, 12, -2, p.Shadow.Alpha(.28)).Padding(t.Space(5.75), padding, 0)
}

func (v *View) card(c *ui.Context, icon, title string, body func()) {
	t, p := c.Theme(), v.palette
	v.panel(c).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2.5)).MarginBottom(t.Space(1.25)).Children(func() {
			icons.Draw(c, icon, t.Space(5), p.Brand)
			ui.Text(c, title).FontSize(t.Rem(1.2)).LineHeight(1.5).FontWeight(650).TextColor(p.Text).Grow(1).MinWidth(0)
		})
		body()
	})
}
func (v *View) hint(c *ui.Context, text string) {
	if text != "" {
		ui.Text(c, text).FontSize(c.Theme().Rem(.87)).LineHeight(1.5).TextColor(v.palette.TextMuted).FillWidth()
	}
}
func (v *View) warning(c *ui.Context, text string) {
	t := c.Theme()
	ui.Text(c, text).FillWidth().TextColor(t.Danger).FontSize(t.Rem(.91)).Background(t.Danger.Alpha(.075)).Radius(t.Radius).Padding(t.Space(3))
}
func (v *View) line(c *ui.Context, first, wide bool) ui.Element {
	t, p := c.Theme(), v.palette
	stack := v.compact && wide
	line := ui.Row(c)
	if stack {
		line.Column().Gap(t.Space(3))
	} else {
		line.AlignItems(ui.Center).Gap(t.Space(5))
	}
	line.FillWidth().PaddingY(t.Space(4.75))
	if !first {
		line.BorderWidth(1, 0, 0, 0).BorderColor(p.Line)
	}
	return line
}
func (v *View) row(c *ui.Context, first bool, label, hint string, wide bool, control func()) {
	t, p := c.Theme(), v.palette
	v.line(c, first, wide).Children(func() {
		copy := ui.Column(c).Gap(t.Space(1))
		if v.compact && wide {
			copy.FillWidth()
		} else {
			copy.Grow(1).MinWidth(0)
		}
		copy.Children(func() {
			ui.Text(c, label).FontSize(t.Rem(1)).LineHeight(1.5).FontWeight(550).TextColor(p.Text).FillWidth()
			v.hint(c, hint)
		})
		if control != nil {
			control()
		}
	})
}
func settingSwitch(c *ui.Context, label string, value *bool, disabled bool) ui.Element {
	t := c.Theme()
	return ui.Switch(c, value).Label(label).Disabled(disabled).Size(t.Space(10.5), t.Space(6)).Radius(theme.PillRadius)
}

func (v *View) toggle(c *ui.Context, first bool, label, hint string, val, disabled bool, fn func(bool)) {
	v.row(c, first, label, hint, false, func() {
		if settingSwitch(c.Key(label), label, &val, disabled).Changed() {
			fn(val)
		}
	})
}
func (v *View) selectValue(c *ui.Context, label string, value string, items []string, width float32, disabled bool, choose func(int)) {
	field := ui.Select(c.Key(label), &value, items).Label(label).Height(c.Theme().Space(10)).Radius(c.Theme().Space(2.5)).FontSize(c.Theme().Rem(.94)).Disabled(disabled)
	if v.compact || width == 0 {
		field.FillWidth()
	} else {
		field.Width(width)
	}
	if field.Changed() {
		if i := slices.Index(items, value); i >= 0 {
			choose(i)
		}
	}
}

// Reading a login item can synchronously contact the OS. Run off the UI thread
// when a UI dispatcher is installed and publish updates via Dispatcher().
func (v *View) RefreshLogin() {
	if v.Desktop == nil || !v.LoginAvailable {
		return
	}
	desktop := v.Desktop
	v.loginGen++
	gen := v.loginGen
	apply := func(enabled bool) {
		if gen != v.loginGen {
			return
		}
		if v.openAtLogin != enabled {
			v.openAtLogin = enabled
			if v.active && v.page == General {
				v.refreshUI()
			}
		}
	}
	if dispatch := v.uiDispatcher(); dispatch != nil {
		go func() {
			enabled := desktop.OpenAtLogin()
			dispatch(func() { apply(enabled) })
		}()
		return
	}
	apply(desktop.OpenAtLogin())
}

func (v *View) setOpenAtLogin(b bool) {
	if v.Desktop == nil || !v.LoginAvailable || v.loginBusy {
		return
	}
	desktop := v.Desktop
	v.loginGen++
	gen := v.loginGen
	apply := func(err error, enabled bool) {
		if gen != v.loginGen {
			return
		}
		v.loginBusy = false
		v.openAtLogin = enabled
		if err != nil || enabled != b {
			v.problem = v.t("FailedLocal")
		} else {
			v.problem = ""
		}
		v.refreshUI()
	}
	if dispatch := v.uiDispatcher(); dispatch != nil {
		v.loginBusy = true
		go func() {
			err := desktop.SetOpenAtLogin(b)
			enabled := desktop.OpenAtLogin()
			dispatch(func() { apply(err, enabled) })
		}()
		return
	}
	err := desktop.SetOpenAtLogin(b)
	apply(err, desktop.OpenAtLogin())
}

func (v *View) general(c *ui.Context) {
	t, p := c.Theme(), v.palette
	prefs := v.Prefs.Value
	v.card(c, "palette", v.t("Appearance"), func() {
		space := t.Space(4.5)
		if v.compact {
			space = t.Space(2)
		}
		ui.Row(c).FillWidth().Gap(space).Padding(t.Space(2.5), 0, t.Space(5.25)).Children(func() {
			for i, name := range []string{"Light", "Dark", "System"} {
				label := v.t(name)
				mode := []string{"light", "dark", "system"}[i]
				active := prefs.Appearance == mode
				b := ui.ButtonBase(c.Key(mode)).Column().Grow(1).MinWidth(0).Label(label).AccessSelected(active).Radius(t.Radius).AlignItems(ui.Center).Gap(t.Space(2))
				b.Children(func() {
					box := ui.Box(c).FillWidth().Padding(t.Space(.75)).Radius(t.Radius+4).Border(2, ui.Transparent).
						Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
					if active {
						box.BorderColor(p.Brand)
					} else if b.Hovered() {
						box.BorderColor(p.Brand.Alpha(.45))
					}
					motion.PressScale(b, box, 0.98)
					box.Children(func() {
						ui.Image(c, previews[i]).FillWidth().AspectRatio(240.0 / 124).Radius(t.Radius * .8).Fit(ui.Cover)
						if active {
							d := t.Space(5.5)
							ui.Box(c.Key("active-check")).Absolute().Right(t.Space(3)).Bottom(t.Space(3)).Size(d, d).Center().
								Background(p.Brand).Border(2, t.AccentText).Radius(d / 2).
								Transition(motion.BadgePopTransition).
								Children(func() { icons.Draw(c, "check", d*.67, t.AccentText) })
						}
					})
					text := ui.Text(c, label).FontSize(t.Rem(.94)).TextColor(p.Text)
					if active {
						text.TextColor(p.Brand).FontWeight(600)
					}
				})
				if b.Clicked() {
					if pt, ok := motion.BoundsCenter(b.LayoutBounds()); ok && v.OnThemeChange != nil {
						v.OnThemeChange(pt)
					}
					prefs.Appearance = mode
					v.Prefs.Set(prefs)
				}
			}
		})
		v.row(c, false, v.t("Color"), "", true, func() {
			ui.Row(c).Gap(t.Space(.75)).Children(func() {
				for i, name := range []string{"Purple", "Blue", "Teal", "Orange", "Pink", "Graphite"} {
					col := ui.Hex(theme.Accents[i])
					active := prefs.Accent == i
					b := ui.ButtonBase(c.Key(name)).Size(t.Space(8.75), t.Space(8.75)).Center().Label(v.t(name)).Tooltip(v.t(name)).AccessSelected(active).Radius(theme.PillRadius).
						Border(2, ui.Transparent).
						Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
					if active || b.Hovered() {
						b.BorderColor(col)
					}
					b.Children(func() {
						dot := ui.Box(c).Size(t.Space(6.25), t.Space(6.25)).Radius(theme.PillRadius).Center().Background(col)
						motion.PressScale(b, dot, 0.88)
						dot.Children(func() {
							if active {
								icons.Draw(c.Key("check"), "check", t.Space(4), t.AccentText).
									Transition(motion.BadgePopTransition)
							}
						})
					})
					if b.Clicked() {
						if pt, ok := motion.BoundsCenter(b.LayoutBounds()); ok && v.OnThemeChange != nil {
							v.OnThemeChange(pt)
						}
						prefs.Accent = i
						v.Prefs.Set(prefs)
					}
				}
			})
		})
	})
	v.card(c, "sliders", v.t("Basic"), func() {
		v.row(c, true, v.t("Language"), v.t("LanguageHint"), true, func() {
			languages := []string{"简体中文", "English"}
			current := languages[1]
			if prefs.Locale == "zh-Hans" || prefs.Locale == "" && isChinese(c.Locale()) {
				current = languages[0]
			}
			v.selectValue(c, v.t("Language"), current, languages, t.Space(38), false, func(i int) { prefs.Locale = []string{"zh-Hans", "en"}[i]; v.Prefs.Set(prefs) })
		})
		if v.Desktop != nil {
			if v.LoginAvailable {
				v.toggle(c, false, v.t("Startup"), v.t("StartupHint"), v.openAtLogin, v.loginBusy, func(b bool) {
					v.setOpenAtLogin(b)
				})
			}
			if v.Desktop.TrayAvailable() {
				v.toggle(c, false, v.t("Tray"), v.t("TrayHint"), prefs.CloseToTray, false, func(b bool) { prefs.CloseToTray = b; v.Prefs.Set(prefs) })
			}
		}
	})
}
func isChinese(locale string) bool { return len(locale) >= 2 && locale[:2] == "zh" }

func (v *View) chat(c *ui.Context) {
	p := v.Prefs.Value
	v.card(c, "messages", v.t("Replies"), func() {
		v.row(c, true, v.t("Shortcut"), v.t("ShortcutHint"), true, func() {
			keys := []string{"Enter", "Ctrl + Enter"}
			current := keys[0]
			if p.ModifierSend {
				current = keys[1]
			}
			v.selectValue(c, v.t("Shortcut"), current, keys, c.Theme().Space(40), false, func(i int) { p.ModifierSend = i == 1; v.Prefs.Set(p) })
		})
		v.toggle(c, false, v.t("Stream"), v.t("StreamHint"), p.Stream, false, func(b bool) { p.Stream = b; v.Prefs.Set(p) })
		v.toggle(c, false, v.t("Tools"), v.t("ToolsHint"), p.ShowTools, false, func(b bool) { p.ShowTools = b; v.Prefs.Set(p) })
	})
}

func (v *View) about(c *ui.Context) {
	t := c.Theme()
	v.card(c, "info", v.t("About"), func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).PaddingY(t.Space(6)).Children(func() {
			ui.Image(c, mark).Size(t.Space(20), t.Space(20))
			ui.Text(c, "PicoBot").Bold().FontSize(t.Rem(1.6))
			ui.Text(c, v.t("AboutHint")).TextColor(v.palette.TextMuted)
		})
		version := v.version
		if version == "" {
			version = v.t("DevBuild")
		}
		v.row(c, false, v.t("Version"), "", true, func() { ui.Text(c, version).TextColor(v.palette.TextMuted).Selectable() })
	})
}

// The appearance options show the supplied artwork in its own colors.
var (
	//go:embed appearance/light.svg
	lightArt []byte
	//go:embed appearance/dark.svg
	darkArt []byte
	//go:embed appearance/system.svg
	systemArt []byte
	previews  = [...]*ui.SVG{ui.MustParseSVG(lightArt), ui.MustParseSVG(darkArt), ui.MustParseSVG(systemArt)}
)
