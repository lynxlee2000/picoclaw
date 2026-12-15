// Package motion adds visual feedback to existing MyGo controls.
package motion

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const highlightDuration = 220 * time.Millisecond

var pressAnimation = ui.Animation{Duration: 120 * time.Millisecond}

// HighlightStyle gives a shared hover highlight its appearance and timing.
// A zero Duration uses the default 220 ms.
type HighlightStyle struct {
	Color    ui.Color
	Radius   float32
	Duration time.Duration
}

type highlightKey struct{}

// HoverHighlight builds a group's children with a shared background that
// slides between the controls given to track. The controls handle their own
// selection and clicks. Use an unbordered layout group inside any outer
// decorative border so the highlight uses the same origin as the controls.
func HoverHighlight(c *ui.Context, group ui.Element, style HighlightStyle, children func(track func(ui.Element))) {
	last := ui.Local(group, highlightKey{}, func() ui.Rect { return ui.Rect{} })
	duration := style.Duration
	if duration == 0 {
		duration = highlightDuration
	}
	group.Children(func() {
		color := style.Color.Alpha(0)
		children(func(item ui.Element) {
			if !item.Hovered() {
				return
			}
			bounds := item.LayoutBounds()
			if bounds.W <= 0 || bounds.H <= 0 {
				return
			}
			parent := group.LayoutBounds()
			bounds.X -= parent.X
			bounds.Y -= parent.Y
			*last, color = bounds, style.Color
		})
		if last.W <= 0 {
			return
		}
		ui.Box(c.Key(highlightKey{})).Absolute().Left(last.X).Top(last.Y).
			Size(last.W, last.H).Radius(style.Radius).Background(color).ZIndex(-1).IgnoreInput(true).
			Transition(ui.ElementTransition{
				Position: true,
				Size:     true,
				Colors:   true,
				Duration: duration,
				Enter:    &ui.Motion{},
			})
	})
}

// PressScale scales a button's visual content on press and release. Pass a
// separate face or icon so the outer button keeps its full hit area.
func PressScale(button, face ui.Element, scale float32) ui.Element {
	pose := ui.Pose{}
	if button.Pressed() {
		pose.Scale = scale
	}
	return face.AnimatePose(pose, pressAnimation)
}
