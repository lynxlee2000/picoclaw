package chat

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/locales"
)

type sourceLink struct {
	store.Source
	host string
}

type sourceView struct {
	text         string
	supplied     []store.Source
	links        []sourceLink
	open, reveal bool
}

// Collect only links the answer actually cites. Tool logs, code examples and
// image destinations are not citations. No preview or favicon is fetched.
func answerSources(text string, supplied []store.Source) []sourceLink {
	var links []sourceLink
	seen := make(map[string]bool)
	add := func(s store.Source) {
		s.URL = strings.TrimSpace(s.URL)
		u, err := url.Parse(s.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || strings.ContainsAny(s.URL, " \t\r\n\\") {
			return
		}
		u.Host = strings.ToLower(u.Host)
		if u.Path == "" {
			u.Path = "/"
		}
		key := u.String()
		if seen[key] {
			return
		}
		seen[key] = true
		s.Title = strings.TrimSpace(s.Title)
		if s.Title == "" || s.Title == s.URL {
			s.Title = u.Host + u.EscapedPath()
		}
		links = append(links, sourceLink{Source: s, host: u.Host})
	}
	for _, s := range supplied {
		add(s)
	}
	if !strings.Contains(text, "://") && !strings.Contains(text, "www.") {
		return links
	}
	doc := parser.Parse(text)
	for i := 1; i < doc.Len(); i++ {
		inlines := doc.Inlines(i)
		for j := 0; j < len(inlines); j++ {
			node := inlines[j]
			if node.Kind == parser.Image {
				j = node.Next - 1
				continue
			}
			if node.Kind != parser.Link || node.Pending {
				continue
			}
			var label strings.Builder
			for _, child := range inlines[j+1 : node.Next] {
				if child.Kind == parser.SoftBreak || child.Kind == parser.LineBreak {
					label.WriteByte(' ')
				} else {
					label.WriteString(child.Text)
				}
			}
			title := strings.TrimSpace(label.String())
			if _, err := strconv.Atoi(strings.Trim(title, "[]")); title == "" || node.Auto || err == nil {
				title = node.Title
			}
			add(store.Source{URL: node.Dest, Title: title})
			j = node.Next - 1
		}
	}
	return links
}

func (p *Pane) addSources(slots *message.Slots, key any, reply *replyFooter, l locales.Messages) {
	if p.ui.sources == nil {
		p.ui.sources = make(map[any]*sourceView)
	}
	s := p.ui.sources[key]
	if s == nil || s.text != reply.text || !slices.Equal(s.supplied, reply.sources) {
		s = &sourceView{text: reply.text, supplied: reply.sources, links: answerSources(reply.text, reply.sources)}
		p.ui.sources[key] = s
	}
	if len(s.links) == 0 {
		return
	}
	slots.Sources = func(c *ui.Context) {
		t := c.Theme()
		label := l.MessageSources(strconv.Itoa(len(s.links)))
		b := ui.ButtonBase(c).Label(label).Expanded(s.open).AlignItems(ui.Center).Gap(t.Space(1.5)).
			Height(message.InlineActionHeight(c)).PaddingX(t.Space(2)).
			Border(1, t.Border).Radius(t.Rem(2))
		if b.Hovered() || s.open {
			b.Background(t.SurfaceHover)
		}
		if b.Clicked() {
			s.open = !s.open
			s.reveal = s.open
			c.Invalidate()
		}
		b.Children(func() {
			icons.Draw(c, "globe", t.Rem(.98), t.TextMuted)
			ui.Text(c, label).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			arrow := icons.Draw(c, "chev-r", t.Rem(.82), t.TextMuted)
			if s.open {
				arrow.Rotate(90)
			}
		})
	}
	if s.open {
		slots.Details = func(c *ui.Context) {
			sourceDetails(c, s.links, l, s.reveal)
			s.reveal = false
		}
	}
}

func sourceDetails(c *ui.Context, links []sourceLink, l locales.Messages, reveal bool) {
	t := c.Theme()
	_, h := c.Size()
	top, _, bottom, _ := c.SafeArea()
	panel := ui.Scroll(c).FillWidth().MaxHeight(min(t.Rem(21), (h-top-bottom)*.4)).KeepScrollbars(true)
	if reveal {
		panel.ScrollIntoView()
	}
	panel.Children(func() {
		ui.Column(c).FillWidth().Background(t.Surface).Border(1, t.Border).Radius(t.Radius).PaddingX(t.Space(3)).Children(func() {
			for i, link := range links {
				if i > 0 {
					ui.Divider(c)
				}
				ui.Row(c.Key(link.URL)).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).PaddingY(t.Space(2)).Children(func() {
					ui.Text(c, strconv.Itoa(i+1)).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
					ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(.75)).Children(func() {
						ui.Link(c, link.Title, link.URL).Tooltip(link.URL).TextColor(t.Text).FontSize(t.Rem(.94)).SingleLine()
						ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
							icons.Draw(c, "external", t.Rem(.8), t.TextMuted)
							ui.Text(c, link.host).FontSize(t.Rem(.8)).TextColor(t.TextMuted).SingleLine().Grow(1).MinWidth(0)
						})
						if link.Snippet != "" {
							ui.Text(c, link.Snippet).TextColor(t.TextMuted).MaxLines(3).FontSize(t.Rem(.85))
						}
					})
					message.Copy(c, link.URL, l.MessageCopyLink())
				})
			}
		})
	})
}
