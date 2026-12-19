package genui

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	model "github.com/sipeed/picoclaw/pkg/genui"
)

func itemValue(m props, key string, i int) any {
	if key != "" && m[key] != nil {
		return m[key]
	}
	return i
}

func sameSelection(a, b any) bool {
	if a == nil || b == nil {
		return false
	}
	// JSON indices are float64 on input and int after a local edit.
	if i, ok := a.(int); ok {
		a = float64(i)
	}
	if i, ok := b.(int); ok {
		b = float64(i)
	}
	switch a.(type) {
	case float64, string, bool:
		return a == b
	}
	return false
}

func (r renderer) pick(c *ui.Context, n *node, item any, index int, value any) {
	r.set(c, n.s("path"), value)
	scoped := *n
	scoped.scope.Item, scoped.scope.Index = item, index
	r.act(c, &scoped, n.Action)
}

func (r renderer) split(c *ui.Context, n *node) {
	t, w := r.t, n.w
	vertical := n.s("dir") == "col"
	limits := ui.SplitLimits{FirstMin: float32(num(n.p["minA"], 0)), SecondMin: float32(num(n.p["minB"], 0))}
	minimum := max(t.Rem(3), limits.FirstMin) + max(t.Rem(3), limits.SecondMin) + t.Space(1)
	// Visibility and each can change the number of panes after validation.
	if len(n.children) != 2 || !vertical && r.width < max(t.Rem(32), minimum) {
		r.renderAll(c, n.children)
		return
	}
	if w.percent == 0 {
		w.percent = float32(100 * max(.15, min(.85, num(n.p["ratio"], .35))))
	}
	height := float32(num(n.p["height"], 20))
	if height < 40 {
		height = t.Rem(height)
	}
	split := ui.SplitPercent
	if vertical {
		split = ui.SplitVerticalPercent
		height = max(height, minimum)
	}
	pane := func(ch *node, idx int) func() {
		sub := r
		if !vertical && r.width > 0 {
			share := w.percent / 100
			if idx == 1 {
				share = 1 - share
			}
			sub.width = max(t.Rem(6), r.width*share-t.Space(3))
		}
		return func() {
			sc := ui.Scroll(c).Fill().MinWidth(0)
			if vertical {
				if idx == 0 {
					sc.PaddingBottom(t.Space(2))
				} else {
					sc.PaddingTop(t.Space(2))
				}
			} else if idx == 0 {
				sc.PaddingRight(t.Space(2))
			} else {
				sc.PaddingLeft(t.Space(3))
			}
			sc.Children(func() { sub.render(c, ch) })
		}
	}
	split(c, &w.percent, pane(n.children[0], 0), pane(n.children[1], 1)).SplitLimits(limits).FillWidth().Height(height)
}

func (r renderer) tree(c *ui.Context, n *node) {
	w, t := n.w, r.t
	if w.expanded == nil {
		w.expanded = map[string]*bool{}
	}
	if yes(n.p["searchable"]) {
		ui.SearchField(c, &w.search).FillWidth()
	}
	query := strings.ToLower(strings.TrimSpace(w.search))
	selected := w.text
	if n.s("path") != "" {
		selected = str(n.value())
	}
	items := list(n.p["items"])
	matches := map[string]bool{}
	budget := model.MaxCardNodes
	var filter func([]any, int) bool
	filter = func(items []any, depth int) bool {
		if depth > model.MaxCardDepth/2 {
			return false
		}
		found := false
		for _, raw := range items {
			if budget <= 0 {
				break
			}
			budget--
			m := obj(raw)
			if filter(list(m["children"]), depth+1) || strings.Contains(strings.ToLower(str(m["label"])+" "+str(m["subtitle"])+" "+str(m["badge"])), query) {
				matches[str(m["id"])] = true
				found = true
			}
		}
		return found
	}
	if query != "" {
		filter(items, 1)
	}
	budget = model.MaxCardNodes
	var show func([]any, int)
	show = func(items []any, depth int) {
		if depth > model.MaxCardDepth/2 {
			return
		}
		for i, raw := range items {
			if budget <= 0 {
				break
			}
			budget--
			m := obj(raw)
			id := str(m["id"])
			if id == "" || query != "" && !matches[id] {
				continue
			}
			children := list(m["children"])
			var open *bool
			if len(children) > 0 {
				if query != "" {
					expanded := true
					open = &expanded
				} else {
					if w.expanded[id] == nil {
						expanded := yes(m["open"])
						w.expanded[id] = &expanded
					}
					open = w.expanded[id]
				}
			}
			row := ui.TreeItem(c.Key(id), str(m["label"]), open, func() { show(children, depth+1) }).Selected(id == selected).MinWidth(0).Clip()
			if id == selected {
				row.Background(r.accent.Alpha(.14)).TextColor(t.Text)
			}
			row.Children(func() {
				drawIcon(c, str(m["icon"]), t.TextMuted)
				if sub := str(m["subtitle"]); sub != "" {
					ui.Text(c, sub).MinWidth(0).SingleLine().TextColor(t.TextMuted).FontSize(t.Rem(.85))
				}
				if badge := str(m["badge"]); badge != "" {
					ui.Spacer(c)
					r.badge(c, badge, "", r.accent)
				}
			})
			if row.Clicked() {
				w.text = id
				r.pick(c, n, raw, i, id)
			}
		}
	}
	ui.Tree(c, func() { show(items, 1) }).MinWidth(0)
}

