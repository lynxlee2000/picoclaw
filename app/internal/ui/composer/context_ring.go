package composer

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
)

// ContextRingProps describes the circular context-window meter shown in the
// composer toolbar along with its breakdown popover.
type ContextRingProps struct {
	Percent int
	Size    float32
	Label   string
	Title   string
	Summary string
	Items   []message.MetricItem
}

// ContextRing renders a crisp circular progress ring button inside the composer
// toolbar and anchors a MetricPopover above it when opened.
func ContextRing(c *ui.Context, open *bool, props ContextRingProps) {
	if props.Percent <= 0 {
		return
	}
	clamped := min(max(props.Percent, 0), 100)
	t := c.Theme()
	ringColor := t.TextMuted
	if clamped >= 85 {
		ringColor = t.Warning
	}
	if clamped >= 95 {
		ringColor = t.Danger
	}

	btn := message.ActionFocus(ui.ButtonBase(c.Key("context-ring")).Label(props.Label).Tooltip(props.Label)).
		Size(props.Size, props.Size).Radius(props.Size / 2).Center().Cursor(ui.CursorPointer).
		Background(ui.Transparent).
		Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
	if btn.Hovered() || btn.Focused() || *open {
		btn.Background(t.SurfaceHover)
	}
	animatedFraction := float64(btn.AnimateTo("fraction", float32(clamped)/100, ui.Smooth))
	animatedColor := btn.AnimateColor("color", ringColor, motion.OklabColorEase)
	btn.Children(func() {
		ringSize := t.Space(5)
		ring := ui.Box(c).Size(ringSize, ringSize)
		motion.PressScale(btn, ring, 0.9)
		ProgressRing(c, ring, animatedFraction, animatedColor)
	})
	if btn.Clicked() {
		*open = !*open
	}

	message.MetricPopover(c.Key("context-popover"), btn, open, message.MetricPopoverOptions{
		Title:  props.Title,
		Anchor: ui.AnchorTopEnd,
		Attach: ui.AnchorBottomEnd,
		Width:  t.Rem(17),
		Header: func(c *ui.Context) {
			ui.Text(c, fmt.Sprintf("%d%%", clamped)).FontSize(t.Rem(1.15)).Bold().TextColor(animatedColor).
				FontFeatures("tnum").ContentTransition(motion.NumericTransition)
			if props.Summary != "" {
				ui.Text(c, props.Summary).Font("monospace").FontSize(t.Rem(.82)).TextColor(t.TextMuted)
			}
		},
		Items: props.Items,
	})
}

// ProgressRing draws the fraction around a composer control without moving its icon.
func ProgressRing(c *ui.Context, target ui.Element, fraction float64, color ui.Color) {
	stroke := c.Theme().Space(.5)
	track := c.Theme().TextMuted.Alpha(.25)
	target.Draw(func(p *ui.Painter, bounds ui.Rect) {
		r := min(bounds.W, bounds.H)/2 - stroke
		if r <= 0 {
			return
		}
		circle := topCirclePath(bounds.X+bounds.W/2, bounds.Y+bounds.H/2, r)
		p.StrokePath(circle, stroke, track)
		if fraction > 0 {
			p.StrokePath(circle.Trim(0, min(float32(fraction), 1)).Cap(ui.RoundCap), stroke, color)
		}
	})
}

func topCirclePath(cx, cy, r float32) *ui.Path {
	const k = 0.5522847498
	var p ui.Path
	p.MoveTo(cx, cy-r)
	p.CubeTo(cx+r*k, cy-r, cx+r, cy-r*k, cx+r, cy)
	p.CubeTo(cx+r, cy+r*k, cx+r*k, cy+r, cx, cy+r)
	p.CubeTo(cx-r*k, cy+r, cx-r, cy+r*k, cx-r, cy)
	p.CubeTo(cx-r, cy-r*k, cx-r*k, cy-r, cx, cy-r)
	return p.Close()
}
