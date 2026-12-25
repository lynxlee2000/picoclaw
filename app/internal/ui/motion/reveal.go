package motion

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// RevealMode selects how a captured snapshot is masked during a radial reveal.
type RevealMode uint8

const (
	// RevealExpandHole punches a growing circular hole through the old snapshot,
	// revealing the live new view underneath as it spreads from the origin.
	RevealExpandHole RevealMode = iota
	// RevealShrinkDisc shrinks the old snapshot as a circular disc back toward
	// the origin, revealing the live new view underneath around it.
	RevealShrinkDisc
)

const revealEdgeFeather float32 = 1.5

var (
	// Tier 4 GPU LayerEffect: clips a live entering layer to an anti-aliased
	// expanding disc using MyGo's native layerSample (handles Retina & canvas insets).
	revealLayerShader = shader.MustCompile(`package main

var Origin vec2
var Radius float
var Feather float
var RimColor vec4

func LayerEffect(pos vec2) vec4 {
	d := distance(pos, Origin)
	if d > Radius+Feather {
		return vec4(0)
	}
	a := 1.0 - smoothstep(Radius-Feather, Radius+Feather, d)
	c := layerSample(pos)
	delta := (d - Radius) / max(Feather*1.6, 1.0)
	rim := exp(-(delta * delta)) * RimColor.a
	rgb := c.rgb + RimColor.rgb*rim
	return vec4(rgb, c.a) * a
}
`)

	// Tier 4 GPU shader: draws image0 inside an anti-aliased disc centered at Origin.
	revealDiscShader = shader.MustCompile(`package main

var Origin vec2
var Radius float
var Feather float
var RimColor vec4

func Fragment(dst vec4, pos vec2) vec4 {
	d := distance(pos, Origin)
	if d > Radius+Feather {
		discard()
	}
	a := 1.0 - smoothstep(Radius-Feather, Radius+Feather, d)
	uv := pos / max(rectSize(), vec2(1, 1)) * image0Size()
	c := image0Sample(uv)
	delta := (d - Radius) / max(Feather*1.6, 1.0)
	rim := exp(-(delta * delta)) * RimColor.a
	rgb := c.rgb + RimColor.rgb*rim
	return vec4(rgb, c.a) * a
}
`)

	// Tier 4 GPU shader: draws image0 outside an anti-aliased hole centered at Origin.
	revealHoleShader = shader.MustCompile(`package main

var Origin vec2
var Radius float
var Feather float
var RimColor vec4

func Fragment(dst vec4, pos vec2) vec4 {
	d := distance(pos, Origin)
	if d < Radius-Feather {
		discard()
	}
	a := smoothstep(Radius-Feather, Radius+Feather, d)
	uv := pos / max(rectSize(), vec2(1, 1)) * image0Size()
	c := image0Sample(uv)
	delta := (d - Radius) / max(Feather*1.6, 1.0)
	rim := exp(-(delta * delta)) * RimColor.a
	rgb := c.rgb + RimColor.rgb*rim
	return vec4(rgb, c.a) * a
}
`)
)

// BoundsCenter returns the center point of a non-empty layout rectangle.
func BoundsCenter(r ui.Rect) (ui.Point, bool) {
	if r.W <= 0 || r.H <= 0 {
		return ui.Point{}, false
	}
	return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, true
}

