package genui

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func (r renderer) display(c *ui.Context, n *node) {
	t, a := r.t, r.accent
	tone := r.color(n.s("tone"))
	switch n.Type {
	case "Hero":
		r.hero(c, n)
	case "Gauge":
		r.gauge(c, n)
	case "Comparison":
		r.comparison(c, n)
	case "MediaList":
		r.mediaList(c, n)
	case "KeyValue":
		r.keyValue(c, n)
	case "Text":
		if yes(n.p["markdown"]) {
			o := r.o.Markdown
			if o == nil {
				o = &markdown.Options{OnLink: func(url string) { r.open(c, url) }}
			}
			markdown.View(c, n.s("text"), o)
			return
		}
		e := ui.Text(c, n.s("text")).MinWidth(0).Selectable().TextColor(t.Text)
		if n.s("tone") != "" {
			e.TextColor(tone)
		}
		switch n.s("role") {
		case "display":
			e.FontSize(min(t.Rem(3.3), max(t.Rem(2), r.width*.12))).FontWeight(720)
		case "title":
			e.FontSize(t.Rem(1.5)).FontWeight(670)
		case "heading":
			e.FontSize(t.Rem(1.17)).FontWeight(620)
		case "caption":
			e.FontSize(t.Rem(.86))
			if n.s("tone") == "" {
				e.TextColor(t.TextMuted)
			}
		case "mono":
			e.Font("monospace")
		}
		if yes(n.p["tabular"]) {
			e.FontFeatures("tnum").ContentTransition(ui.ContentTransition{Numeric: true})
		}
	case "Badge":
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() { drawIcon(c, n.s("icon"), tone); r.badge(c, n.label("text"), n.s("style"), tone) })
	case "Metric":
		ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
			drawIcon(c, n.s("icon"), tone)
			if x := n.label("label"); x != "" {
				ui.Text(c, x).FontSize(t.Rem(.88)).TextColor(t.TextMuted)
			}
		})
		x := n.s("value")
		size := t.Rem(1.95)
		if w, _ := c.MeasureText(0, ui.Span{Text: x + n.s("unit"), Size: size}); w > r.width {
			size = max(t.Rem(1.05), size*r.width/w)
		}
		ui.Row(c).AlignItems(ui.Center).Wrap().Gap(4).Children(func() {
			ui.Text(c, x).FontSize(size).FontWeight(680).FontFeatures("tnum").ContentTransition(ui.ContentTransition{Numeric: true})
			if u := n.s("unit"); u != "" {
				ui.Text(c, u).TextColor(t.TextMuted)
			}
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			if d := n.s("delta"); d != "" {
				color := t.Success
				if strings.HasPrefix(d, "-") || strings.HasPrefix(d, "−") {
					color = t.Danger
				}
				r.badge(c, d, "", color)
			}
			if pts := list(n.p["sparkline"]); len(pts) > 1 {
				ui.Column(c).Grow(1).MinWidth(0).Children(func() { r.chart(c, props{"kind": "sparkline", "data": pts}, n.w) })
			}
		})
	case "Callout":
		ui.Row(c).Gap(10).AlignItems(ui.Stretch).Children(func() {
			ui.Box(c).Width(3).Background(tone).Radius(2)
			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					drawIcon(c, n.s("icon"), tone)
					if h := n.label("title"); h != "" {
						ui.Text(c, h).Bold().TextColor(tone)
					}
				})
				if x := n.s("text"); x != "" {
					ui.Text(c, x).Selectable()
				}
			})
		})
	case "Timeline":
		items := list(n.p["items"])
		for j, item := range items {
			m := obj(item)
			mark := fmt.Sprint(j + 1)
			color := a
			switch m["status"] {
			case "done", "complete":
				mark = "✓"
				color = t.Success
			case "pending":
				color = t.TextMuted
			case "failed":
				mark = "!"
				color = t.Danger
			}
			ui.Row(c.Key(j)).AlignItems(ui.Stretch).Gap(10).Children(func() {
				ui.Column(c).AlignItems(ui.Center).Gap(3).Children(func() {
					r.badge(c, mark, "solid", color)
					if j < len(items)-1 {
						ui.Box(c).Width(2).MinHeight(14).Grow(1).Background(a.Alpha(.3))
					}
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).PaddingBottom(10).Children(func() {
					ui.Row(c).Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
						if x := str(m["time"]); x != "" {
							ui.Text(c, x).FontFeatures("tnum").TextColor(color)
						}
						if x := str(m["badge"]); x != "" {
							r.badge(c, x, "", color)
						}
					})
					ui.Text(c, str(m["title"])).Bold()
					for _, k := range []string{"subtitle", "detail", "meta"} {
						if x := str(m[k]); x != "" {
							e := ui.Text(c, x).Selectable()
							if k != "detail" {
								e.TextColor(t.TextMuted).FontSize(t.Rem(.9))
							}
						}
					}
					if img := r.source(c, str(m["image"])); img != nil {
						ui.Image(c, img).FillWidth().Height(t.Rem(7)).Radius(t.Radius).Fit(ui.Cover)
					}
				})
			})
		}
	case "Progress", "Meter":
		r.progress(c, n.p)
	case "Chart":
		r.chart(c, n.p, n.w)
	case "Table":
		r.table(c, n)
	case "Graphic", "Image", "Media":
		r.asset(c, n)
	case "Code", "Diff":
		r.code(c, n)
	}
}
func (r renderer) progress(c *ui.Context, p props) {
	t := r.t
	v, lo, hi := num(p["value"], 0), num(p["min"], 0), num(p["max"], 100)
	if hi <= lo {
		hi = lo + 1
	}
	fraction := min(1, max(0, (v-lo)/(hi-lo)))
	a := r.accent
	for _, x := range list(p["thresholds"]) {
		m := obj(x)
		if v >= num(m["value"], num(m["min"], 0)) {
			a = r.color(cmp.Or(str(m["tone"]), str(m["accent"])))
		}
	}
	ui.Row(c).FillWidth().Children(func() {
		ui.Text(c, str(p["label"])).Grow(1)
		value := str(p["value"])
		if yes(p["percent"]) {
			value = fmt.Sprintf("%.0f%%", 100*fraction)
		}
		ui.Text(c, value).FontFeatures("tnum").Bold()
	})
	track := ui.Row(c).FillWidth().Height(t.Space(2)).Radius(9).Background(a.Alpha(.14)).Clip()
	width := track.AnimateTo("width", float32(fraction)*100, ui.Smooth)
	track.Children(func() { ui.Box(c).WidthPercent(width).FillHeight().Radius(9).Gradient(a, a.Mix(t.Text, .14), 90) })
}