func (n *node) sectionOpen(id any) bool {
	if yes(n.p["multiple"]) {
		return slices.ContainsFunc(list(n.w.active), func(v any) bool { return sameSelection(v, id) })
	}
	return sameSelection(n.w.active, id)
}

func (r renderer) accordion(c *ui.Context, n *node) {
	w := n.w
	path := n.s("path")
	multiple := yes(n.p["multiple"])
	ui.Accordion(c, func() {
		for i, raw := range list(n.p["items"]) {
			m := obj(raw)
			id := itemValue(m, "id", i)
			title := str(m["title"])
			if sub := str(m["subtitle"]); sub != "" {
				title += " · " + sub
			}
			if badge := str(m["badge"]); badge != "" {
				title += "  [" + badge + "]"
			}
			open := n.sectionOpen(id)
			ui.AccordionItem(c.Key(id), title, &open, func() {
				if i < len(n.sections) {
					r.renderAll(c, n.sections[i])
				} else {
					ui.Text(c, str(m["text"]))
				}
			}).OnChange(func() {
				var next any
				if multiple {
					ids := slices.DeleteFunc(slices.Clone(list(w.active)), func(v any) bool { return sameSelection(v, id) })
					if open {
						ids = append(ids, id)
					}
					next = ids
				} else if open {
					next = id
				}
				w.active = next
				r.set(c, path, next)
			})
		}
	})
}

func (r renderer) breadcrumbs(c *ui.Context, n *node) {
	items := list(n.p["items"])
	labels := make([]string, len(items))
	for i, x := range items {
		labels[i] = optionLabel(x)
	}
	label := cmp.Or(str(resolve(n.scope, n.Accessibility["label"])), "Breadcrumb")
	if ui.Breadcrumbs(c, labels, &n.w.index).Label(label).Changed() {
		if i := n.w.index; i >= 0 && i < len(items) {
			r.pick(c, n, items[i], i, itemValue(obj(items[i]), "value", i))
		}
	}
}

func (r renderer) popover(c *ui.Context, n *node) {
	w, t := n.w, r.t
	prev := w.open
	anchor := ui.Button(c, n.label("trigger"))
	if icon := n.s("icon"); icon != "" {
		anchor.Row().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() { drawIcon(c, icon, t.Text) })
	}
	if anchor.Clicked() {
		w.open = !w.open
	}
	ui.Popover(c, anchor, &w.open, func() {
		width, height := c.Size()
		r.width = min(width-t.Space(6), t.Rem(22))
		ui.Scroll(c).Width(r.width).MaxHeight(height * .7).Children(func() {
			ui.Column(c).FillWidth().MinWidth(0).Padding(t.Space(2)).Gap(t.Space(2)).Children(func() { r.renderAll(c, n.children) })
		})
	})
	if prev != w.open {
		r.set(c, n.s("path"), w.open)
	}
}
