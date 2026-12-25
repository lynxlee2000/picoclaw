package chat

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/iosnav"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/attachment"
	"github.com/sipeed/picoclaw/app/internal/ui/composer"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	native "github.com/sipeed/picoclaw/app/internal/ui/surface"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (p *Pane) messageRow(c *ui.Context, row timelineRow, key any, typing, showActions bool, l locales.Messages) {
	m := *row.message
	slots := p.messageParts(m, key, typing && row.active, l)
	if reply := row.footer; reply != nil {
		if !p.phone && (reply.text != "" || reply.usage != nil) {
			slots.Actions = func(c *ui.Context) {
				if reply.text != "" {
					p.messageActions(c, reply.text, l.MessageCopy(), l.MessageQuote())
				}
				p.turnStatsButton(c, key, reply.usage, l)
			}
		}
		p.addSources(&slots, key, reply, l)
	}
	if p.MessageSlots != nil {
		slots = p.MessageSlots(m, slots)
	}
	opts := message.Options{User: m.Kind == "user", AlwaysShowActions: showActions}
	if p.phone {
		target := p.mobileMessageTarget(row, l)
		if target.hasAny() {
			if iosnav.HasNativeMessageMenu() {
				opts.OnLongPress = func(bounds ui.Rect) {
					p.openMobileOverlay(c, row, key, bounds, target, l)
				}
				if target.text != "" {
					opts.OnDoubleTap = func(bounds ui.Rect) {
						p.openMobileSelect(c, bounds, target, l)
					}
				}
			} else {
				opts.ContextMenu = func(menu *ui.Menu) {
					p.buildMobileMessageMenu(c, menu, target, l)
				}
			}
		}
	}
	message.View(c, slots, opts)
}

func (p *Pane) messageParts(m store.ChatMessage, key any, active bool, l locales.Messages) message.Slots {
	var slots message.Slots
	switch m.Kind {
	case "approval":
		slots.Activity = func(c *ui.Context) { p.approvalRow(c, key, m, l) }
	case "user":
		return p.userParts(m, l)
	case "thought":
		// The Gateway can start an answer or a tool without a final thought frame.
		slots.Activity = func(c *ui.Context) { p.thought(c, key, m, active && !m.Done && !m.Stopped, l) }
	case "tool":
		slots.Activity = func(c *ui.Context) { p.tool(c, key, m, l) }
	case "assistant", "normal":
		if strings.TrimSpace(m.Text) != "" || len(m.Media) == 0 {
			slots.Body = p.markdownBody(m)
		}
		if len(m.Media) > 0 {
			slots.Attachments = func(c *ui.Context) { p.assistantMedia(c, m, l) }
		}
	case "artifact", "voice":
		if strings.TrimSpace(m.Text) != "" {
			slots.Body = p.markdownBody(m)
		}
		if len(m.Media) > 0 || m.ArtifactCard != nil {
			slots.Attachments = func(c *ui.Context) { p.assistantMedia(c, m, l) }
		}
	case "failover":
		slots.Activity = func(c *ui.Context) { p.failoverCard(c, key, m, l) }
	case "approval_notice":
		slots.Activity = func(c *ui.Context) { p.approvalNoticeRow(c, m) }
	case "a2ui":
		slots.Body = func(c *ui.Context) {
			if m.Surface != nil {
				st := p.ui.surfaces[m.Surface.SurfaceID]
				onAction := func(msg client.Action) {
					if _, err := p.store.SendAction(msg); err != nil {
						if errors.Is(err, store.ErrStaleAction) {
							c.Toast(l.ChatCardExpired())
						} else {
							c.Toast(l.ChatCardUnavailable())
						}
					}
				}
				native.View(c, st, native.Options{
					Media: p.store.AttachmentReader(p.gateway), Web: p.WebHost, Item: m.Surface, OnOpenStage: func() { p.store.OpenStage(m.Surface.SurfaceID) }, Pending: m.PendingAction, NoSelect: p.phone,
					OnAction: onAction,
				})
			} else if strings.TrimSpace(m.Text) != "" {
				messageMarkdown(c, m.Text, m.Done, p.markdownOptions())
			}
		}
	default:
		if strings.TrimSpace(m.Text) != "" {
			slots.Status = func(c *ui.Context) { ui.Text(c, m.Text).SingleLine().TextColor(c.Theme().TextMuted).Selectable() }
		}
	}
	return slots
}

