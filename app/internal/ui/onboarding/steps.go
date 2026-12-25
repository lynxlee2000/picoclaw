package onboarding

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
)

type providerPreset struct {
	ID            string
	Protocol      string
	Name          string
	DefaultBase   string
	SupportsAuth  []string
	SupportsFetch bool
}

var providerPresets = []providerPreset{
	{ID: "deepseek", Protocol: "deepseek", Name: "DeepSeek", DefaultBase: "https://api.deepseek.com/v1", SupportsAuth: []string{"api_key"}, SupportsFetch: true},
	{ID: "openai", Protocol: "openai", Name: "OpenAI", DefaultBase: "https://api.openai.com/v1", SupportsAuth: []string{"api_key", "oauth"}, SupportsFetch: true},
	{ID: "anthropic", Protocol: "anthropic", Name: "Anthropic", DefaultBase: "https://api.anthropic.com/v1", SupportsAuth: []string{"api_key", "oauth"}, SupportsFetch: false},
	{ID: "gemini", Protocol: "gemini", Name: "Gemini", DefaultBase: "https://generativelanguage.googleapis.com/v1beta", SupportsAuth: []string{"api_key"}, SupportsFetch: false},
	{ID: "ollama", Protocol: "ollama", Name: "Ollama", DefaultBase: "http://127.0.0.1:11434/v1", SupportsAuth: []string{"none"}, SupportsFetch: true},
	{ID: "custom", Protocol: "openai", Name: "", DefaultBase: "", SupportsAuth: []string{"api_key", "none"}, SupportsFetch: true},
}

func findPreset(id string) providerPreset {
	for _, p := range providerPresets {
		if p.ID == id {
			return p
		}
	}
	return providerPresets[0]
}

func defaultPresetBase(id string) string { return findPreset(id).DefaultBase }

func (v *View) stepHeader(c *ui.Context, p theme.Palette, glyph, title, subtitle string) {
	t := c.Theme()
	ui.Column(c).FillWidth().Gap(t.Space(1.25)).MarginBottom(t.Space(4.5)).Children(func() {
		ui.Box(c).Size(t.Space(11.5), t.Space(11.5)).Radius(t.Space(3.5)).Center().
			Background(p.Brand.Alpha(.13)).MarginBottom(t.Space(2)).Children(func() {
			icons.Draw(c, glyph, t.Space(5.5), p.Brand)
		})
		ui.Text(c, title).FontSize(t.Rem(1.4)).LineHeight(1.3).FontWeight(700).TextColor(p.Text).FillWidth()
		if subtitle != "" {
			ui.Text(c, subtitle).FontSize(t.Rem(0.9)).LineHeight(1.45).TextColor(p.TextMuted).FillWidth()
		}
	})
}

func (v *View) errorBanner(c *ui.Context, msg string) {
	if msg == "" {
		return
	}
	t := c.Theme()
	ui.Text(c, msg).FillWidth().TextColor(t.Danger).FontSize(t.Rem(0.88)).LineHeight(1.45).
		Background(t.Danger.Alpha(.08)).Radius(t.Radius).Padding(t.Space(2.75), t.Space(3.25))
}

func (v *View) primaryCTA(c *ui.Context, label string, disabled bool) ui.Element {
	t := c.Theme()
	return ui.PrimaryButton(c, label).FillWidth().Height(t.Space(11)).Radius(t.Space(3)).
		FontSize(t.Rem(0.98)).FontWeight(650).Disabled(disabled)
}

func (v *View) quietCTA(c *ui.Context, p theme.Palette, label string, disabled bool) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c).FillWidth().Height(t.Space(9)).Radius(t.Space(2.5)).
		Center().Disabled(disabled).Label(label)
	if b.Hovered() {
		b.Background(p.Surface2)
	}
	b.Children(func() {
		ink := p.TextMuted
		if b.Hovered() {
			ink = p.Text
		}
		ui.Text(c, label).FontSize(t.Rem(0.88)).FontWeight(550).TextColor(ink)
	})
	return b
}

