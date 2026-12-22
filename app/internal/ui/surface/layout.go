package surface

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/locales"
)

func (r renderer) renderAll(c *ui.Context, nodes []*node) {
	for _, n := range nodes {
		r.render(c, n)
	}
}
func (r renderer) render(c *ui.Context, n *node) {
	if n == r.heading && n.Type == "Text" {
		r.heading = nil
		ui.Row(c.Key("surface-header")).FillWidth().AlignItems(ui.Center).Gap(r.t.Space(2)).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() { r.render(c, n) })
			r.expand(c)
		})
		return
	}
	t, w := r.t, n.w

	box := ui.Column(c.Key(n.key)).MinWidth(0).Gap(t.Space(1.5))
	if label := str(resolve(n.scope, n.Accessibility["label"])); label != "" {
		box.Label(label)
	}
	if n.Weight > 0 {
		box.Grow(float32(min(n.Weight, 1024)))
	}
	if a := box.LayoutBounds().W; a > 0 {
		r.width = a
	}
	style := ""
	switch n.Type {
	case "Chart", "Sparkline", "Table", "Comparison", "Timeline", "Tree", "MediaList", "KeyValue", "Code", "Diff", "Gauge", "Split", "Graphic", "SVG", "Mermaid", "Html":
		style = "card"
	case "Metric", "Callout":
		style = "tinted"
	case "Overlay", "Hero":
		style = "hero"
	}
	if style != "" {
		r.surface(box, style)
		padding := t.Space(2.5)
		if style == "card" && r.width >= t.Rem(36) {
			padding = t.Space(4)
		}
		box.Padding(padding)
		r.width -= 2 * padding
	}
	gap := r.space(n.s("gap"))
	box.Children(func() {
		children := func() { r.renderAll(c, n.children) }
		switch n.Type {
		case "Chart", "Sparkline", "Table", "Comparison", "Timeline", "Tree", "MediaList", "KeyValue", "Diff", "Graphic", "Mermaid", "Html", "SVG", "Split":
			title := n.s("title")
			if title == "" {
				title = n.s("label")
			}
			if title != "" {
				ui.Text(c, title).FontWeight(620).TextColor(t.Text).PaddingBottom(t.Space(1))
			}
		}
		switch n.Type {
		case "Card":
			r.surface(box, "card")
			box.Padding(t.Space(3))
			children()
		case "Icon":
			basicIcon(c, n.p["name"], t.Text, w)
		case "SVG":
			if source := n.s("source"); w.last != source {
				w.last = source
				w.svg, _ = ui.ParseSVG([]byte(source))
			}
			if w.svg != nil {
				ui.Image(c, w.svg).FillWidth().Height(float32(min(900, max(24, num(n.p["height"], float64(t.Rem(7))))))).Fit(ui.Contain)
			} else {
				ui.Text(c, locales.In(c.Locale()).StageError()).Role(ui.RoleAlert)
			}
		case "Html", "McpApp", "Mermaid":
			if r.o.ReadOnly || r.o.Web == nil && n.Type != "McpApp" {
				ui.Text(c, n.Type+" · "+locales.In(c.Locale()).StageSource()).TextColor(t.TextMuted)
				ui.Text(c, n.s("source")).Font("monospace").Selectable()
			} else if r.o.Web != nil {
				r.o.Web.RenderWeb(c, r.o.Item, n.p, r.o.InStage, func(path string, v any) { r.s.write(path, v) })
			} else {
				ui.Text(c, locales.In(c.Locale()).StageError()).Role(ui.RoleAlert)
			}
		case "Sparkline":
			r.chart(c, props{"kind": "sparkline", "data": n.p["data"]}, w)
		case "List", "Row", "Column":
			e := box.Gap(gap)
			if n.Type == "Row" || n.Type == "List" && n.s("direction") == "horizontal" {
				e.Row().AlignItems(ui.Center)
				if r.width < t.Rem(30) {
					e.Wrap()
				}
			}
			if n.s("align") != "" {
				e.AlignItems(align(n.s("align")))
			}
			e.Justify(align(n.s("justify")))
			children()
		case "Grid":
			cols := max(1, min(6, int(num(n.p["cols"], num(n.p["columns"], 3))), int((r.width+gap)/(t.Rem(float32(max(1, num(n.p["minWidth"], 9))))+gap))))
			box.Grid().Columns(cols).Gap(gap)
			children()
		case "Overlay":
			box.Clip().Gap(gap)
			if h := num(n.p["height"], 0); h > 0 {
				box.MinHeight(float32(min(h, 900)))
			}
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
			box.Justify(ui.End)
			children()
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
			// TrackScroll reports the previous frame. Compute the extent from
			// the fixed child widths so arrows work as soon as the tab opens.
			extent := max(0, float32(len(n.children))*(width+gap)-gap-r.width)
			if hint := n.s("hint"); hint != "" || extent > 0 {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					if hint != "" {
						ui.Text(c, hint).Grow(1).MinWidth(0).TextColor(t.TextMuted).FontSize(t.Rem(.84))
					}
					step := max(1, width+gap)
					if extent > 0 && yes(n.p["arrows"]) && ui.Button(c, "‹").MinWidth(44).MinHeight(44).Disabled(w.scroll.X <= 0).Clicked() {
						w.scroll.ScrollTo(w.scroll.X-step, 0, ui.Snappy)
					}
					page := min(len(n.children), 1+int((w.scroll.X+step/2)/step))
					pages := len(n.children)
					if yes(n.p["arrows"]) {
						pages = min(pages, 1+int(math.Ceil(float64(extent/step))))
						if w.scroll.X >= extent-0.5 {
							page = pages
						}
					}
					if len(n.children) > 0 {
						ui.Text(c, fmt.Sprintf("%d / %d", page, pages)).TextColor(t.TextMuted)
					}
					if extent <= 0 {
						return
					}
					if yes(n.p["arrows"]) {
						if ui.Button(c, "›").MinWidth(44).MinHeight(44).Disabled(w.scroll.X >= extent-0.5).Clicked() {
							w.scroll.ScrollTo(w.scroll.X+step, 0, ui.Snappy)
						}
					} else {
						drawIcon(c, "arrow-right", t.TextMuted)
					}
				})
			}
		case "Tabs":
			names := list(n.p["tabs"])
			var labels []string
			for j := range n.children {
				v := fmt.Sprint(j + 1)
				if j < len(names) {
					v = optionLabel(names[j])
				}
				labels = append(labels, v)
			}
			if len(labels) > 0 {
				r.tabs(c, &w.index, labels)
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
				trigger := n.s("triggerLabel")
				if trigger == "" {
					trigger = n.s("title")
					if trigger == "" {
						trigger = locales.In(c.Locale()).StagePreview()
					}
				}
				button := ui.PrimaryButton(c, trigger).MinHeight(44)
				if t.Dark {
					button.Background(t.Accent.Mix(t.Background, .5)).TextColor(t.Text)
				}
				if button.Clicked() {
					w.open = true
				}
				ui.Modal(c, &w.open, func() {
					ui.Row(c).FillWidth().Children(func() {
						title := n.s("title")
						if title == "" {
							title = trigger
						}
						ui.Text(c, title).Grow(1).Bold()
						if ui.Button(c, "×").MinWidth(44).MinHeight(44).Label(locales.In(c.Locale()).ChatPreviewClose()).Clicked() {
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
			if n.s("axis") == "vertical" {
				ui.Box(c).Width(1).MinHeight(t.Space(4)).Background(t.Border)
			} else {
				ui.Divider(c)
			}
		case "Button", "TextField", "Switch", "CheckBox", "ChoicePicker", "Slider", "Stepper", "DateTimeInput":
			r.input(c, n)
		case "RangeSlider", "Combobox", "TokenField", "Calendar", "NumberInput", "Rating", "ColorPicker", "ToggleGroup":
			r.form(c, n)
		default:
			r.display(c, n)
		}
		if w.dirty {
			if msg := n.problem(); msg != "" {
				ui.Text(c, msg).TextColor(t.Danger).Role(ui.RoleAlert)
			}
		}
	})
}

// Keep a single keyboard tab stop and the native arrow-key navigation even
// when labels require several rows. Measure translated labels before wrapping.
func (r renderer) tabs(c *ui.Context, index *int, labels []string) {
	t := r.t
	widest := t.Rem(5)
	for _, label := range labels {
		w, _ := c.MeasureText(0, ui.Span{Text: label, Size: t.Rem(1), Weight: 600})
		widest = max(widest, w+t.Space(5))
	}
	cols := max(1, min(len(labels), int(r.width/(widest+t.Space(1)))))
	if cols == len(labels) && r.width >= t.Rem(32) {
		ui.Tabs(c, index, labels...)
		return
	}
	rows := (len(labels) + cols - 1) / cols
	cols = (len(labels) + rows - 1) / rows
	tabs := ui.TabsBase(c, index, len(labels))
	tabs.List.Grid().Columns(cols).Gap(t.Space(1)).FillWidth().Children(func() {
		for i, label := range labels {
			tab := tabs.Tab(i).Label(label).MinWidth(0).MinHeight(44).Padding(6, 4).Radius(t.Radius).Center()
			fg := t.Text
			if *index == i {
				tab.Background(t.Accent)
				fg = t.AccentText
				if t.Dark {
					tab.Background(t.Accent.Mix(t.Background, .5))
					fg = t.Text
				}
			} else if tab.Hovered() {
				tab.Background(t.SurfaceHover)
			} else {
				tab.Background(t.Surface).Border(1, t.Border)
			}
			tab.Children(func() { ui.Text(c, label).TextColor(fg).FontWeight(560).MinWidth(0) })
		}
	})
}
