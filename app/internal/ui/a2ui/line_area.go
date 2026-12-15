package a2ui

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

func (p *passContext) renderCartesianLineOrArea(
	c *ui.Context,
	comp proto.Component,
	scope, title string,
	labels []string,
	series []resolvedSeries,
	unit string,
	isArea, stacked bool,
	curveName string,
	showLegend bool,
) {
	t := c.Theme()
	band := chart.NewBand(labels...).Padding(0.1, 0.1)

	curve := chart.CurveMonotone
	switch curveName {
	case "linear":
		curve = chart.CurveLinear
	case "step":
		curve = chart.CurveStepAfter
	}

	spec := prepareCartesian(band, labels, series, unit, isArea && stacked, isArea)
	sel := p.chartSelectionPtr(comp, scope)

	plotLabel := title
	if plotLabel == "" {
		if isArea {
			plotLabel = "Area chart"
		} else {
			plotLabel = "Line chart"
		}
	}

	chart.Plot(c.Key(p.key(comp.ID, scope, "line-plot")), chart.Axes{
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
			if spec.stackedSegs != nil {
				for si, segs := range spec.stackedSegs {
					loYs := make([]float32, spec.n)
					hiYs := make([]float32, spec.n)
					for i, seg := range segs {
						loYs[i] = spec.yScale.At(seg.Lo)
						hiYs[i] = spec.yScale.At(seg.Hi)
					}
					painter.FillPath(chart.Area(r, spec.xs, loYs, hiYs, curve), series[si].color.Alpha(0.22))
					painter.StrokePath(chart.Line(r, spec.xs, hiYs, curve), 2, series[si].color)
				}
				return
			}
			for _, s := range series {
				count := min(spec.n, len(s.values))
				sxs := spec.xs[:count]
				sys := make([]float32, count)
				for i := 0; i < count; i++ {
					sys[i] = spec.yScale.At(s.values[i])
				}
				if isArea {
					painter.FillPath(chart.Area(r, sxs, nil, sys, curve), s.color.Alpha(0.18))
				}
				painter.StrokePath(chart.Line(r, sxs, sys, curve), 2, s.color)
			}
		})
		dotSize := t.Rem(0.45)
		for si, s := range series {
			for i := 0; i < spec.n && i < len(s.values); i++ {
				yVal := s.values[i]
				if spec.stackedSegs != nil {
					yVal = spec.stackedSegs[si][i].Hi
				}
				chart.Point(c, spec.xs[i], spec.yScale.At(yVal), dotSize, dotSize).
					Radius(dotSize / 2).
					Background(s.color).
					Tooltip(fmt.Sprintf("%s · %s: %s", labels[i], s.name, formatChartValue(s.values[i], unit)))
			}
		}
		renderCartesianSelection(c, area, sel, spec, 0.5)
	}).Label(plotLabel).FillWidth().Height(t.Rem(13)).Gap(t.Space(1.5))

	if showLegend {
		p.renderChartLegend(c, series)
	}
}