func (v *View) welcomeBody(c *ui.Context, p theme.Palette, l locales.Messages) {
	t := c.Theme()
	ui.Spacer(c).Grow(2)
	ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(3)).Children(func() {
		// Soft radial glow behind the brand mark.
		ui.Box(c).Size(t.Space(24), t.Space(24)).Center().Children(func() {
			ui.Box(c).Absolute().Size(t.Space(24), t.Space(24)).Radius(theme.PillRadius).
				Background(p.Brand.Alpha(.14))
			ui.Box(c).Absolute().Size(t.Space(19), t.Space(19)).Radius(theme.PillRadius).
				Background(p.Brand.Alpha(.10))
			ui.Image(c, brandMark).Size(t.Space(16), t.Space(16))
		})
		ui.Text(c, strings.ToUpper(l.Brand())).FontSize(t.Rem(0.84)).FontWeight(650).
			LetterSpacing(3).TextColor(p.TextMuted).MarginTop(t.Space(2))
		ui.Text(c, l.OnboardWelcomeTitle()).FontSize(t.Rem(1.65)).LineHeight(1.32).
			FontWeight(700).TextColor(p.Text).TextAlign(ui.Center)
	})
	ui.Spacer(c).Grow(3)
}

func (v *View) welcomeFooter(c *ui.Context, _ theme.Palette, l locales.Messages) {
	if v.primaryCTA(c.Key("welcome-start"), l.OnboardGetStarted(), false).Clicked() {
		v.goStep(StepGateway)
	}
}

func (v *View) gatewayBody(c *ui.Context, p theme.Palette, l locales.Messages) {
	if v.isMobileQR() {
		v.mobileQRBody(c, p, l)
		return
	}
	v.desktopGatewayBody(c, p, l)
}

func (v *View) gatewayFooter(c *ui.Context, p theme.Palette, l locales.Messages) {
	if v.isMobileQR() {
		v.mobileQRFooter(c, p, l)
		return
	}
	v.desktopGatewayFooter(c, p, l)
}

func (v *View) mobileQRBody(c *ui.Context, p theme.Palette, l locales.Messages) {
	t := c.Theme()
	ui.Spacer(c)
	v.stepHeader(c, p, "qrcode", l.OnboardMobileScanTitle(), l.OnboardMobileScanSubtitle())

	ui.Column(c).FillWidth().Gap(t.Space(3)).Children(func() {
		if v.scanner != nil && v.scanner.Preview() != nil {
			ui.Box(c.Key("qr-preview-frame")).FillWidth().Height(t.Space(64)).
				Radius(t.Space(4)).Border(1.5, p.Brand.Alpha(.45)).Background(p.Surface).Clip().Children(func() {
				ui.WebView(c.Key("qr-camera"), v.scanner.Preview()).Fill()
			})
		} else {
			ui.Column(c.Key("qr-placeholder")).FillWidth().Padding(t.Space(7), t.Space(5)).
				Radius(t.Space(4)).Border(1, p.Line).Background(p.Surface).
				AlignItems(ui.Center).Gap(t.Space(3)).Children(func() {
				ui.Box(c).Size(t.Space(14), t.Space(14)).Radius(t.Space(3.5)).Center().
					Background(p.Brand.Alpha(.12)).Children(func() {
					icons.Draw(c, "qrcode", t.Space(7.5), p.Brand)
				})
				statusText := l.OnboardMobileScanSubtitle()
				if v.connecting {
					statusText = l.OnboardConnecting()
				} else if v.scanStarted && v.scanErr == "" && v.gatewayErr == "" {
					statusText = l.OnboardMobileScanStarting()
				}
				ui.Text(c, statusText).FontSize(t.Rem(0.9)).TextColor(p.TextMuted).TextAlign(ui.Center)
			})
		}
		v.errorBanner(c, v.scanErr)
		v.errorBanner(c, v.gatewayErr)
	})
	ui.Spacer(c).Grow(2)
}

