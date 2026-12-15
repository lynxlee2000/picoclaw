package main

import (
	"context"
	_ "embed"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/host"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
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
	mygo.KeepState(state)

	mygo.App.OnActivate(func(bool) { appStore.EnsureConnected() })
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		appStore.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := h.Shutdown(ctx); err != nil {
			log.Print(err)
		}
	})
	mygo.App.WhenReady(func() {
		if state.Language != "" {
			mygo.App.SetLocale(state.Language)
		}
		win := mygo.NewWindow(mygo.WindowOptions{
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
			Content:              ui.View(func(c *ui.Context) { shell.View(c, state, shell.DefaultSlots(state)) }),
		})
		_ = win.SetIcon(appIcon)
		appStore.Dispatch = win.Update
		appStore.Notify = func(store.Change) { win.Invalidate() }
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
