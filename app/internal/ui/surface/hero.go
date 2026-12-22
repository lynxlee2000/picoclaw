package surface

import (
	"cmp"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/locales"
)

func (r renderer) hero(c *ui.Context, n *node) {
	t := r.t
	ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
			ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
				drawIcon(c, n.s("icon"), r.accent)
				if x := n.label("eyebrow"); x != "" {
					ui.Text(c, x).TextColor(r.accent).FontSize(t.Rem(.85)).Bold()
				}
				if x := n.s("badge"); x != "" {
					r.badge(c, x, "solid", r.accent)
				}
			})
			ui.Text(c, cmp.Or(n.s("title"), n.s("label"), n.s("text"))).FontSize(t.Rem(1.45)).FontWeight(670).TextColor(t.Text)
			if x := n.s("value"); x != "" {
				ui.Text(c, x).FontSize(min(t.Rem(3), max(t.Rem(1.6), r.width*.095))).FontWeight(720).FontFeatures("tnum").ContentTransition(ui.ContentTransition{Numeric: true})
			}
			if x := n.s("subtitle"); x != "" {
				ui.Text(c, x).TextColor(t.TextMuted)
			}
		})
		if r.heading == n {
			r.expand(c)
		}
		if len(n.children) > 0 {
			ui.Column(c).WidthPercent(36).MinWidth(0).Children(func() { r.renderAll(c, n.children) })
		}
	})
}

func (r renderer) keyValue(c *ui.Context, n *node) {
	pad := float32(2)
	if n.s("density") == "loose" {
		pad = 9
	}
	for j, x := range list(n.p["items"]) {
		m := obj(x)
		value := str(m["value"])
		tone := r.color(cmp.Or(str(m["tone"]), "default"))
		if j > 0 && yes(n.p["divider"]) {
			ui.Divider(c)
		}
		ui.Row(c.Key(j)).PaddingY(pad).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, cmp.Or(str(m["label"]), str(m["key"]))).Grow(1).MinWidth(0).TextColor(r.t.TextMuted)
			ui.Text(c, value).MaxWidthPercent(50).FontWeight(570).TextColor(tone).Selectable()
			if badge := str(m["badge"]); badge != "" {
				r.badge(c, badge, "", tone)
			}
			if yes(m["copyable"]) {
				b := ui.ButtonBase(c).Size(30, 30).Center().Label(locales.In(c.Locale()).MessageCopy() + " " + value)
				b.Children(func() { icons.Draw(c, "copy", 15, r.t.TextMuted) })
				if b.Clicked() {
					c.WriteClipboard(value)
				}
			}
		})
	}
}

func (r renderer) rowAction(c *ui.Context, n *node, m props) {
	a := obj(m["action"])
	if a == nil {
		a = n.Action
	}
	if a == nil {
		return
	}
	label := cmp.Or(str(m["actionLabel"]), "→")
	if ui.Button(c, label).Disabled(a["event"] != nil && (r.o.Pending || r.o.OnAction == nil)).Clicked() {
		r.act(c, n, a)
	}
}

func (r renderer) comparison(c *ui.Context, n *node) {
	columns := list(n.p["columns"])
	if len(columns) == 0 {
		return
	}
	count := len(columns) + 1
	ui.ScrollHorizontal(c).FillWidth().Children(func() {
		ui.Box(c).Width(max(r.width, float32(count)*92)).Grid().Columns(count).Children(func() {
			cell := func(j int, body func()) {
				e := ui.Column(c).MinWidth(0).Padding(8).Gap(4)
				if j >= 0 && yes(obj(columns[j])["recommended"]) {
					e.Background(r.accent.Alpha(.1))
				}
				e.Children(body)
			}
			cell(-1, func() {})
			for j, x := range columns {
				m := obj(x)
				cell(j, func() {
					if yes(m["recommended"]) {
						r.badge(c, cmp.Or(str(m["badge"]), "★"), "solid", r.accent)
					}
					ui.Text(c, optionLabel(x)).Bold()
					if v := str(m["price"]); v != "" {
						ui.Text(c, v).TextColor(r.accent)
					}
				})
			}
			for _, x := range list(n.p["rows"]) {
				m := obj(x)
				label := str(m["label"])
				values := list(m["values"])
				if a := list(x); len(a) > 0 {
					label, values = str(a[0]), a[1:]
				}
				cell(-1, func() { ui.Text(c, label).TextColor(r.t.TextMuted) })
				for j := range columns {
					cell(j, func() {
						if j < len(values) {
							ui.Text(c, str(values[j]))
						}
					})
				}
			}
			hasActions := n.Action != nil
			for _, x := range columns {
				if obj(x)["action"] != nil {
					hasActions = true
					break
				}
			}
			if hasActions {
				cell(-1, func() {})
				for j, x := range columns {
					cell(j, func() { r.rowAction(c, n, obj(x)) })
				}
			}
		})
	})
}

