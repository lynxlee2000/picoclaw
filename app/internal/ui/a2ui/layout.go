package a2ui

import (
	"fmt"
	"iter"

	"github.com/egoist/mygo/ui"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

// A card has a single child. When it opens with a header image, give that
// image the full width and apply the same inset to the remaining content.
func (p *passContext) renderCard(c *ui.Context, comp proto.Component, scope string, depth int, onTrigger func()) {
	t := c.Theme()
	inset, radius := p.design.inset, p.design.radius
	if depth > 0 {
		inset, radius = p.design.tileInset, p.design.tileRadius
	}
	card := ui.Column(c.Key(p.key(comp.ID, scope, "card")))
	p.design.frame(card, t, depth > 0)
	p.applyWeight(card, comp)
	p.applyAccessibility(card, comp, scope)
	childID, _ := comp.Props["child"].(string)
	body := p.surf.Components[childID]
	if body.Component == "Column" {
		list, _ := proto.ParseChildList(body.Props["children"])
		if len(list.Static) > 1 {
			header := p.surf.Components[list.Static[0]]
			if header.Component == "Image" && header.Props["variant"] == "header" {
				card.Children(func() {
					p.image(c, header, scope, radius-1)
					content := ui.Column(c.Key(p.key(body.ID, scope, "col"))).FillWidth().Padding(inset).Gap(p.design.sectionGap)
					p.stackAlignment(content, body)
					p.applyAccessibility(content, body, scope)
					content.Children(func() {
						p.renderChildList(c, proto.ChildList{Static: list.Static[1:]}, scope, depth+2, "", false, onTrigger)
					})
				})
				return
			}
		}
	}
	card.Padding(inset).Children(func() {
		p.renderComponent(c, childID, scope, depth+1, false, onTrigger)
	})
}

func (p *passContext) stackAlignment(el ui.Element, comp proto.Component) {
	if justify, _ := comp.Props["justify"].(string); justify != "" && justify != "stretch" {
		el.Justify(mapAlign(justify))
	}
	if align, _ := comp.Props["align"].(string); align != "" {
		el.AlignItems(mapAlign(align))
	} else {
		el.AlignItems(ui.Stretch)
	}
}

func (p *passContext) renderStack(c *ui.Context, comp proto.Component, scope string, depth int, horizontal, inRow bool, onTrigger func()) {
	list, ok := proto.ParseChildList(comp.Props["children"])
	if !ok {
		return
	}
	t := c.Theme()
	var container ui.Element
	if horizontal {
		container = ui.Row(c.Key(p.key(comp.ID, scope, "row"))).Gap(t.Space(2))
	} else {
		gap := p.design.sectionGap
		if depth > 1 {
			gap = p.design.itemGap
		}
		if p.isTextGroup(list) {
			gap = p.design.tightGap
		}
		container = ui.Column(c.Key(p.key(comp.ID, scope, "col"))).Gap(gap)
	}
	container.MinWidth(0)
	if !inRow {
		container.FillWidth()
	}
	p.stackAlignment(container, comp)
	p.applyWeight(container, comp)
	p.applyAccessibility(container, comp, scope)
	container.Children(func() {
		if horizontal && (!inRow || len(list.Static) > 1) {
			p.renderRowChildren(c, container, comp, list, scope, depth+1, onTrigger)
		} else {
			p.renderChildList(c, list, scope, depth+1, "", horizontal, onTrigger)
		}
	})
}

// A title and its supporting text should read as a group. Inputs, sections
// and groups need more space between them than lines in the same group.
func (p *passContext) isTextGroup(list proto.ChildList) bool {
	if len(list.Static) == 0 {
		return false
	}
	for _, id := range list.Static {
		switch p.surf.Components[id].Component {
		case "Text", "Icon", "Badge", "Row":
		default:
			return false
		}
	}
	return true
}

func fluidItem(kind string) bool {
	if proto.IsScene(kind) {
		return true
	}
	switch kind {
	case "Card", "Column", "TextField", "ChoicePicker", "Slider", "DateTimeInput", "Grid", "Metric", "List", "Table", "Chart", "Tabs", "Progress", "Meter", "CodeBlock", "DiffView", "Collapsible":
		return true
	}
	return false
}

// Rows remain flex rows. Explicit weights divide the available space;
// minItemWidth sets the wrapping basis in rem. Use Grid for equal columns.
func (p *passContext) renderRowChildren(c *ui.Context, row ui.Element, parent proto.Component, list proto.ChildList, scope string, depth int, onTrigger func()) {
	t := c.Theme()
	wrap, explicit := parent.Props["wrap"].(bool)
	if !explicit {
		wrap = true
	}
	if wrap {
		row.Wrap().GapY(p.design.itemGap)
	}
	minimum, hasMinimum := p.surf.ResolveNumber(parent.Props["minItemWidth"], scope)
	for id, childScope := range p.instances(list, scope) {
		item := p.surf.Components[id]
		var weight float32
		if item.Weight != nil && *item.Weight > 0 {
			weight = float32(min(*item.Weight, 1024))
		}
		if wideImage(item) && weight == 0 && len(list.Static) > 1 {
			ui.Column(c.Key(p.key(id, childScope, "media"))).WidthPercent(34).MaxWidth(t.Rem(14)).MinWidth(0).Shrink(1).Children(func() {
				p.renderComponent(c, id, childScope, depth, false, onTrigger)
			})
			continue
		}
		fluid := fluidItem(item.Component) || wideImage(item)
		if !fluid && weight == 0 && parent.Props["justify"] != "stretch" {
			p.renderComponent(c, id, childScope, depth, true, onTrigger)
			continue
		}
		if weight == 0 {
			weight = 1
		}
		var basis float32
		if wrap {
			if hasMinimum {
				basis = t.Rem(float32(max(0, min(48, minimum))))
			} else if fluid {
				basis = t.Rem(8)
			}
		}
		ui.Column(c.Key(p.key(id, childScope, "slot"))).Grow(weight).Basis(basis).MinWidth(0).MaxWidthPercent(100).Children(func() {
			p.renderComponent(c, id, childScope, depth, false, onTrigger)
		})
	}
}

func (p *passContext) renderList(c *ui.Context, comp proto.Component, scope string, depth int) {
	list, ok := proto.ParseChildList(comp.Props["children"])
	if !ok {
		return
	}
	t := c.Theme()
	horizontal := comp.Props["direction"] == "horizontal"
	var el ui.Element
	if horizontal {
		el = ui.ScrollHorizontal(c.Key(p.key(comp.ID, scope, "hlist")))
	} else {
		el = ui.Column(c.Key(p.key(comp.ID, scope, "vlist")))
	}
	el.FillWidth().MinWidth(0).Gap(t.Space(3)).AlignItems(ui.Stretch)
	if align, _ := comp.Props["align"].(string); align != "" {
		el.AlignItems(mapAlign(align))
	}
	p.applyWeight(el, comp)
	p.applyAccessibility(el, comp, scope)
	el.Children(func() {
		if !horizontal {
			style, _ := comp.Props["listStyle"].(string)
			p.renderChildList(c, list, scope, depth+1, style, false, nil)
			return
		}
		// A scrolling axis has no useful percentage basis. Give the item a
		// finite viewport, leaving the next item visible as a scroll cue.
		width := min(t.Rem(18), p.width*.77)
		for id, childScope := range p.instances(list, scope) {
			item := p.surf.Components[id]
			if fluidItem(item.Component) || item.Component == "Row" || item.Component == "Image" && item.Props["variant"] != "avatar" && item.Props["variant"] != "icon" && item.Props["variant"] != "smallFeature" {
				ui.Column(c.Key(p.key(id, childScope, "tile"))).Width(width).Shrink(0).Children(func() {
					p.renderComponent(c, id, childScope, depth+1, false, nil)
				})
			} else {
				p.renderComponent(c, id, childScope, depth+1, true, nil)
			}
		}
	})
}

func wideImage(comp proto.Component) bool {
	if comp.Component != "Image" {
		return false
	}
	switch comp.Props["variant"] {
	case "icon", "avatar", "smallFeature":
		return false
	}
	return true
}

func equalMetrics(s *proto.Surface, ids []string) bool {
	var weight float64
	for i, id := range ids {
		c := s.Components[id]
		if c.Component != "Metric" {
			return false
		}
		w := 1.0
		if c.Weight != nil && *c.Weight > 0 {
			w = *c.Weight
		}
		if i > 0 && w != weight {
			return false
		}
		weight = w
	}
	return len(ids) > 0
}

func (p *passContext) renderGrid(c *ui.Context, comp proto.Component, scope string, depth int) {
	list, ok := proto.ParseChildList(comp.Props["children"])
	if !ok {
		return
	}
	limit, ok := p.surf.ResolveNumber(comp.Props["columns"], scope)
	if !ok {
		limit = 3
	}
	metrics := equalMetrics(p.surf, list.Static)
	if list.Template != nil {
		metrics = p.surf.Components[list.Template.ComponentID].Component == "Metric"
	}
	minWidth, ok := p.surf.ResolveNumber(comp.Props["minItemWidth"], scope)
	if !ok {
		minWidth = 12
		if metrics {
			minWidth = 8
		}
	}
	p.componentGrid(c, comp, list, scope, depth, int(max(1, min(limit, 6))), float32(max(6, min(minWidth, 48))), metrics, nil)
}

func (p *passContext) componentGrid(c *ui.Context, comp proto.Component, list proto.ChildList, scope string, depth, limit int, minRem float32, metrics bool, onTrigger func()) {
	count := 0
	for range p.surf.Children(list, scope) {
		count++
	}
	gap := p.design.itemGap
	grid := ui.Grid(c.Key(p.key(comp.ID, scope, "grid"))).FillWidth().MinWidth(0).Gap(gap)
	columns := gridColumns(availableWidth(c, grid), gap, c.Theme().Rem(minRem), count, limit)
	grid.Columns(columns)
	p.applyWeight(grid, comp)
	p.applyAccessibility(grid, comp, scope)
	lead := metrics && columns == 2 && count%2 == 1
	grid.Children(func() {
		for id, childScope := range p.instances(list, scope) {
			if lead {
				lead = false
				ui.Column(c.Key(p.key(id, childScope, "leading-metric"))).ColumnSpan(-1).Children(func() {
					p.renderComponent(c, id, childScope, depth+1, false, onTrigger)
				})
				continue
			}
			p.renderComponent(c, id, childScope, depth+1, false, onTrigger)
		}
	})
}

// LayoutBounds is from the preceding frame. Measure inside the chat column,
// not across the window (which can include a sidebar and a detail pane).
func availableWidth(c *ui.Context, el ui.Element) float32 {
	window, _ := c.Size()
	if width := el.LayoutBounds().W; width > 0 {
		return width
	}
	return window
}

// A component ID identifies a definition, not necessarily one sibling.
// Repeated icons and dividers need separate MyGo keys. Template instances
// already have a unique pointer scope. Do not change that scope for events.
func (p *passContext) instances(list proto.ChildList, scope string) iter.Seq2[string, string] {
	if len(list.Static) < 2 {
		return p.surf.Children(list, scope)
	}
	return func(yield func(string, string) bool) {
		previous := p.occurrence
		counts := make(map[string]int)
		for _, id := range list.Static {
			p.occurrence = counts[id]
			counts[id]++
			if !yield(id, scope) {
				break
			}
		}
		p.occurrence = previous
	}
}

func (p *passContext) renderChildList(c *ui.Context, list proto.ChildList, scope string, depth int, listStyle string, inRow bool, onTrigger func()) {
	t := c.Theme()
	i := 0
	for childID, childScope := range p.instances(list, scope) {
		i++
		if listStyle == "ordered" || listStyle == "unordered" {
			marker := "•"
			if listStyle == "ordered" {
				marker = fmt.Sprintf("%d.", i)
			}
			ui.Row(c.Key(p.key(childID, childScope, "li"))).FillWidth().Gap(t.Space(1.5)).AlignItems(ui.Start).Children(func() {
				ui.Text(c, marker).TextColor(t.TextMuted)
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					p.renderComponent(c, childID, childScope, depth, false, onTrigger)
				})
			})
		} else {
			p.renderComponent(c, childID, childScope, depth, inRow, onTrigger)
		}
	}
}
