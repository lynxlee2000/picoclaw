package a2ui

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

func (p *passContext) renderBarChart(
	c *ui.Context,
	comp proto.Component,
	scope, title string,
	labels []string,
	series []resolvedSeries,
	unit string,
	stacked, showLegend bool,
) {
	t := c.Theme()
	band := chart.NewBand(labels...).Padding(0.28, 0.14)
	spec := prepareCartesian(band, labels, series, unit, stacked, true)
	sel := p.chartSelectionPtr(comp, scope)

	plotLabel := title
	if plotLabel == "" {
		plotLabel = "Bar chart"
	}

	chart.Plot(c.Key(p.key(comp.ID, scope, "bar-plot")), chart.Axes{
		Left:   spec.ticks,
		Bottom: p.axisLabels(c, band.Ticks()),
		Label: func(_ chart.Side, tick chart.Tick) {
			ui.Text(c, tick.Label).NoWrap().FontSize(t.Rem(0.78)).TextColor(t.TextMuted)
		},
	}, func(area ui.Element) {
		area.Draw(func(painter *ui.Painter, r ui.Rect) {
			for _, tick := range spec.ticks {
				painter.Line(r.X, chart.Y(r, tick.At), r.X+r.W, chart.Y(r, tick.At), 1, t.Border)
			}
		})
		if spec.stackedSegs != nil {
			for si, segs := range spec.stackedSegs {
				for i, seg := range segs {
					b := band.Band(i)
					chart.Rect(c, b, spec.yScale.Span(seg.Lo, seg.Hi)).
						Radius(t.Rem(0.2)).
						Background(series[si].color).
						Tooltip(fmt.Sprintf("%s · %s: %s", labels[i], series[si].name, formatChartValue(seg.Hi-seg.Lo, unit)))
				}
			}
		} else {
			sCount := float32(len(series))
			for si, s := range series {
				for i := 0; i < spec.n && i < len(s.values); i++ {
					b := band.Band(i)
					if len(series) > 1 {
						subW := (b.Hi - b.Lo) / sCount
						loX := b.Lo + float32(si)*subW
						b.Lo, b.Hi = loX, loX+subW*0.88
					}
					v := s.values[i]
					chart.Rect(c, b, spec.yScale.Span(0, v)).
						Radius(t.Rem(0.25)).
						Background(s.color).
						Tooltip(fmt.Sprintf("%s · %s: %s", labels[i], s.name, formatChartValue(v, unit)))
				}
			}
		}
		renderCartesianSelection(c, area, sel, spec, 0.45)
	}).Label(plotLabel).FillWidth().Height(t.Rem(13)).Gap(t.Space(1.5))

	if showLegend {
		p.renderChartLegend(c, series)
	}
}
