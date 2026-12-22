package surface

import (
	"cmp"
	"math"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
)

type series struct {
	name, kind  string
	color       ui.Color
	axis        int
	curve       chart.Curve
	values, low []float64
	segments    []chart.Segment
	bar         int
}

func side(v any) int {
	if v == "right" {
		return 1
	}
	return 0
}

func (r renderer) chartSeries(p props) ([]series, int, int) {
	var sets []series
	count, bars := 0, 0
	add := func(m props, raw any, j int) {
		s := series{name: str(m["name"]), kind: cmp.Or(str(m["type"]), str(p["kind"])), axis: side(m["axis"]), color: r.palette(j)}
		if a := str(m["accent"]); a != "" {
			s.color = r.color(a)
		}
		switch cmp.Or(str(m["curve"]), str(p["curve"])) {
		case "step":
			s.curve = chart.CurveStep
		case "smooth":
			s.curve = chart.CurveMonotone
		}
		if s.kind == "range" {
			if m["low"] != nil {
				s.low = values(m["low"])
				s.values = values(m["high"])
				n := min(len(s.low), len(s.values))
				s.low, s.values = s.low[:n], s.values[:n]
			} else {
				for _, v := range list(raw) {
					lo, hi := obj(v)["low"], obj(v)["high"]
					if a := list(v); len(a) == 2 {
						lo, hi = a[0], a[1]
					}
					s.low = append(s.low, num(lo, 0))
					s.values = append(s.values, num(hi, 0))
				}
			}
		} else {
			s.values = values(raw)
		}
		if len(s.values) == 0 {
			return
		}
		if s.kind == "bar" {
			s.bar = bars
			bars++
		}
		sets = append(sets, s)
		count = max(count, len(s.values))
	}
	for j, x := range list(p["series"]) {
		m := obj(x)
		raw := m["data"]
		if len(list(raw)) == 0 {
			raw = m["values"]
		}
		if raw == nil {
			raw = x
		}
		add(m, raw, j)
	}
	if len(sets) == 0 {
		add(nil, p["data"], 0)
	}
	mode := str(p["stackMode"])
	if mode == "" && yes(p["stacked"]) {
		mode = "standard"
	}
	// Stack pads ragged inputs to their longest row. Fall back to grouped layers for oversized matrices.
	if (mode == "standard" || mode == "normalized") && count*len(sets) <= 1<<20 {
		how := chart.StackStandard
		if mode == "normalized" {
			how = chart.StackNormalized
		}
		bars = 0
		for axis := range 2 {
			var rows [][]float64
			var indices []int
			hasBar := false
			for j, s := range sets {
				if s.axis == axis && s.kind != "range" {
					indices = append(indices, j)
					rows = append(rows, s.values)
					if s.kind == "bar" {
						sets[j].bar = bars
						hasBar = true
					}
				}
			}
			if hasBar {
				bars++
			}
			for j, segments := range chart.Stack(rows, how) {
				sets[indices[j]].segments = segments
			}
		}
	}
	return sets, count, bars
}

func (s series) bounds(i int) (base, top float64) {
	if s.low != nil {
		return s.low[i], s.values[i]
	}
	if s.segments != nil {
		seg := s.segments[i]
		if s.values[i] < 0 {
			return seg.Hi, seg.Lo
		}
		return seg.Lo, seg.Hi
	}
	return 0, s.values[i]
}

type chartScale interface {
	At(float64) float32
	Ticks(int) []chart.Tick
}
type valueAxis struct {
	scale        chartScale
	ticks        []chart.Tick
	unit, format string
}

func (a valueAxis) text(v float64) string {
	suffix := a.unit
	switch a.format {
	case "percent":
		v *= 100
		if suffix != "%" {
			suffix = "%" + suffix
		}
	case "compact":
		for _, k := range []struct {
			n float64
			s string
		}{{1e9, "B"}, {1e6, "M"}, {1e3, "K"}} {
			if math.Abs(v) >= k.n {
				return strconv.FormatFloat(v/k.n, 'g', 3, 64) + k.s + suffix
			}
		}
	}
	return formatChartVal(v) + suffix
}

