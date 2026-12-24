package iosnav

import "C"
import "sync/atomic"

type keyboardHandler func(float32)

var keyboardEdge atomic.Pointer[keyboardHandler]

func OnKeyboardEdge(fn keyboardHandler) { keyboardEdge.Store(&fn) }

//export picoKeyboardEdge
func picoKeyboardEdge(inset C.float) {
	if fn := keyboardEdge.Load(); fn != nil {
		(*fn)(float32(inset))
	}
}
