package a2ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
)

type cartesianSpec struct {
	n           int
	xs          []float32
	stackedSegs [][]chart.Segment
	yScale      chart.Linear
	ticks       []chart.Tick
	describe    func(int) string
}

func prepareCartesian(
	band chart.Band,
	labels []string,
	series []resolvedSeries,
	unit string,
	stack, anchorZero bool,
) cartesianSpec {
	n := len(labels)
	xs := make([]float32, n)
	for i := range labels {
		xs[i] = band.At(i)
	}

	var lo, hi float64
	hasMin := anchorZero
	var stackedSegs [][]chart.Segment
	if stack && len(series) > 1 {
		matrix := make([][]float64, len(series))
		for si, s := range series {
			row := make([]float64, n)
			copy(row, s.values)
			matrix[si] = row
		}
		stackedSegs = chart.Stack(matrix, chart.StackStandard)
		for _, segs := range stackedSegs {
			for _, seg := range segs {
				if !hasMin || seg.Lo < lo {
					lo = seg.Lo
					hasMin = true
				}
				if seg.Hi > hi {
					hi = seg.Hi
				}
			}
		}
	} else {
		for _, s := range series {
			for _, v := range s.values {
				if !hasMin || v < lo {
					lo = v
					hasMin = true
				}
				if v > hi {
					hi = v
				}
			}
		}
		if anchorZero && lo > 0 {
			lo = 0
		}
	}
	if hi <= lo {
		hi = lo + 1
	}

	yScale := chart.NewLinear(lo, hi).Nice(4)
	ticks := yScale.Ticks(4)
	for i, tick := range ticks {
		if math.Abs(tick.Value) >= 1000 && math.Mod(tick.Value, 1000) == 0 {
			ticks[i].Label = strconv.FormatFloat(tick.Value/1000, 'f', -1, 64) + "k"
		}
	}

	describe := func(i int) string {
		if i < 0 || i >= n {
			return ""
		}
		if len(series) == 1 && i < len(series[0].values) {
			return fmt.Sprintf("%s: %s", labels[i], formatChartValue(series[0].values[i], unit))
		}
		parts := make([]string, 0, len(series))
		for _, s := range series {
			if i < len(s.values) {
				parts = append(parts, fmt.Sprintf("%s %s", s.name, formatChartValue(s.values[i], unit)))
			}
		}
		return labels[i] + " · " + strings.Join(parts, ", ")
	}

	return cartesianSpec{
		n:           n,
		xs:          xs,
		stackedSegs: stackedSegs,
		yScale:      yScale,
		ticks:       ticks,
		describe:    describe,
	}
}

func renderCartesianSelection(c *ui.Context, area ui.Element, sel *int, spec cartesianSpec, ruleAlpha float32) {
	t := c.Theme()
	chart.Select(c, area, sel, spec.xs, spec.describe)
	if i := *sel; i >= 0 && i < spec.n {
		chart.RuleX(c, spec.xs[i], 1).Background(t.TextMuted.Alpha(ruleAlpha))
		chart.Anchor(c, spec.xs[i], 1, ui.Center, ui.Start, func() {
			ui.Text(c, spec.describe(i)).NoWrap().
				FontSize(t.Rem(0.78)).
				Padding(t.Space(0.75), t.Space(2)).
				Radius(t.Radius).
				Background(t.Inverse).
				TextColor(t.InverseText)
		})
	}
}
