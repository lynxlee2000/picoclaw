package motion

import "github.com/egoist/mygo/ui"

// SheetTransition drives the follow-up animation frame required by MyGo 0.11's
// mobile.Sheet and mobile.Drawer when their Draggable snap target updates on
// frame 2 after opening.
type SheetTransition struct {
	wasOpen  bool
	entering bool
}

// Kick schedules the follow-up frame across an opening transition.
func (s *SheetTransition) Kick(c *ui.Context, open bool) {
	opening := open && !s.wasOpen
	if s.entering {
		c.AnimationFrame()
	}
	s.entering = opening
	s.wasOpen = open
}
