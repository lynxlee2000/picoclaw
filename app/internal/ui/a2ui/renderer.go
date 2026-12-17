// Package a2ui renders A2UI surfaces natively with MyGo widgets.
package a2ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sipeed/picoclaw/app/locales"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

// Options configures callbacks for a rendered A2UI surface.
type Options struct {
	// OnAction is called after the frame pass when a component triggers an
	// A2UI client-to-server action.
	OnAction func(proto.ClientMessage)
	// OnOpenURL overrides default browser opening for the openUrl client function.
	OnOpenURL func(string)
	// Markdown configures markdown rendering for Text components containing markup.
	Markdown *markdown.Options
	Fallback string
	// Pending prevents a second submission until the host completes the request.
	Pending bool
	// Streaming marks an ephemeral progressive preview whose content is still
	// growing and whose controls must not submit actions yet.
	Streaming bool
	// ImageSource optionally supplies already decoded assets for offline hosts.
	// The default loader fetches HTTP(S) images off the UI thread.
	ImageSource func(url string) ui.ImageSource
}

type passContext struct {
	st            *State
	surf          *proto.Surface
	opts          Options
	pendingAction *pendingEvent
	fields        []fieldRef
	pendingURL    string
	width         float32
	design        cardDesign
	inButton      bool
	occurrence    int
}

type pendingEvent struct {
	source, scope string
	event         *proto.EventAction
}

type fieldRef struct {
	component proto.Component
	scope     string
}

type componentKey struct {
	occurrence int
	surface    string
	id         string
	scope      string
	part       string
}

func (p *passContext) key(id, scope, part string) componentKey {
	return componentKey{surface: p.surf.InstanceID, id: id, scope: scope, part: part, occurrence: p.occurrence}
}

// View renders an A2UI surface using native MyGo widgets.
func View(c *ui.Context, st *State, opts Options) {
	if st == nil {
		return
	}
	surf := st.live
	if surf == nil || surf.RootID() == "" {
		if opts.Fallback != "" {
			ui.Text(c, opts.Fallback).Selectable()
		}
		return
	}
	rootID := surf.RootID()

	if opts.Markdown == nil {
		if st.markdown == nil {
			st.markdown = &markdown.Options{}
		}
		open := opts.OnOpenURL
		if open == nil {
			open = c.Services().OpenURL
		}
		st.markdown.OnLink = func(raw string) {
			if link := proto.LinkURL(raw); link != "" {
				open(link)
			}
		}
		opts.Markdown = st.markdown
	}
	p := &passContext{
		st:   st,
		surf: surf,
		opts: opts,
	}

	// An instance owns its focus, text buffers and selection across frames.
	t := c.Theme()
	surface := ui.Column(c.Key(componentKey{surface: surf.InstanceID, part: "surface"})).FillWidth().MinWidth(0)
	p.width = availableWidth(c, surface)
	p.design = designFor(t, p.width)
	surface.Children(func() {
		p.renderComponent(c, rootID, "/", 0, false, nil)
		if len(st.failed) > 0 {
			l := locales.In(c.Locale())
			ui.Text(c, l.CardEditFailed()).Role(ui.RoleAlert).TextColor(t.Danger)
			if ui.Button(c, l.CardRestore()).Clicked() {
				st.restoreFailed()
				c.Invalidate()
			}
		}
	})

	// Flush deferred actions after the build pass completes.
	if p.pendingURL != "" {
		if link := proto.LinkURL(p.pendingURL); link == "" {
			c.Toast(locales.In(c.Locale()).CardInvalidLink())
		} else if opts.OnOpenURL != nil {
			opts.OnOpenURL(link)
		} else {
			c.OpenURL(link)
		}
	}
	if action := p.pendingAction; action != nil && !opts.Pending {
		// Only validate controls actually built, after all of this pass's
		// edits. An inactive tab or a retired field cannot block a submission.
		// A 1.0 navigation event with no submitted data (e.g. Back) must
		// remain usable when a required input is empty.
		submits := len(action.event.Context) > 0 || surf.SendDataModel
		if submits && (len(st.failed) > 0 || !p.validateSurface(action.scope)) {
			st.validationScope = action.scope
			c.Invalidate()
			return
		}
		st.validationScope = ""
		if opts.OnAction != nil {
			opts.OnAction(surf.BuildAction(action.source, action.event, action.scope))
		}
	}
}

func (p *passContext) renderComponent(c *ui.Context, id, scope string, depth int, inRow bool, onTrigger func()) {
	if depth >= proto.MaxRenderDepth || id == "" {
		return
	}
	comp, ok := p.surf.Components[id]
	if !ok {
		return
	}

	p.renderNode(c, comp, scope, depth, inRow, onTrigger)
}

