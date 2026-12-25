package chat

import (
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func workDuration(ms int64, l locales.Messages) string {
	number := func(n int64) string { return strconv.FormatInt(n, 10) }
	if ms < 1000 {
		return l.ChatMilliseconds(number(ms))
	}
	if ms < 10000 {
		tenths := (ms + 50) / 100
		return l.ChatSeconds(strconv.FormatFloat(float64(tenths)/10, 'f', -1, 64))
	}
	// Round before choosing units so 59.5 seconds carries into the minutes.
	total := ms / 1000
	if ms%1000 >= 500 {
		total++
	}
	h, m, s := total/3600, total/60%60, total%60
	switch {
	case total < 60:
		return l.ChatSeconds(number(s))
	case h == 0:
		return l.ChatMinutesSeconds(number(m), number(s))
	case m > 0:
		return l.ChatHoursMinutesSeconds(number(h), number(m), number(s))
	case s > 0:
		return l.ChatHoursSeconds(number(h), number(s))
	default:
		return l.ChatHours(number(h))
	}
}

func (f *turnHeader) label(l locales.Messages) string {
	if f.elapsedMS <= 0 {
		switch {
		case f.continued:
			return l.ChatContinued()
		case f.status == protocol.TurnFailed:
			return l.ChatWorkFailed()
		default:
			return l.ChatWorked()
		}
	}
	duration := workDuration(f.elapsedMS, l)
	switch {
	case f.continued:
		return l.ChatContinuedFor(duration)
	case f.status == protocol.TurnFailed:
		return l.ChatWorkFailedAfter(duration)
	default:
		return l.ChatWorkedFor(duration)
	}
}

func workingStatus(c *ui.Context, since time.Time, l locales.Messages) {
	t := c.Theme()
	label := l.ChatThinking()
	if !since.IsZero() {
		elapsed := max(0, c.Now().Sub(since))
		// The virtual list only schedules the clock while this row is built.
		c.After(time.Second - elapsed%time.Second)
		seconds := int64(elapsed / time.Second)
		duration := l.ChatSeconds("0")
		if seconds > 0 {
			duration = workDuration(seconds*1000, l)
		}
		label = l.ChatWorkingFor(duration)
	}
	workHeading(c, false, func() {
		ui.Text(c, label).Role(ui.RoleStatus).TextColor(t.TextMuted).FontSize(t.Rem(.92)).
			FontFeatures("tnum").PaddingX(t.Space(1)).ContentTransition(motion.NumericTransition)
	})
}

func workHeading(c *ui.Context, touch bool, content func()) {
	t := c.Theme()
	row := ui.Row(c).FillWidth().MinHeight(t.Space(6)).AlignItems(ui.Center).Gap(t.Space(1)).PaddingEnd(t.Space(.5))
	if !touch {
		row.Margin(t.Space(1), 0, t.Space(2))
	}
	row.Children(content)
	ui.Divider(c)
}

func (p *Pane) renderTurnHeader(c *ui.Context, f *turnHeader, since time.Time, l locales.Messages) {
	if f.status == protocol.TurnRunning {
		workingStatus(c, since, l)
		return
	}
	t := c.Theme()
	label := f.label(l)
	timestamp := func() {
		if !f.start.IsZero() {
			ui.Spacer(c)
			ui.Text(c, f.start.Local().Format("15:04")).FontFeatures("tnum").FontSize(t.Rem(.82)).TextColor(t.TextMuted).Shrink(0)
		}
	}
	if !f.expandable {
		workHeading(c, false, func() {
			ink := t.TextMuted
			if f.status == protocol.TurnFailed {
				ink = t.Danger
			}
			ui.Text(c, label).Role(ui.RoleStatus).TextColor(ink).FontSize(t.Rem(.92)).
				FontFeatures("tnum").PaddingX(t.Space(1)).Shrink(1).MinWidth(0)
			timestamp()
		})
		return
	}
	workHeading(c, p.phone, func() {
		// The native trigger owns focus, keyboard and accessibility. Its
		// contents are subsequent virtual rows, so large turns stay lazy.
		fold := ui.CollapsibleBase(c, &f.expanded)
		trigger := fold.Trigger.Label(label).Shrink(1).MinWidth(0).AlignItems(ui.Center).
			Gap(t.Space(1)).MinHeight(t.Space(6)).PaddingX(t.Space(1)).Radius(t.Radius)
		if p.phone {
			// Put the existing margins inside the hit target on touch screens.
			trigger.Grow(1).MinHeight(t.Space(9)).PaddingTop(t.Space(1)).PaddingBottom(t.Space(2)).PaddingEnd(0)
		}
		ink := t.TextMuted
		if trigger.Hovered() || trigger.Pressed() {
			ink = t.Text
		}
		if trigger.Pressed() {
			trigger.Background(t.SurfaceHover)
		}
		trigger.Children(func() {
			ui.Text(c, label).FontFeatures("tnum").FontSize(t.Rem(.92)).TextColor(ink).Shrink(1).MinWidth(0)
			icons.Draw(c, "chev-r", t.Rem(.95), ink).Shrink(0).Rotate(90 * fold.Progress())
			if p.phone {
				timestamp()
			}
		})
		if !p.phone {
			timestamp()
		}
		if trigger.Changed() {
			if f.expanded {
				if p.ui.expandedTurns == nil {
					p.ui.expandedTurns = make(map[turnKey]bool)
				}
				p.ui.expandedTurns[f.key] = true
			} else {
				delete(p.ui.expandedTurns, f.key)
			}
			p.ui.rows = nil
			p.ui.list.HoldPlace()
			c.Invalidate()
		}
	})
}

// The icon and its margins occupy six spacing units in every work row.
const (
	workInset      = .5
	workGap        = 1.5
	workLabelInset = workInset + 6 + workGap
)

func workIcon(c *ui.Context, name string, ink ui.Color) {
	t := c.Theme()
	icons.Draw(c, name, t.Space(4), ink).Margin(t.Space(1)).Shrink(0)
}

func (p *Pane) workEntry(c *ui.Context, open *bool) ui.CollapsibleParts {
	t := c.Theme()
	fold := ui.CollapsibleBase(c, open)
	fold.Trigger.AlignSelf(ui.Start).MaxWidthPercent(100).AlignItems(ui.Center).
		Gap(t.Space(workGap)).Padding(t.Space(workInset)).PaddingEnd(t.Space(1.5)).Radius(t.Space(2))
	if p.phone {
		fold.Trigger.FillWidth()
	}
	if fold.Trigger.Hovered() || fold.Trigger.Pressed() {
		fold.Trigger.Background(t.SurfaceHover)
	}
	return fold
}

func workDetails(c *ui.Context) ui.Element {
	t := c.Theme()
	return ui.Column(c).FillWidth().PaddingStart(t.Space(workLabelInset)).PaddingEnd(t.Space(workInset))
}
