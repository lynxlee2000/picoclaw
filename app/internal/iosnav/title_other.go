//go:build !ios

package iosnav

func SetTabLabel(int, string) {}

func SetDrawerProgress(float32) {}

// MessageMenuItem describes one action in the native iOS Liquid Glass menu.
type MessageMenuItem struct {
	ID       string
	Label    string
	Symbol   string
	Disabled bool
}

func DrawerInsets(top, bottom float32) (float32, float32)                                  { return top, bottom }
func OnChatSwipe(func(float32, bool, bool))                                                {}
func OnKeyboardEdge(func(float32))                                                         {}
func HasNativeMessageMenu() bool                                                           { return false }
func ShowFloatingMenu(float32, float32, float32, float32, []MessageMenuItem, func(string)) {}
func PositionFloatingMenu(float32, float32)                                                {}
func DismissFloatingMenu()                                                                 {}
func ShowSelectOverlay(string, bool, float32, float32, float32, float32, string, func(string), func()) {
}
func DismissSelectOverlay() {}
