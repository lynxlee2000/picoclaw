// Package attachment renders attachment previews in editors and messages.
package attachment

import (
	"context"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
)

// Preview describes one attachment tile. Label is used for accessibility and
// tooltips. Render fills the tile and can draw new attachment types.
type Preview struct {
	Key    any
	Label  string
	Render func(*ui.Context)
	Load   func(context.Context) (Content, error)
	Save   func()
	close  func()
}

// Close releases any animated playback resources owned by the preview tile.
func (p Preview) Close() {
	if p.close != nil {
		p.close()
	}
}

func Thumbnail(label string, picture Picture) Preview {
	return Preview{
		Label: label,
		Render: func(c *ui.Context) {
			picture.Element(c).Fill().Fit(ui.Cover)
		},
		close: picture.Close,
	}
}

func Placeholder(label, icon, caption string) Preview {
	return Preview{Label: label, Render: func(c *ui.Context) {
		t := c.Theme()
		ui.Column(c).Fill().Center().Gap(t.Space(.75)).Children(func() {
			icons.Draw(c, icon, t.Space(5.5), t.TextMuted)
			if caption != "" {
				ui.Text(c, caption).SingleLine().FontSize(t.Rem(.72)).TextColor(t.TextMuted)
			}
		})
	}}
}

type Options struct {
	Scroll          *ui.ScrollState
	RemoveLabel     func(string) string
	RemovalDisabled bool
	OnOpen          func(Preview)
}

// Strip combines MyGo v0.11.1's scrolling, preview and button widgets into
// attachment tiles. It reports the index of a removed item, or -1.
func Strip(c *ui.Context, items []Preview, options Options) int {
	if len(items) == 0 {
		return -1
	}
	t := c.Theme()
	side, gap := t.Space(16), t.Space(2)
	width := float32(len(items))*side + float32(len(items)-1)*gap
	row := ui.ScrollHorizontal(c.Key("attachments")).Width(width).MaxWidthPercent(100).
		Height(side + t.Space(1)).Gap(gap)
	if options.Scroll != nil {
		row.TrackScroll(options.Scroll)
	}
	removed := -1
	row.Children(func() {
		for i, item := range items {
			key := item.Key
			if key == nil {
				key = i
			}
			ui.Box(c.Key(key)).Size(side, side).Shrink(0).Radius(t.Radius).
				Background(t.SurfaceHover).Border(1, t.Border).Clip().
				Transition(motion.TileTransition).Children(func() {
				if item.Load != nil && options.OnOpen != nil {
					button := ui.ButtonBase(c.Key("preview")).Fill().Radius(t.Radius).
						Label(item.Label).Tooltip(item.Label).Cursor(ui.CursorPointer)
					button.Children(func() { item.Render(c) })
					if button.Clicked() {
						options.OnOpen(item)
					}
				} else {
					ui.Box(c).Fill().Role(ui.RoleImage).Label(item.Label).Tooltip(item.Label).
						Children(func() { item.Render(c) })
				}
				if options.RemoveLabel != nil &&
					removeButton(c, options.RemoveLabel(item.Label), options.RemovalDisabled) {
					removed = i
				}
			})
		}
	})
	return removed
}

func removeButton(c *ui.Context, label string, disabled bool) bool {
	t := c.Theme()
	button := message.ActionFocus(ui.ButtonBase(c.Key("remove")).Label(label).Tooltip(label)).Disabled(disabled).
		Absolute().Top(0).End(0).Size(t.Space(7), t.Space(7)).Padding(t.Space(1)).
		AlignItems(ui.Start).Justify(ui.End).Radius(t.Radius)
	background, color := t.Surface, t.TextMuted
	if !disabled && (button.Hovered() || button.Focused()) {
		background, color = t.SurfacePressed, t.Text
	}
	button.Children(func() {
		ui.Box(c).Size(t.Space(5), t.Space(5)).Radius(t.Space(2.5)).Center().
			Background(background).Border(1, t.Border).Children(func() {
			icons.Draw(c, "x", t.Space(3), color)
		})
	})
	return button.Clicked()
}
