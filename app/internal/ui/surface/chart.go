package surface

import (
	"cmp"
	"fmt"
	"math"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/sipeed/picoclaw/pkg/a2ui"
)

const (
	chartLongPressDelay = 350 * time.Millisecond
	chartScrubSlop      = 6.0
)

// On macOS, AppKit tags MacBook/Magic Trackpad mouse events with
// NSEventSubtypeTouch (ui.PointerTouch) even though macOS has no touchscreen.
// On iOS/Android, MyGo's mobile surface sends Touch=true with Pointer=PointerMouse,
// so isTouchOS identifies mobile touchscreens directly.
var (
	isTouchOS      = runtime.GOOS == "ios" || runtime.GOOS == "android"
	hasTouchscreen = runtime.GOOS != "darwin"
)

type chartInteract struct {
	hover        int
	keyIndex     int
	hovering     bool
	lastX, lastY float32
	pointerY     float32
	hasPointerY  bool
	touching     bool
	touchDownAt  time.Time
	touchDownX   float32
	touchDownY   float32
	scrubbing    bool
	scrubEnded   bool
	lastPointer  ui.PointerType
	lastAnnounce int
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

func formatChartVal(v float64) string {
	if math.Abs(v) >= 1e10 || v != 0 && math.Abs(v) < 1e-6 {
		return strconv.FormatFloat(v, 'g', 5, 64)
	}
	return strconv.FormatFloat(math.Round(v*1e8)/1e8, 'f', -1, 64)
}

func (r renderer) chart(c *ui.Context, p props, w *widget) {
	t := r.t
	kind := str(p["kind"])
	if kind == "doughnut" {
		kind = "donut"
	}
	spark := kind == "sparkline"
	pie := kind == "pie" || kind == "donut"
	labels := list(p["labels"])
	if len(labels) == 0 {
		labels = list(p["categories"])
	}
	sets, count, bars := r.chartSeries(p)
	if len(labels) == 0 {
		for _, x := range list(p["data"]) {
			labels = append(labels, obj(x)["label"])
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
	if pie {
		count = len(sets[0].values)
	}
	refs := list(p["referenceLines"])
	bands := list(p["bands"])
	notes := list(p["annotations"])
	if ref := p["referenceLine"]; ref != nil {
		if obj(ref) == nil {
			ref = props{"value": ref}
		}
		refs = append([]any{ref}, refs...)
	}
	axes := [2]valueAxis{buildAxis(obj(p["yAxis"]), 0, sets, refs, bands, notes), buildAxis(obj(p["yAxisRight"]), 1, sets, refs, bands, notes)}
	stack := sets[0].segments != nil && len(axes[1].ticks) == 0 && p["stackMode"] != "normalized"
	path := str(p["path"])
	if path != "" {
		v := a2ui.Resolve(r.s.data, path)
		idx := num(v, -1)
		w.open = idx >= 0 && idx < float64(count) && idx == math.Trunc(idx)
		w.index = int(idx)
	}
	height := float32(min(900, max(96, num(p["height"], float64(t.Rem(11))))))
	var plot ui.Element
	if spark && path == "" {
		plot = ui.Box(c).FillWidth().Height(t.Rem(2.3))
	} else if spark {
		plot = ui.ButtonBase(c).Label(cmp.Or(kind, "chart")).Cursor(ui.CursorCrosshair).FillWidth().Height(t.Rem(2.3))
	} else if pie {
		plot = ui.ButtonBase(c).Label(cmp.Or(kind, "chart")).Cursor(ui.CursorPointer).FillWidth().Height(height)
	} else {
		// MyGo v0.11.1 Plot owns the axes. Axis labels sit in 0-width centering slots,
		// so they must use NoWrap() rather than SingleLine() to avoid clipping to 0 width.
		axis := chart.Axes{Left: axes[0].ticks, Right: axes[1].ticks, Label: func(_ chart.Side, tick chart.Tick) {
			ui.Text(c, tick.Label).NoWrap().FontFeatures("tnum").FontSize(t.Rem(.73)).TextColor(t.TextMuted)
		}}
		ticks := min(num(obj(p["xAxis"])["ticks"], float64(count)), float64(r.width/t.Rem(5)))
		stride := max(1, int(math.Ceil(float64(count)/max(1, ticks))))
		for i := 0; i < count; i += stride {
			axis.Bottom = append(axis.Bottom, chart.Tick{At: (float32(i) + .5) / float32(count), Label: label(i)})
		}
		chart.Plot(c, axis, func(area ui.Element) {
			plot = ui.ButtonBase(c).Label(cmp.Or(kind, "chart")).Cursor(ui.CursorCrosshair).Fill()
		}).FillWidth().Height(height).Gap(t.Space(1)).Margin(t.Space(2), 0)
	}
	plot.Clip()
	total := 0.
	nonZero := 0
	for _, x := range sets[0].values {
		if x > 0 {
			total += x
			nonZero++
		}
	}
	var xs []float32
	var slices []chart.Slice
	if pie {
		pad := 0.0
		if nonZero > 1 {
			pad = 0.015
		}
		slices = chart.Pie(sets[0].values, pad)
	} else {
		xs = make([]float32, count)
		for i := range count {
			xs[i] = (float32(i) + 0.5) / float32(count)
			if spark && count > 1 {
				xs[i] = float32(i) / float32(count-1)
			}
		}
	}

	hitTest := func(px, py float32, b ui.Rect, clampX bool) (int, bool) {
		if b.W <= 0 || b.H <= 0 || count == 0 {
			return -1, false
		}
		if pie {
			if total <= 0 {
				return -1, false
			}
			rad := min(b.W, b.H) * 0.46
			inner := float32(0)
			if kind == "donut" {
				inner = rad * 0.59
			}
			idx, ok := chart.SliceAt(slices, px-b.W/2, py-b.H/2, inner, rad*1.06)
			if !ok || idx < 0 || idx >= len(sets[0].values) || sets[0].values[idx] <= 0 {
				return -1, false
			}
			return idx, true
		}
		if !clampX && (px < 0 || px > b.W) {
			return -1, false
		}
		frac := max(float32(0), min(float32(1), px/b.W))
		idx := chart.Nearest(xs, frac)
		if idx < 0 {
			return -1, false
		}
		return idx, true
	}

	describe := func(idx int) string {
		if idx < 0 || idx >= count {
			return ""
		}
		if pie {
			v := sets[0].values[idx]
			if total > 0 {
				return fmt.Sprintf("%s: %s (%.1f%%)", label(idx), formatChartVal(v), 100*max(0, v)/total)
			}
			return fmt.Sprintf("%s: %s", label(idx), formatChartVal(v))
		}
		var parts []string
		for _, s := range sets {
			if idx < len(s.values) {
				if s.name != "" {
					parts = append(parts, s.name+" "+s.text(idx, axes[s.axis]))
				} else {
					parts = append(parts, s.text(idx, axes[s.axis]))
				}
			}
		}
		return label(idx) + ": " + strings.Join(parts, ", ")
	}

	liveIdx := -1
	selected := -1
	showTooltip := false
	touchScrubbing := false
	var st *chartInteract
	b := plot.LayoutBounds()

	if !spark || path != "" {
		st = ui.Local(plot, "interact", func() chartInteract {
			return chartInteract{hover: -1, keyIndex: -1, lastAnnounce: -1}
		})
		plot.HandleInput(func(ev ui.InputEvent) bool {
			switch ev.Kind {
			case ui.InputPointerDown, ui.InputPointerMove, ui.InputPointerUp:
				st.lastPointer = ev.Pointer
			}
			return false
		})
		if st.hover >= count {
			st.hover = -1
		}
		if st.keyIndex >= count {
			st.keyIndex = -1
		}
		if w.index >= count {
			w.open = false
			w.index = 0
		}

		px, py, over := plot.PointerPosition()
		pressed := plot.Pressed()
		ptr, _, ptrOk := plot.PressedPointer()
		touchPointer := isTouchOS || (hasTouchscreen && (st.lastPointer == ui.PointerTouch || (ptrOk && ptr == ui.PointerTouch)))
		isTouch := pressed && touchPointer

		announce := false
		activeBase := st.keyIndex
		if activeBase < 0 {
			activeBase = st.hover
		}
		if activeBase < 0 && w.open {
			activeBase = w.index
		}
		moveKey := func(idx int) {
			st.keyIndex = max(0, min(count-1, idx))
			if path != "" {
				w.open = true
				w.index = st.keyIndex
				r.set(c, path, w.index)
			}
			st.hover = -1
			announce = true
		}
		switch {
		case plot.Shortcut(0, ui.KeyRight):
			if activeBase < 0 {
				moveKey(0)
			} else {
				moveKey(activeBase + 1)
			}
		case plot.Shortcut(0, ui.KeyLeft):
			if activeBase < 0 {
				moveKey(count - 1)
			} else {
				moveKey(activeBase - 1)
			}
		case plot.Shortcut(0, ui.KeyHome):
			moveKey(0)
		case plot.Shortcut(0, ui.KeyEnd):
			moveKey(count - 1)
		case plot.Shortcut(0, ui.KeyEscape):
			r.set(c, path, nil)
			st.keyIndex = -1
			st.hover = -1
			w.open = false
		}
		if !plot.Focused() && !announce {
			st.keyIndex = -1
		}

		switch {
		case plot.PressCanceled():
			st.touching = false
			st.scrubbing = false
			st.scrubEnded = false
			st.hovering = false
			st.hover = -1
			st.hasPointerY = false
		case isTouch:
			if !st.touching {
				st.touching = true
				st.touchDownAt = c.Now()
				st.touchDownX, st.touchDownY = px, py
				st.scrubbing = false
				st.scrubEnded = false
			}
			dx := math.Abs(float64(px - st.touchDownX))
			dy := math.Abs(float64(py - st.touchDownY))
			if !st.scrubbing && dx >= chartScrubSlop && dx >= dy {
				st.scrubbing = true
			}
			if !st.scrubbing {
				if elapsed := c.Now().Sub(st.touchDownAt); elapsed >= chartLongPressDelay {
					st.scrubbing = true
				} else {
					c.After(chartLongPressDelay - elapsed)
				}
			}
			if st.scrubbing {
				// Take over drag once scrubbing begins so vertical/diagonal moves stay locked to the chart.
				plot.Dragged()
				st.keyIndex = -1
				if idx, ok := hitTest(px, py, b, true); ok {
					st.hover = idx
				} else {
					st.hover = -1
				}
				st.pointerY = max(0, min(b.H, py))
				st.hasPointerY = b.H > 0
			}
		default:
			if st.touching {
				wasScrubbing := st.scrubbing
				st.touching = false
				st.scrubbing = false
				if wasScrubbing {
					st.scrubEnded = true
					st.hovering = false
					st.hover = -1
					st.hasPointerY = false
				}
			}
			if over && !st.scrubEnded && !touchPointer {
				if b.W > 0 && b.H > 0 && !announce && (!st.hovering || px != st.lastX || py != st.lastY) {
					st.hovering = true
					st.lastX, st.lastY = px, py
					st.keyIndex = -1
					if idx, ok := hitTest(px, py, b, false); ok {
						st.hover = idx
					} else {
						st.hover = -1
					}
					st.pointerY = max(0, min(b.H, py))
					st.hasPointerY = true
				}
			} else if st.hovering {
				st.hovering = false
				st.hover = -1
				st.hasPointerY = false
			}
		}

		if plot.Clicked() {
			if st.scrubEnded {
				st.scrubEnded = false
			} else if idx, ok := hitTest(px, py, b, !pie); ok {
				if w.open && w.index == idx {
					w.open = false
					r.set(c, path, nil)
				} else {
					w.index = idx
					w.open = true
					r.set(c, path, idx)
				}
			} else {
				w.open = false
				r.set(c, path, nil)
			}
		} else if st.scrubEnded && !pressed {
			st.scrubEnded = false
		}

		liveIdx = st.hover
		if liveIdx < 0 && st.keyIndex >= 0 {
			liveIdx = st.keyIndex
		}
		showTooltip = liveIdx >= 0 && liveIdx < count
		touchScrubbing = st.scrubbing
		selected = liveIdx
		if selected < 0 && w.open && w.index >= 0 && w.index < count {
			selected = w.index
		}
		if selected >= 0 {
			desc := describe(selected)
			plot.Value(desc)
			if announce && selected != st.lastAnnounce {
				c.Announce(desc)
			}
			st.lastAnnounce = selected
		} else {
			st.lastAnnounce = -1
		}
	}

	start := ui.Local(plot, "start", func() bool { return false })
	target := float32(1)
	if !*start {
		*start = true
		target = 0
		c.Invalidate()
	}
	growth := plot.AnimateTo("grow", target, ui.Smooth)

	// Pick the snapped horizontal crosshair value for the active Cartesian point.
	hasCrossY := false
	crossFracY := float32(0.5)
	if !pie && selected >= 0 {
		best := float32(math.MaxFloat32)
		for _, s := range sets {
			if selected >= len(s.values) {
				continue
			}
			bottom, top := s.position(axes[s.axis], selected, growth)
			candidates := []float32{top}
			if s.low != nil {
				candidates = append(candidates, bottom)
			}
			for _, v := range candidates {
				d := float32(0)
				if st != nil && st.hasPointerY {
					d = float32(math.Abs(float64((1-v)*b.H - st.pointerY)))
				}
				if d < best {
					best = d
					hasCrossY = true
					crossFracY = 1 - v
				}
			}
		}
	}

	drawing := chartPlot{sets: sets, axes: axes, xs: xs, refs: refs, bands: bands, bars: bars, selected: selected, growth: growth, spark: spark, cross: showTooltip && hasCrossY, crossY: crossFracY}
	if !pie && (len(notes) > 0 || yes(p["autoExtrema"])) {
		plot.Children(func() { drawing.annotations(c, r, notes, yes(p["autoExtrema"])) })
	}
	// Build an invisible anchor inside the plot so the floating tooltip attaches accurately in an Overlay.
	var tipAnchor ui.Element
	var anchorPctX float32
	scrubAbove := touchScrubbing && plot.Bounds().Y >= t.Rem(5)
	if showTooltip {
		var anchorPctY float32
		if pie {
			if b.W > 0 && b.H > 0 && liveIdx < len(slices) {
				rad := min(b.W, b.H) * 0.46
				rMid := rad * 0.62
				if kind == "donut" {
					rMid = rad * 0.8
				}
				mx, my := chart.Polar(b.W/2, b.H/2, rMid, slices[liveIdx].Mid())
				anchorPctX = max(5, min(95, mx/b.W*100))
				if scrubAbove {
					anchorPctY = 0
				} else {
					anchorPctY = max(12, min(88, my/b.H*100))
				}
			} else {
				anchorPctX, anchorPctY = 50, 50
			}
		} else {
			anchorPctX = xs[liveIdx] * 100
			if scrubAbove {
				anchorPctY = 0
			} else {
				anchorPctY = max(12, min(88, crossFracY*100))
			}
		}
		plot.Children(func() {
			tipAnchor = ui.Box(c).Absolute().
				LeftPercent(anchorPctX).TopPercent(anchorPctY).
				Size(0, 0).PassThrough().AccessHidden(true)
		})
	}

	plot.Draw(func(painter *ui.Painter, b ui.Rect) {
		if pie {
			if total <= 0 {
				return
			}
			cx, cy, rad := b.X+b.W/2, b.Y+b.H/2, min(b.W, b.H)*.46
			inner := float32(0)
			if kind == "donut" {
				inner = rad * .59
			}
			for j, v := range sets[0].values {
				if v <= 0 || j >= len(slices) {
					continue
				}
				s := slices[j]
				scaled := chart.Slice{
					Start: s.Start * float64(growth),
					End:   s.End * float64(growth),
					Pad:   s.Pad * float64(growth),
				}
				outer := rad
				col := r.palette(j)
				if selected == j {
					outer *= 1.06
				} else if selected >= 0 {
					col = col.Alpha(.72)
				}
				painter.FillPath(chart.Sector(cx, cy, inner, outer, scaled), col)
			}
			return
		}
		drawing.draw(painter, b, r)
	})

	if showTooltip && tipAnchor.Valid() {
		shadowAlpha := float32(.16)
		if t.Dark {
			shadowAlpha = .38
		}
		ui.Overlay(c, func() {
			tip := ui.Column(c).
				Padding(t.Space(2), t.Space(2.5)).
				Gap(t.Space(1)).
				MinWidth(t.Rem(7)).
				MaxWidth(t.Rem(16)).
				Radius(t.Radius).
				Background(t.Surface).
				Border(1, t.Border).
				Shadow(0, 4, 16, 0, ui.RGBA(0, 0, 0, shadowAlpha)).
				AttachEdgeMargin(t.Space(2)).
				IgnoreInput(true).
				Role(ui.RoleTooltip)
			switch {
			case scrubAbove:
				tip.AttachTo(tipAnchor, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, t.Space(2), 0)
			case anchorPctX > 55:
				tip.AttachTo(tipAnchor, ui.AnchorLeft, ui.AnchorRight).Margin(0, t.Space(3), 0, 0)
			default:
				tip.AttachTo(tipAnchor, ui.AnchorRight, ui.AnchorLeft).Margin(0, 0, 0, t.Space(3))
			}
			tip.Children(func() {
				ui.Text(c, label(liveIdx)).FontSize(t.Rem(.8)).FontWeight(650).TextColor(t.Text).NoWrap()
				if pie {
					v := sets[0].values[liveIdx]
					valText := formatChartVal(v)
					if total > 0 {
						valText = fmt.Sprintf("%s (%.1f%%)", valText, 100*max(0, v)/total)
					}
					ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
						ui.Box(c).Size(t.Space(2), t.Space(2)).Radius(99).Background(r.palette(liveIdx)).Shrink(0)
						ui.Text(c, valText).FontSize(t.Rem(.82)).FontWeight(600).TextColor(t.Text).FontFeatures("tnum").NoWrap()
					})
					return
				}
				rowSum := 0.0
				shown := 0
				for _, s := range sets {
					if liveIdx >= len(s.values) {
						continue
					}
					v := s.values[liveIdx]
					if s.segments != nil {
						rowSum += v
						shown++
					}
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
						ui.Box(c).Size(t.Space(2), t.Space(2)).Radius(99).Background(s.color).Shrink(0)
						if s.name != "" {
							ui.Text(c, s.name).FontSize(t.Rem(.78)).TextColor(t.TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
						}
						ui.Text(c, s.text(liveIdx, axes[s.axis])).FontSize(t.Rem(.82)).FontWeight(600).TextColor(t.Text).FontFeatures("tnum").NoWrap()
					})
				}
				if stack && shown > 1 {
					ui.Divider(c)
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(t.Space(2)).Children(func() {
						ui.Text(c, "Σ").FontSize(t.Rem(.78)).TextColor(t.TextMuted).NoWrap()
						ui.Text(c, axes[0].text(rowSum)).FontSize(t.Rem(.82)).FontWeight(650).TextColor(t.Text).FontFeatures("tnum").NoWrap()
					})
				}
			})
		})
	}

	if spark {
		return
	}
	if title := str(obj(p["xAxis"])["label"]); title != "" {
		ui.Text(c, title).FontSize(t.Rem(.78)).TextColor(t.TextMuted)
	}
	ui.Row(c).Wrap().Gap(t.Space(2)).Children(func() {
		if pie {
			for j, x := range sets[0].values {
				r.badge(c, label(j)+"  "+formatChartVal(x), "", r.palette(j))
			}
		} else {
			for _, s := range sets {
				if s.name != "" {
					r.badge(c, s.name, "", s.color)
				}
			}
		}
		for _, v := range refs {
			m := obj(v)
			r.badge(c, strings.TrimSpace("┄ "+str(m["label"])+" "+axes[side(m["axis"])].text(num(m["value"], 0))), "", r.color(cmp.Or(str(m["tone"]), "warning")))
		}
		for _, v := range bands {
			m := obj(v)
			if name := str(m["label"]); name != "" {
				r.badge(c, name, "", r.color(str(m["tone"])))
			}
		}
	})
	if w.open && w.index >= 0 && w.index < count {
		pinned := w.index
		parts := []string{label(pinned)}
		for _, s := range sets {
			if pinned < len(s.values) {
				parts = append(parts, s.text(pinned, axes[s.axis]))
			}
		}
		ui.Text(c, strings.Join(parts, "   ·   ")).Bold().FontFeatures("tnum")
	}
}