func (v *View) mobileQRFooter(c *ui.Context, p theme.Palette, l locales.Messages) {
	if v.gateway.Available() && !v.connecting {
		if v.primaryCTA(c.Key("mobile-continue-btn"), l.OnboardContinue(), false).Clicked() {
			v.goStep(StepAppearance)
		}
		if v.quietCTA(c.Key("mobile-rescan-btn"), p, l.OnboardMobileScanAction(), false).Clicked() {
			v.scanErr = ""
			v.gatewayErr = ""
			v.startScanner()
		}
		return
	}
	label := l.OnboardMobileScanAction()
	if v.connecting {
		label = l.OnboardConnecting()
	} else if v.scanner != nil {
		label = l.OnboardRetry()
	}
	if v.primaryCTA(c.Key("mobile-scan-btn"), label, v.connecting).Clicked() {
		v.scanErr = ""
		v.gatewayErr = ""
		v.startScanner()
	}
}

func (v *View) desktopGatewayBody(c *ui.Context, p theme.Palette, l locales.Messages) {
	t := c.Theme()
	ui.Spacer(c)
	v.stepHeader(c, p, "server", l.OnboardGatewayTitle(), l.OnboardGatewaySubtitle())

	ui.Column(c).FillWidth().Gap(t.Space(2.5)).Children(func() {
		v.gatewayOptionCard(c.Key("gw-local"), p, "monitor", l.OnboardLocalTitle(), l.OnboardLocalDesc(), l.OnboardRecommended(), v.gatewayMode == "local", func() {
			v.gatewayMode = "local"
			v.gatewayErr = ""
		})
		v.gatewayOptionCard(c.Key("gw-remote"), p, "globe", l.OnboardRemoteTitle(), l.OnboardRemoteDesc(), "", v.gatewayMode == "remote", func() {
			v.gatewayMode = "remote"
			v.gatewayErr = ""
		})

		if v.gatewayMode == "remote" {
			ui.Column(c.Key("gw-remote-form")).FillWidth().Background(p.Surface).
				Border(1, p.Line).Radius(t.Space(3.75)).Padding(t.Space(3.75)).Gap(t.Space(2.75)).
				Transition(motion.CollapseSlotTransition).Children(func() {
				ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
					ui.Text(c, l.OnboardRemoteAddress()).FontSize(t.Rem(0.86)).FontWeight(600).TextColor(p.Text)
					ui.TextInput(c.Key("remote-addr"), &v.remoteAddr).Label(l.OnboardRemoteAddress()).
						Placeholder("https://gateway.example.com").Keyboard(ui.KeyboardURL).
						Disabled(v.connecting).FillWidth().Height(t.Space(9.5)).Radius(t.Space(2.5))
				})
				ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
					ui.Text(c, l.OnboardRemoteCode()).FontSize(t.Rem(0.86)).FontWeight(600).TextColor(p.Text)
					code := ui.TextInput(c.Key("remote-code"), &v.pairCode).Label(l.OnboardRemoteCode()).
						Placeholder("ABCD-1234").Password().
						Disabled(v.connecting).FillWidth().Height(t.Space(9.5)).Radius(t.Space(2.5))
					if code.Submitted() && v.canSubmitRemote() {
						v.pairRemote(l)
					}
				})
			})
		}

		v.errorBanner(c, v.gatewayErr)
	})
	ui.Spacer(c).Grow(2)
}

func (v *View) desktopGatewayFooter(c *ui.Context, _ theme.Palette, l locales.Messages) {
	alreadyRemote := v.gatewayMode == "remote" && !v.canSubmitRemote() && v.gateway.Available() && v.snapshot.ActiveGatewayID != "local"
	label := l.OnboardContinue()
	disabled := v.connecting
	if v.gatewayMode == "remote" && !alreadyRemote {
		if v.connecting {
			label = l.OnboardConnecting()
		} else {
			label = l.OnboardConnect()
		}
		disabled = disabled || !v.canSubmitRemote()
	}
	if v.primaryCTA(c.Key("gateway-continue"), label, disabled).Clicked() {
		if alreadyRemote {
			v.goStep(StepAppearance)
		} else if v.gatewayMode == "local" {
			v.startLocalInBackground()
			v.goStep(StepAppearance)
		} else {
			v.pairRemote(l)
		}
	}
}

