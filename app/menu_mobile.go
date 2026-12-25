//go:build ios || android

package main

import (
	"github.com/egoist/mygo"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
)

func installDesktopMenu(*mygo.Window, *shell.State, shell.Slots, func()) func() {
	return func() {}
}
