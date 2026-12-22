package surface

import (
	"bytes"
	"image/png"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
)

func pngBytes(t *testing.T, tt *ui.Tester) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, tt.Image()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestChartMouseHoverCrosshairAndTooltip(t *testing.T) {
	item := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Column","children":["c1","c2"]},{"id":"c1","component":"Chart","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","kind":"line","labels":["12/09","12/10","12/11","12/12","12/13"],"series":[{"name":"Close","data":[62.4,63.8,65.07,64.1,68.2]}]},{"id":"c2","component":"Text","text":"FooterSentinel"}],"dataModel":{}}}`)
	var s State
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, &s, Options{Item: item})
	}, 640, 480)
	tt.Advance(time.Second)
	if tt.FramePending() {
		t.Fatal("chart did not settle after entrance animation")
	}

	plot, ok := tt.Find("line")
	if !ok || plot.W <= 0 || plot.H <= 0 {
		t.Fatalf("missing chart plot bounds: %+v", plot)
	}
	footerBefore, ok := tt.Find("FooterSentinel")
	if !ok {
		t.Fatal("missing footer sentinel")
	}
	if tt.HasText("65.07") {
		t.Fatalf("tooltip value should not be visible at rest: %v", tt.Texts())
	}
	idlePNG := pngBytes(t, tt)

	// Hover middle point (index 2: 12/11 -> 65.07).
	midX := plot.X + plot.W*0.5
	midY := plot.Y + plot.H*0.5
	tt.Move(midX, midY)
	if !tt.HasText("65.07") || !tt.HasText("Close") {
		t.Fatalf("expected hover tooltip with 65.07 and Close, texts=%v", tt.Texts())
	}
	if tt.Cursor() != ui.CursorCrosshair {
		t.Fatalf("expected crosshair cursor, got %v", tt.Cursor())
	}
	tipInfo, ok := tt.AccessByRole(ui.RoleTooltip, "")
	if !ok {
		t.Fatalf("expected tooltip role element while hovering")
	}
	if tipInfo.Bounds.X < 0 || tipInfo.Bounds.X+tipInfo.Bounds.W > 640 {
		t.Fatalf("tooltip overflowed window horizontally: %+v", tipInfo.Bounds)
	}
	// Hovering must not shift layout height below the chart.
	footerHover, _ := tt.Find("FooterSentinel")
	if math.Abs(float64(footerHover.Y-footerBefore.Y)) > 0.5 {
		t.Fatalf("hover shifted footer Y: got %.2f want %.2f", footerHover.Y, footerBefore.Y)
	}
	hoverPNG := pngBytes(t, tt)
	if bytes.Equal(idlePNG, hoverPNG) {
		t.Fatal("expected crosshair/marker/tooltip pixels to differ from idle state")
	}

	// Move to rightmost point (index 4: 12/13 -> 68.2) and verify tooltip flips inside window.
	rightX := plot.X + plot.W*0.92
	tt.Move(rightX, midY)
	if !tt.HasText("68.2") || tt.HasText("65.07") {
		t.Fatalf("expected tooltip to follow mouse to 68.2, texts=%v", tt.Texts())
	}
	rightTip, ok := tt.AccessByRole(ui.RoleTooltip, "")
	if !ok || rightTip.Bounds.X < 0 || rightTip.Bounds.X+rightTip.Bounds.W > 640 {
		t.Fatalf("right-edge tooltip overflowed window: ok=%v bounds=%+v", ok, rightTip.Bounds)
	}
	// On the right half of the plot, tooltip flips to the left of the active point.
	if rightTip.Bounds.X+rightTip.Bounds.W > rightX+4 {
		t.Fatalf("expected right-half tooltip to flip left of %.1f, got %+v", rightX, rightTip.Bounds)
	}

	// Leave the chart: floating tooltip hides automatically.
	tt.Move(4, 4)
	if tt.HasText("68.2") {
		t.Fatalf("expected tooltip to hide when mouse leaves plot, texts=%v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTooltip, ""); ok {
		t.Fatal("expected no tooltip role after mouse leaves plot")
	}
	if tt.FramePending() {
		t.Fatal("chart kept asking for frames after mouse left")
	}
}

