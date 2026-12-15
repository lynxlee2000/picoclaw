package chat

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/composer"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/locales"
)

type approvalPrompt struct {
	gateway                   store.GatewayRef
	sending, failed, allowing bool
}

// Keep in-flight decisions across list virtualization and streaming updates.
func (p *Pane) syncApprovals(s store.Snapshot) {
	if len(s.Approvals) == 0 && len(p.approvals) == 0 {
		return
	}
	next := make(map[string]*approvalPrompt)
	for _, a := range s.Approvals {
		if a.GatewayID != s.ActiveGatewayID || a.Token == "" ||
			a.SessionKey != "" && a.SessionKey != s.ActiveSession.Key {
			continue
		}
		state := p.approvals[a.Token]
		if state == nil || state.gateway != s.ActiveConnection {
			state = &approvalPrompt{gateway: s.ActiveConnection}
		}
		next[a.Token] = state
	}
	if p.approvals[p.reviewToken] != nil && next[p.reviewToken] == nil {
		p.reviewToken = ""
	}
	p.approvals = next
}

func (p *Pane) pendingApproval(a *store.ApprovalCard) bool {
	return a != nil && a.Status == "pending" && p.approvals[a.Token] != nil && strings.TrimSpace(a.Command) != "" && (a.ExpiresAt.IsZero() || p.clockNow().Before(a.ExpiresAt))
}

// Match by call identity in this conversation. Two concurrent commands
// may have the same text or may be waiting on different decisions.
func (p *Pane) awaitingApproval(callID string) bool {
	if callID == "" || len(p.approvals) == 0 {
		return false
	}
	for _, m := range p.snapshot.Messages {
		if a := m.ApprovalCard; a != nil && a.ToolCallID == callID && p.pendingApproval(a) {
			return true
		}
	}
	return false
}

// Use conversation order, independent of gateway-wide request expiry order.
func (p *Pane) approvalSlots(c *ui.Context, l locales.Messages) composer.Slots {
	if len(p.approvals) == 0 {
		return composer.Slots{}
	}
	var first *store.ApprovalCard
	count := 0
	for _, m := range p.snapshot.Messages {
		a := m.ApprovalCard
		if !p.pendingApproval(a) {
			continue
		}
		if first == nil {
			first = a
		}
		count++
		if !a.ExpiresAt.IsZero() {
			if remaining := a.ExpiresAt.Sub(c.Now()); remaining > 0 {
				c.After(remaining)
			}
		}
	}
	if first == nil {
		return composer.Slots{}
	}
	label := l.ApprovalPending(strconv.Itoa(count))
	return composer.Slots{
		Key: "approval:" + first.Token, Label: label,
		AboveInput: func(c *ui.Context, collapse func()) {
			approvalPanel(c, func() { p.approvalContent(c, first, l, false, collapse, count) })
		},
		BottomSheet: func(c *ui.Context, collapse func()) {
			p.approvalContent(c, first, l, false, collapse, count)
		},
		Collapsed: func(c *ui.Context, expand func()) {
			t := c.Theme()
			button := ui.Button(c, "").Label(label).Radius(t.Rem(2)).Padding(t.Space(2), t.Space(3.5)).Gap(t.Space(1.5))
			button.Children(func() {
				icons.Draw(c, "shield-clock", t.Rem(1.15), t.Text)
				ui.Text(c, label).SingleLine()
			})
			if button.Clicked() {
				expand()
			}
		},
	}
}

func approvalPanel(c *ui.Context, content func()) {
	t := c.Theme()
	ui.Column(c).FillWidth().Background(t.Surface).Border(1, t.Border).Radius(t.Radius).
		Padding(t.Space(2), t.Space(3), t.Space(3)).Gap(t.Space(2)).Children(content)
}

func (p *Pane) approvalRow(c *ui.Context, m store.ChatMessage, l locales.Messages) {
	a := m.ApprovalCard
	if a == nil || a.Token == "" || strings.TrimSpace(a.Command) == "" {
		ui.Text(c, m.Text).Selectable()
		return
	}
	approvalPanel(c.Key(a.Token), func() { p.approvalContent(c, a, l, false, nil, 0) })
}

func (p *Pane) approvalDialog(c *ui.Context, l locales.Messages) {
	if p.reviewToken == "" {
		return
	}
	for _, m := range p.snapshot.Messages {
		a := m.ApprovalCard
		if a == nil || a.Token != p.reviewToken {
			continue
		}
		t := c.Theme()
		w, _ := c.Size()
		top, _, bottom, _ := c.SafeArea()
		open := true
		ui.Modal(c.Key(a.Token), &open, func() {
			ui.Column(c).Width(min(t.Rem(44), w-t.Space(20))).Gap(t.Space(3)).Children(func() {
				p.approvalContent(c, a, l, true, nil, 0)
			})
		}).Margin(top, 0, bottom, 0)
		if !open {
			p.reviewToken = ""
		}
		return
	}
	p.reviewToken = ""
}

