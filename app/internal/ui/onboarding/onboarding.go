// Package onboarding renders the minimalist first-run setup flow for desktop
// and mobile. Every step uses a single centered column and asks one question.
package onboarding

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/host"
	"github.com/sipeed/picoclaw/app/internal/preferences"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/app/resources"
)

// Step identifies the current page in the first-run flow.
type Step uint8

const (
	StepWelcome Step = iota
	StepGateway
	StepAppearance
	StepModel
)

const totalSteps = 3

var (
	brandMark = ui.MustParseSVG(resources.Mark)
	stepSlide = ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut}
)

// View owns transient first-run wizard state. Credentials are never persisted
// locally and are cleared as soon as the flow finishes or closes.
type View struct {
	Prefs          *preferences.Preferences
	OpenURL        func(string) error
	StartQRScanner func(onPairLink func(string)) (host.QRScanner, error)
	Invalidate     func()
	OnComplete     func()
	OnThemeChange  func(ui.Point)

	store    *store.AppStore
	mobile   bool
	active   bool
	step     Step
	navDir   int
	navSeq   uint64
	scroll   ui.ScrollState
	snapshot store.Snapshot
	gateway  store.GatewayRef
	locale   string

	// Gateway step state.
	gatewayMode string // "local" or "remote"
	remoteAddr  string
	pairCode    string
	connecting  bool
	gatewayErr  string
	scanner     host.QRScanner
	scannerGen  uint64
	scanStarted bool
	scanErr     string

	// Model step state.
	data           client.SettingsSnapshot
	settingsLoaded bool
	providerID     string // Preset chip ID: deepseek, openai, anthropic, gemini, ollama, custom
	createdAcctID  string
	authMode       string // "api_key", "oauth", "none"
	apiKey         string
	showKey        bool
	baseURL        string
	modelInput     string
	fetchedModels  []fetchedOption
	selectedModel  string
	fetchFailed    bool
	oauthFlow      client.OAuthFlow
	oauthToken     string
	oauthReady     bool
	modelBusy      bool
	fetchingModels bool
	savingModel    bool
	modelErr       string

	// Background task cancellation and stale-result guards (model work vs gateway connect).
	modelCtx    context.Context
	modelCancel context.CancelFunc
	modelGen    uint64
	connectGen  uint64
}

type fetchedOption struct {
	ID         string
	UpstreamID string
	Label      string
}

// New creates an inactive onboarding controller. Call Open to present it.
func New(s *store.AppStore, prefs *preferences.Preferences, mobile bool) *View {
	if prefs == nil {
		prefs = preferences.Open("", nil)
	}
	mode := "local"
	if mobile || (s != nil && !s.LocalAvailable()) {
		mode = "remote"
	}
	v := &View{
		Prefs:       prefs,
		store:       s,
		mobile:      mobile,
		gatewayMode: mode,
		providerID:  "deepseek",
		authMode:    "api_key",
		baseURL:     defaultPresetBase("deepseek"),
	}
	return v
}

// Active reports whether onboarding currently owns the window.
func (v *View) Active() bool { return v != nil && v.active }

// Connecting reports whether onboarding currently has a Gateway connection attempt in flight.
func (v *View) Connecting() bool { return v != nil && v.connecting }

// SetOnThemeChange registers a callback invoked with the clicked theme control's center.
func (v *View) SetOnThemeChange(fn func(ui.Point)) {
	if v != nil {
		v.OnThemeChange = fn
	}
}

// Step returns the current onboarding step (primarily for tests and state inspection).
func (v *View) Step() Step { return v.step }

// Open activates the onboarding wizard from the welcome screen.
func (v *View) Open() {
	v.cancelAllWork()
	v.stopScanner()
	v.active = true
	v.step = StepWelcome
	v.navDir = 0
	v.navSeq = 0
	v.createdAcctID = ""
	v.gatewayErr = ""
	v.scanErr = ""
	v.modelErr = ""
	v.clearSecrets()
	if v.store != nil {
		v.Sync(v.store.Snapshot())
	}
	v.refreshUI()
}

// Close tears down active scanners, cancels in-flight requests, and wipes secrets.
func (v *View) Close() {
	v.active = false
	v.cancelAllWork()
	v.stopScanner()
	v.clearSecrets()
}

func (v *View) clearSecrets() {
	v.pairCode = ""
	v.apiKey = ""
	v.showKey = false
	v.oauthToken = ""
	v.oauthFlow = client.OAuthFlow{}
	v.oauthReady = false
}

// Sync receives store snapshots when Gateway state changes.
func (v *View) Sync(snapshot store.Snapshot) {
	v.snapshot = snapshot
	if !v.active {
		return
	}
	if snapshot.ActiveConnection != v.gateway {
		v.gateway = snapshot.ActiveConnection
		v.settingsLoaded = false
		v.createdAcctID = ""
		v.fetchedModels = nil
		v.selectedModel = ""
		v.fetchFailed = false
		v.oauthFlow = client.OAuthFlow{}
		v.oauthReady = false
		if v.gateway.Available() && (v.step == StepAppearance || v.step == StepModel) && v.needsModelStep() {
			v.loadModelState()
		}
	}
	if v.step == StepModel && v.gateway.Available() && !v.needsModelStep() && !v.savingModel {
		v.complete()
	}
}

