package chat

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/locales"
)

type toolView struct {
	open, revealing bool
}

func (p *Pane) toolGroup(c *ui.Context, calls []*store.ChatMessage, l locales.Messages) {
	t := c.Theme()
	id := calls[0].ID
	if p.ui.toolGroups == nil {
		p.ui.toolGroups = make(map[string]bool)
	}
	open, seen := p.ui.toolGroups[id]
	// Preserve an explicitly expanded call as the assistant starts replying.
	if !seen {
		for _, m := range calls {
			if st := p.ui.tools[m.ID]; st != nil && st.open {
				open = true
				break
			}
		}
	}
	group := ui.Column(c).FillWidth()
	group.Children(func() {
		fold := ui.CollapsibleBase(c, &open)
		fold.Trigger.AlignSelf(ui.Start).AlignItems(ui.Center).Gap(t.Space(1.5)).Padding(t.Space(1.5), 0).Children(func() {
			icons.Draw(c, "wrench", t.Rem(1.08), t.TextMuted)
			ui.Text(c, l.MessageToolGroup(strconv.Itoa(len(calls)))).FontSize(t.Rem(.92)).TextColor(t.TextMuted)
			icons.Draw(c, "chev-r", t.Rem(.95), t.TextMuted).Rotate(90 * fold.Progress())
		})
		if open && (fold.Trigger.Changed() || fold.Progress() < 1) {
			group.ScrollIntoView()
		}
		fold.Panel(func() {
			ui.Column(c).FillWidth().PaddingStart(t.Space(3)).Gap(t.Space(1)).Children(func() {
				for _, call := range calls {
					p.messageRow(c.Key(call.ID), *call, call.ID, false, true, l)
				}
			})
		})
	})
	p.ui.toolGroups[id] = open
}

func toolStatus(c *ui.Context, state string, l locales.Messages) (string, string, ui.Color) {
	t := c.Theme()
	switch state {
	case "recorded":
		return l.MessageToolNoResult(), "clock", t.TextMuted
	case "run":
		return l.MessageToolRunning(), "", t.Accent
	case "denied":
		return l.MessageToolDenied(), "x", t.Warning
	case "stopped":
		return l.MessageToolStopped(), "x", t.TextMuted
	case "failed":
		return l.MessageToolFailed(), "warning", t.Danger
	default:
		return l.MessageToolDone(), "check", t.Success
	}
}

