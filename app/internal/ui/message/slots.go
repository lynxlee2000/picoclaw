// Package message lays out conversation rows. Slot owners supply the contents
// and actions; the layout has no dependency on the Gateway or the chat store.
package message

import (
	"time"

	"github.com/egoist/mygo/ui"
)

type doubleTapKey struct{}

type Slot func(*ui.Context)

// Slots are evaluated in reading order. Activity precedes the content,
// Quote and Attachments travel inside the user's bubble, and Sources shares
// the footer with Actions. Details can expand beneath it without a popup.
type Slots struct {
	Activity, Quote, Body, Attachments, Status Slot
	Actions, Sources, Details                  Slot
}

type Options struct {
	User              bool
	AlwaysShowActions bool
	ContextMenu       func(*ui.Menu)
	OnLongPress       func(ui.Rect)
	OnDoubleTap       func(ui.Rect)
}

func View(c *ui.Context, slots Slots, o Options) {
	t := c.Theme()
	row := ui.Column(c).FillWidth().Gap(t.Space(1))
	actionGap := t.Space(2)
	if o.User {
		row.AlignItems(ui.End)
		actionGap = t.Space(.5)
	} else if slots.Body != nil {
		row.Padding(t.Space(.5), t.Space(1)).Gap(t.Space(1.5))
	}
	row.Children(func() {
		if slots.Activity != nil {
			slots.Activity(c)
		}
		if slots.Quote != nil || slots.Body != nil || slots.Attachments != nil {
			body := ui.Column(c).Gap(t.Space(2))
			if o.User {
				body.MaxWidthPercent(80).Padding(t.Space(2), t.Space(3)).Background(t.SurfaceHover).Radius(t.Radius).LineHeight(1.5)
			} else {
				body.FillWidth()
			}
			if o.OnLongPress != nil {
				if body.LongPressed() {
					o.OnLongPress(body.Bounds())
				}
			} else if o.ContextMenu != nil {
				body.ContextMenu(o.ContextMenu)
			}
			if o.OnDoubleTap != nil && body.Clicked() {
				last := ui.Local(body, doubleTapKey{}, func() time.Time { return time.Time{} })
				now := c.Now()
				if !last.IsZero() && now.Sub(*last) <= 350*time.Millisecond {
					*last = time.Time{}
					o.OnDoubleTap(body.Bounds())
				} else {
					*last = now
				}
			}
			body.Children(func() {
				if slots.Quote != nil {
					slots.Quote(c)
				}
				if slots.Body != nil {
					slots.Body(c)
				}
				if slots.Attachments != nil {
					slots.Attachments(c)
				}
			})
		}
		if slots.Status != nil {
			slots.Status(c)
		}
		if slots.Actions != nil || slots.Sources != nil {
			ui.Row(c).MaxWidthPercent(100).AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
				if slots.Actions != nil {
					// Reserve the row on hover so the text under the pointer never moves.
					actions := ui.Row(c).AlignItems(ui.Center).Gap(actionGap)
					if !o.AlwaysShowActions && !row.Hovered() && !row.FocusWithin() {
						actions.Opacity(0)
					}
					actions.Children(func() { slots.Actions(c) })
				}
				if slots.Sources != nil {
					slots.Sources(c)
				}
			})
		}
		if slots.Details != nil {
			slots.Details(c)
		}
	})
}
