package main

import (
	"bytes"
	"image/png"
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/iosnav"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/chat"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/navigation"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
)

// Each UIKit tab retains its own view tree. Only chat owns the Gateway
// callbacks and Stage. Appearance preferences live on the persisted state.
func newIOSTabs(state *shell.State, slots shell.Slots, pane *chat.Pane) (*mygo.Window, func()) {
	pane.FloatingComposer = true
	var tabs *mygo.Tabs
	var openSettings func()
	var settingsWin, detailWin *mygo.Window
	var settingsTab int
	var roots []*mygo.Window
	var states []*shell.State
	// The floating tab strip overlays the whole controller, including a
	// pushed settings stack. Keep it hidden through detail pushes and pops.
	updateDock := func(depth float32) {
		if settingsWin != nil && tabs.Selected() == settingsTab {
			depth = 1
		}
		iosnav.SetDrawerProgress(depth)
	}
	didSelect := func(i int) {
		for _, s := range states {
			s.ResetDrawer()
		}
		if i != 0 {
			pane.CancelVoice()
		}
		updateDock(0)
		roots[i].Invalidate()
	}
	selectTab := func(i int) {
		tabs.Select(i)
		// Programmatic selection does not fire Tabs.OnSelect.
		didSelect(i)
	}
	newPage := func(s *shell.State, content shell.Slots, title string) *mygo.Window {
		var pending func()
		if s.Tab != store.TabSettings {
			content.Left = func(c *ui.Context, palette theme.Palette, _ bool) {
				pane.Drawer(c, palette, s.DrawerProgress(), func(tab store.NavTab) {
					s.DrawerOpen = false
					pending = func() {
						if tab == store.TabSettings {
							openSettings()
							return
						}
						for i, target := range states {
							if target.Tab == tab {
								selectTab(i)
								return
							}
						}
					}
				})
			}
		}

		var drawerProgress float32
		var win *mygo.Window
		win = mygo.NewWindow(mygo.WindowOptions{
			Hidden: true, Title: title, BackgroundColor: "light-dark(#fcfcfd, #17171a)",
			Content: ui.View(func(c *ui.Context) {
				s.ThemeMode = state.ThemeMode
				if s == state {
					pane.DrawerDepth = s.DrawerProgress()
				}
				shell.View(c, s, content)
				if drawerProgress != s.DrawerProgress() {
					if tabs != nil && roots[tabs.Selected()] != win {
						pending = nil
						drawerProgress = 0
						return
					}
					drawerProgress = s.DrawerProgress()
					updateDock(drawerProgress)
					if drawerProgress == 0 && pending != nil {
						action := pending
						pending = nil
						action()
					}
				}
			}),
		})
		if s.Tab == store.TabSettings {
			win.OnClosed(mygo.App.OnLocaleChanged(func(locale string) {
				if content.NativeSettingsList {
					win.SetTitle(locales.In(locale).Settings())
				} else if content.Settings != nil {
					win.SetTitle(content.Settings.DetailTitle(locale))
				}
			}))
		}
		win.OnFocus(func() {
			updateDock(s.DrawerProgress())
			win.Invalidate()
		})
		return win
	}

	openSettings = func() {
		if settingsWin != nil {
			selectTab(settingsTab)
			return
		}
		pane.CancelVoice()
		settingsTab = tabs.Selected()
		s := shell.New()
		s.Tab = store.TabSettings
		s.UseNativeNavigation(openSettings)
		content := shell.DefaultSlots(s)
		content.Settings = slots.Settings
		if content.Settings != nil {
			content.Settings.Open()
		}
		content.CloseSettings = func() {
			if settingsWin != nil {
				settingsWin.Pop()
			}
		}
		content.NativeSettingsList = true
		settingsWin = newPage(s, content, locales.Settings())
		if panel := content.Settings; panel != nil {
			panel.DismissDetail = func() {
				if detailWin != nil {
					detailWin.Pop()
				}
			}
			panel.PresentDetail = func() {
				title := panel.DetailTitle(mygo.App.Locale())
				if detailWin != nil {
					detailWin.SetTitle(title)
					detailWin.Invalidate()
					return
				}
				detailState := shell.New()
				detailState.Tab = store.TabSettings
				detailState.UseNativeNavigation(openSettings)
				detailContent := shell.DefaultSlots(detailState)
				detailContent.Settings = panel
				detailContent.CloseSettings = panel.DismissDetail
				detailWin = newPage(detailState, detailContent, title)
				detailWin.OnClosed(func() {
					panel.DetailClosed()
					detailWin = nil
					if settingsWin != nil {
						settingsWin.Invalidate()
					}
				})
				settingsWin.Push(detailWin)
			}
		}
		settingsWin.OnClosed(func() {
			if slots.Settings != nil {
				slots.Settings.PresentDetail, slots.Settings.DismissDetail = nil, nil
				slots.Settings.Close()
			}
			settingsWin = nil
			if tabs.Selected() == settingsTab {
				updateDock(0)
			}
			roots[settingsTab].Invalidate()
		})
		updateDock(0)
		roots[settingsTab].Push(settingsWin)
	}

	var items []mygo.TabItem
	for _, tab := range navigation.Destinations(locales.In(mygo.App.Locale())) {
		s, content := state, slots
		if tab.Tab != store.TabChat {
			s = shell.New()
			s.Tab = tab.Tab
			content = shell.DefaultSlots(s)
			content.Settings = slots.Settings
		}
		s.UseNativeNavigation(openSettings)
		win := newPage(s, content, "")
		roots = append(roots, win)
		states = append(states, s)
		// MyGo decodes template icons at 3x. An empty title keeps the
		// native navigation bar hidden at the root, including after a pop.
		var icon bytes.Buffer
		if err := png.Encode(&icon, icons.SVG(tab.Icon).Image(75, 75, nil)); err != nil {
			log.Fatal(err)
		}
		items = append(items, mygo.TabItem{Icon: icon.Bytes(), Window: win})
	}
	var err error
	tabs, err = mygo.NewTabs(items...)
	if err != nil {
		log.Fatal(err)
	}
	tabs.OnSelect(didSelect)
	iosnav.OnKeyboardEdge(func(inset float32) {
		roots[0].Update(func() { pane.KeyboardEdge = inset })
	})
	iosnav.OnChatSwipe(func(progress float32, ended, commit bool) {
		roots[0].Update(func() {
			if tabs.Selected() == 0 {
				state.SwipeDrawer(progress, ended, commit)
			}
		})
	})
	updateLabels := func(locale string) {
		for i, tab := range navigation.Destinations(locales.In(locale)) {
			iosnav.SetTabLabel(i, tab.Label)
		}
	}
	updateLabels(mygo.App.Locale())
	mygo.App.OnLocaleChanged(updateLabels)
	// UIKit can be waiting for MyGo's startup event to return. Create
	// the backing view off the Go event loop, then publish it to chat.
	go func() {
		if glass := iosnav.ComposerGlass(); glass != nil {
			roots[0].Update(func() { pane.ComposerGlass = glass })
		}
	}()
	return roots[0], func() {
		for _, root := range roots {
			root.Invalidate()
		}
		if settingsWin != nil {
			settingsWin.Invalidate()
		}
		if detailWin != nil {
			detailWin.Invalidate()
		}
		if i := tabs.Selected(); i != 0 && states[i].DrawerOpen {
			roots[i].Invalidate()
		}
	}
}
