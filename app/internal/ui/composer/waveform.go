package composer

import (
	"math"
	"sync"

	"github.com/egoist/mygo/ui"
)

// WaveformMode describes the visual state of the composer voice waveform.
type WaveformMode uint8

const (
	WaveformIdle WaveformMode = iota
	WaveformConnecting
	WaveformRecording
	WaveformProcessing
)

const (
	waveformCapacity = 256
	waveformBarW     = float32(2.2)
	waveformBarGap   = float32(2.8)
	waveformBarStep  = waveformBarW + waveformBarGap
	waveformFadeFrac = float32(0.14)
	waveformFPS      = 30
)

// Waveform stores a bounded ring buffer of normalized microphone levels [0, 1].
// Push is safe to call from an audio capture goroutine while Draw paints on the
// UI thread.
type Waveform struct {
	mu       sync.Mutex
	samples  [waveformCapacity]float32
	head     int
	count    int
	smoothed float32
}

// NewWaveform creates an empty waveform buffer ready for live audio levels.
func NewWaveform() *Waveform { return &Waveform{} }

// Push records the next normalized audio amplitude in [0, 1] with fast attack
// and smooth release so speech contours flow organically across bars.
func (w *Waveform) Push(level float32) {
	if w == nil {
		return
	}
	if level < 0 {
		level = 0
	} else if level > 1 {
		level = 1
	}
	w.mu.Lock()
	if level > w.smoothed {
		w.smoothed += (level - w.smoothed) * 0.72
	} else {
		w.smoothed += (level - w.smoothed) * 0.42
	}
	if w.smoothed < 0.01 {
		w.smoothed = 0
	}
	w.samples[w.head] = w.smoothed
	w.head = (w.head + 1) % len(w.samples)
	if w.count < len(w.samples) {
		w.count++
	}
	w.mu.Unlock()
}

// Snapshot fills dst in chronological order (oldest on the left, newest on the
// right), leaving any older unfilled leading slots at zero.
func (w *Waveform) Snapshot(dst []float32) {
	clear(dst)
	if w == nil || len(dst) == 0 {
		return
	}
	w.mu.Lock()
	n := min(len(dst), w.count)
	start := (w.head - n + len(w.samples)) % len(w.samples)
	offset := len(dst) - n
	for i := range n {
		dst[offset+i] = w.samples[(start+i)%len(w.samples)]
	}
	w.mu.Unlock()
}

// WaveformView paints a centered horizontal strip of rounded capsule bars that
// fade into baseline dots during silence and dissolve smoothly at both edges.
func WaveformView(c *ui.Context, wave *Waveform, mode WaveformMode, height float32, label string) ui.Element {
	reduceMotion := c.Preferences().ReduceMotion
	ink := c.Theme().Text
	box := ui.Box(c.Key("waveform")).FillWidth().Height(height)
	if label != "" {
		box.Label(label)
	}
	return box.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		switch mode {
		case WaveformRecording:
			p.AnimationFrameRate(waveformFPS)
		case WaveformConnecting, WaveformProcessing:
			if !reduceMotion {
				p.AnimationFrameRate(waveformFPS)
			}
		}

		bars := min(max(int((r.W+waveformBarGap)/waveformBarStep), 1), waveformCapacity)
		totalW := float32(bars)*waveformBarStep - waveformBarGap
		startX := r.X + (r.W-totalW)/2
		cy := r.Y + r.H/2
		minH := waveformBarW
		maxH := max(minH, r.H*0.80)

		var raw, smooth [waveformCapacity]float32
		wave.Snapshot(raw[:bars])
		for i := range bars {
			v := raw[i] * 0.64
			if i > 0 {
				v += raw[i-1] * 0.18
			}
			if i+1 < bars {
				v += raw[i+1] * 0.18
			}
			smooth[i] = min(v, 1)
		}

		nowMs := p.Now().UnixMilli()
		connectPhase := float64(nowMs%1600) / 1600.0 * 2 * math.Pi
		shimmerPos := float32(nowMs%1400) / 1400.0

		for i := range bars {
			x := startX + float32(i)*waveformBarStep
			u := (x + waveformBarW/2 - r.X) / r.W
			edgeFade := smoothstep01(u/waveformFadeFrac) * smoothstep01((1-u)/waveformFadeFrac)
			if edgeFade <= 0.005 {
				continue
			}

			var amp, baseAlpha float32
			switch mode {
			case WaveformRecording:
				amp = smooth[i]
				baseAlpha = 0.26 + 0.70*min(1, amp*1.85)
			case WaveformConnecting:
				if !reduceMotion {
					waveVal := float32(0.5 + 0.5*math.Sin(connectPhase-float64(u)*math.Pi*3))
					amp = 0.03 * waveVal
					baseAlpha = 0.20 + 0.22*waveVal
				} else {
					baseAlpha = 0.26
				}
			case WaveformProcessing:
				amp = smooth[i] * 0.42
				if !reduceMotion {
					dist := u - shimmerPos
					if dist < 0 {
						dist = -dist
					}
					shimmer := max(0, 1-dist/0.22)
					shimmer *= shimmer
					amp = min(1, amp*(0.65+0.35*shimmer)+0.04*shimmer)
					baseAlpha = 0.22 + 0.28*min(1, amp*1.5) + 0.36*shimmer
				} else {
					baseAlpha = 0.24 + 0.24*amp
				}
			default: // WaveformIdle
				amp = smooth[i] * 0.35
				baseAlpha = 0.20 + 0.22*amp
			}

			alpha := baseAlpha * edgeFade
			if alpha < 0.01 {
				continue
			}
			barH := minH + amp*(maxH-minH)
			p.Fill(ui.Rect{X: x, Y: cy - barH/2, W: waveformBarW, H: barH}, ink.Alpha(alpha), waveformBarW/2)
		}
	})
}

func smoothstep01(t float32) float32 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return t * t * (3 - 2*t)
}
