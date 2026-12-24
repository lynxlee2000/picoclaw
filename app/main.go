package main

import (
	"context"
	_ "embed"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/host"
	"github.com/sipeed/picoclaw/app/internal/preferences"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/chat"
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
	dataDir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		configDir, cfgErr := os.UserConfigDir()
		if cfgErr != nil {
			log.Fatal(err)
		}
		dataDir = filepath.Join(configDir, "PicoBot")
	}

	h := host.New(appIcon)
	appStore := store.NewAppStore(context.Background(), store.NewRegistry(filepath.Join(dataDir, "gateways.json"), nil), h)
	state := shell.New()
	pane := chat.New(appStore, shell.Mobile)
	slots := shell.WithChat(state, pane)
	prefs := preferences.Open(filepath.Join(dataDir, "preferences.json"), func(apply func()) { appStore.Dispatch(apply) })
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
	pane.OpenModelSettings = state.ConfigureModels
	slots.BeforeSettings = pane.CancelVoice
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

	mygo.App.OnActivate(func(bool) { appStore.EnsureConnected() })
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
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
			win, invalidate = newIOSTabs(state, slots, pane)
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
		appStore.Dispatch = win.Update
		appStore.Notify = func(change store.Change) { pane.Update(change); panel.Sync(appStore.SettingsState()); invalidate() }
		panel.Invalidate = invalidate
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
		pane.PickFiles = func(title string) ([]string, error) {
			return mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: title, Multiple: true})
		}
		pane.SaveFile = func(title, filename string) (string, error) {
			return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: win, Title: title, DefaultPath: filename})
		}
		pane.Start()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
