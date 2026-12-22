package surface

import (
	"cmp"
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
)

type chartPlot struct {
	sets           []series
	axes           [2]valueAxis
	xs             []float32
	refs, bands    []any
	bars, selected int
	growth         float32
	spark, cross   bool
	crossY         float32
}

func (d chartPlot) annotations(c *ui.Context, r renderer, notes []any, extrema bool) {
	primary := d.sets[0]
	mark := func(i int, y float32, label string, col ui.Color) {
		x := d.xs[i]
		h, v := ui.Start, ui.End
		if x > .5 {
			h = ui.End
		}
		if y > .72 {
			v = ui.Start
		}
		chart.Point(c, x, y, 7, 7).Background(col).Radius(4).IgnoreInput(true)
		chart.Anchor(c, x, y, h, v, func() {
			ui.Text(c, label).NoWrap().FontSize(r.t.Rem(.74)).FontWeight(600).FontFeatures("tnum").TextColor(col).Background(r.t.Surface.Alpha(.9)).Padding(r.t.Space(.5), r.t.Space(1.25)).Radius(r.t.Radius * .6).Margin(r.t.Space(1))
		}).IgnoreInput(true)
	}
	for _, v := range notes {
		m := obj(v)
		i := int(num(m["index"], -1))
		if i < 0 || i >= len(d.xs) {
			continue
		}
		axis := primary.axis
		if m["axis"] != nil {
			axis = side(m["axis"])
		}
		value := num(m["value"], 0)
		if m["value"] == nil {
			if i >= len(primary.values) {
				continue
			}
			_, value = primary.bounds(i)
		}
		mark(i, d.axes[axis].scale.At(value), str(m["label"]), r.color(str(m["tone"])))
	}
	if extrema {
		minI, maxI := 0, 0
		low := primary.values
		if primary.low != nil {
			low = primary.low
		}
		for i, x := range primary.values {
			if low[i] < low[minI] {
				minI = i
			}
			if x > primary.values[maxI] {
				maxI = i
			}
		}
		a := d.axes[primary.axis]
		base, y := primary.position(a, minI, d.growth)
		if primary.low != nil {
			y = base
		}
		mark(minI, y, a.text(low[minI]), primary.color)
		if low[minI] != primary.values[maxI] {
			_, y = primary.position(a, maxI, d.growth)
			mark(maxI, y, a.text(primary.values[maxI]), primary.color)
		}
	}
}

func (d chartPlot) draw(p *ui.Painter, b ui.Rect, r renderer) {
	t := r.t
	dx := b.W / float32(len(d.xs))
	if !d.spark {
		gridAxis := d.axes[0]
		if len(gridAxis.ticks) == 0 {
			gridAxis = d.axes[1]
		}
		for _, tick := range gridAxis.ticks {
			y := chart.Y(b, tick.At)
			p.Line(b.X, y, b.X+b.W, y, 1, t.Border.Alpha(.5))
		}
	}
	for _, v := range d.bands {
		m := obj(v)
		lo, hi := num(m["from"], 0), num(m["to"], 0)
		rect := b
		if m["axis"] == "x" {
			rect.X += float32(lo) * dx
			rect.W = float32(hi-lo+1) * dx
		} else {
			a := d.axes[side(m["axis"])]
			rect.Y = chart.Y(b, a.scale.At(hi))
			rect.H = chart.Y(b, a.scale.At(lo)) - rect.Y
		}
		p.Fill(rect, r.color(str(m["tone"])).Alpha(.12), 0)
	}
	if d.selected >= 0 && !d.spark {
		cx := chart.X(b, d.xs[d.selected])
		if d.bars > 0 {
			p.Fill(ui.Rect{X: cx - dx/2, Y: b.Y, W: dx, H: b.H}, t.Text.Alpha(.05), 4)
		}
		var guide ui.Path
		guide.MoveTo(cx, b.Y).LineTo(cx, b.Y+b.H).Dash(0, 4, 3)
		p.StrokePath(&guide, 1, t.TextMuted.Alpha(.55))
		if d.cross {
			cy := b.Y + b.H*d.crossY
			var horizontal ui.Path
			horizontal.MoveTo(b.X, cy).LineTo(b.X+b.W, cy).Dash(0, 4, 3)
			p.StrokePath(&horizontal, 1, t.TextMuted.Alpha(.45))
		}
	}
	for _, kind := range []string{"bar", "range", "area", "line", "sparkline", "scatter"} {
		for _, s := range d.sets {
			if s.kind == kind {
				d.drawSeries(p, b, s, dx)
			}
		}
	}
	for _, v := range d.refs {
		m := obj(v)
		yy := chart.Y(b, d.axes[side(m["axis"])].scale.At(num(m["value"], 0)))
		var line ui.Path
		line.MoveTo(b.X, yy).LineTo(b.X+b.W, yy).Dash(0, 5, 4)
		p.StrokePath(&line, 1.5, r.color(cmp.Or(str(m["tone"]), "warning")))
	}
	for _, s := range d.sets {
		idx := d.selected
		if len(d.xs) == 1 {
			idx = 0
		}
		if idx < 0 || idx >= len(s.values) || s.kind == "bar" {
			continue
		}
		x := chart.X(b, d.xs[idx])
		base, top := s.position(d.axes[s.axis], idx, d.growth)
		dot := func(f float32) {
			y := chart.Y(b, f)
			p.Fill(ui.Rect{X: x - 8, Y: y - 8, W: 16, H: 16}, s.color.Alpha(.18), 8)
			p.Fill(ui.Rect{X: x - 5, Y: y - 5, W: 10, H: 10}, t.Surface, 5)
			p.Fill(ui.Rect{X: x - 3.25, Y: y - 3.25, W: 6.5, H: 6.5}, s.color, 3.25)
		}
		dot(top)
		if s.low != nil {
			dot(base)
		}
	}
}

