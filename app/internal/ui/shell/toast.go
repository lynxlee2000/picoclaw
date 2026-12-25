package shell

import (
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
)

var toastFade = ui.Animation{Duration: 200 * time.Millisecond}

type toastStyle struct {
	fill, edge, text, muted, shadow ui.Color
	action, actionHover             ui.Color
	blur                            float32
}

func toastStyleFor(t *ui.Theme, p theme.Palette) toastStyle {
	if t.Dark {
		return toastStyle{
			fill:        theme.Tint(p.Surface2, 0.90),
			edge:        p.LineStrong,
			text:        p.Text,
			muted:       p.TextMuted,
			shadow:      ui.RGBA(0, 0, 0, 0.45),
			action:      t.Accent.Mix(p.Text, 0.25),
			actionHover: theme.Tint(p.Text, 0.08),
			blur:        14,
		}
	}
	return toastStyle{
		fill:        theme.Tint(p.Surface, 0.92),
		edge:        p.LineStrong,
		text:        p.Text,
		muted:       p.TextMuted,
		shadow:      ui.RGBA(23, 23, 26, 0.14),
		action:      t.Accent,
		actionHover: p.Surface2,
		blur:        14,
	}
}

// toastViewport places and styles app toasts using MyGo's ToastViewportBase
// as frosted-glass pills centered below the top chrome of the active content
// pane so they never cover the composer, approval slots, picker, or keyboard.
func toastViewport(c *ui.Context, p theme.Palette, s *State, narrow bool) {
	t := c.Theme()
	st := toastStyleFor(t, p)
	left, right, top := toastInsets(c, s, narrow)
	w, _ := c.Size()
	maxWidth := max(0, w-left-right-t.Space(8))

	ui.ToastViewportBase(c, func(viewport ui.Element, toasts []ui.Toast) {
		viewport.Left(left).Right(right).Top(top).Justify(ui.Start).AlignItems(ui.Center).Gap(t.Space(2))
		for _, ts := range toasts {
			tp := ui.ToastBase(c, ts)
			radius, padY := float32(theme.PillRadius), float32(9)
			if ts.Description != "" {
				radius, padY = t.Radius, 10
			}
			box := tp.Root.Row().AlignItems(ui.Center).Gap(12).
				Padding(padY, 16).Radius(radius).MaxWidth(maxWidth).
				Material(glass.Blur{Radius: st.blur}).
				Background(st.fill).Border(0.5, st.edge).TextColor(st.text).
				Shadow(0, 8, 24, -4, st.shadow).
				Transition(ui.ElementTransition{
					Animation: &toastFade,
					Enter:     &ui.Motion{Y: -6},
					Exit:      &ui.Motion{},
				})
			box.Children(func() {
				if ts.Description == "" {
					ui.Text(c, ts.Title).FontSize(13).FontWeight(500)
				} else {
					ui.Column(c).Shrink(1).Gap(2).Children(func() {
						ui.Text(c, ts.Title).FontSize(13).FontWeight(600)
						ui.Text(c, ts.Description).FontSize(12).TextColor(st.muted)
					})
				}
				if ts.Action == "" {
					return
				}
				b := tp.ActionButton().Padding(4, 10).Radius(theme.PillRadius).
					TextColor(st.action).FontSize(12.5).FontWeight(600)
				if b.Hovered() {
					b.Background(st.actionHover)
				}
				b.Children(func() { ui.Text(c, ts.Action) })
			})
		}
	})
}

func toastInsets(c *ui.Context, s *State, narrow bool) (left, right, top float32) {
	t := c.Theme()
	if !narrow {
		if !s.full {
			if s.Tab == store.TabSettings {
				if s.activeSettings == nil || !s.activeSettings.SidebarCollapsed() {
					left = theme.LeftWidth
				}
			} else if !s.LeftCollapsed {
				left = s.LeftWidth
			}
		}
		top = desktopTopBandHeight(c.TitleBar()) + t.Space(2)
		return left, 0, top
	}
	safeTop, _, _, _ := c.SafeArea()
	top = safeTop + t.Space(2)
	if s.openSettings == nil {
		top += t.Space(3) + theme.CircleSize
	}
	return 0, 0, top
}