func (r renderer) gauge(c *ui.Context, n *node) {
	v, lo, hi := num(n.p["value"], 0), num(n.p["min"], 0), num(n.p["max"], 100)
	fraction := float32(0)
	if hi > lo {
		fraction = float32(min(1, max(0, (v-lo)/(hi-lo))))
	}
	color, track := r.accent, r.t.TextMuted.Alpha(.16)
	best := math.Inf(-1)
	for _, x := range list(n.p["thresholds"]) {
		m := obj(x)
		at := num(m["value"], num(m["min"], 0))
		if at <= v && at >= best {
			best = at
			color = r.color(cmp.Or(str(m["tone"]), str(m["color"])))
		}
	}
	ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
		arc := ui.Box(c).FillWidth().Height(82)
		entered := ui.Local(arc, "entered", func() bool { return false })
		if !*entered {
			fraction = 0
			*entered = true
			c.Invalidate()
		}
		fraction = arc.AnimateTo("value", fraction, ui.Smooth)
		arc.Draw(func(p *ui.Painter, b ui.Rect) {
			radius := min(b.W/2, b.H) - 6
			if radius <= 0 {
				return
			}
			x, y := b.X+b.W/2, b.Y+b.H-6
			k := radius * .55228475
			var path ui.Path
			path.MoveTo(x-radius, y)
			path.CubeTo(x-radius, y-k, x-k, y-radius, x, y-radius)
			path.CubeTo(x+k, y-radius, x+radius, y-k, x+radius, y)
			p.StrokePath(path.Cap(ui.RoundCap), 9, track)
			if fraction > 0 {
				p.StrokePath(path.Trim(0, fraction).Cap(ui.RoundCap), 9, color)
			}
		})
		ui.Text(c, n.s("value")+n.s("unit")).FontSize(r.t.Rem(1.4)).Bold().TextColor(color)
		if label := n.s("label"); label != "" {
			ui.Text(c, label).TextColor(r.t.TextMuted)
		}
	})
}

func (r renderer) mediaList(c *ui.Context, n *node) {
	items := list(n.p["items"])
	if len(items) == 0 && n.s("title") != "" {
		items = []any{n.p}
	}
	for j, x := range items {
		m := obj(x)
		var row ui.Element
		if path := n.s("path"); path != "" {
			value := itemValue(m, n.s("itemKey"), j)
			selected := sameSelection(n.value(), value)
			row = ui.ButtonBase(c.Key(j)).Row().Label(str(m["title"])).Selected(selected).Radius(r.t.Radius)
			if selected {
				row.Background(r.accent.Alpha(.14)).TextColor(r.t.Text)
			}
			if row.Clicked() {
				r.set(c, path, value)
			}
		} else {
			row = ui.Row(c.Key(j))
		}
		row.Gap(r.t.Space(2)).PaddingY(r.t.Space(1.25)).AlignItems(ui.Center).Children(func() {
			if img := r.source(c, cmp.Or(str(m["image"]), str(m["url"]))); img != nil {
				ui.Image(c, img).Size(46, 46).Radius(10).Fit(ui.Cover)
			} else if name := str(m["icon"]); name != "" || m["image"] != nil || m["url"] != nil {
				if name == "" {
					name = "image"
				}
				ui.Box(c).Size(40, 40).Radius(12).Center().Background(r.accent.Alpha(.1)).Children(func() {
					if icons.Known(name) {
						icons.Draw(c, name, 21, r.accent)
					} else {
						ui.Text(c, name)
					}
				})
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Text(c, cmp.Or(str(m["title"]), str(m["label"]), str(m["name"]))).Bold()
				if x := str(m["subtitle"]); x != "" {
					ui.Text(c, x).TextColor(r.t.TextMuted)
				}
				if x := str(m["badge"]); x != "" {
					ui.Row(c).Children(func() { r.badge(c, x, "", r.accent) })
				}
			})
			ui.Column(c).MaxWidthPercent(32).AlignItems(ui.End).Children(func() {
				if x := str(m["price"]); x != "" {
					ui.Text(c, x).Bold()
				}
				if x := str(m["meta"]); x != "" {
					ui.Text(c, x).TextColor(r.t.TextMuted)
				}
			})
			r.rowAction(c, n, m)
		})
	}
	r.renderAll(c, n.children)
}
