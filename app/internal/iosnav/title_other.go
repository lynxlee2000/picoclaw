//go:build !ios

package iosnav

import "github.com/egoist/mygo/ui"

func SetTabLabel(int, string) {}

func ComposerGlass() ui.PlatformView { return nil }

func SetDrawerProgress(float32) {}

func DrawerInsets(top, bottom float32) (float32, float32) { return top, bottom }
func OnChatSwipe(func(float32, bool, bool))               {}
func OnKeyboardEdge(func(float32))                        {}