func TestChartStacksAndAxisFormatting(t *testing.T) {
	var r renderer
	data := props{"kind": "bar", "stacked": true, "series": []any{[]any{2, 3}, props{"values": []any{6, -2}, "accent": "brand"}}}
	r.t = &ui.Theme{}
	sets, _, bars := r.chartSeries(data)
	if l, h := sets[1].bounds(1); l != 0 || h != -2 || bars != 1 {
		t.Fatal(l, h, bars)
	}
	data["stackMode"] = "normalized"
	sets, _, _ = r.chartSeries(data)
	if l, h := sets[1].bounds(0); l != .25 || h != 1 {
		t.Fatal(l, h)
	}
	data["stackMode"] = "none"
	sets, _, bars = r.chartSeries(data)
	if sets[1].segments != nil || bars != 2 {
		t.Fatal(bars)
	}
	if (valueAxis{format: "percent"}).text(.25) != "25%" || (valueAxis{format: "compact", unit: "m"}).text(1200) != "1.2Km" {
		t.Fatal("formatting")
	}
}

func TestChartClickPinToggleAndKeyboard(t *testing.T) {
	item := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Chart","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","kind":"area","labels":["Mon","Tue","Wed"],"series":[{"name":"Rev","data":[10,25,18]}]}],"dataModel":{}}}`)
	var s State
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, &s, Options{Item: item})
	}, 520, 420)
	tt.UseScreenReader()
	tt.Advance(time.Second)

	plot, ok := tt.Find("area")
	if !ok {
		t.Fatal("missing area plot")
	}
	// Click middle point (index 1: Tue -> 25), then move mouse out.
	tt.ClickAt(plot.X+plot.W*0.5, plot.Y+plot.H*0.5)
	tt.Move(4, 4)
	if !tt.HasText("Tue   ·   25") {
		t.Fatalf("expected pinned readout after click, texts=%v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTooltip, ""); ok {
		t.Fatal("floating tooltip should stay hidden after mouse leaves even when pinned")
	}

	// Keyboard navigation moves selection, shows tooltip, and announces to screen readers.
	tt.Announcements() // drain any prior announcements
	tt.Key(0, ui.KeyRight)
	if !tt.HasText("18") {
		t.Fatalf("expected KeyRight to move to Wed (18), texts=%v", tt.Texts())
	}
	if got := tt.Announcements(); len(got) == 0 {
		t.Fatal("expected screen reader announcement on keyboard chart navigation")
	}
	tt.Key(0, ui.KeyHome)
	if !tt.HasText("10") {
		t.Fatalf("expected KeyHome to move to Mon (10), texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if _, visible := tt.AccessByRole(ui.RoleTooltip, ""); visible || tt.HasText("Tue   ·   25") {
		t.Fatalf("expected Escape to clear tooltip and pin, texts=%v", tt.Texts())
	}

	// Click to pin, click same point again to unpin.
	tt.ClickAt(plot.X+plot.W*0.5, plot.Y+plot.H*0.5)
	tt.Move(4, 4)
	if !tt.HasText("Tue   ·   25") {
		t.Fatalf("expected pin on first click, texts=%v", tt.Texts())
	}
	tt.ClickAt(plot.X+plot.W*0.5, plot.Y+plot.H*0.5)
	tt.Move(4, 4)
	if tt.HasText("Tue   ·   25") {
		t.Fatalf("expected second click on same point to unpin, texts=%v", tt.Texts())
	}
}

func TestChartStackedBarAndDonutHover(t *testing.T) {
	item := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Column","children":["c1","c2"]},{"id":"c1","component":"Chart","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","kind":"bar","stacked":true,"labels":["Q1","Q2"],"series":[{"name":"Alpha","data":[12,20]},{"name":"Beta","data":[8,15]}]},{"id":"c2","component":"Chart","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","kind":"donut","labels":["North","South"],"data":[25,75]}],"dataModel":{}}}`)
	var s State
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, &s, Options{Item: item})
	}, 600, 680)
	tt.Advance(time.Second)

	barPlot, ok := tt.Find("bar")
	if !ok {
		t.Fatal("missing bar plot")
	}
	// Hover Q2 (right half): should show Alpha 20, Beta 15, and stacked sum 35.
	tt.Move(barPlot.X+barPlot.W*0.75, barPlot.Y+barPlot.H*0.5)
	for _, want := range []string{"Alpha", "20", "Beta", "15", "35"} {
		if !tt.HasText(want) {
			t.Fatalf("stacked bar tooltip missing %q, texts=%v", want, tt.Texts())
		}
	}

	donutPlot, ok := tt.Find("donut")
	if !ok {
		t.Fatal("missing donut plot")
	}
	cx := donutPlot.X + donutPlot.W/2
	cy := donutPlot.Y + donutPlot.H/2
	rad := min(donutPlot.W, donutPlot.H) * 0.46

	// Hover center hole: no tooltip should appear.
	tt.Move(cx, cy)
	if _, ok := tt.AccessByRole(ui.RoleTooltip, ""); ok {
		t.Fatalf("expected no tooltip in donut center hole, texts=%v", tt.Texts())
	}

	// Hover top-right slice (North: 25 = 25.0%, 0..90 deg clockwise from 12 o'clock).
	tt.Move(cx+rad*0.55, cy-rad*0.55)
	if !tt.HasText("25 (25.0%)") {
		t.Fatalf("expected donut hover tooltip with percentage, texts=%v", tt.Texts())
	}
	if tt.Cursor() != ui.CursorPointer {
		t.Fatalf("expected pointer cursor on donut, got %v", tt.Cursor())
	}

	// Move outside donut circle: tooltip hides.
	tt.Move(donutPlot.X+4, donutPlot.Y+4)
	if tt.HasText("25 (25.0%)") {
		t.Fatalf("expected donut tooltip to hide outside ring, texts=%v", tt.Texts())
	}
}

