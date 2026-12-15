package chat

import (
	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/locales"
)

// A distinct list key keeps the temporary indicator separate from wire IDs and history indices.
type waitingRow struct{}

type thoughtState struct {
	open, active, manual bool
}

func thinkingLabel(c *ui.Context, label string) {
	t := c.Theme()
	loading.Ring(c, loading.Options{Size: t.Rem(1), Color: t.TextMuted}).AccessHidden(true)
	ui.Text(c, label).FontSize(t.Rem(.92)).TextColor(t.TextMuted)
}

func (p *Pane) thought(c *ui.Context, key any, m store.ChatMessage, active bool, l locales.Messages) {
	// A virtualized row may leave the screen and come back. Keep its disclosure
	// with the conversation and respect an explicit choice through later updates.
	if p.ui.thoughts == nil {
		p.ui.thoughts = make(map[any]*thoughtState)
	}
	state := p.ui.thoughts[key]
	if state == nil {
		state = &thoughtState{}
		p.ui.thoughts[key] = state
	}
	if !state.manual && state.active != active {
		state.open, state.active = active, active
	}

	t := c.Theme()
	ui.Column(c).FillWidth().Children(func() {
		fold := ui.CollapsibleBase(c, &state.open)
		fold.Trigger.AlignSelf(ui.Start).AlignItems(ui.Center).Gap(t.Space(1.5)).
			Padding(t.Space(1.5), 0).PaddingEnd(t.Space(2)).Children(func() {
			if active {
				thinkingLabel(c, l.ChatThinking())
			} else {
				icons.Draw(c, "brain", t.Rem(1.12), t.TextMuted)
				label := l.ChatThought()
				if m.Stopped {
					label = l.ChatThoughtStopped()
				}
				ui.Text(c, label).FontSize(t.Rem(.92)).TextColor(t.TextMuted)
			}
			icons.Draw(c, "chev-r", t.Rem(.95), t.TextMuted).Rotate(90 * fold.Progress())
		})
		changed := fold.Trigger.Changed()
		if changed {
			state.manual = true
		}
		// HoldPlace lasts one layout. The panel grows over several layouts,
		// so keep the heading in place throughout a user-initiated expansion.
		if changed || state.manual && state.open && fold.Progress() < 1 {
			p.ui.list.HoldPlace()
		}
		fold.Panel(func() {
			options := markdown.Options{Theme: &markdown.Theme{FontSize: t.Rem(.92), Text: t.TextMuted}}
			messageMarkdown(c, m.Text, !active, &options)
		})
	})
}