func (v *View) gatewayOptionCard(c *ui.Context, p theme.Palette, glyph, title, desc, badge string, selected bool, onSelect func()) {
	t := c.Theme()
	card := ui.ButtonBase(c).FillWidth().Padding(t.Space(3.5), t.Space(3.75)).Radius(t.Space(3.75)).
		Border(1.5, p.Line).Background(p.Surface).AlignItems(ui.Center).Gap(t.Space(3.25)).
		Label(title).Description(desc).AccessSelected(selected).Disabled(v.connecting).
		Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
	if selected {
		card.BorderColor(p.Brand).Background(p.Brand.Alpha(.10))
	} else if card.Hovered() {
		card.BorderColor(p.Brand.Alpha(.45))
	}
	card.Children(func() {
		iconBg, iconInk := p.Surface2, p.Text
		if selected {
			iconBg, iconInk = p.Brand, t.AccentText
		}
		ui.Box(c).Size(t.Space(9.5), t.Space(9.5)).Radius(t.Space(2.75)).Center().Background(iconBg).Shrink(0).Children(func() {
			icons.Draw(c, glyph, t.Space(4.75), iconInk)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(0.75)).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Wrap().Children(func() {
				ui.Text(c, title).FontSize(t.Rem(0.96)).FontWeight(650).TextColor(p.Text)
				if badge != "" {
					ui.Text(c, badge).FontSize(t.Rem(0.75)).FontWeight(600).TextColor(p.Brand).
						Background(p.Brand.Alpha(.14)).Radius(theme.PillRadius).Padding(t.Space(0.5), t.Space(2))
				}
			})
			ui.Text(c, desc).FontSize(t.Rem(0.84)).LineHeight(1.4).TextColor(p.TextMuted).FillWidth()
		})
		// Radio indicator.
		dot := ui.Box(c).Size(t.Space(4.5), t.Space(4.5)).Radius(theme.PillRadius).Center().Shrink(0).
			Border(1.5, p.LineStrong)
		if selected {
			dot.BorderColor(p.Brand).Background(p.Brand).Children(func() {
				ui.Box(c).Size(t.Space(1.75), t.Space(1.75)).Radius(theme.PillRadius).Background(t.AccentText)
			})
		}
	})
	if card.Clicked() {
		onSelect()
	}
}

func (v *View) canSubmitRemote() bool {
	return strings.TrimSpace(v.remoteAddr) != "" && strings.TrimSpace(v.pairCode) != ""
}

