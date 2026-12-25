//go:build !ios && !android

package main

import (
	"runtime"

	"github.com/egoist/mygo"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/navigation"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
	"github.com/sipeed/picoclaw/app/locales"
)

func installDesktopMenu(win *mygo.Window, state *shell.State, slots shell.Slots, invalidate func()) func() {
	var (
		activeMenu           *mygo.Menu
		lastBack, lastForward bool
	)
	run := func(fn func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			if slots.Onboarding != nil && slots.Onboarding.Active() {
				return
			}
			fn()
			invalidate()
		}
	}
	syncNav := func() {
		if activeMenu == nil {
			return
		}
		canBack, canForward := state.CanGoBack(), state.CanGoForward()
		if canBack != lastBack {
			if it := activeMenu.ItemByID("nav-back"); it != nil {
				it.SetEnabled(canBack)
			}
			lastBack = canBack
		}
		if canForward != lastForward {
			if it := activeMenu.ItemByID("nav-forward"); it != nil {
				it.SetEnabled(canForward)
			}
			lastForward = canForward
		}
	}
	openSettings := run(func() {
		win.Show()
		state.OpenSettings()
	})
	newChat := run(func() {
		win.Show()
		if state.SelectTab(store.TabChat) && slots.NewChat != nil {
			slots.NewChat()
		}
	})
	build := func(locale string) {
		if locale == "" {
			locale = mygo.App.Locale()
		}
		l := locales.In(locale)
		canBack, canForward := state.CanGoBack(), state.CanGoForward()
		lastBack, lastForward = canBack, canForward

		var items []*mygo.MenuItem
		if runtime.GOOS == "darwin" {
			items = append(items, &mygo.MenuItem{
				Label: l.Brand(),
				Submenu: []*mygo.MenuItem{
					{Role: mygo.RoleAbout},
					mygo.Separator(),
					{
						ID:          "settings",
						Label:       l.MenuSettings(),
						Accelerator: navigation.ShortcutSettings.Accelerator,
						Click:       openSettings,
					},
					mygo.Separator(),
					{Role: mygo.RoleServices},
					mygo.Separator(),
					{Role: mygo.RoleHide},
					{Role: mygo.RoleHideOthers},
					{Role: mygo.RoleUnhide},
					mygo.Separator(),
					{Role: mygo.RoleQuit},
				},
			})
		}

		fileMenu := []*mygo.MenuItem{
			{
				ID:          "new-chat",
				Label:       l.ChatNew(),
				Accelerator: navigation.ShortcutNewChat.Accelerator,
				Click:       newChat,
			},
		}
		if runtime.GOOS == "darwin" {
			fileMenu = append(fileMenu, mygo.Separator(), &mygo.MenuItem{Role: mygo.RoleClose})
		} else {
			fileMenu = append(fileMenu,
				mygo.Separator(),
				&mygo.MenuItem{
					ID:          "settings",
					Label:       l.MenuSettings(),
					Accelerator: navigation.ShortcutSettings.Accelerator,
					Click:       openSettings,
				},
				mygo.Separator(),
				&mygo.MenuItem{Role: mygo.RoleQuit},
			)
		}

		items = append(items,
			&mygo.MenuItem{Label: l.MenuFile(), Submenu: fileMenu},
			&mygo.MenuItem{Role: mygo.RoleEditMenu},
			&mygo.MenuItem{
				Label: l.MenuView(),
				Submenu: []*mygo.MenuItem{
					{
						ID:          "toggle-sidebar",
						Label:       l.MenuToggleSidebar(),
						Accelerator: navigation.ShortcutToggleSidebar.Accelerator,
						Click:       run(func() { state.ToggleSidebar(slots.Left != nil) }),
					},
					mygo.Separator(),
					{
						ID:          "nav-back",
						Label:       l.PrefBack(),
						Accelerator: navigation.ShortcutBack.Accelerator,
						Disabled:    !canBack,
						Click:       run(state.GoBack),
					},
					{
						ID:          "nav-forward",
						Label:       l.PrefForward(),
						Accelerator: navigation.ShortcutForward.Accelerator,
						Disabled:    !canForward,
						Click:       run(state.GoForward),
					},
					mygo.Separator(),
					{
						ID:          "tab-chat",
						Label:       l.Chat(),
						Accelerator: navigation.ShortcutChat.Accelerator,
						Click:       run(func() { win.Show(); state.SelectTab(store.TabChat) }),
					},
					{
						ID:          "tab-feed",
						Label:       l.Feed(),
						Accelerator: navigation.ShortcutFeed.Accelerator,
						Click:       run(func() { win.Show(); state.SelectTab(store.TabFeed) }),
					},
					{
						ID:          "tab-explore",
						Label:       l.ExploreCompact(),
						Accelerator: navigation.ShortcutExplore.Accelerator,
						Click:       run(func() { win.Show(); state.SelectTab(store.TabExplore) }),
					},
					mygo.Separator(),
					{Role: mygo.RoleToggleFullScreen},
				},
			},
			&mygo.MenuItem{Role: mygo.RoleWindowMenu},
		)

		activeMenu = mygo.NewMenu(items)
		mygo.App.SetMenu(activeMenu)
	}

	state.OnNavChange = syncNav
	build(state.Language)
	remove := mygo.App.OnLocaleChanged(build)
	return func() {
		state.OnNavChange = nil
		remove()
	}
}
