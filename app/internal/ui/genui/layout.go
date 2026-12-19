package genui

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

func (r renderer) renderAll(c *ui.Context, nodes []*node) {
	for _, n := range nodes {
		r.render(c, n)
	}
}
func (r renderer) render(c *ui.Context, n *node) {
	t, w := r.t, n.w
	r.accent = r.color(n.s("accent"))
	box := ui.Column(c.Key(n.key)).MinWidth(n.minimum).Gap(t.Space(1.5))
	if label := str(resolve(n.scope, n.Accessibility["label"])); label != "" {
		box.Label(label)
	}
	if n.Weight > 0 {
		box.Grow(float32(min(n.Weight, 1024)))
	}
	if span := int(num(n.p["span"], 1)); span > 1 {
		box.ColumnSpan(min(span, 6))
	}
	if a := box.LayoutBounds().W; a > 0 {
		r.width = a
	}
	style := n.s("surface")
	if style == "" {
		switch n.Type {
		case "Metric", "Callout":
			style = "tinted"
		case "Overlay", "Hero":
			style = "hero"
		}
	}
	if style != "" {
		r.surface(box, style)
	}
	if n.p["padding"] != nil || style != "" && style != "plain" {
		p := r.space(n.s("padding"))
		box.Padding(p)
		r.width -= 2 * p
	}
	gap := r.space(n.s("gap"))
	box.Children(func() {
		children := func() { r.renderAll(c, n.children) }
		switch n.Type {
		case "Stack":
			e := box.Gap(gap)
			if n.s("dir") == "row" {
				e.Row().AlignItems(ui.Center)
				if yes(n.p["wrap"]) {
					e.Wrap()
					if minWidth := num(n.p["minItemWidth"], 0); minWidth > 0 {
						for _, child := range n.children {
							child.minimum = min(max(0, r.width), t.Rem(float32(minWidth)))
						}
					}
				}
			}
			if n.s("align") != "" {
				e.AlignItems(align(n.s("align")))
			}
			e.Justify(align(n.s("justify")))
			children()
		case "Grid":
			cols := max(1, min(6, int(num(n.p["cols"], 3)), int((r.width+gap)/(t.Rem(float32(max(1, num(n.p["minWidth"], 9))))+gap))))
			if cols > 2 && len(n.children)%cols == 1 && len(n.children)%(cols-1) == 0 {
				cols--
			}
			box.Grid().Columns(cols).Gap(gap)
			for _, ch := range n.children {
				if ch.p == nil {
					ch.p = props{}
				}
				ch.p["span"] = min(cols, int(num(ch.p["span"], 1)))
				r.render(c, ch)
			}
		case "Overlay":
			box.Clip().Gap(gap)
			if img := r.source(c, n.s("background")); img != nil {
				ui.Image(c, img).Absolute().ZIndex(-1).Left(0).Top(0).Fill().Fit(ui.Cover)
			}
			if k := n.s("scrim"); k != "" && k != "none" {
				a, b := ui.RGBA(0, 0, 0, 0), t.Surface.Alpha(.96)
				switch k {
				case "dark":
					a, b = ui.Hex("#0a0e16").Alpha(0), ui.Hex("#0a0e16").Alpha(.82)
					light := *t
					light.Text = ui.Hex("#fffcf5")
					light.TextMuted = light.Text.Alpha(.88)
					r.t = &light
					r.accent = light.Text
					box.TextColor(light.Text)
				case "accent":
					a, b = r.accent.Alpha(.06), r.accent.Alpha(.52)
				case "surface":
					a, b = t.Surface.Alpha(0), t.Surface
				case "top":
					a, b = b, a
				}
				ui.Box(c).Absolute().ZIndex(-1).Left(0).Top(0).Fill().Gradient(a, b, 180)
			}
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).Children(func() {
				for _, ch := range n.children {
					switch ch.s("slot") {
					case "topLeft", "top-left", "top":
						r.render(c, ch)
					}
				}
				ui.Spacer(c)
				for _, ch := range n.children {
					switch ch.s("slot") {
					case "topRight", "top-right":
						r.render(c, ch)
					}
				}
			})
			ui.Spacer(c).MinHeight(t.Space(4))
			for _, ch := range n.children {
				switch ch.s("slot") {
				case "topLeft", "top-left", "topRight", "top-right", "top":
				default:
					r.render(c, ch)
				}
			}
		case "ScrollRow":
			width := float32(num(n.p["width"], 14))
			if width <= 0 {
				width = 14
			}
			if width < 40 {
				width = t.Rem(width)
			}
			width = min(max(80, r.width*.91), width)
			ui.ScrollHorizontal(c).TrackScroll(&w.scroll).FillWidth().Children(func() {
				ui.Row(c).Gap(gap).Children(func() {
					for _, ch := range n.children {
						ui.Column(c.Key(ch.key)).Width(width).Children(func() { r.render(c, ch) })
					}
				})
			})
			if hint := n.s("hint"); hint != "" || float32(len(n.children))*(width+gap) > r.width {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					if hint != "" {
						ui.Text(c, hint).Grow(1).MinWidth(0).TextColor(t.TextMuted).FontSize(t.Rem(.84))
					}
					step := max(1, width+gap)
					if yes(n.p["arrows"]) && ui.Button(c, "‹").Disabled(w.scroll.X <= 0).Clicked() {
						w.scroll.ScrollTo(w.scroll.X-step, 0, ui.Snappy)
					}
					page := min(len(n.children), 1+int((w.scroll.X+step/2)/step))
					if len(n.children) > 0 {
						ui.Text(c, fmt.Sprintf("%d / %d", page, len(n.children))).TextColor(t.TextMuted)
					}
					if yes(n.p["arrows"]) {
						if ui.Button(c, "›").Disabled(w.scroll.X >= w.scroll.MaxX).Clicked() {
							w.scroll.ScrollTo(w.scroll.X+step, 0, ui.Snappy)
						}
					} else {
						drawIcon(c, "arrow-right", t.TextMuted)
					}
				})
			}
		case "Tabs":
			names := list(n.p["labels"])
			if names == nil {
				names = list(n.p["tabs"])
			}
			var labels []string
			for j := range n.children {
				v := fmt.Sprint(j + 1)
				if j < len(names) {
					v = optionLabel(names[j])
				}
				labels = append(labels, v)
			}
			if len(labels) > 0 {
				ui.ScrollHorizontal(c).TrackScroll(&w.scroll).FillWidth().Children(func() {
					if ui.Tabs(c, &w.index, labels...).Changed() {
						r.set(c, n.s("path"), w.index)
					}
				})
				r.render(c, n.children[w.index])
			}
		case "Split":
			r.split(c, n)
		case "Tree":
			r.tree(c, n)
		case "Accordion":
			r.accordion(c, n)
		case "Breadcrumbs":
			r.breadcrumbs(c, n)
		case "Popover":
			r.popover(c, n)
		case "Collapsible", "Modal":
			prev := w.open
			if n.Type == "Modal" {
				trigger := n.s("trigger")
				if trigger == "" {
					trigger = n.s("title")
				}
				if ui.Button(c, trigger).Clicked() {
					w.open = true
				}
				ui.Modal(c, &w.open, func() {
					ui.Row(c).FillWidth().Children(func() {
						ui.Text(c, n.s("title")).Grow(1).Bold()
						if ui.Button(c, "×").Clicked() {
							w.open = false
						}
					})
					children()
				})
			} else {
				ui.Collapsible(c, n.s("title"), &w.open, children)
			}
			if prev != w.open {
				r.set(c, n.s("path"), w.open)
			}
		case "Divider":
			if n.s("text") == "" {
				ui.Divider(c)
			} else {
				ui.Row(c).AlignItems(ui.Center).Gap(gap).Children(func() { ui.Divider(c).Grow(1); ui.Text(c, n.s("text")).TextColor(t.TextMuted); ui.Divider(c).Grow(1) })
			}
		case "Button", "TextField", "Switch", "CheckBox", "Choice", "Slider", "Stepper", "DateTime":
			r.input(c, n)
		case "RangeSlider", "Combobox", "TokenField", "Calendar", "NumberInput", "Rating", "ColorPicker", "ToggleGroup":
			r.form(c, n)
		default:
			r.display(c, n)
		}
		if r.s.checked || w.dirty {
			if msg := n.problem(); msg != "" {
				ui.Text(c, msg).TextColor(t.Danger).Role(ui.RoleAlert)
			}
		}
	})
}