// maxRevealRadius returns the distance from origin to the farthest corner of box.
func maxRevealRadius(origin ui.Point, box ui.Rect) float32 {
	dx := max(abs32(origin.X-box.X), abs32(origin.X-(box.X+box.W)))
	dy := max(abs32(origin.Y-box.Y), abs32(origin.Y-(box.Y+box.H)))
	return float32(math.Hypot(float64(dx), float64(dy))) + revealEdgeFeather*2
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func clampOrigin(origin ui.Point, box ui.Rect) ui.Point {
	if origin == (ui.Point{}) {
		return ui.Point{X: box.X + box.W/2, Y: box.Y + box.H/2}
	}
	return origin
}

// rimEnvelope gently fades the wavefront highlight in at takeoff and out at arrival.
func rimEnvelope(progress float32) float32 {
	return float32(math.Sin(float64(min(1, max(0, progress))) * math.Pi))
}

// LiveRadialReveal drives an expanding circular reveal directly on a live
// entering layer (such as the Settings view entering over the cached workspace).
type LiveRadialReveal struct {
	active   bool
	origin   ui.Point
	rim      ui.Color
	started  time.Time
	duration time.Duration
}

// Start begins a live radial reveal expanding from origin over duration.
func (r *LiveRadialReveal) Start(origin ui.Point, duration time.Duration) {
	r.StartWithRim(origin, duration, ui.Color{})
}

// StartWithRim begins a live radial reveal with an optional subtle wavefront rim color.
func (r *LiveRadialReveal) StartWithRim(origin ui.Point, duration time.Duration, rim ui.Color) {
	if duration <= 0 {
		duration = RevealEnterDuration
	}
	r.active = true
	r.origin = origin
	r.rim = rim
	r.started = time.Time{}
	r.duration = duration
}

// Reset cancels any active reveal.
func (r *LiveRadialReveal) Reset() {
	*r = LiveRadialReveal{}
}

// Active reports whether the reveal is currently running.
func (r *LiveRadialReveal) Active() bool { return r.active }

// Effect advances the reveal clock for the current frame and returns a ui.Effect
// to attach to the entering layer, or nil once settled or under ReduceMotion.
func (r *LiveRadialReveal) Effect(c *ui.Context) ui.Effect {
	if !r.active {
		return nil
	}
	if c.Preferences().ReduceMotion || c.Instant() {
		r.Reset()
		return nil
	}
	now := c.Now()
	if r.started.IsZero() {
		r.started = now
	}
	elapsed := now.Sub(r.started)
	if elapsed >= r.duration {
		r.Reset()
		return nil
	}
	raw := max(float32(0), float32(elapsed)/float32(r.duration))
	progress := RevealEase(raw)
	c.AnimationFrame()
	rim := r.rim
	if rim.A > 0 {
		rim = rim.Alpha(float32(rim.A) / 255 * rimEnvelope(raw))
	}
	return radialLayerEffect{origin: r.origin, progress: progress, rim: rim}
}

type radialLayerEffect struct {
	origin   ui.Point
	progress float32
	rim      ui.Color
}

func (radialLayerEffect) EffectMargin() ui.Point { return ui.Point{} }

func (fx radialLayerEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	if content == nil || box.W <= 0 || box.H <= 0 {
		return
	}
	origin := clampOrigin(fx.origin, box)
	radius := maxRevealRadius(origin, box) * fx.progress
	if radius <= 0.5 {
		return
	}
	if p.Accelerated() {
		revealLayerShader.Effect(shader.Options{
			Uniforms: map[string]any{
				"Origin":   [2]float32{origin.X - box.X, origin.Y - box.Y},
				"Radius":   radius,
				"Feather":  revealEdgeFeather,
				"RimColor": fx.rim,
			},
		}).PaintEffect(p, box, content, inset)
		return
	}
	circle := (&ui.Path{}).Circle(origin.X, origin.Y, radius)
	p.ClipPath(circle, func() {
		p.Image(content, box, ui.FillBox)
	})
}

type snapshotPhase uint8

const (
	snapshotIdle snapshotPhase = iota
	snapshotCapturing
	snapshotRevealing
)

// SnapshotReveal captures one frame of the outgoing view into a GPU canvas and
// then reveals the live incoming view underneath with a radial mask transition.
type SnapshotReveal struct {
	phase        snapshotPhase
	mode         RevealMode
	origin       ui.Point
	rim          ui.Color
	duration     time.Duration
	started      time.Time
	captureGen   uint64
	paintedGen   uint64
	captureTicks int
	canvas       *ui.Canvas
	rawProgress  float32
	progress     float32
}

// BeginCapture schedules a 1-frame snapshot of the outgoing view before
// revealing the incoming view with mode centered at origin.
func (s *SnapshotReveal) BeginCapture(origin ui.Point, mode RevealMode, duration time.Duration) {
	s.BeginCaptureWithRim(origin, mode, duration, ui.Color{})
}

// BeginCaptureWithRim schedules a 1-frame snapshot reveal with an optional wavefront rim color.
func (s *SnapshotReveal) BeginCaptureWithRim(origin ui.Point, mode RevealMode, duration time.Duration, rim ui.Color) {
	if duration <= 0 {
		duration = ThemeRevealDuration
	}
	s.captureGen++
	s.phase = snapshotCapturing
	s.mode = mode
	s.origin = origin
	s.rim = rim
	s.duration = duration
	s.started = time.Time{}
	s.captureTicks = 0
	s.rawProgress = 0
	s.progress = 0
}

// Reset cancels any capture or active reveal, clears transient state,
// and releases the offscreen snapshot canvas.
func (s *SnapshotReveal) Reset() {
	s.phase = snapshotIdle
	s.started = time.Time{}
	s.captureTicks = 0
	s.rawProgress = 0
	s.progress = 0
	s.canvas = nil
}

// Capturing reports whether the current frame must render the outgoing view
// so its snapshot can be captured.
func (s *SnapshotReveal) Capturing() bool { return s.phase == snapshotCapturing }

// Revealing reports whether the radial snapshot overlay is currently animating.
func (s *SnapshotReveal) Revealing() bool { return s.phase == snapshotRevealing }

// Active reports whether a capture or reveal is in progress.
func (s *SnapshotReveal) Active() bool { return s.phase != snapshotIdle }

// Step advances the snapshot state machine at the start of a build pass.
// It returns true on the exact transition frame when capture completes and
// the caller should commit any deferred cleanup (such as closing settings).
func (s *SnapshotReveal) Step(c *ui.Context) (captureFinished bool) {
	if s.phase == snapshotIdle {
		return false
	}
	if c.Preferences().ReduceMotion || c.Instant() {
		wasCapturing := s.phase == snapshotCapturing
		s.Reset()
		return wasCapturing
	}
	switch s.phase {
	case snapshotCapturing:
		if s.paintedGen == s.captureGen && s.canvas != nil {
			s.phase = snapshotRevealing
			s.started = c.Now()
			s.rawProgress = 0
			s.progress = 0
			c.AnimationFrame()
			return true
		}
		s.captureTicks++
		if s.captureTicks > 4 {
			// Safety guard: never stay stuck in capture if the element was culled.
			s.Reset()
			return true
		}
		c.AnimationFrame()
		return false
	case snapshotRevealing:
		now := c.Now()
		if s.started.IsZero() {
			s.started = now
		}
		elapsed := now.Sub(s.started)
		if elapsed >= s.duration {
			s.Reset()
			return false
		}
		raw := max(float32(0), float32(elapsed)/float32(s.duration))
		s.rawProgress = raw
		s.progress = RevealEase(raw)
		c.AnimationFrame()
		return false
	}
	return false
}

// CaptureEffect returns the ui.Effect to attach to the root element while
// Capturing() is true. It blits the rendered frame into the snapshot canvas
// and draws the frame unchanged so there is no visual flash.
func (s *SnapshotReveal) CaptureEffect() ui.Effect {
	if s.phase != snapshotCapturing {
		return nil
	}
	return snapshotCaptureEffect{state: s, gen: s.captureGen}
}

type snapshotCaptureEffect struct {
	state *SnapshotReveal
	gen   uint64
}

func (snapshotCaptureEffect) EffectMargin() ui.Point { return ui.Point{} }

func (fx snapshotCaptureEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, _ ui.Point) {
	if content == nil || box.W <= 0 || box.H <= 0 {
		return
	}
	if fx.state != nil && fx.state.captureGen == fx.gen {
		w, h := content.Size()
		if w > 0 && h > 0 {
			if fx.state.canvas == nil {
				fx.state.canvas = ui.NewCanvas(w, h)
			} else if cw, ch := fx.state.canvas.Size(); cw != w || ch != h {
				fx.state.canvas = ui.NewCanvas(w, h)
			}
			fx.state.canvas.Draw(p, func(cp *ui.Painter) {
				cp.Image(content, ui.Rect{W: float32(w), H: float32(h)}, ui.FillBox)
			})
			fx.state.paintedGen = fx.gen
		}
	}
	p.Image(content, box, ui.FillBox)
}

type snapshotOverlayKey struct{}

// Overlay renders the non-interactive radial snapshot layer over the live view
// while Revealing() is true.
func (s *SnapshotReveal) Overlay(c *ui.Context) {
	if s.phase != snapshotRevealing || s.canvas == nil {
		return
	}
	bm := s.canvas.Bitmap()
	mode := s.mode
	origin := s.origin
	progress := s.progress
	rim := s.rim
	if rim.A > 0 {
		rim = rim.Alpha(float32(rim.A) / 255 * rimEnvelope(s.rawProgress))
	}
	ui.Box(c.Key(snapshotOverlayKey{})).Absolute().Top(0).Left(0).Right(0).Bottom(0).
		ZIndex(900).PassThrough().AccessHidden(true).
		Draw(func(p *ui.Painter, r ui.Rect) {
			if bm == nil || r.W <= 0 || r.H <= 0 {
				return
			}
			center := clampOrigin(origin, r)
			maxR := maxRevealRadius(center, r)
			switch mode {
			case RevealExpandHole:
				radius := maxR * progress
				if radius <= 0.5 {
					p.Image(bm, r, ui.FillBox)
					return
				}
				paintMaskedHole(p, r, bm, center, radius, rim)
			case RevealShrinkDisc:
				radius := maxR * (1 - progress)
				if radius <= 0.5 {
					return
				}
				paintMaskedDisc(p, r, bm, center, radius, rim)
			}
		})
}

func paintMaskedDisc(p *ui.Painter, box ui.Rect, bm *ui.Bitmap, origin ui.Point, radius float32, rim ui.Color) {
	if p.Accelerated() {
		revealDiscShader.Draw(p, box, shader.Options{
			Images: [4]*ui.Bitmap{bm},
			Uniforms: map[string]any{
				"Origin":   [2]float32{origin.X - box.X, origin.Y - box.Y},
				"Radius":   radius,
				"Feather":  revealEdgeFeather,
				"RimColor": rim,
			},
		})
		return
	}
	circle := (&ui.Path{}).Circle(origin.X, origin.Y, radius)
	p.ClipPath(circle, func() {
		p.Image(bm, box, ui.FillBox)
	})
}

func paintMaskedHole(p *ui.Painter, box ui.Rect, bm *ui.Bitmap, origin ui.Point, radius float32, rim ui.Color) {
	if p.Accelerated() {
		revealHoleShader.Draw(p, box, shader.Options{
			Images: [4]*ui.Bitmap{bm},
			Uniforms: map[string]any{
				"Origin":   [2]float32{origin.X - box.X, origin.Y - box.Y},
				"Radius":   radius,
				"Feather":  revealEdgeFeather,
				"RimColor": rim,
			},
		})
		return
	}
	hole := (&ui.Path{}).
		MoveTo(box.X, box.Y).
		LineTo(box.X+box.W, box.Y).
		LineTo(box.X+box.W, box.Y+box.H).
		LineTo(box.X, box.Y+box.H).
		Close().
		Circle(origin.X, origin.Y, radius).
		FillRule(ui.EvenOdd)
	p.ClipPath(hole, func() {
		p.Image(bm, box, ui.FillBox)
	})
}