func (p *Pane) markdownOptions() *markdown.Options {
	if p.phone {
		return &p.mdPhone
	}
	return &p.md
}

func (p *Pane) markdownBody(m store.ChatMessage) message.Slot {
	return func(c *ui.Context) {
		body := messageMarkdown(c, m.Text, m.Done, p.markdownOptions())
		if m.Done && !p.phone {
			p.selectionActions(c, body)
		}
	}
}

func (p *Pane) messageActions(c *ui.Context, text, copyLabel, quoteLabel string) {
	message.Copy(c, text, copyLabel)
	if message.InlineAction(c, "quote", quoteLabel, p.input.sending) {
		p.quote(c, text)
	}
}

func (p *Pane) userParts(m store.ChatMessage, l locales.Messages) message.Slots {
	var slots message.Slots
	sent, local := p.ui.sent[m.ID]
	quote, text := protocol.SplitQuote(m.Text)
	if local {
		quote, text = sent.quote, sent.text.String()
	}
	if quote != "" {
		slots.Quote = func(c *ui.Context) { quoteView(c, quote, nil, !p.phone, l) }
	}
	if text != "" {
		slots.Body = func(c *ui.Context) {
			if local {
				composer.MessageSelectable(c, sent.text, !p.phone)
			} else {
				el := ui.Text(c, text)
				if !p.phone {
					el.Selectable()
				}
			}
		}
		if !p.phone {
			slots.Actions = func(c *ui.Context) {
				p.messageActions(c, text, l.MessageCopyUser(), l.MessageQuoteUser())
			}
		}
	}
	previews := make([]attachment.Preview, len(m.Media))
	for i, file := range m.Media {
		previews[i] = p.previewForAttachment(file, l)
		if i < len(sent.previews) && sent.previews[i].Label == previews[i].Label {
			previews[i].Render = sent.previews[i].Render
		}
	}
	if len(previews) > 0 {
		slots.Attachments = func(c *ui.Context) {
			attachment.Strip(c, previews, attachment.Options{OnOpen: p.openAttachment})
		}
	}
	if m.Stopped || m.Queued || m.Steered || m.Unconfirmed() {
		slots.Status = func(c *ui.Context) {
			t := c.Theme()
			switch {
			case m.Cancelled():
				ui.Row(c).AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
					ui.Text(c, l.ChatCancelled()).TextColor(t.TextMuted).FontSize(t.Rem(.85))
					if message.ActionFocus(ui.Button(c, l.ChatResend())).Clicked() {
						p.resendCancelled(m.ID, l)
					}
				})
			case m.Unconfirmed():
				ui.Text(c, l.ChatUnconfirmed()).TextColor(t.TextMuted).FontSize(t.Rem(.85))
			case m.Stopped:
				ui.Text(c, l.ChatFailed()).TextColor(t.Danger)
			case m.Queued:
				ui.Text(c, l.ChatQueued()).TextColor(t.TextMuted).FontSize(t.Rem(.85))
			case m.Steered:
				ui.Badge(c, l.ChatSteered()).Background(t.SurfaceHover).TextColor(t.TextMuted)
			}
		}
	}
	return slots
}

func (p *Pane) resendCancelled(id string, l locales.Messages) {
	result := p.store.ResendCancelled(id)
	input := p.input
	go func() {
		r := <-result
		p.dispatch(func() {
			if p.ctx.Err() != nil || p.input != input {
				return
			}
			if r.Err != nil {
				input.setProblem(l.ComposerSendFailed())
				return
			}
			if original, ok := p.ui.sent[id]; ok {
				delete(p.ui.sent, id)
				p.ui.sent[r.Value] = original
			}
			p.jumpToBottom()
		})
	}()
}
