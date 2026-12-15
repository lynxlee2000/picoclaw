package a2ui

import (
	"fmt"
	"math"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

func (p *passContext) renderPieChart(
	c *ui.Context,
	comp proto.Component,
	scope, title string,
	labels []string,
	values []float64,
	unit string,
	donut, showLegend bool,
) {
	t := c.Theme()
	palette := chartPalette(t)
	slicesData := chart.Pie(values, 0.03)
	total := 0.0
	for _, v := range values {
		if v > 0 {
			total += v
		}
	}
	ringSize := t.Rem(9.5)
	pad := t.Space(1)
	labelName := title
	if labelName == "" {
		if donut {
			labelName = "Donut chart"
		} else {
			labelName = "Pie chart"
		}
	}

	ui.Row(c.Key(p.key(comp.ID, scope, "pie-row"))).FillWidth().Wrap().Gap(t.Space(4)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		ring := ui.Box(c.Key(p.key(comp.ID, scope, "pie-box"))).Size(ringSize, ringSize).Label(labelName)
		half := ringSize / 2
		outerBase := half - pad
		inner := float32(0)
		if donut {
			inner = outerBase * 0.66
			label := formatChartValue(total, unit)
			if len([]rune(label)) <= 7 {
				ring.Center().Children(func() {
					ui.Text(c, label).FontSize(t.Rem(1.22)).FontWeight(650).FontFeatures("tnum").SingleLine()
				})
			}
		}
		hover := -1
		if px, py, over := ring.PointerPosition(); over {
			if i, ok := chart.SliceAt(slicesData, px-half, py-half, inner, half); ok {
				hover = i
			}
		}
		ring.Draw(func(painter *ui.Painter, r ui.Rect) {
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			for i, s := range slicesData {
				outer := outerBase
				if i == hover {
					outer = half
				}
				painter.FillPath(chart.Sector(cx, cy, inner, outer, s), palette[i%len(palette)])
			}
		})

		if showLegend {
			ui.Column(c).Grow(1).MinWidth(t.Rem(10)).Gap(t.Space(1.25)).Children(func() {
				for i, v := range values {
					lbl := ""
					if i < len(labels) {
						lbl = labels[i]
					}
					pct := 0.0
					if total > 0 && v > 0 {
						pct = (v / total) * 100
					}
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
						ui.Row(c).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Size(t.Rem(0.65), t.Rem(0.65)).Radius(t.Rem(0.2)).Background(palette[i%len(palette)])
							ui.Text(c, lbl).FontSize(t.Rem(0.9))
						})
						share := strconv.FormatFloat(math.Round(pct*10)/10, 'f', -1, 64)
						valDisplay := fmt.Sprintf("%s (%s%%)", formatChartValue(v, unit), share)
						if unit == "%" && math.Abs(v-pct) < 0.5 {
							valDisplay = formatChartValue(v, unit)
						}
						ui.Text(c, valDisplay).
							FontSize(t.Rem(0.85)).
							TextColor(t.TextMuted)
					})
				}
			})
		}
	})
}