func (v *View) goStep(next Step) {
	if v.step == next {
		return
	}
	if v.step == StepGateway && next != StepGateway {
		v.stopScanner()
	}
	if v.step == StepModel && next != StepModel {
		v.cancelModelWork()
		v.discardCreatedProvider()
		v.oauthFlow = client.OAuthFlow{}
		v.oauthReady = false
	}
	if next > v.step {
		v.navDir = 1
	} else {
		v.navDir = -1
	}
	v.step = next
	v.navSeq++
	v.scroll.ScrollTo(0, 0, ui.Animation{})
	if next == StepWelcome || next == StepGateway {
		v.gatewayErr = ""
	}
	v.scanErr = ""
	v.modelErr = ""
	if next == StepModel && !v.gateway.Available() && v.gatewayErr != "" {
		v.modelErr = v.gatewayErr
	}
	if next == StepGateway && v.isMobileQR() {
		v.startScanner()
	}
	if next == StepModel && v.gateway.Available() && !v.settingsLoaded && !v.modelBusy {
		v.loadModelState()
	}
	v.refreshUI()
}

func (v *View) isMobileQR() bool {
	return v.mobile || (v.store != nil && !v.store.LocalAvailable())
}

func (v *View) activeGatewayNode() *store.GatewayNode {
	for i := range v.snapshot.Gateways {
		if v.snapshot.Gateways[i].ID == v.snapshot.ActiveGatewayID {
			return &v.snapshot.Gateways[i]
		}
	}
	return nil
}

// needsModelStep reports whether the connected Gateway requires model setup
// and the current device is allowed to configure it.
func (v *View) needsModelStep() bool {
	node := v.activeGatewayNode()
	if node == nil {
		// Still connecting locally in the background; keep model step available
		// until Gateway info confirms otherwise.
		return v.gatewayMode == "local" && v.connecting
	}
	if node.Info.GatewayID == "" {
		return true
	}
	return node.Info.NeedsModel && node.Info.CanManageSettings
}

func (v *View) complete() {
	if !v.active {
		return
	}
	v.active = false
	v.cancelModelWork()
	v.discardCreatedProvider()
	v.stopScanner()
	v.clearSecrets()
	if v.Prefs != nil {
		next := v.Prefs.Value
		next.OnboardingCompleted = true
		v.Prefs.Set(next)
	}
	if v.OnComplete != nil {
		v.OnComplete()
	}
	v.refreshUI()
}

func (v *View) refreshUI() {
	if v.Invalidate != nil {
		v.Invalidate()
	}
}

// View renders the active onboarding step inside the window's themed root.
func (v *View) View(c *ui.Context, p theme.Palette, narrow bool) {
	v.locale = c.Locale()
	t, l := c.Theme(), locales.In(c.Locale())
	topInset, rightInset, bottomInset, leftInset := c.SafeArea()
	topBand := topInset
	if !narrow {
		if bar := c.TitleBar(); bar.Height > 0 {
			topBand = max(topBand, bar.Height)
		}
	}

	ui.Column(c.Key("onboarding-root")).Fill().Background(p.Bg).
		Padding(topBand, rightInset, bottomInset, leftInset).Children(func() {
		// Drag strip on desktop hidden-titlebar windows, plus compact language
		// toggle on the welcome screen.
		if !narrow {
			ui.Row(c.Key("onboarding-chrome")).FillWidth().Height(t.Space(10)).PaddingX(t.Space(4)).
				AlignItems(ui.Center).Justify(ui.End).DragWindow().Children(func() {
				if v.step == StepWelcome {
					v.languageToggle(c, p)
				}
			})
		} else if v.step == StepWelcome {
			ui.Row(c.Key("onboarding-mobile-chrome")).FillWidth().Padding(t.Space(2), t.Space(4), 0).
				AlignItems(ui.Center).Justify(ui.End).Children(func() {
				v.languageToggle(c, p)
			})
		}

		// Centered 440 DIP column (identical calm single-column layout on desktop and mobile).
		ui.Column(c.Key("onboarding-column")).Grow(1).MinHeight(0).FillWidth().
			MaxWidth(t.Rem(29.5)).AlignSelf(ui.Center).PaddingX(t.Space(6)).PaddingBottom(t.Space(5)).
			Children(func() {
				v.topStepBar(c, p, l)

				type stepKey struct {
					step Step
					seq  uint64
				}
				enterX := float32(18)
				if v.navDir < 0 {
					enterX = -18
				}
				stage := ui.Box(c.Key("onboarding-stage")).Grow(1).MinHeight(0).FillWidth().Clip()
				if v.navSeq > 0 {
					stage.ChildExit(ui.Motion{X: -enterX})
				}
				stage.Children(func() {
					page := ui.Box(c.Key(stepKey{v.step, v.navSeq})).Absolute().Top(0).Left(0).Right(0).Bottom(0)
					if v.navSeq > 0 {
						page.Transition(ui.ElementTransition{
							Colors:    true,
							Animation: &stepSlide,
							Enter:     &ui.Motion{X: enterX, Opacity: 0},
							Exit:      &ui.Motion{X: -enterX, Opacity: 0},
						})
					}
					page.Children(func() {
						ui.Column(c).Fill().Children(func() {
							ui.Scroll(c.Key("onboarding-scroll")).TrackScroll(&v.scroll).Scrollbars(false).
								Grow(1).MinHeight(0).FillWidth().Children(func() {
								ui.Column(c).FillWidth().MinHeightPercent(100).Children(func() {
									switch v.step {
									case StepWelcome:
										v.welcomeBody(c, p, l)
									case StepGateway:
										v.gatewayBody(c, p, l)
									case StepAppearance:
										v.appearanceBody(c, p, l)
									case StepModel:
										v.modelBody(c, p, l)
									}
								})
							})
							ui.Column(c.Key("onboarding-footer")).FillWidth().PaddingTop(t.Space(3.5)).Gap(t.Space(1.5)).Children(func() {
								switch v.step {
								case StepWelcome:
									v.welcomeFooter(c, p, l)
								case StepGateway:
									v.gatewayFooter(c, p, l)
								case StepAppearance:
									v.appearanceFooter(c, p, l)
								case StepModel:
									v.modelFooter(c, p, l)
								}
							})
						})
					})
				})
			})
	})
}

