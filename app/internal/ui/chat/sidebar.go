package chat

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/navigation"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (p *Pane) Title(l locales.Messages) string {
	if p.sidebarReady {
		return chatTitle(l, p.snapshot.ActiveSession)
	}
	_, session := p.store.ActiveSession()
	return chatTitle(l, session)
}

func chatTitle(l locales.Messages, session protocol.SessionSummary) string {
	title := strings.TrimSpace(session.Title)
	switch {
	case session.ChatID == "":
		return ""
	case session.ChatID == store.MainChatID:
		return l.ChatMain()
	case title != "":
		return title
	case !session.UpdatedAt.IsZero():
		return session.UpdatedAt.Local().Format("2006-01-02 15:04")
	default:
		return l.ChatUntitled()
	}
}

// Sidebar is shared by the desktop sidebar and the narrow window's drawer.
func (p *Pane) Sidebar(c *ui.Context, palette theme.Palette, narrow bool) bool {
	t, l := c.Theme(), locales.In(c.Locale())
	var (
		gateway, selected string
		sessions          []protocol.SessionSummary
	)
	if p.sidebarReady {
		gateway, selected = p.sidebarGateway, p.sidebarSelected
		sessions = slices.Clone(p.sidebarSessions)
	} else {
		gateway, selected, sessions = p.store.ChatSessions()
	}
	gutter := t.Space(3)
	create := ui.Button(c, l.ChatNew()).AlignSelf(ui.Stretch).MarginX(gutter).Disabled(gateway == "" || p.connecting)
	if narrow {
		create.MinHeight(theme.CircleSize)
	}
	if create.Clicked() {
		p.connectFailed = p.store.NewChat(gateway) != nil
		return !p.connectFailed
	}
	if gateway == "" || p.connecting {
		return false
	}
	// A new chat with only a draft isn't in the Gateway's list yet. Keep it
	// reachable without sending anything or allocating a second ID.
	var drafts []protocol.SessionSummary
	for key, draft := range p.drafts {
		if key.gateway != gateway || key.chat == "" || key.chat == store.MainChatID || key.chat == selected {
			continue
		}
		if !slices.ContainsFunc(sessions, func(s protocol.SessionSummary) bool { return s.ChatID == key.chat }) {
			drafts = append(drafts, protocol.SessionSummary{Channel: "pico", ChatID: key.chat, Title: draft.title})
		}
	}
	if len(drafts) > 0 {
		slices.SortFunc(drafts, func(a, b protocol.SessionSummary) int { return strings.Compare(a.ChatID, b.ChatID) })
		sessions = append(drafts, sessions...)
	}
	sidebar := ui.Sidebar(c, &selected, func() {
		navigation.Group(c, palette, func(style navigation.Style) {
			item := func(id, label string) {
				row := ui.SidebarItem(c, id, nil, label)
				if narrow {
					row.MinHeight(theme.CircleSize)
				}
				style(row, id == selected)
			}
			item(store.MainChatID, l.ChatMain())
			if len(sessions) > 0 {
				ui.SidebarSection(c, l.ChatRecent(), nil, func() {
					for _, session := range sessions {
						item(session.ChatID, chatTitle(l, session))
					}
				})
			}
		}).Gap(t.Space(.5))
	}).Grow(1).MinHeight(0).FillWidth().Background(palette.Bg).Padding(t.Space(2), gutter)
	settings := ui.Button(c.Key("speech-settings"), l.SpeechTitle()).AlignSelf(ui.Stretch).
		MarginX(gutter).Disabled(!p.gateway.Available() || p.recording != nil || p.speech != nil)
	if narrow {
		settings.MinHeight(theme.CircleSize)
	}
	if settings.Clicked() {
		p.beginSpeech(l, true)
		return true
	}
	if !sidebar.Changed() {
		return false
	}
	if selected == store.MainChatID {
		p.connectFailed = p.store.OpenMainChat(gateway) != nil
		return !p.connectFailed
	}
	for _, session := range sessions {
		if session.ChatID == selected {
			p.connectFailed = p.store.OpenSession(gateway, session) != nil
			return !p.connectFailed
		}
	}
	return false
}
