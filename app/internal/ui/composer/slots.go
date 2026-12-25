package composer

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
)

// Slots supplies the three presentation sites for content associated with the
// composer. The owner supplies the current item and decides when to advance.
// Closing a site only changes the presentation, never the underlying item.
type Slots struct {
	Key, Label  string
	AboveInput  func(c *ui.Context, collapse func())
	BottomSheet func(c *ui.Context, collapse func())
	Collapsed   func(c *ui.Context, expand func())
}

// SlotState is local to a conversation. An uninterrupted batch stays collapsed
// even when its first item is resolved on another device.
type SlotState struct {
	open     *bool
	entering bool
}

// Open reports whether the slot's expanded presentation is currently open.
func (s *SlotState) Open() bool {
	return s != nil && s.open != nil && *s.open
}

// View belongs immediately before the editor. An empty slot takes no space.
func (s *SlotState) View(c *ui.Context, phone bool, slots Slots) {
	if slots.Key == "" {
		*s = SlotState{}
		return
	}
	opening := s.open == nil
	if opening {
		open := true
		s.open = &open
	}
	collapse := func() { *s.open = false }
	expand := func() { *s.open = true; opening = true }
	if !*s.open && slots.Collapsed != nil {
		ui.Row(c.Key("slot-collapsed:"+slots.Key)).FillWidth().Justify(ui.Center).
			Transition(motion.CollapseSlotTransition).
			Children(func() { slots.Collapsed(c, expand) })
	}
	if !phone {
		if *s.open && slots.AboveInput != nil {
			ui.Column(c.Key("slot-expanded:"+slots.Key)).FillWidth().
				Transition(motion.CollapseSlotTransition).
				Children(func() { slots.AboveInput(c.Key(slots.Key), collapse) })
		}
		return
	}
	if slots.BottomSheet == nil {
		return
	}
	// The sheet starts below the window. Schedule the layout that moves it
	// to its detent even when the rest of the conversation is idle.
	if s.entering {
		c.AnimationFrame()
	}
	s.entering = opening
	t := c.Theme()
	_, h := c.Size()
	top, _, bottom, _ := c.SafeArea()
	// Sheet includes the keyboard inset in the detent height.
	height := min(h-top, bottom+min(t.Rem(27), max(t.Rem(22), (h-top-bottom)*.5)))
	mobile.Sheet(c, s.open, mobile.SheetOptions{Label: slots.Label, Detents: []float32{height / max(h, 1)}, Background: &t.Surface}, func() {
		ui.Column(c.Key(slots.Key)).FillWidth().Grow(1).MinHeight(0).Padding(t.Space(2), t.Space(4), t.Space(4)).Gap(t.Space(3)).Children(func() {
			slots.BottomSheet(c, collapse)
		})
	})
}