func (v *View) topStepBar(c *ui.Context, p theme.Palette, l locales.Messages) {
	t := c.Theme()
	if v.step == StepWelcome {
		return
	}
	stepIndex := int(v.step) // 1..3
	stepCount := totalSteps
	if !v.needsModelStep() && v.step != StepModel && v.gateway.Available() {
		stepCount = 2
	}
	if stepIndex > stepCount {
		stepIndex = stepCount
	}
	ui.Row(c.Key("onboarding-topbar")).FillWidth().Height(t.Space(12)).AlignItems(ui.Center).Children(func() {
		back := ui.ButtonBase(c.Key("onboarding-back")).Size(t.Space(8.5), t.Space(8.5)).
			Radius(theme.PillRadius).Center().Label(l.OnboardBack()).Disabled(v.connecting || v.savingModel || v.modelBusy || v.fetchingModels).
			Background(ui.Transparent).
			Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
		if back.Hovered() {
			back.Background(p.Surface2)
		}
		back.Children(func() {
			ink := p.TextMuted
			if back.Hovered() {
				ink = p.Text
			}
			motion.PressScale(back, icons.Draw(c, "chev-l", t.Space(4.75), ink), 0.86)
		})
		if back.Clicked() {
			v.goStep(v.step - 1)
		}

		ui.Spacer(c)

		// Thin centered segmented step bar (120 x 3 DIPs).
		ui.Row(c.Key("onboarding-progress")).Width(t.Space(30)).Gap(t.Space(1.5)).
			AlignItems(ui.Center).Role(ui.RoleStatus).
			Label(l.OnboardStep(itoa(stepIndex), itoa(stepCount))).Children(func() {
			for i := 1; i <= stepCount; i++ {
				fill := p.LineStrong
				if i <= stepIndex {
					fill = p.Brand
				}
				ui.Box(c.Key(i)).Grow(1).Height(t.Space(0.75)).Radius(theme.PillRadius).Background(fill).
					Transition(ui.ElementTransition{Colors: true, Animation: &motion.OklabColorEase})
			}
		})

		ui.Spacer(c)
		// Mirror back button width to keep step bar optically centered.
		ui.Box(c).Size(t.Space(8.5), t.Space(8.5))
	})
}

func (v *View) languageToggle(c *ui.Context, p theme.Palette) {
	t := c.Theme()
	zh := isChinese(c.Locale())
	if v.Prefs != nil {
		if v.Prefs.Value.Locale == "zh-Hans" {
			zh = true
		} else if v.Prefs.Value.Locale == "en" {
			zh = false
		}
	}
	label := "English"
	nextLocale := "zh-Hans"
	if zh {
		label = "简体中文"
		nextLocale = "en"
	}
	btn := ui.ButtonBase(c.Key("onboarding-lang")).Height(t.Space(7.5)).PaddingX(t.Space(3)).
		Radius(theme.PillRadius).Border(1, p.Line).Background(p.Surface).Center().Label(label)
	if btn.Hovered() {
		btn.BorderColor(p.LineStrong)
	}
	btn.Children(func() {
		ui.Text(c, label).FontSize(t.Rem(0.82)).FontWeight(550).TextColor(p.TextMuted)
	})
	if btn.Clicked() && v.Prefs != nil {
		next := v.Prefs.Value
		next.Locale = nextLocale
		v.Prefs.Set(next)
	}
}

func isChinese(locale string) bool {
	return strings.HasPrefix(strings.ToLower(locale), "zh")
}

func itoa(n int) string {
	switch n {
	case 1:
		return "1"
	case 2:
		return "2"
	case 3:
		return "3"
	default:
		return "0"
	}
}