func TestChartMacTrackpadHoverAndClick(t *testing.T) {
	prevTouchOS, prevHasTouch := isTouchOS, hasTouchscreen
	isTouchOS, hasTouchscreen = false, false
	t.Cleanup(func() { isTouchOS, hasTouchscreen = prevTouchOS, prevHasTouch })

	item := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Chart","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","kind":"line","labels":["11/30","12/1","12/2","12/3","12/4"],"data":[72.72,71.84,73.6,72.84,67.52]}],"dataModel":{}}}`)
	var s State
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, &s, Options{Item: item})
	}, 600, 400)
	tt.Advance(time.Second)

	plot, ok := tt.Find("line")
	if !ok {
		t.Fatal("missing line plot")
	}
	// macOS AppKit tags MacBook/Magic Trackpad mouse events as NSEventSubtypeTouch (PointerTouch).
	tt.UsePointer(ui.PointerTouch, 0)
	tt.Move(plot.X+plot.W*0.5, plot.Y+plot.H*0.5)
	if !tt.HasText("73.6") || !tt.HasText("12/2") {
		t.Fatalf("expected trackpad hover tooltip on macOS, texts=%v", tt.Texts())
	}
	tt.Move(plot.X+plot.W*0.9, plot.Y+plot.H*0.5)
	if !tt.HasText("67.52") || tt.HasText("73.6") {
		t.Fatalf("expected trackpad hover to follow movement, texts=%v", tt.Texts())
	}
	tt.ClickAt(plot.X+plot.W*0.5, plot.Y+plot.H*0.5)
	tt.Move(4, 4)
	if !tt.HasText("12/2   ·   73.6") {
		t.Fatalf("expected trackpad click to pin readout, texts=%v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTooltip, ""); ok {
		t.Fatal("expected floating tooltip to hide when trackpad pointer leaves plot")
	}
}

