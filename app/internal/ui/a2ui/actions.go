package a2ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

func (p *passContext) renderTabs(c *ui.Context, comp proto.Component, scope string, depth int) {
	tabs := proto.ParseTabs(comp.Props["tabs"])
	if len(tabs) == 0 {
		return
	}
	key := widgetKey{comp.ID, scope, comp.Component}
	sel, _ := p.st.widgets[key].(*int)
	if sel == nil {
		v := 0
		sel = &v
		p.st.widgets[key] = sel
	}
	if *sel < 0 || *sel >= len(tabs) {
		*sel = 0
	}
	labels := make([]string, len(tabs))
	for i, item := range tabs {
		labels[i] = p.surf.ResolveString(item.Title, scope)
	}
	t := c.Theme()
	col := ui.Column(c.Key(p.key(comp.ID, scope, "tabs-wrap"))).FillWidth().Gap(t.Space(2))
	p.applyWeight(col, comp)
	col.Children(func() {
		ui.ScrollHorizontal(c.Key(p.key(comp.ID, scope, "tab-scroll"))).FillWidth().Children(func() {
			ui.Tabs(c.Key(p.key(comp.ID, scope, "tabs")), sel, labels...)
		})
		if *sel >= 0 && *sel < len(tabs) {
			p.renderComponent(c, tabs[*sel].Child, scope, depth+1, false, nil)
		}
	})
}

func (p *passContext) renderModal(c *ui.Context, comp proto.Component, scope string, depth int) {
	triggerID, _ := comp.Props["trigger"].(string)
	contentID, _ := comp.Props["content"].(string)
	key := widgetKey{comp.ID, scope, comp.Component}
	open, _ := p.st.widgets[key].(*bool)
	if open == nil {
		v := false
		open = &v
		p.st.widgets[key] = open
	}
	if triggerID != "" {
		p.renderComponent(c, triggerID, scope, depth+1, false, func() {
			*open = true
		})
	}
	if contentID != "" {
		t := c.Theme()
		ui.Modal(c.Key(p.key(comp.ID, scope, "modal")), open, func() {
			ui.Column(c).
				Width(t.Rem(34)).MaxWidthPercent(94).MaxHeightPercent(88).
				Padding(t.Space(3)).
				Gap(t.Space(2)).
				Background(t.Surface).
				Radius(t.Radius).
				Border(1, t.Border).
				Children(func() {
					ui.Scroll(c).FillWidth().MinHeight(0).Children(func() {
						p.renderComponent(c, contentID, scope, depth+1, false, nil)
					})
				})
		})
	}
}

func (p *passContext) renderMediaLink(c *ui.Context, comp proto.Component, scope string, kind string) {
	t := c.Theme()
	urlStr := httpURL(p.surf.ResolveString(comp.Props["url"], scope))
	desc := strings.TrimSpace(p.surf.ResolveString(comp.Props["description"], scope))
	if desc == "" {
		desc = kind
	}
	if kind == "Video" && comp.Props["posterUrl"] != nil {
		p.image(c, proto.Component{ID: comp.ID, Props: map[string]any{"url": comp.Props["posterUrl"], "description": desc, "variant": "largeFeature"}}, scope, 0)
	}
	row := ui.Row(c.Key(p.key(comp.ID, scope, "media"))).
		FillWidth().
		Padding(t.Space(2)).
		Gap(t.Space(2)).
		AlignItems(ui.Center).
		Background(t.SurfaceHover).
		Radius(t.Radius)
	p.applyWeight(row, comp)
	row.Children(func() {
		ui.Icon(c, lookupCatalogIcon("play")).Size(t.Rem(1.1), t.Rem(1.1)).TextColor(t.Text)
		if urlStr != "" {
			ui.Link(c, desc, urlStr)
		} else {
			ui.Text(c, desc).TextColor(t.TextMuted)
		}
	})
}

func (p *passContext) renderButton(c *ui.Context, comp proto.Component, scope string, depth int, onTrigger func()) {
	variant, _ := comp.Props["variant"].(string)
	childID, _ := comp.Props["child"].(string)

	// Extract plain label when the child is a simple Text component so native button
	// typography, focus ring, and accessibility name work directly.
	var label string
	inlineChild := false
	if childID != "" {
		if child, ok := p.surf.Components[childID]; ok && child.Component == "Text" {
			label = p.surf.ResolveString(child.Props["text"], scope)
		} else {
			inlineChild = true
		}
	} else if rawText, ok := comp.Props["text"]; ok {
		label = p.surf.ResolveString(rawText, scope)
	}

	t := c.Theme()
	var btn ui.Element
	btnCtx := c.Key(p.key(comp.ID, scope, "btn"))
	switch variant {
	case "primary":
		btn = ui.PrimaryButton(btnCtx, label)
		if t.Dark {
			btn.TextColor(t.Background)
		}
	case "borderless":
		btn = ui.ButtonBase(btnCtx).Center().TextColor(t.Accent)
		if btn.Hovered() {
			btn.Background(t.Accent.Alpha(.09))
		}
		if label != "" && !inlineChild {
			btn.Label(label).Children(func() { ui.Text(c, label) })
		}
	default:
		btn = ui.Button(btnCtx, label)
	}
	btn.Padding(t.Space(2), t.Space(3.5)).MinHeight(t.Rem(2.5)).MaxWidthPercent(100).Radius(t.Radius * .82).FontWeight(550)
	if p.design.compact {
		btn.MinHeight(t.Rem(2.8)).PaddingX(t.Space(3))
	}
	if inlineChild {
		btn.Children(func() {
			previous := p.inButton
			p.inButton = true
			p.renderComponent(c, childID, scope, depth+1, true, nil)
			p.inButton = previous
		})
	}
	if reason := p.componentValidationError(comp, scope); reason != "" {
		btn.Disabled(true).Description(reason)
	}
	act, _ := proto.ParseAction(comp.Props["action"])
	if p.opts.Streaming {
		btn.Disabled(true)
	} else if p.opts.Pending && act != nil && act.Event != nil {
		btn.Disabled(true).Busy(true)
	}
	p.applyWeight(btn, comp)
	p.applyAccessibility(btn, comp, scope)

	if btn.Clicked() && !p.opts.Streaming {
		if onTrigger != nil {
			onTrigger()
		}
		p.dispatchAction(comp.ID, act, scope)
	}
}

func (p *passContext) dispatchAction(sourceID string, act *proto.Action, scope string) {
	if act == nil {
		return
	}
	if act.FunctionCall != nil {
		if act.FunctionCall.Call == "openUrl" {
			if urlStr, ok := p.surf.EvalFunction(act.FunctionCall, scope).(string); ok && strings.TrimSpace(urlStr) != "" {
				p.pendingURL = urlStr
			}
			return
		}
		_ = p.surf.EvalFunction(act.FunctionCall, scope)
		return
	}
	if act.Event != nil {
		p.pendingAction = &pendingEvent{source: sourceID, scope: scope, event: act.Event}
	}
}
