package iosnav

import "C"
import "sync/atomic"

type swipeHandler func(float32, bool, bool)

var chatSwipe atomic.Pointer[swipeHandler]

func OnChatSwipe(fn swipeHandler) { chatSwipe.Store(&fn) }

//export picoChatPan
func picoChatPan(progress C.float, ended, commit C.int) {
	if fn := chatSwipe.Load(); fn != nil {
		(*fn)(float32(progress), ended != 0, commit != 0)
	}
}
