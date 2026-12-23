package iosnav

/*
#include <stdint.h>
uintptr_t picoComposerGlass(void);
*/
import "C"

import (
	_ "github.com/egoist/mygo/native" // Register the platform view host.
	"github.com/egoist/mygo/ui"
)

type glassView uintptr

func (v glassView) NativeView() uintptr { return uintptr(v) }

func ComposerGlass() ui.PlatformView {
	if view := C.picoComposerGlass(); view != 0 {
		return glassView(view)
	}
	return nil
}