func (v *View) appearanceBody(c *ui.Context, p theme.Palette, l locales.Messages) {
	t := c.Theme()
	prefs := v.Prefs.Value
	ui.Spacer(c)
	v.stepHeader(c, p, "palette", l.OnboardAppearanceTitle(), l.OnboardAppearanceSubtitle())

	ui.Column(c.Key("appearance-card")).FillWidth().Background(p.Surface).Border(1, p.Line).
		Radius(t.Space(4)).Padding(t.Space(4)).Gap(t.Space(3.75)).Children(func() {
		// Light / Dark / System mode cards.
		modes := []struct {
			id, glyph, label string
		}{
			{"light", "sun", l.PrefLight()},
			{"dark", "moon", l.PrefDark()},
			{"system", "monitor", l.PrefSystem()},
		}
		ui.Row(c.Key("appearance-modes")).FillWidth().Gap(t.Space(2)).Children(func() {
			for _, m := range modes {
				active := prefs.Appearance == m.id
				btn := ui.ButtonBase(c.Key(m.id)).Column().Grow(1).MinWidth(0).Center().
					Padding(t.Space(2.75), t.Space(1.5)).Radius(t.Space(2.75)).Gap(t.Space(1.5)).
					Border(1.5, ui.Transparent).Background(p.Surface2).
					Label(m.label).AccessSelected(active).
					Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
				if active {
					btn.BorderColor(p.Brand).Background(p.Brand.Alpha(.12))
				} else if btn.Hovered() {
					btn.BorderColor(p.Brand.Alpha(.45))
				}
				ink := p.TextMuted
				if active {
					ink = p.Brand
				} else if btn.Hovered() {
					ink = p.Text
				}
				btn.Children(func() {
					face := ui.Column(c).Center().Gap(t.Space(1.5))
					motion.PressScale(btn, face, 0.94)
					face.Children(func() {
						icons.Draw(c, m.glyph, t.Space(4.75), ink)
						txt := ui.Text(c, m.label).FontSize(t.Rem(0.86)).TextColor(ink)
						if active {
							txt.FontWeight(650)
						} else {
							txt.FontWeight(550)
						}
					})
				})
				if btn.Clicked() {
					if pt, ok := motion.BoundsCenter(btn.LayoutBounds()); ok && v.OnThemeChange != nil {
						v.OnThemeChange(pt)
					}
					prefs.Appearance = m.id
					v.Prefs.Set(prefs)
				}
			}
		})

		ui.Divider(c)

		// 6 Accent color swatches matching Settings -> General.
		accentNames := []string{l.PrefPurple(), l.PrefBlue(), l.PrefTeal(), l.PrefOrange(), l.PrefPink(), l.PrefGraphite()}
		ui.Row(c.Key("appearance-accents")).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).
			PaddingX(t.Space(1)).Children(func() {
			for i, hex := range theme.Accents {
				col := ui.Hex(hex)
				active := prefs.Accent == i
				sw := ui.ButtonBase(c.Key(i)).Size(t.Space(8.25), t.Space(8.25)).Center().
					Radius(theme.PillRadius).Label(accentNames[i]).Tooltip(accentNames[i]).AccessSelected(active).
					Border(2, ui.Transparent).
					Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
				if active || sw.Hovered() {
					sw.BorderColor(col)
				}
				sw.Children(func() {
					dot := ui.Box(c).Size(t.Space(6), t.Space(6)).Radius(theme.PillRadius).Center().Background(col)
					motion.PressScale(sw, dot, 0.88)
					dot.Children(func() {
						if active {
							checkInk := ui.Hex("#ffffff")
							if i == 2 || i == 3 || i == 4 {
								checkInk = ui.Hex("#17171a")
							}
							icons.Draw(c.Key("check"), "check", t.Space(3.5), checkInk).
								Transition(motion.BadgePopTransition)
						}
					})
				})
				if sw.Clicked() {
					if pt, ok := motion.BoundsCenter(sw.LayoutBounds()); ok && v.OnThemeChange != nil {
						v.OnThemeChange(pt)
					}
					prefs.Accent = i
					v.Prefs.Set(prefs)
				}
			}
		})
	})
	ui.Spacer(c).Grow(2)
}

func (v *View) appearanceFooter(c *ui.Context, _ theme.Palette, l locales.Messages) {
	if v.primaryCTA(c.Key("appearance-continue"), l.OnboardContinue(), false).Clicked() {
		if v.gateway.Available() && !v.needsModelStep() {
			v.complete()
		} else {
			v.goStep(StepModel)
		}
	}
}