func TestChartMobileTouchLongPressScrubAndScroll(t *testing.T) {
	prevTouchOS, prevHasTouch := isTouchOS, hasTouchscreen
	isTouchOS, hasTouchscreen = true, true
	t.Cleanup(func() { isTouchOS, hasTouchscreen = prevTouchOS, prevHasTouch })
	item := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Column","children":["c1","c2"]},{"id":"c1","component":"Chart","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","kind":"line","labels":["D1","D2","D3","D4","D5"],"series":[{"name":"Price","data":[101,105,112,108,120]}]},{"id":"c2","component":"Text","text":"Spacer"}],"dataModel":{}}}`)
	var s State
	var scroll ui.ScrollState
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Scroll(c).Fill().TrackScroll(&scroll).Children(func() {
			View(c, &s, Options{Item: item})
			ui.Box(c).Height(900).Shrink(0)
		})
	}, 375, 560)
	tt.Advance(time.Second)

	plot, ok := tt.Find("line")
	if !ok {
		t.Fatal("missing line plot")
	}
	midY := plot.Y + plot.H*0.5

	// 1. Long-press (350ms+) activates scrubbing and follows finger moves without scrolling.
	startX := plot.X + plot.W*0.1
	tt.FingerDown(startX, midY)
	tt.Advance(200 * time.Millisecond)
	if tt.HasText("101") {
		t.Fatalf("scrub tooltip should not show before long-press threshold, texts=%v", tt.Texts())
	}
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("101") {
		t.Fatalf("expected long-press scrub tooltip to show 101, texts=%v", tt.Texts())
	}
	// Slide finger diagonally (both X and Y) while scrubbing: must follow data, not scroll.
	tt.FingerMove(plot.X+plot.W*0.5, midY-25)
	if !tt.HasText("112") || scroll.Y != 0 {
		t.Fatalf("expected scrub move to show 112 without scrolling, scroll.Y=%.1f texts=%v", scroll.Y, tt.Texts())
	}
	tipInfo, ok := tt.AccessByRole(ui.RoleTooltip, "")
	if !ok || tipInfo.Bounds.X < 0 || tipInfo.Bounds.X+tipInfo.Bounds.W > 375 {
		t.Fatalf("mobile tooltip should stay within 375px width: ok=%v bounds=%+v", ok, tipInfo.Bounds)
	}
	tt.FingerMove(plot.X+plot.W*0.9, midY+20)
	if !tt.HasText("120") || scroll.Y != 0 {
		t.Fatalf("expected scrub move to show 120 without scrolling, scroll.Y=%.1f texts=%v", scroll.Y, tt.Texts())
	}
	tt.FingerUp(plot.X+plot.W*0.9, midY+20)
	tt.Advance(time.Second)
	if _, visible := tt.AccessByRole(ui.RoleTooltip, ""); visible || tt.HasText("D5   ·   120") {
		t.Fatalf("expected scrub tooltip to hide and not pin on lift, texts=%v", tt.Texts())
	}
	if tt.FramePending() {
		t.Fatal("chart did not settle after touch scrub ended")
	}

	// 2. Direct horizontal slide scrubs immediately without waiting for long-press.
	tt.FingerDown(plot.X+plot.W*0.15, midY)
	tt.Advance(16 * time.Millisecond)
	tt.FingerMove(plot.X+plot.W*0.5, midY)
	if !tt.HasText("112") || scroll.Y != 0 {
		t.Fatalf("expected horizontal slide to scrub to 112, scroll.Y=%.1f texts=%v", scroll.Y, tt.Texts())
	}
	tt.FingerUp(plot.X+plot.W*0.5, midY)
	if tt.HasText("112") {
		t.Fatalf("expected horizontal scrub tooltip to hide on lift, texts=%v", tt.Texts())
	}

	// 3. Quick tap pins the point cleanly.
	tt.FingerDown(plot.X+plot.W*0.5, midY)
	tt.Advance(40 * time.Millisecond)
	tt.FingerUp(plot.X+plot.W*0.5, midY)
	if !tt.HasText("D3   ·   112") {
		t.Fatalf("expected quick tap to pin D3 · 112, texts=%v", tt.Texts())
	}

	// 4. Vertical swipe over the chart still scrolls the outer feed.
	tt.FingerDown(plot.X+plot.W*0.5, midY)
	tt.Advance(16 * time.Millisecond)
	tt.FingerMove(plot.X+plot.W*0.5, midY-30)
	tt.Advance(16 * time.Millisecond)
	tt.FingerMove(plot.X+plot.W*0.5, midY-70)
	tt.FingerUp(plot.X+plot.W*0.5, midY-70)
	tt.Advance(time.Second)
	if scroll.Y <= 0 {
		t.Fatalf("expected vertical swipe on chart to scroll outer Scroll, got scroll.Y=%.1f", scroll.Y)
	}
	if _, ok := tt.AccessByRole(ui.RoleTooltip, ""); ok {
		t.Fatal("vertical scroll should not leave a floating tooltip visible")
	}
}

func TestChartScalesAndSampling(t *testing.T) {
	for _, kind := range []string{"line", "area", "scatter", "range", "bar"} {
		s := series{kind: kind, values: []float64{101, 103, 102}}
		if kind == "range" {
			s.low = []float64{99, 100, 98}
		}
		axis := func(p props) valueAxis { return buildAxis(p, 0, []series{s}, nil, nil, nil) }
		a := axis(nil)
		if len(a.ticks) < 2 || (a.ticks[0].Value == 0) != (kind == "bar") {
			t.Error(kind, a.ticks)
		}
		if axis(props{"zeroBaseline": true}).ticks[0].Value != 0 || axis(props{"zeroBaseline": false}).ticks[0].Value == 0 {
			t.Error(kind)
		}
		if a := axis(props{"min": 100, "max": 104}); a.scale.At(102) != .5 {
			t.Fatal(a)
		}
	}
	for _, tc := range []struct {
		scale string
		v     []float64
		mid   float64
		want  chartScale
	}{
		{"log", []float64{1, 100}, 10, chart.Log{}}, {"log", []float64{-2, 2}, 0, chart.Linear{}}, {"symlog", []float64{-100, 100}, 0, chart.SymLog{}},
	} {
		a := buildAxis(props{"scale": tc.scale}, 0, []series{{kind: "line", values: tc.v}}, nil, nil, nil)
		if a.scale.At(tc.mid) != .5 || reflect.TypeOf(a.scale) != reflect.TypeOf(tc.want) {
			t.Fatal(tc, a)
		}
	}
	x, lo, hi := make([]float32, 5000), make([]float32, 5000), make([]float32, 5000)
	for i := range x {
		x[i] = float32(i) / 5000
	}
	lo[305] = -1
	hi[306] = 1
	sx, sl, sh := sampleChart(x, lo, hi, 100)
	if len(sx) > 410 || !slices.Contains(sl, float32(-1)) || !slices.Contains(sh, float32(1)) {
		t.Fatal(len(sx))
	}
}