func (p *Pane) tool(c *ui.Context, key any, m store.ChatMessage, l locales.Messages) {
	t := c.Theme()
	card := m.ToolCard
	if card == nil {
		return
	}
	if p.ui.tools == nil {
		p.ui.tools = make(map[any]*toolView)
	}
	state := p.ui.tools[key]
	if state == nil {
		state = &toolView{}
		p.ui.tools[key] = state
	}
	summary := card.Description()
	name := card.Name
	if name == "" {
		name = l.MessageTool()
	}
	icon := icons.Tool(card.Name)
	status, mark, color := toolStatus(c, card.State, l)
	if card.State == "run" && p.awaitingApproval(card.CallID) {
		status, mark, color = l.MessageToolWaiting(), "shield-clock", t.TextMuted
	}
	if m.Tag == "tool_feedback" && card.Name == "" && card.Args == "" {
		ui.Row(c).AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
			if card.State == "run" {
				loading.Ring(c, loading.Options{Size: t.Rem(1), Color: t.TextMuted})
			} else {
				icons.Draw(c, mark, t.Rem(1), color)
			}
			ui.Text(c, card.Output).FontSize(t.Rem(.92)).TextColor(t.TextMuted).Grow(1).MinWidth(0).MaxLines(2).Selectable()
		})
		return
	}
	group := ui.Column(c).FillWidth()
	group.Children(func() {
		fold := ui.CollapsibleBase(c, &state.open)
		trigger := fold.Trigger.AlignSelf(ui.Start).MaxWidthPercent(100).AlignItems(ui.Center).Gap(t.Space(1.5)).
			Padding(t.Space(1.5), 0).PaddingEnd(t.Space(1.5)).Radius(t.Space(2)).Label(name + " · " + status)
		if trigger.Hovered() {
			trigger.Background(t.SurfaceHover)
		}
		trigger.Children(func() {
			icons.Draw(c, icon, t.Rem(1.1), t.TextMuted).Shrink(0)
			// Only the description yields space to the state and the chevron.
			// Cap long commands so the controls stay near the name on wide panes.
			ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Shrink(1).MinWidth(0).MaxWidth(t.Rem(30)).Children(func() {
				ui.Text(c, name).TextColor(t.TextMuted).FontSize(t.Rem(.92)).SingleLine().Shrink(0).MaxWidthPercent(100)
				if summary != "" {
					hint := ui.Text(c, summary).FontSize(t.Rem(.85)).TextColor(t.TextMuted).SingleLine().Shrink(1).MinWidth(0)
					if card.FilePath != "" {
						hint.TruncateMiddle()
					}
					if hint.Truncated() {
						hint.Tooltip(summary)
					}
				}
			})
			if mark == "" {
				loading.Ring(c, loading.Options{Size: t.Rem(.95), Color: t.TextMuted}).Shrink(0)
			} else {
				icons.Draw(c, mark, t.Rem(.95), color).Shrink(0)
			}
			if card.State != "done" {
				ui.Text(c, status).TextColor(color).FontSize(t.Rem(.82)).SingleLine().Shrink(0)
			}
			icons.Draw(c, "chev-r", t.Rem(.95), t.TextMuted).Shrink(0).Rotate(90 * fold.Progress())
		})
		if trigger.Changed() {
			state.revealing = state.open
		}
		// Reveal a growing panel as far as the viewport allows. A long result
		// starts at the trigger instead of pushing the heading off the top.
		if state.revealing {
			group.ScrollIntoView()
			state.revealing = fold.Progress() < 1
		}
		fold.Panel(func() {
			ui.Column(c).FillWidth().PaddingStart(t.Space(3)).Gap(t.Space(2)).Children(func() {
				if card.Args != "" {
					toolBlock(c, l.MessageToolArgs(), l.MessageToolCopyArgs(), card.Args)
				}
				if card.Output != "" {
					toolBlock(c, l.MessageToolResult(), l.MessageToolCopyResult(), card.Output)
				} else {
					label := status
					if card.State == "done" {
						label = l.MessageToolNoResult()
					}
					ui.Text(c, label).TextColor(t.TextMuted).FontSize(t.Rem(.88))
				}
			})
		})
	})
}

// Render tool data as inert text. Indenting JSON never changes the copied bytes.
func toolBlock(c *ui.Context, title, copyLabel, raw string) {
	t := c.Theme()
	block := ui.Column(c.Key(title)).FillWidth().Padding(t.Space(1), t.Space(3), t.Space(3)).Background(t.Surface).Radius(t.Radius).Border(1, t.Border)
	type formatted struct{ raw, text string }
	value := ui.Local(block, struct{}{}, func() formatted { return formatted{} })
	if value.raw != raw {
		value.raw, value.text = raw, raw
		if text := strings.TrimSpace(raw); strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
			var out bytes.Buffer
			if json.Indent(&out, []byte(text), "", "  ") == nil {
				value.text = out.String()
			}
		}
	}
	block.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			ui.Text(c, title).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			ui.Spacer(c)
			message.Copy(c, raw, copyLabel)
		})
		_, h := c.Size()
		top, _, bottom, _ := c.SafeArea()
		ui.Scroll(c).FillWidth().KeepScrollbars(true).MaxHeight(min(t.Rem(18), (h-top-bottom)*.4)).Children(func() {
			ui.Text(c, value.text).FillWidth().PaddingEnd(t.Space(2)).Selectable().Font("monospace").FontSize(t.Rem(.88))
		})
	})
}