func (v *View) modelBody(c *ui.Context, p theme.Palette, l locales.Messages) {
	t := c.Theme()
	preset := findPreset(v.providerID)
	ui.Spacer(c)
	v.stepHeader(c, p, "sparkle", l.OnboardModelTitle(), l.OnboardModelSubtitle())

	ui.Column(c.Key("model-card")).FillWidth().Background(p.Surface).Border(1, p.Line).
		Radius(t.Space(4)).Padding(t.Space(3.75)).Gap(t.Space(3)).Children(func() {
		// Popular provider chips.
		ui.Row(c.Key("provider-chips")).FillWidth().Wrap().Gap(t.Space(1.75)).Children(func() {
			for _, item := range providerPresets {
				label := item.Name
				if item.ID == "custom" {
					label = l.OnboardProviderCustom()
				}
				active := v.providerID == item.ID
				chip := ui.ButtonBase(c.Key(item.ID)).Height(t.Space(8)).PaddingX(t.Space(3)).
					Radius(theme.PillRadius).Border(1, p.LineStrong).Background(p.Surface2).
					AlignItems(ui.Center).Gap(t.Space(1.5)).Label(label).AccessSelected(active).
					Disabled(v.modelBusy || v.savingModel)
				if active {
					chip.BorderColor(p.Brand).Background(p.Brand)
				} else if chip.Hovered() {
					chip.BorderColor(p.Brand.Alpha(.45))
				}
				ink := p.Text
				if active {
					ink = t.AccentText
				}
				chip.Children(func() {
					ui.Text(c, label).FontSize(t.Rem(0.84)).FontWeight(600).TextColor(ink)
				})
				if chip.Clicked() && v.providerID != item.ID {
					v.selectPreset(item)
				}
			}
		})

		// Base URL is always editable for every provider (official default or custom relay).
		ui.Column(c.Key("model-base")).FillWidth().Gap(t.Space(1)).Children(func() {
			ui.Text(c, l.OnboardBaseURL()).FontSize(t.Rem(0.85)).FontWeight(600).TextColor(p.Text)
			basePlaceholder := v.resolveProtocolBase(preset)
			if basePlaceholder == "" {
				basePlaceholder = "https://api.example.com/v1"
			}
			baseInput := ui.TextInput(c.Key("base-url-input"), &v.baseURL).Label(l.OnboardBaseURL()).
				Placeholder(basePlaceholder).Keyboard(ui.KeyboardURL).
				Disabled(v.modelBusy || v.savingModel).FillWidth().Height(t.Space(9.5)).Radius(t.Space(2.5))
			if baseInput.Changed() {
				v.fetchedModels = nil
				v.selectedModel = ""
				v.fetchFailed = false
			}
		})

		// Credentials (API Key / OAuth / None).
		if slices.Contains(preset.SupportsAuth, "api_key") || slices.Contains(preset.SupportsAuth, "oauth") {
			v.modelAuthSection(c, p, l, preset)
		}

		// Default chat model selector or direct upstream model ID.
		v.modelSelectionSection(c, p, l, preset)

		errText := v.modelErr
		if errText == "" && !v.gateway.Available() && !v.connecting {
			errText = v.gatewayErr
		}
		v.errorBanner(c, errText)
		if !v.gateway.Available() && !v.connecting && v.gatewayMode == "local" && v.store != nil && v.store.LocalAvailable() {
			if ui.Button(c.Key("model-retry-local"), l.OnboardRetry()).FillWidth().Height(t.Space(9)).
				Radius(t.Space(2.5)).Clicked() {
				v.startLocalInBackground()
			}
		}
	})
	ui.Spacer(c).Grow(2)
}

func (v *View) modelFooter(c *ui.Context, p theme.Palette, l locales.Messages) {
	ctaLabel := l.OnboardFinish()
	if v.savingModel {
		ctaLabel = l.OnboardSaving()
	} else if v.connecting {
		ctaLabel = l.OnboardConnecting()
	}
	if v.primaryCTA(c.Key("model-finish"), ctaLabel, v.savingModel || v.fetchingModels || v.connecting).Clicked() {
		v.saveModelAndFinish(l)
	}
	if v.quietCTA(c.Key("model-skip"), p, l.OnboardSkipLater(), v.savingModel || v.connecting).Clicked() {
		v.complete()
	}
}