func (p *passContext) renderNode(c *ui.Context, comp proto.Component, scope string, depth int, inRow bool, onTrigger func()) {
	switch comp.Component {
	case "TextField", "CheckBox", "ChoicePicker", "Slider", "DateTimeInput":
		p.fields = append(p.fields, fieldRef{component: comp, scope: scope})
	}

	switch comp.Component {
	case "Column":
		p.renderStack(c, comp, scope, depth, false, inRow, onTrigger)
	case "Row":
		p.renderStack(c, comp, scope, depth, true, inRow, onTrigger)
	case "Grid":
		p.renderGrid(c, comp, scope, depth)
	case "Metric":
		p.renderMetric(c, comp, scope)
	case "Card":
		p.renderCard(c, comp, scope, depth, onTrigger)
	case "List":
		p.renderList(c, comp, scope, depth)
	case "Tabs":
		p.renderTabs(c, comp, scope, depth)
	case "Modal":
		p.renderModal(c, comp, scope, depth)
	case "Divider":
		p.applyWeight(ui.Divider(c.Key(p.key(comp.ID, scope, "div"))), comp)
	case "Text":
		p.renderText(c, comp, scope)
	case "Image":
		p.image(c, comp, scope, 0)
	case "Icon":
		p.renderIcon(c, comp, scope)
	case "Video":
		p.renderMediaLink(c, comp, scope, "Video")
	case "AudioPlayer":
		p.renderMediaLink(c, comp, scope, "Audio")
	case "Button":
		p.renderButton(c, comp, scope, depth, onTrigger)
	case "TextField":
		p.renderTextField(c, comp, scope)
	case "CheckBox":
		p.renderCheckBox(c, comp, scope)
	case "ChoicePicker":
		p.renderChoicePicker(c, comp, scope)
	case "Slider":
		p.renderSlider(c, comp, scope)
	case "DateTimeInput":
		p.renderDateTimeInput(c, comp, scope)
	// PicoClaw Extended Catalog components
	case "Chart":
		props, err := p.surf.ResolveChart(comp, scope)
		if err != nil {
			ui.Text(c, locales.In(c.Locale()).CardChartUnavailable()).Role(ui.RoleStatus).TextColor(c.Theme().TextMuted)
			return
		}
		comp.Props = props
		p.renderChart(c, comp, scope, false)
	case "Table":
		p.renderTable(c, comp, scope)
	case "Progress":
		p.renderProgress(c, comp, scope)
	case "Meter":
		p.renderMeter(c, comp, scope)
	case "Badge":
		p.renderBadge(c, comp, scope, inRow)
	case "Collapsible":
		p.renderCollapsible(c, comp, scope, depth)
	case "CodeBlock":
		p.renderCodeBlock(c, comp, scope)
	case "DiffView":
		p.renderDiffView(c, comp, scope)
	default:
		if proto.IsScene(comp.Component) {
			p.renderScene(c, comp, scope, depth)
			return
		}
		// Graceful fallback for unknown future catalog components: render child/children if present.
		if childID, ok := comp.Props["child"].(string); ok && childID != "" {
			p.renderComponent(c, childID, scope, depth+1, inRow, onTrigger)
		} else if list, ok := proto.ParseChildList(comp.Props["children"]); ok {
			p.renderChildList(c, list, scope, depth+1, "", inRow, onTrigger)
		}
	}
}

func (p *passContext) applyWeight(el ui.Element, comp proto.Component) ui.Element {
	if comp.Weight != nil && *comp.Weight > 0 {
		el.Grow(float32(min(*comp.Weight, 1024))).MinWidth(0)
	}
	return el
}

func (p *passContext) applyAccessibility(el ui.Element, comp proto.Component, scope string) ui.Element {
	acc := comp.Accessibility
	if acc == nil {
		return el
	}
	if p.surf.ResolveBool(acc.Hidden, scope) {
		el.AccessHidden(true)
	}
	if comp.Component == "Text" {
		switch acc.Live {
		case "polite":
			el.Role(ui.RoleStatus)
		case "assertive":
			el.Role(ui.RoleAlert)
		}
	}
	if label := strings.TrimSpace(p.surf.ResolveString(acc.Label, scope)); label != "" {
		el.Label(label)
	}
	if desc := strings.TrimSpace(p.surf.ResolveString(acc.Description, scope)); desc != "" {
		el.Description(desc).Tooltip(desc)
	}
	return el
}

func mapAlign(v string) ui.Align {
	switch v {
	case "center":
		return ui.Center
	case "end":
		return ui.End
	case "stretch":
		return ui.Stretch
	case "spaceBetween":
		return ui.SpaceBetween
	case "spaceAround":
		return ui.SpaceAround
	case "spaceEvenly":
		return ui.SpaceEvenly
	default:
		return ui.Start
	}
}
