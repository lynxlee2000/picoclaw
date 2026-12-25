package iosnav

/*
#include <stdint.h>
#include <stdlib.h>
void picoShowFloatingMenu(uint64_t token, float x, float y, float w, float h,
                          int count, const char **ids, const char **titles, const char **symbols, const int *disabled);
void picoPositionFloatingMenu(float x, float y);
void picoDismissFloatingMenu(void);
void picoShowSelectOverlay(uint64_t token, const char *markdownText, int isUser, float x, float y, float w, float h, const char *quoteLabel);
void picoDismissSelectOverlay(void);
*/
import "C"
import (
	"sync/atomic"
	"unsafe"
)

// MessageMenuItem describes one action in the native iOS Liquid Glass menu.
type MessageMenuItem struct {
	ID       string
	Label    string
	Symbol   string
	Disabled bool
}

type menuPickEntry struct {
	token uint64
	fn    func(string)
}

type selectOverlayEntry struct {
	token     uint64
	onQuote   func(string)
	onDismiss func()
}

var (
	nextOverlayToken atomic.Uint64
	activeMenuPick   atomic.Pointer[menuPickEntry]
	activeSelect     atomic.Pointer[selectOverlayEntry]
)

// HasNativeMessageMenu reports whether the current platform renders the native
// Liquid Glass floating menu overlay.
func HasNativeMessageMenu() bool { return true }

// ShowFloatingMenu presents ONLY the compact native iOS Liquid Glass floating
// menu at (x, y, w, h) above MyGo's blurred backdrop and real lifted message card.
func ShowFloatingMenu(x, y, w, h float32, items []MessageMenuItem, onPick func(string)) {
	if len(items) == 0 {
		return
	}
	tok := nextOverlayToken.Add(1)
	activeMenuPick.Store(&menuPickEntry{token: tok, fn: onPick})

	n := len(items)
	ids := make([]*C.char, n)
	titles := make([]*C.char, n)
	symbols := make([]*C.char, n)
	disabled := make([]C.int, n)
	for i, item := range items {
		ids[i] = C.CString(item.ID)
		titles[i] = C.CString(item.Label)
		symbols[i] = C.CString(item.Symbol)
		if item.Disabled {
			disabled[i] = 1
		}
	}
	defer func() {
		for i := range n {
			C.free(unsafe.Pointer(ids[i]))
			C.free(unsafe.Pointer(titles[i]))
			C.free(unsafe.Pointer(symbols[i]))
		}
	}()

	C.picoShowFloatingMenu(
		C.uint64_t(tok),
		C.float(x), C.float(y), C.float(w), C.float(h),
		C.int(n),
		(**C.char)(unsafe.Pointer(&ids[0])),
		(**C.char)(unsafe.Pointer(&titles[0])),
		(**C.char)(unsafe.Pointer(&symbols[0])),
		(*C.int)(unsafe.Pointer(&disabled[0])),
	)
}

// PositionFloatingMenu smoothly updates the native floating menu origin when
// the lifted MyGo message card finishes laying out.
func PositionFloatingMenu(x, y float32) {
	C.picoPositionFloatingMenu(C.float(x), C.float(y))
}

// DismissFloatingMenu hides the native floating menu if visible.
func DismissFloatingMenu() {
	activeMenuPick.Store(nil)
	C.picoDismissFloatingMenu()
}

// ShowSelectOverlay opens an in-place formatted selectable UITextView over the
// message card bounds with native blue selection handles and a Quote edit item.
func ShowSelectOverlay(markdownText string, isUser bool, x, y, w, h float32, quoteLabel string, onQuote func(string), onDismiss func()) {
	tok := nextOverlayToken.Add(1)
	activeSelect.Store(&selectOverlayEntry{token: tok, onQuote: onQuote, onDismiss: onDismiss})

	cText := C.CString(markdownText)
	cQuote := C.CString(quoteLabel)
	defer C.free(unsafe.Pointer(cText))
	defer C.free(unsafe.Pointer(cQuote))

	userFlag := C.int(0)
	if isUser {
		userFlag = 1
	}
	C.picoShowSelectOverlay(C.uint64_t(tok), cText, userFlag, C.float(x), C.float(y), C.float(w), C.float(h), cQuote)
}

// DismissSelectOverlay hides the in-place text selection overlay if visible.
func DismissSelectOverlay() {
	activeSelect.Store(nil)
	C.picoDismissSelectOverlay()
}

//export picoMessageMenuPick
func picoMessageMenuPick(token C.uint64_t, actionID *C.char) {
	if actionID == nil {
		return
	}
	id := C.GoString(actionID)
	cur := activeMenuPick.Load()
	if cur == nil || cur.token != uint64(token) {
		return
	}
	if activeMenuPick.CompareAndSwap(cur, nil) && cur.fn != nil {
		cur.fn(id)
	}
}

//export picoSelectOverlayQuote
func picoSelectOverlayQuote(token C.uint64_t, selectedText *C.char) {
	if selectedText == nil {
		return
	}
	text := C.GoString(selectedText)
	cur := activeSelect.Load()
	if cur == nil || cur.token != uint64(token) {
		return
	}
	if activeSelect.CompareAndSwap(cur, nil) && cur.onQuote != nil {
		cur.onQuote(text)
	}
}

//export picoSelectOverlayDismiss
func picoSelectOverlayDismiss(token C.uint64_t) {
	cur := activeSelect.Load()
	if cur == nil || cur.token != uint64(token) {
		return
	}
	if activeSelect.CompareAndSwap(cur, nil) && cur.onDismiss != nil {
		cur.onDismiss()
	}
}