func (v *View) modelAuthSection(c *ui.Context, p theme.Palette, l locales.Messages, preset providerPreset) {
	t := c.Theme()
	canOAuth := slices.Contains(preset.SupportsAuth, "oauth")
	canKey := slices.Contains(preset.SupportsAuth, "api_key")

	if v.authMode == "oauth" && canOAuth {
		ui.Column(c.Key("model-oauth")).FillWidth().Gap(t.Space(2)).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Text(c, l.PrefLogin()).FontSize(t.Rem(0.85)).FontWeight(600).TextColor(p.Text)
				if canKey {
					sw := ui.ButtonBase(c.Key("switch-to-key")).Label(l.OnboardKeySwitch()).Disabled(v.modelBusy || v.savingModel)
					sw.Children(func() {
						ui.Text(c, l.OnboardKeySwitch()).FontSize(t.Rem(0.8)).FontWeight(550).TextColor(p.Brand)
					})
					if sw.Clicked() {
						v.authMode = "api_key"
						v.oauthFlow = client.OAuthFlow{}
						v.modelErr = ""
					}
				}
			})

			if preset.ID == "anthropic" {
				ui.TextInput(c.Key("oauth-token-input"), &v.oauthToken).Label(l.OnboardOAuthToken()).
					Placeholder(l.OnboardOAuthToken()).Password().
					Disabled(v.modelBusy || v.savingModel).FillWidth().Height(t.Space(9.5)).Radius(t.Space(2.5))
			} else if v.oauthFlow.ID != "" {
				if v.oauthFlow.UserCode != "" {
					ui.Text(c, l.OnboardOAuthCode(v.oauthFlow.UserCode)).FontSize(t.Rem(0.88)).FontWeight(600).TextColor(p.Text).Selectable()
				}
				ui.Text(c, l.OnboardOAuthWaiting()).FontSize(t.Rem(0.82)).TextColor(p.TextMuted).FillWidth()
				ui.Row(c).FillWidth().Gap(t.Space(2)).Children(func() {
					if ui.Button(c.Key("oauth-open"), l.OnboardOAuthStart()).Grow(1).Disabled(v.modelBusy).Clicked() {
						v.openOAuthURL()
					}
					if ui.Button(c.Key("oauth-poll"), l.OnboardOAuthPoll()).Grow(1).Disabled(v.modelBusy).Clicked() {
						v.pollOAuth(l)
					}
				})
			} else if v.oauthReady {
				ui.Text(c, l.PrefConfigured()).FontSize(t.Rem(0.85)).FontWeight(600).TextColor(p.Brand)
			} else {
				if ui.Button(c.Key("oauth-start"), l.OnboardOAuthStart()).FillWidth().Height(t.Space(9.5)).
					Disabled(v.modelBusy || v.savingModel).Clicked() {
					v.startOAuth(l)
				}
			}
		})
		return
	}

	if !canKey {
		return
	}
	ui.Column(c.Key("model-apikey")).FillWidth().Gap(t.Space(1)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(t.Space(2)).Children(func() {
			ui.Text(c, l.OnboardAPIKey()).FontSize(t.Rem(0.85)).FontWeight(600).TextColor(p.Text)
			if canOAuth {
				sw := ui.ButtonBase(c.Key("switch-to-oauth")).Label(l.OnboardOAuthSwitch()).Disabled(v.modelBusy || v.savingModel)
				sw.Children(func() {
					ui.Text(c, l.OnboardOAuthSwitch()).FontSize(t.Rem(0.8)).FontWeight(550).TextColor(p.Brand)
				})
				if sw.Clicked() {
					v.authMode = "oauth"
					v.fetchedModels = nil
					v.selectedModel = ""
					v.fetchFailed = false
					v.modelErr = ""
				}
			}
		})
		box := ui.Row(c).FillWidth().Height(t.Space(9.5)).AlignItems(ui.Center).PaddingRight(t.Space(1)).
			Radius(t.Space(2.5)).Border(1, p.LineStrong).Background(p.Bg)
		box.Children(func() {
			inp := ui.TextInput(c.Key("api-key-input"), &v.apiKey).Label(l.OnboardAPIKey()).
				Placeholder(l.OnboardAPIKeyPlaceholder()).Disabled(v.modelBusy || v.savingModel).
				Grow(1).MinWidth(0).Height(t.Space(9)).Border(0, ui.Transparent).Background(ui.Transparent).FocusRing(false)
			if inp.Changed() {
				v.fetchedModels = nil
				v.selectedModel = ""
				v.fetchFailed = false
			}
			if !v.showKey {
				inp.Password()
			}
			if inp.Focused() {
				box.BorderColor(p.Brand)
			}
			eyeGlyph, eyeLabel := "eye", l.PrefShowKey()
			if v.showKey {
				eyeGlyph, eyeLabel = "eye-off", l.PrefHideKey()
			}
			eye := ui.ButtonBase(c.Key("toggle-key")).Size(t.Space(7.5), t.Space(7.5)).Center().
				Radius(t.Space(2)).Label(eyeLabel).KeepFocus().Disabled(v.modelBusy || v.savingModel)
			if eye.Hovered() {
				eye.Background(p.Surface2)
			}
			eye.Children(func() { icons.Draw(c, eyeGlyph, t.Space(4), p.TextMuted) })
			if eye.Clicked() {
				v.showKey = !v.showKey
			}
		})
	})
}

