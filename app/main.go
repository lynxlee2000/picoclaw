package main

import (
	"context"
	_ "embed"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/host"
	"github.com/sipeed/picoclaw/app/internal/preferences"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/chat"
	"github.com/sipeed/picoclaw/app/internal/ui/onboarding"
	"github.com/sipeed/picoclaw/app/internal/ui/settings"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
	"github.com/sipeed/picoclaw/app/internal/ui/stage"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
)

//go:embed resources/icon.png
var appIcon []byte

// The system bars sit above the app's background, which can be pinned
// independently of the phone's appearance.
func applyAppearance(source mygo.ThemeSource) {
	mygo.Theme.SetSource(source)
	if !shell.Mobile {
		return
	}
	style := mygo.BarStyleAuto
	switch source {
	case mygo.ThemeLight:
		style = mygo.BarStyleDark
	case mygo.ThemeDark:
		style = mygo.BarStyleLight
	}
	mygo.SystemBars.SetStyle(style)
}

func main() {
	mygo.App.SetName(locales.Brand())
	if !shell.Mobile && !mygo.App.RequestSingleInstanceLock() {
		return
	}
	dataDir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		configDir, cfgErr := os.UserConfigDir()
		if cfgErr != nil {
			log.Fatal(err)
		}
		dataDir = filepath.Join(configDir, "PicoBot")
	}

	h := host.New(appIcon)
	registry := store.NewRegistry(filepath.Join(dataDir, "gateways.json"), nil)
	appStore := store.NewAppStore(context.Background(), registry, h)
	state := shell.New()
	pane := chat.New(appStore, shell.Mobile)
	slots := shell.WithChat(state, pane)
	prefs := preferences.Open(filepath.Join(dataDir, "preferences.json"), func(apply func()) {
		if dispatch := appStore.Dispatcher(); dispatch != nil {
			dispatch(apply)
		}
	})
	if prefs.Error != nil {
		log.Printf("preferences load warning: %v", prefs.Error)
	}
	slots.AppearancePrefs = func() (string, int) {
		return prefs.Value.Appearance, prefs.Value.Accent
	}
	onboard := onboarding.New(appStore, prefs, shell.Mobile)
	onboard.OpenURL = h.OpenExternal
	slots.Onboarding = onboard
	panel := settings.New(appStore, prefs)
	panel.OpenURL = h.OpenExternal
	panel.SetBuildVersion(mygo.App.Version())
	panel.Desktop, _ = h.(settings.Desktop)
	panel.LoginAvailable = panel.Desktop != nil
	if runtime.GOOS == "darwin" {
		exe, _ := os.Executable()
		panel.LoginAvailable = strings.Contains(exe, ".app/Contents/MacOS/")
	}
	slots.Settings = panel
	pane.Prefs = prefs
	pane.OpenModelSettings = state.ConfigureModels
	slots.BeforeSettings = func() {
		pane.CancelVoice()
		pane.DismissOverlays()
		pane.PauseMedia()
	}
	applyAppearance(mygo.ThemeSource(prefs.Value.Appearance))
	if prefs.Value.Locale != "" {
		mygo.App.SetLocale(prefs.Value.Locale)
	}
	pane.ModifierSend, pane.HideStream, pane.HideTools = prefs.Value.ModifierSend, !prefs.Value.Stream, !prefs.Value.ShowTools
	appStore.Thumbnails = store.NewThumbnailCache(dataDir)
	controller := stage.New(appStore)
	pane.WebHost = controller
	slots.Stage = controller
	if err := mygo.Protocol.Handle("mcpapp", &controller.Protocol); err != nil {
		log.Fatal(err)
	}
	mygo.KeepState(state)

	// Precompute local model config off the UI thread before App.Run so
	// WhenReady never blocks on config/catalog I/O.
	var localModelCh chan bool
	if !prefs.Value.OnboardingCompleted && h.LocalAvailable() {
		localModelCh = make(chan bool, 1)
		go func() {
			localModelCh <- h.HasConfiguredLocalModel()
		}()
	}

	var (
		readyMu              sync.Mutex
		appReady             bool
		pendingPairLink      string
		handlePairLink       func(string)
		handleOAuthDone      func()
		activateWindow       func()
		lastDeepLink         string
		lastDeepLinkAt       time.Time
		removeActivate       func()
		removeNetworkWatcher func()
		removeMenu           func()
		removeSecondInstance func()
	)
	handleDeepLink := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		lower := strings.ToLower(trimmed)
		now := time.Now()
		readyMu.Lock()
		if trimmed == lastDeepLink && now.Sub(lastDeepLinkAt) < time.Second {
			readyMu.Unlock()
			return
		}
		lastDeepLink, lastDeepLinkAt = trimmed, now
		if lower == "picobot://oauth/complete" || strings.HasPrefix(lower, "picobot://oauth/complete?") || strings.HasPrefix(lower, "picobot://oauth/complete/") {
			fn := handleOAuthDone
			readyMu.Unlock()
			if fn != nil {
				fn()
			}
			return
		}
		if strings.HasPrefix(lower, "picobot://pair") {
			if !appReady || handlePairLink == nil {
				pendingPairLink = trimmed
				readyMu.Unlock()
				return
			}
			fn := handlePairLink
			readyMu.Unlock()
			fn(trimmed)
			return
		}
		readyMu.Unlock()
	}
	removeOpenURL := mygo.App.OnOpenURL(handleDeepLink)
	if !shell.Mobile {
		removeSecondInstance = mygo.App.OnSecondInstance(func(args []string, _ string) {
			readyMu.Lock()
			activate := activateWindow
			readyMu.Unlock()
			if activate != nil {
				activate()
			}
			for _, arg := range args {
				trimmed := strings.TrimSpace(arg)
				if strings.HasPrefix(strings.ToLower(trimmed), "picobot://") {
					handleDeepLink(trimmed)
				}
			}
		})
	}
	mygo.App.OnQuit(func() {
		removeOpenURL()
		if removeSecondInstance != nil {
			removeSecondInstance()
		}
		if removeActivate != nil {
			removeActivate()
		}
		if removeNetworkWatcher != nil {
			removeNetworkWatcher()
		}
		if removeMenu != nil {
			removeMenu()
		}
		prefs.Changed = nil
		appStore.SetNotify(nil)
		appStore.SetDispatch(nil)
		onboard.Close()
		panel.Close()
		prefs.Close()
		pane.Close()
		appStore.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := h.Shutdown(ctx); err != nil {
			log.Print(err)
		}
	})
	mygo.App.WhenReady(func() {
		// Keep restored layout preferences, but always launch into chat without an empty Stage sidebar.
		state.Tab, state.DrawerOpen, state.SheetOpen, state.RightOpen = store.TabChat, false, false, false
		state.Language = prefs.Value.Locale
		var win *mygo.Window
		var invalidate func()
		if runtime.GOOS == "ios" {
			win, invalidate = newIOSTabs(state, slots, panel, pane)
		} else {
			win = mygo.NewWindow(mygo.WindowOptions{
				Title:                locales.Brand(),
				Width:                1160,
				Height:               760,
				MinWidth:             760,
				MinHeight:            530,
				StateKey:             "picobot",
				TitleBarStyle:        mygo.TitleBarHidden,
				TitleBarHeight:       theme.TopBarHeight,
				TrafficLightPosition: &mygo.Point{X: 12, Y: 14},
				BackgroundColor:      "light-dark(#fcfcfd, #17171a)",
				Content:              ui.View(func(c *ui.Context) { shell.View(c, state, slots) }),
			})
			invalidate = win.Invalidate
		}
		if err := controller.Attach(win); err != nil {
			log.Print(err)
		}
		_ = win.SetIcon(appIcon)
		cancelVoice := func() { win.Update(pane.CancelVoice) }
		win.OnHide(cancelVoice)
		win.OnMinimize(cancelVoice)
		appStore.SetDispatch(win.Update)
		appStore.SetNotify(func(change store.Change) {
			pane.Update(change)
			panel.Sync(appStore.SettingsState())
			onboard.Sync(appStore.Snapshot())
			invalidate()
		})
		removeActivate = mygo.App.OnActivate(func(bool) {
			appStore.EnsureConnected()
			appStore.ReconcileRoutes(false)
		})
		removeNetworkWatcher = mygo.Network.OnChanged(func(status mygo.NetworkStatus) {
			if status.Online {
				appStore.EnsureConnected()
				appStore.ReconcileRoutes(true)
			}
		})
		activateWin := func() {
			win.Update(func() {
				if win.IsMinimized() {
					win.Restore()
				}
				win.Show()
				win.Focus()
			})
		}
		panel.Invalidate = invalidate
		if panel.Desktop != nil {
			panel.ReturnFromOAuth = activateWin
		}
		onboard.Invalidate = invalidate
		onboard.StartQRScanner = func(onPairLink func(string)) (host.QRScanner, error) {
			return h.StartQRScanner(win, onPairLink)
		}
		onboard.OnComplete = func() {
			if !appStore.Snapshot().ActiveConnection.Available() && !onboard.Connecting() {
				pane.Start()
			} else {
				pane.Update(store.Change{})
			}
			invalidate()
		}
		removeMenu = installDesktopMenu(win, state, slots, invalidate)
		h.IntegrateDesktop(win, invalidate, nil, nil, pane.CancelVoice)
		if panel.Desktop != nil {
			// Warm the status independently of the first click on Settings.
			// A return from System Settings may have changed it.
			pendingLoginCheck := true
			checkLogin := func() {
				if pendingLoginCheck {
					pendingLoginCheck = false
					panel.RefreshLogin()
				}
			}
			win.OnBlur(func() { pendingLoginCheck = true })
			win.OnFocus(checkLogin)
			win.Update(checkLogin)
			panel.Desktop.SetCloseToTray(prefs.Value.CloseToTray)
		}
		prefs.Changed = func(v preferences.Value) {
			if state.Language != v.Locale {
				state.Language = v.Locale
				mygo.App.SetLocale(v.Locale)
			}
			if mygo.Theme.Source() != mygo.ThemeSource(v.Appearance) {
				applyAppearance(mygo.ThemeSource(v.Appearance))
			}
			if panel.Desktop != nil {
				panel.Desktop.SetCloseToTray(v.CloseToTray)
			}
			pane.ModifierSend, pane.HideStream, pane.HideTools = v.ModifierSend, !v.Stream, !v.ShowTools
			pane.Update(store.Change{})
			invalidate()
		}
		panel.PickSkill = func(title string) ([]string, error) {
			return mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: title, Filters: []mygo.FileFilter{{Name: "SKILL.md / ZIP", Extensions: []string{"md", "zip"}}}})
		}
		if shell.Mobile {
			panel.StartQRScanner = func(onPairLink func(string)) (settings.QRScanner, error) {
				return h.StartQRScanner(win, onPairLink)
			}
			pane.StartQRScanner = func(onPairLink func(string)) (chat.QRScanner, error) {
				return h.StartQRScanner(win, onPairLink)
			}
		}
		pane.PickFiles = func(title string) ([]string, error) {
			return mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: title, Multiple: true})
		}
		pane.SaveFile = func(title, filename string) (string, error) {
			return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: win, Title: title, DefaultPath: filename})
		}
		readyMu.Lock()
		activateWindow = activateWin
		handleOAuthDone = panel.ReturnFromOAuth
		handlePairLink = func(raw string) {
			win.Update(func() {
				if onboard.Active() {
					onboard.HandlePairLink(raw)
					invalidate()
					return
				}
				if pane.PairFromLink(raw, func() { h.HapticSuccess(); invalidate() }) {
					invalidate()
				}
			})
		}
		appReady = true
		queuedLink := pendingPairLink
		pendingPairLink = ""
		readyMu.Unlock()
		appStore.StartRouteMonitor()

		finishStartup := func(hasLocalModel bool) {
			if shouldStartOnboarding(registry, prefs, h.LocalAvailable(), func() bool { return hasLocalModel }) {
				onboard.Open()
			} else {
				pane.Start()
			}
			if queuedLink != "" {
				handlePairLink(queuedLink)
			}
		}
		if localModelCh == nil {
			finishStartup(false)
		} else {
			select {
			case hasLocalModel := <-localModelCh:
				finishStartup(hasLocalModel)
			default:
				go func() {
					hasLocalModel := <-localModelCh
					win.Update(func() { finishStartup(hasLocalModel) })
				}()
			}
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func shouldStartOnboarding(registry *store.Registry, prefs *preferences.Preferences, localAvailable bool, hasConfiguredLocalModel func() bool) bool {
	if prefs.Value.OnboardingCompleted {
		return false
	}
	if items, err := registry.List(); err == nil {
		for _, item := range items {
			if !localAvailable || item.ID != "local" {
				next := prefs.Value
				next.OnboardingCompleted = true
				prefs.Set(next)
				return false
			}
		}
	}
	if !localAvailable {
		return true
	}
	if hasConfiguredLocalModel != nil && hasConfiguredLocalModel() {
		next := prefs.Value
		next.OnboardingCompleted = true
		prefs.Set(next)
		return false
	}
	return true
}
