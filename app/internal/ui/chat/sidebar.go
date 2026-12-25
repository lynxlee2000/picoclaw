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
	gateway, selected, sessions := p.sidebarData()
	gutter := t.Space(3)
	create := ui.Button(c, l.ChatNew()).AlignSelf(ui.Stretch).MarginX(gutter).Disabled(gateway == "" || p.connecting)
	navigation.ShortcutNewChat.Decorate(create, l.ChatNew(), !p.phone)
	if narrow {
		create.MinHeight(theme.CircleSize)
	}
	if create.Clicked() {
		return p.createChat(gateway, selected, sessions)
	}
	if gateway == "" || p.connecting {
		return false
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
	if !sidebar.Changed() {
		return false
	}
	return p.selectChat(gateway, selected, sessions)
}

func (p *Pane) sidebarData() (string, string, []protocol.SessionSummary) {
	var (
		gateway, selected string
		sessions          []protocol.SessionSummary
	)
	if p.sidebarReady {
		gateway, selected = p.sidebarGateway, p.sidebarSelected
		// Read only. Any draft rows are prepended into their own slice.
		sessions = p.sidebarSessions
	} else {
		gateway, selected, sessions = p.store.ChatSessions()
	}
	var drafts []protocol.SessionSummary
	for key, draft := range p.drafts {
		if key.gateway == gateway && draft.sessionKey != "" && key.chat != selected && unlistedChat(sessions, key.chat) {
			drafts = append(drafts, protocol.SessionSummary{Channel: "pico", ChatID: key.chat, Title: draft.title})
		}
	}
	if len(drafts) > 0 {
		slices.SortFunc(drafts, func(a, b protocol.SessionSummary) int { return strings.Compare(a.ChatID, b.ChatID) })
		sessions = append(drafts, sessions...)
	}
	return gateway, selected, sessions
}

func unlistedChat(sessions []protocol.SessionSummary, id string) bool {
	return id != "" && id != store.MainChatID && !slices.ContainsFunc(sessions, func(s protocol.SessionSummary) bool { return s.ChatID == id })
}

// NewChat creates or focuses an unsent chat on the active gateway.
func (p *Pane) NewChat() bool {
	gateway, selected, sessions := p.sidebarData()
	if gateway == "" || p.connecting {
		return false
	}
	return p.createChat(gateway, selected, sessions)
}

func (p *Pane) createChat(gateway, selected string, sessions []protocol.SessionSummary) bool {

	if unlistedChat(sessions, selected) && !p.input.sending {
		return true
	}
	// Resume an unsent draft through New Chat.
	for key, d := range p.drafts {
		if key.gateway == gateway && d.sessionKey == "" && !d.sending && unlistedChat(sessions, key.chat) {
			p.connectFailed = p.store.OpenSession(gateway, protocol.SessionSummary{Channel: "pico", ChatID: key.chat}) != nil
			return !p.connectFailed
		}
	}
	p.connectFailed = p.store.NewChat(gateway) != nil
	return !p.connectFailed
}

func (p *Pane) selectChat(gateway, selected string, sessions []protocol.SessionSummary) bool {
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