func (p *Pane) approvalContent(c *ui.Context, a *store.ApprovalCard, l locales.Messages, expanded bool, collapse func(), count int) {
	t := c.Theme()
	state := p.approvals[a.Token]
	title, glyph, color := l.ApprovalTitle(), "shield-clock", t.Text
	pending := false
	switch {
	case a.Status == "denied":
		title, glyph, color = l.ApprovalDenied(), "x", t.Danger
	case a.Status == "cancelled":
		title, glyph, color = l.ApprovalCancelled(), "x", t.TextMuted
	case a.Status == "expired" || !a.ExpiresAt.IsZero() && !c.Now().Before(a.ExpiresAt):
		title, glyph, color = l.ApprovalExpired(), "clock", t.TextMuted
	case state == nil || a.Status != "pending":
		title, color = l.ApprovalUnavailable(), t.TextMuted
	default:
		pending = true
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
		icons.Draw(c, glyph, t.Rem(1.25), color).MarginRight(t.Space(1))
		ui.Text(c, title).Bold().Grow(1).MinWidth(0)
		if count > 1 {
			ui.Badge(c, strconv.Itoa(count)).Label(l.ApprovalPending(strconv.Itoa(count)))
		}
		if message.Action(c, "copy", l.ApprovalCopy(), false) {
			c.WriteClipboard(a.Command)
			c.Toast(l.ApprovalCopied())
		}
		if expanded {
			if message.Action(c, "x", l.ChatPreviewClose(), false) {
				p.reviewToken = ""
			}
		} else {
			if (collapse == nil || !p.phone) && message.Action(c, "expand", l.ApprovalReview(), false) {
				p.reviewToken = a.Token
			}
			if collapse != nil && message.Action(c, "collapse", l.CollapsePanel(), false) {
				collapse()
			}
		}
	})
	if !pending && !expanded {
		ui.Text(c, a.Command).Font("monospace").FontSize(t.Rem(.88)).TextColor(t.TextMuted).SingleLine().FillWidth().Selectable()
		return
	}
	_, h := c.Size()
	top, _, bottom, _ := c.SafeArea()
	limit := (h - top - bottom) * .42
	sheet := collapse != nil && p.phone
	if !expanded {
		limit = min(t.Rem(11), (h-top-bottom)*.24)
	}
	scroll := ui.Scroll(c).FillWidth().KeepScrollbars(true)
	if sheet {
		scroll.Grow(1).MinHeight(0).Basis(0)
	} else {
		scroll.MaxHeight(limit)
	}
	scroll.Children(func() {
		ui.Column(c).FillWidth().Gap(t.Space(2.5)).Children(func() {
			if a.Reason != "" {
				reason := ui.Text(c, a.Reason).TextColor(t.TextMuted).FontSize(t.Rem(.92)).FillWidth()
				if !expanded && !sheet {
					reason.MaxLines(2)
				}
			}
			ui.Text(c, a.Command).Font("monospace").FontSize(t.Rem(.9)).FillWidth().Selectable().
				Padding(t.Space(3), t.Space(4), t.Space(3), t.Space(3)).Background(t.SurfaceHover).Radius(t.Space(2))
		})
	})
	if !pending {
		return
	}
	if state.failed {
		ui.Text(c, l.ApprovalFailed()).Role(ui.RoleAlert).TextColor(t.Danger)
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		if !a.ExpiresAt.IsZero() {
			ui.Text(c, l.ApprovalExpires(a.ExpiresAt.Local().Format("15:04:05"))).FontSize(t.Rem(.8)).TextColor(t.TextMuted).Grow(1).MinWidth(0)
		} else {
			ui.Spacer(c)
		}
		if ui.Button(c, l.ApprovalDeny()).Disabled(state.sending).Busy(state.sending && !state.allowing).Clicked() {
			p.decide(state, a.Token, false)
		}
		allow := ui.PrimaryButton(c, l.ApprovalAllow()).Disabled(state.sending).Busy(state.sending && state.allowing)
		if t.Dark && !state.sending {
			allow.TextColor(t.Background)
		}
		if allow.Clicked() {
			p.decide(state, a.Token, true)
		}
	})
}

func (p *Pane) decide(state *approvalPrompt, token string, approve bool) {
	if state.sending {
		return
	}
	state.sending, state.failed, state.allowing = true, false, approve
	result := p.store.ResolveApproval(state.gateway, token, approve)
	go func() {
		r := <-result
		p.dispatch(func() {
			if p.ctx.Err() != nil || p.approvals[token] != state {
				return
			}
			state.failed = r.Err != nil
			state.sending = false
		})
	}()
}