// Keep a shared x sample for both edges so a narrow excursion on either survives.
func sampleChart(xs, lo, hi []float32, width int) ([]float32, []float32, []float32) {
	if len(xs) <= width {
		return xs, lo, hi
	}
	x, y := chart.MinMax(nil, nil, xs, hi, width)
	if lo == nil {
		return x, nil, y
	}
	lower, _ := chart.MinMax(nil, nil, xs, lo, width)
	x = append(x, lower...)
	slices.Sort(x)
	x = slices.Compact(x)
	a, b := make([]float32, len(x)), make([]float32, len(x))
	for i, f := range x {
		j, _ := slices.BinarySearch(xs, f)
		a[i], b[i] = lo[j], hi[j]
	}
	return x, a, b
}

func (d chartPlot) drawSeries(p *ui.Painter, b ui.Rect, s series, dx float32) {
	n := len(s.values)
	xs := d.xs[:n]
	hi := make([]float32, n)
	var lo []float32
	if s.low != nil || s.segments != nil || s.kind == "bar" {
		lo = make([]float32, n)
	}
	for i := range n {
		base, top := s.position(d.axes[s.axis], i, d.growth)
		if lo != nil {
			lo[i] = base
		}
		hi[i] = top
	}
	width := max(1, int(math.Ceil(float64(b.W*p.Scale()))))
	xs, lo, hi = sampleChart(xs, lo, hi, width)
	switch s.kind {
	case "bar":
		bw := dx * .74 / float32(max(1, d.bars))
		for i, f := range xs {
			x := chart.X(b, f) + bw*(float32(s.bar)-float32(d.bars-1)/2)
			y0, y1 := chart.Y(b, lo[i]), chart.Y(b, hi[i])
			col := s.color
			if d.selected >= 0 && d.xs[d.selected] != f {
				col = col.Alpha(.56)
			}
			p.Fill(ui.Rect{X: x - bw/2, Y: min(y0, y1), W: max(bw, 1/p.Scale()), H: max(y0, y1) - min(y0, y1)}, col, min(4, bw/4))
		}
	case "scatter":
		for i, f := range xs {
			p.Fill(ui.Rect{X: chart.X(b, f) - 3, Y: chart.Y(b, hi[i]) - 3, W: 6, H: 6}, s.color, 3)
		}
	default:
		if s.kind == "area" || s.kind == "range" || d.spark {
			p.FillPath(chart.Area(b, xs, lo, hi, s.curve), s.color.Alpha(.16))
		}
		if s.low != nil {
			p.StrokePath(chart.Line(b, xs, lo, s.curve), 1, s.color.Alpha(.65))
		}
		p.StrokePath(chart.Line(b, xs, hi, s.curve), 2.3, s.color)
	}
}