func (s series) text(i int, a valueAxis) string {
	if s.low != nil {
		return a.text(s.low[i]) + "–" + a.text(s.values[i])
	}
	return a.text(s.values[i])
}

func buildAxis(p props, sideIndex int, sets []series, refs, bands, notes []any) valueAxis {
	lo, hi := math.Inf(1), math.Inf(-1)
	include := func(x float64) { lo = min(lo, x); hi = max(hi, x) }
	zero := false
	for _, s := range sets {
		if s.axis != sideIndex {
			continue
		}
		zero = zero || s.kind == "bar" && p["scale"] != "log"
		for i := range s.values {
			base, top := s.bounds(i)
			include(top)
			if s.low != nil || s.segments != nil {
				include(base)
			}
		}
	}
	for _, v := range refs {
		m := obj(v)
		if side(m["axis"]) == sideIndex {
			include(num(m["value"], 0))
		}
	}
	for _, v := range bands {
		m := obj(v)
		if m["axis"] != "x" && side(m["axis"]) == sideIndex {
			include(num(m["from"], 0))
			include(num(m["to"], 0))
		}
	}
	for _, v := range notes {
		m := obj(v)
		if m["value"] != nil && side(m["axis"]) == sideIndex {
			include(num(m["value"], 0))
		}
	}
	if lo > hi {
		lo, hi = 0, 1
		if p == nil {
			return valueAxis{scale: chart.NewLinear(0, 1)}
		}
	}
	if p["zeroBaseline"] != nil {
		zero = yes(p["zeroBaseline"])
	}
	if zero {
		include(0)
	}
	logOK := lo > 0
	lo, hi = num(p["min"], lo), num(p["max"], hi)
	if hi <= lo {
		pad := math.Abs(lo) * .05
		if pad == 0 {
			pad = 1
		}
		switch {
		case p["max"] == nil && p["min"] == nil:
			lo -= pad
			hi += pad
		case p["max"] == nil:
			hi = lo + pad
		default:
			lo = hi - pad
		}
	}
	n := max(1, min(100, int(num(p["ticks"], 4))))
	a := valueAxis{format: str(p["format"]), unit: str(p["unit"])}
	domain := func(l, h float64) (float64, float64) {
		if p["min"] != nil {
			l = lo
		}
		if p["max"] != nil {
			h = hi
		}
		return l, h
	}
	switch {
	case p["scale"] == "log" && logOK && lo > 0:
		sc := chart.NewLog(lo, hi).Nice()
		sc.Lo, sc.Hi = domain(sc.Lo, sc.Hi)
		sc.Clamp = true
		a.scale = sc
	case p["scale"] == "symlog":
		sc := chart.NewSymLog(lo, hi).Nice(n)
		sc.Lo, sc.Hi = domain(sc.Lo, sc.Hi)
		sc.Clamp = true
		a.scale = sc
	default:
		sc := chart.NewLinear(lo, hi).Nice(n)
		sc.Lo, sc.Hi = domain(sc.Lo, sc.Hi)
		sc.Clamp = true
		a.scale = sc
	}
	last := float32(-1)
	for _, tick := range a.scale.Ticks(n) {
		if tick.Label == "" || tick.At-last < .12 {
			continue
		}
		tick.Label = a.text(tick.Value)
		a.ticks = append(a.ticks, tick)
		last = tick.At
	}
	return a
}

func (s series) position(a valueAxis, i int, growth float32) (float32, float32) {
	base, top := s.bounds(i)
	start := float32(0)
	if s.kind == "bar" || s.segments != nil {
		start = a.scale.At(base)
	}
	bottom := start
	if s.low != nil {
		bottom = a.scale.At(base) * growth
	}
	return bottom, start + (a.scale.At(top)-start)*growth
}
