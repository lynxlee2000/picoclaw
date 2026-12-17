package genui

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
)

type series struct {
	name   string
	values []float64
	color  ui.Color
}

func (r renderer) palette(i int) ui.Color {
	if i == 0 {
		return r.accent
	}
	return r.color([]string{"violet", "emerald", "amber", "rose", "blue", "slate"}[(i-1)%6])
}
func values(v any) []float64 {
	var out []float64
	for _, x := range list(v) {
		if m := obj(x); m != nil {
			x = m["value"]
		}
		out = append(out, num(x, 0))
	}
	return out
}
func (r renderer) chart(c *ui.Context, p props, w *widget) {
	t := r.t
	kind := str(p["kind"])
	spark := kind == "sparkline"
	pie := kind == "pie" || kind == "donut"
	labels := list(p["labels"])
	var sets []series
	count := 0
	for j, x := range list(p["series"]) {
		m := obj(x)
		v := values(m["data"])
		if len(v) == 0 {
			v = values(m["values"])
		}
		if len(v) == 0 {
			v = values(x)
		}
		if len(v) == 0 {
			continue
		}
		a := r.palette(j)
		if k := str(m["accent"]); k != "" {
			a = r.color(k)
		}
		sets = append(sets, series{str(m["name"]), v, a})
		count = max(count, len(v))
	}
	if len(sets) == 0 {
		v := values(p["data"])
		count = len(v)
		sets = []series{{"", v, r.accent}}
		if len(labels) == 0 {
			for _, x := range list(p["data"]) {
				labels = append(labels, obj(x)["label"])
			}
		}
	}
	if count == 0 {
		return
	}
	label := func(i int) string {
		if i < len(labels) && str(labels[i]) != "" {
			return str(labels[i])
		}
		return fmt.Sprint(i + 1)
	}
	stack := yes(p["stacked"])
	ref := p["referenceLine"]
	refLabel := str(obj(ref)["label"])
	if m := obj(ref); m != nil {
		ref = m["value"]
	}
	low, high := num(ref, 0), num(ref, 0)
	if spark {
		low = sets[0].values[0]
		high = low
	}
	sum := make([]float64, count)
	for _, s := range sets {
		for i, v := range s.values {
			if stack {
				sum[i] += v
				v = sum[i]
			}
			low = min(low, v)
			high = max(high, v)
		}
	}
	if high == low {
		high++
	}
	height := t.Rem(11)
	if spark {
		height = t.Rem(2.3)
	}
	var plot ui.Element
	if spark {
		plot = ui.Box(c)
	} else {
		plot = ui.ButtonBase(c).Label(kind)
	}
	plot.FillWidth().Height(height).Clip()
	total := 0.
	for _, x := range sets[0].values {
		total += max(0, x)
	}
	if !spark && plot.Clicked() {
		x, y, _ := plot.PointerPosition()
		b := plot.LayoutBounds()
		idx := int(x * float32(count) / max(1, b.W))
		if pie {
			angle := math.Atan2(float64(x-b.W/2), float64(b.H/2-y))
			if angle < 0 {
				angle += math.Pi * 2
			}
			v := angle * total / (2 * math.Pi)
			idx = 0
			for _, a := range sets[0].values {
				v -= max(0, a)
				if v <= 0 {
					break
				}
				idx++
			}
		}
		w.index = min(count-1, max(0, idx))
		w.open = true
	}
	selected := -1
	if w.open && w.index < count {
		selected = w.index
	}
	start := ui.Local(plot, "start", func() bool { return false })
	target := float32(1)
	if !*start {
		*start = true
		target = 0
		c.Invalidate()
	}
	growth := plot.AnimateTo("grow", target, ui.Smooth)
	plot.Draw(func(painter *ui.Painter, b ui.Rect) {
		if pie {
			if total <= 0 {
				return
			}
			cx, cy, rad := b.X+b.W/2, b.Y+b.H/2, min(b.W, b.H)*.46
			theta := 0.
			for j, v := range sets[0].values {
				if v <= 0 {
					continue
				}
				extent := 2 * math.Pi * v / total * float64(growth)
				radius := rad
				if selected == j {
					radius *= 1.06
				}
				var path ui.Path
				path.MoveTo(cx, cy)
				steps := max(2, int(extent*34))
				for k := 0; k <= steps; k++ {
					a := theta + extent*float64(k)/float64(steps)
					path.LineTo(cx+radius*float32(math.Sin(a)), cy-radius*float32(math.Cos(a)))
				}
				painter.FillPath(path.Close(), r.palette(j))
				theta += extent
			}
			if kind == "donut" {
				rad *= .59
				painter.Fill(ui.Rect{X: cx - rad, Y: cy - rad, W: 2 * rad, H: 2 * rad}, t.Surface, rad)
			}
			return
		}
		y := func(v float64) float32 { return b.Y + b.H - 3 - (b.H-6)*float32((v-low)/(high-low)) }
		dx := b.W / float32(count)
		if !spark {
			for j := 0; j < 4; j++ {
				yy := b.Y + 3 + (b.H-6)*float32(j)/3
				painter.Line(b.X, yy, b.X+b.W, yy, 1, t.Border.Alpha(.5))
			}
		}
		base := make([]float64, count)
		for j, s := range sets {
			var path ui.Path
			var pts [][2]float32
			for i, v := range s.values {
				bottom := 0.
				if stack {
					bottom = base[i]
					base[i] += v
				}
				x := b.X + dx*(float32(i)+.5)
				yy := y(low + (bottom+v-low)*float64(growth))
				if kind == "bar" {
					yy = y(bottom + v*float64(growth))
				}
				if kind == "bar" {
					bw := dx * .74
					if !stack {
						bw /= float32(len(sets))
						x += bw * (float32(j) - float32(len(sets)-1)/2)
					}
					a := s.color
					if selected >= 0 && selected != i {
						a = a.Alpha(.56)
					}
					y0 := y(bottom)
					painter.Fill(ui.Rect{X: x - bw/2, Y: min(y0, yy), W: bw, H: max(y0, yy) - min(y0, yy)}, a, min(4, bw/4))
					continue
				}
				if spark {
					x = b.X + b.W*float32(i)/float32(max(1, count-1))
				}
				pts = append(pts, [2]float32{x, yy})
				if i == 0 {
					path.MoveTo(x, yy)
				} else {
					path.LineTo(x, yy)
				}
				if selected == i || count == 1 {
					painter.Fill(ui.Rect{X: x - 4, Y: yy - 4, W: 8, H: 8}, s.color, 4)
				}
			}
			if len(pts) > 1 {
				if kind == "area" || spark {
					path.LineTo(pts[len(pts)-1][0], b.Y+b.H).LineTo(pts[0][0], b.Y+b.H).Close()
					painter.FillPath(&path, s.color.Alpha(.11))
				}
				painter.StrokePolyline(pts, 2.3, s.color)
			}
		}
		if ref != nil {
			yy := y(num(ref, 0))
			for x := b.X; x < b.X+b.W; x += 9 {
				painter.Line(x, yy, x+5, yy, 1.5, t.Warning)
			}
		}
	})
	if spark {
		return
	}
	if !pie {
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).Children(func() {
			stride := max(1, int(math.Ceil(float64(count)/max(1, float64(r.width/t.Rem(4))))))
			for i := 0; i < count; i += stride {
				ui.Text(c, label(i)).FontSize(t.Rem(.78)).TextColor(t.TextMuted).SingleLine().Shrink(1)
			}
		})
	}
	ui.Row(c).Wrap().Gap(8).Children(func() {
		if pie {
			for j, x := range sets[0].values {
				r.badge(c, label(j)+"  "+str(x), "", r.palette(j))
			}
		} else {
			for _, s := range sets {
				if s.name != "" {
					r.badge(c, s.name, "", s.color)
				}
			}
		}
		if ref != nil {
			r.badge(c, strings.TrimSpace("┄ "+refLabel+" "+str(ref)), "", t.Warning)
		}
	})
	if selected >= 0 {
		parts := []string{label(selected)}
		for _, s := range sets {
			if selected < len(s.values) {
				parts = append(parts, str(s.values[selected]))
			}
		}
		ui.Text(c, strings.Join(parts, "   ·   ")).Bold()
	}
}