func (v *View) modelSelectionSection(c *ui.Context, p theme.Palette, l locales.Messages, preset providerPreset) {
	t := c.Theme()
	canFetch := v.authMode != "oauth" && preset.SupportsFetch
	ui.Column(c.Key("model-choice")).FillWidth().Gap(t.Space(1.5)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(t.Space(2)).Children(func() {
			ui.Text(c, l.OnboardDefaultModel()).FontSize(t.Rem(0.85)).FontWeight(600).TextColor(p.Text)
			if canFetch && len(v.fetchedModels) > 0 {
				fetchLabel := l.OnboardFetchModels()
				if v.fetchingModels {
					fetchLabel = l.OnboardFetching()
				}
				fb := ui.ButtonBase(c.Key("fetch-models-refresh")).Label(fetchLabel).
					Disabled(v.modelBusy || v.savingModel || v.connecting)
				fb.Children(func() {
					ui.Text(c, fetchLabel).FontSize(t.Rem(0.8)).FontWeight(550).TextColor(p.Brand)
				})
				if fb.Clicked() {
					v.fetchModels(l)
				}
			}
		})

		switch {
		case len(v.fetchedModels) > 0:
			labels := make([]string, len(v.fetchedModels))
			current := v.fetchedModels[0].Label
			for i, opt := range v.fetchedModels {
				labels[i] = opt.Label
				if opt.ID == v.selectedModel {
					current = opt.Label
				}
			}
			sel := ui.Select(c.Key("model-select"), &current, labels).Label(l.OnboardDefaultModel()).
				FillWidth().Height(t.Space(9.5)).Radius(t.Space(2.5)).FontSize(t.Rem(0.92)).
				Disabled(v.modelBusy || v.savingModel)
			if sel.Changed() {
				if idx := slices.Index(labels, current); idx >= 0 {
					v.selectedModel = v.fetchedModels[idx].ID
					v.modelInput = v.fetchedModels[idx].UpstreamID
				}
			}
		case canFetch:
			fetchLabel := l.OnboardFetchModels()
			if v.fetchingModels {
				fetchLabel = l.OnboardFetching()
			}
			if ui.Button(c.Key("fetch-models"), fetchLabel).FillWidth().Height(t.Space(9.5)).
				Radius(t.Space(2.5)).Disabled(v.modelBusy || v.savingModel || v.connecting).Clicked() {
				v.fetchModels(l)
			}
			if v.fetchFailed {
				ui.TextInput(c.Key("model-id-input"), &v.modelInput).Label(l.OnboardDefaultModel()).
					Placeholder(l.OnboardModelPlaceholder()).Disabled(v.modelBusy || v.savingModel).
					FillWidth().Height(t.Space(9.5)).Radius(t.Space(2.5))
			}
		default:
			ui.TextInput(c.Key("model-id-input"), &v.modelInput).Label(l.OnboardDefaultModel()).
				Placeholder(l.OnboardModelPlaceholder()).Disabled(v.modelBusy || v.savingModel).
				FillWidth().Height(t.Space(9.5)).Radius(t.Space(2.5))
		}
	})
}

func (v *View) selectPreset(item providerPreset) {
	v.cancelModelWork()
	v.discardCreatedProvider()
	v.providerID = item.ID
	v.fetchedModels = nil
	v.selectedModel = ""
	v.fetchFailed = false
	v.oauthFlow = client.OAuthFlow{}
	v.oauthReady = false
	v.modelErr = ""
	v.authMode = item.SupportsAuth[0]
	v.baseURL = v.resolveProtocolBase(item)
	v.modelInput = ""
}

func (v *View) resolveProtocolBase(item providerPreset) string {
	for _, proto := range v.data.Protocols {
		if proto.ID == item.Protocol && proto.Base != "" {
			return proto.Base
		}
	}
	return item.DefaultBase
}