func TestChartMixedLayersAndLinkage(t *testing.T) {
	item := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Column","children":["c1","c2","c3"]},{"id":"c1","component":"Hero","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","title":"Selection"},{"id":"c2","component":"Chart","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","kind":"line","labels":["A","B","C"],"curve":"smooth","yAxis":{"unit":"ms","ticks":4},"xAxis":{"label":"Sample","ticks":2},"yAxisRight":{"scale":"log","unit":"kg","zeroBaseline":false},"series":[{"name":"Time","data":[102,106,104]},{"type":"range","data":[[100,104],{"low":104,"high":108},[103,105]]},{"type":"bar","axis":"right","values":[1,10,100]},{"type":"scatter","data":[103,105,101]},{"type":"area","curve":"step","values":[101,102,103]}],"bands":[{"axis":"x","from":0,"to":1,"label":"Test window"},{"from":101,"to":104,"tone":"warning"}],"annotations":[{"index":1,"label":"Peak"}],"referenceLines":[{"axis":"right","value":50,"label":"Limit"}],"autoExtrema":true,"value":{"@path":"/selected"}},{"id":"c3","component":"Text","text":{"@call":"formatString","args":{"value":"Selected ${/selected}"}}}],"dataModel":{"selected":1,"rows":[{"name":"North"},{"name":"South"},{"name":"West"}]}}}`)
	for _, width := range []int{375, 760} {
		for _, dark := range []bool{false, true} {
			var state State
			tt := ui.NewTester(func(c *ui.Context) { View(c, &state, Options{Item: item}) }, width, 700)
			tt.SetDark(dark)
			tt.Advance(time.Second)
			for _, want := range []string{"Selection", "Selected 1", "B   ·   106ms", "100ms", "100kg", "Peak", "Sample", "Test window", "Limit"} {
				if !tt.HasText(want) {
					t.Fatalf("missing %q: %v", want, tt.Texts())
				}
			}
			plot, ok := tt.Find("line")
			if !ok || plot.W < 140 || plot.X+plot.W > float32(width) {
				t.Fatal(plot)
			}
			for _, tick := range []string{"100ms", "100kg", "A", "Peak", "102ms", "106ms"} {
				box, ok := tt.Find(tick)
				if !ok || box.W <= 0 || box.H <= 0 || box.X < 0 || box.X+box.W > float32(width) {
					t.Fatalf("label %q not visibly laid out: ok=%v box=%+v", tick, ok, box)
				}
			}
			x, y := plot.X+plot.W*.85, plot.Y+plot.H*.5
			tt.Move(x, y)
			if !tt.HasText("103ms–105ms") || !tt.HasText("Selected 1") {
				t.Fatal(tt.Texts())
			}
			if tip, ok := tt.AccessByRole(ui.RoleTooltip, ""); !ok || tip.Bounds.X < 0 || tip.Bounds.X+tip.Bounds.W > float32(width) {
				t.Fatal(tip)
			}
			tt.ClickAt(x, y)
			tt.Move(1, 1)
			if state.data["selected"] != 2 || !tt.HasText("Selected 2") {
				t.Fatal(tt.Texts())
			}
			tt.Key(0, ui.KeyHome)
			if state.data["selected"] != 0 || !tt.HasText("Selected 0") {
				t.Fatal(tt.Texts())
			}
			tt.Key(0, ui.KeyEscape)
			tt.Advance(time.Second)
			if state.data["selected"] != nil || !tt.HasText("Selected ") || tt.FramePending() {
				t.Fatal(tt.Texts())
			}
		}
	}
}
