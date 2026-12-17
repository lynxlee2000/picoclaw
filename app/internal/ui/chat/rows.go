package chat

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/attachment"
	"github.com/sipeed/picoclaw/app/internal/ui/composer"
	genuiui "github.com/sipeed/picoclaw/app/internal/ui/genui"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/genui"
)

func (p *Pane) messageRow(c *ui.Context, m store.ChatMessage, key any, active, showActions bool, l locales.Messages) {
	slots := p.messageParts(m, key, active, l)
	if p.MessageSlots != nil {
		slots = p.MessageSlots(m, slots)
	}
	message.View(c, slots, message.Options{User: m.Kind == "user", AlwaysShowActions: showActions})
}

func (p *Pane) messageParts(m store.ChatMessage, key any, active bool, l locales.Messages) message.Slots {
	var slots message.Slots
	switch m.Kind {
	case "approval":
		slots.Activity = func(c *ui.Context) { p.approvalRow(c, m, l) }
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
		if m.Done {
			hasText := strings.TrimSpace(m.Text) != ""
			hasUsage := hasUsageMeta(m.UsageMeta)
			if hasText || hasUsage {
				var extra []message.Slot
				if hasUsage {
					extra = append(extra, func(c *ui.Context) { p.turnStatsButton(c, key, m.UsageMeta, l) })
				}
				if hasText {
					slots.Actions = p.messageActions(m.Text, l.MessageCopy(), l.MessageQuote(), extra...)
				} else {
					slots.Actions = extra[0]
				}
			}
			p.addSources(&slots, key, m, l)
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
	case "genui":
		slots.Body = func(c *ui.Context) {
			if m.GenUIItem != nil {
				st := p.ui.surfaces[m.GenUIItem.InstanceID]
				var onAction func(genui.ClientEvent)
				if !m.GenUIStreaming {
					onAction = func(msg genui.ClientEvent) {
						if _, err := p.store.SendGenUIEvent(msg); err != nil {
							if errors.Is(err, genui.ErrStaleAction) {
								c.Toast(l.ChatCardExpired())
							} else {
								c.Toast(l.ChatCardUnavailable())
							}
						}
					}
				}
				genuiui.View(c, st, genuiui.Options{
					Canvas: p.CanvasHost, Cache: p.store.Thumbnails, Dispatch: p.dispatch, Item: m.GenUIItem, OnOpenStage: func() { p.store.OpenStage(m.GenUIItem.InstanceID, 0) }, Fallback: m.Text,
					Pending:   m.GenUIPending || m.GenUIStreaming,
					Streaming: m.GenUIStreaming,
					OnAction:  onAction,
				})
			} else if strings.TrimSpace(m.Text) != "" {
				messageMarkdown(c, m.Text, m.Done, &p.md)
			}
		}
	default:
		if strings.TrimSpace(m.Text) != "" {
			slots.Status = func(c *ui.Context) { ui.Text(c, m.Text).SingleLine().TextColor(c.Theme().TextMuted).Selectable() }
		}
	}
	return slots
}

func (p *Pane) markdownBody(m store.ChatMessage) message.Slot {
	return func(c *ui.Context) {
		body := messageMarkdown(c, m.Text, m.Done, &p.md)
		if m.Done {
			p.selectionActions(c, body)
		}
	}
}

func (p *Pane) messageActions(text, copyLabel, quoteLabel string, extra ...message.Slot) message.Slot {
	return func(c *ui.Context) {
		message.Copy(c, text, copyLabel)
		if message.InlineAction(c, "quote", quoteLabel, p.input.sending) {
			p.quote(c, text)
		}
		for _, slot := range extra {
			slot(c)
		}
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
		slots.Quote = func(c *ui.Context) { quoteView(c, quote, nil, l) }
	}
	if text != "" {
		slots.Body = func(c *ui.Context) {
			if local {
				composer.Message(c, sent.text)
			} else {
				ui.Text(c, text).Selectable()
			}
		}
		slots.Actions = p.messageActions(text, l.MessageCopyUser(), l.MessageQuoteUser())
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
					if ui.Button(c, l.ChatResend()).KeepFocus().Clicked() {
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
			p.ui.list.ScrollToEnd()
		})
	}()
}
