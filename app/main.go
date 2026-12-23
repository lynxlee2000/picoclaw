package main

import (
	"context"
	_ "embed"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/host"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/chat"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
	"github.com/sipeed/picoclaw/app/internal/ui/stage"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
)

//go:embed resources/icon.png
var appIcon []byte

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
		if state.Language != "" {
			mygo.App.SetLocale(state.Language)
		}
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
		appStore.Notify = func(change store.Change) { pane.Update(change); invalidate() }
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
