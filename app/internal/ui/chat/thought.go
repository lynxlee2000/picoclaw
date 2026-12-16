package chat

import (
	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/locales"
)

type thoughtState struct {
	open, active, manual bool
}

func thinkingLabel(c *ui.Context, label string) {
	t := c.Theme()
	loading.Ring(c, loading.Options{Size: t.Space(4), Color: t.TextMuted}).Margin(t.Space(1)).AccessHidden(true)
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
		fold := p.workEntry(c, &state.open)
		fold.Trigger.Children(func() {
			if active {
				thinkingLabel(c, l.ChatThinking())
			} else {
				workIcon(c, "brain", t.TextMuted)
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
			workDetails(c).PaddingTop(t.Space(.5)).PaddingBottom(t.Space(1.5)).Children(func() {
				options := chatMarkdownOptions()
				options.Theme.FontSize, options.Theme.Text, options.Theme.LineHeight = t.Rem(.92), t.TextMuted, 1.625
				messageMarkdown(c, m.Text, !active, &options)
			})
		})
	})
}
