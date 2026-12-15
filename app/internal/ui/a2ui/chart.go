package a2ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

func chartPalette(t *ui.Theme) []ui.Color {
	return []ui.Color{
		t.Accent,
		t.Success,
		t.Warning,
		ui.RGB(139, 92, 246), // violet
		ui.RGB(6, 182, 212),  // cyan
		ui.RGB(236, 72, 153), // pink
		t.Danger,
		ui.RGB(99, 102, 241), // indigo
	}
}

func parseSafeHexColor(s string) (ui.Color, bool) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "#"))
	switch len(s) {
	case 3:
		r, e1 := strconv.ParseUint(s[0:1]+s[0:1], 16, 8)
		g, e2 := strconv.ParseUint(s[1:2]+s[1:2], 16, 8)
		b, e3 := strconv.ParseUint(s[2:3]+s[2:3], 16, 8)
		if e1 != nil || e2 != nil || e3 != nil {
			return ui.Color{}, false
		}
		return ui.RGB(uint8(r), uint8(g), uint8(b)), true
	case 6:
		r, e1 := strconv.ParseUint(s[0:2], 16, 8)
		g, e2 := strconv.ParseUint(s[2:4], 16, 8)
		b, e3 := strconv.ParseUint(s[4:6], 16, 8)
		if e1 != nil || e2 != nil || e3 != nil {
			return ui.Color{}, false
		}
		return ui.RGB(uint8(r), uint8(g), uint8(b)), true
	case 8:
		r, e1 := strconv.ParseUint(s[0:2], 16, 8)
		g, e2 := strconv.ParseUint(s[2:4], 16, 8)
		b, e3 := strconv.ParseUint(s[4:6], 16, 8)
		a, e4 := strconv.ParseUint(s[6:8], 16, 8)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
			return ui.Color{}, false
		}
		return ui.RGBA(uint8(r), uint8(g), uint8(b), float32(a)/255), true
	default:
		return ui.Color{}, false
	}
}

type resolvedSeries struct {
	name   string
	values []float64
	color  ui.Color
}

func (p *passContext) resolveChartSeries(t *ui.Theme, comp proto.Component, scope string) []resolvedSeries {
	palette := chartPalette(t)
	rawSeries := proto.ParseChartSeries(comp.Props["series"])
	var out []resolvedSeries
	if len(rawSeries) > 0 {
		for i, s := range rawSeries {
			vals := p.surf.ResolveNumberList(s.Values, scope)
			if len(vals) == 0 {
				continue
			}
			col := palette[i%len(palette)]
			if c, ok := parseSafeHexColor(s.Color); ok {
				col = c
			}
			name := strings.TrimSpace(p.surf.ResolveString(s.Name, scope))
			if name == "" {
				name = fmt.Sprintf("Series %d", i+1)
			}
			out = append(out, resolvedSeries{name: name, values: vals, color: col})
		}
		return out
	}
	if vals := p.surf.ResolveNumberList(comp.Props["values"], scope); len(vals) > 0 {
		name := strings.TrimSpace(p.surf.ResolveString(comp.Props["title"], scope))
		if name == "" {
			name = "Value"
		}
		out = append(out, resolvedSeries{name: name, values: vals, color: palette[0]})
	}
	return out
}

func formatChartValue(v float64, unit string) string {
	var num string
	if math.Trunc(v) == v {
		num = strconv.FormatInt(int64(v), 10)
	} else {
		num = strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64)
	}
	if unit == "" {
		return num
	}
	if unit == "$" || unit == "¥" || unit == "€" || unit == "£" {
		return unit + num
	}
	return num + unit
}

func (p *passContext) renderChart(c *ui.Context, comp proto.Component, scope string, titleInTab bool) {
	t := c.Theme()
	variant, _ := comp.Props["variant"].(string)
	if variant == "" {
		variant = "bar"
	}
	title := strings.TrimSpace(p.surf.ResolveString(comp.Props["title"], scope))
	unit := strings.TrimSpace(p.surf.ResolveString(comp.Props["unit"], scope))
	labels := p.surf.ResolveStringList(comp.Props["labels"], scope)
	series := p.resolveChartSeries(t, comp, scope)
	if len(series) == 0 {
		return
	}

	stacked, _ := comp.Props["stacked"].(bool)
	curveName, _ := comp.Props["curve"].(string)
	showLegend := len(series) > 1 || variant == "pie" || variant == "donut"
	if v, ok := comp.Props["showLegend"].(bool); ok {
		showLegend = v
	}

	// Ensure labels cover all data points.
	pointCount := 0
	for _, s := range series {
		if len(s.values) > pointCount {
			pointCount = len(s.values)
		}
	}
	if pointCount == 0 {
		return
	}
	for len(labels) < pointCount {
		labels = append(labels, strconv.Itoa(len(labels)+1))
	}
	labels = labels[:pointCount]

	wrap := ui.Column(c.Key(p.key(comp.ID, scope, "chart-wrap"))).FillWidth().Gap(t.Space(2))
	p.applyWeight(wrap, comp)
	p.applyAccessibility(wrap, comp, scope)

	wrap.Children(func() {
		if title != "" && !titleInTab {
			ui.Text(c, title).Bold().FontSize(t.Rem(1.0))
		}
		switch variant {
		case "pie", "donut":
			p.renderPieChart(c, comp, scope, title, labels, series[0].values, unit, variant == "donut", showLegend)
		case "line", "area":
			p.renderCartesianLineOrArea(c, comp, scope, title, labels, series, unit, variant == "area", stacked, curveName, showLegend)
		default:
			p.renderBarChart(c, comp, scope, title, labels, series, unit, stacked, showLegend)
		}
	})
}

// Keep the data points and selection targets, thinning only labels when
// there isn't enough space to draw each one without colliding.
func (p *passContext) axisLabels(c *ui.Context, ticks []chart.Tick) []chart.Tick {
	t := c.Theme()
	if len(ticks) < 2 {
		return ticks
	}
	room := max(t.Rem(4), p.width-t.Rem(6))
	widest := t.Rem(1)
	for _, tick := range ticks {
		if len(tick.Label) > 128 {
			widest = room
			break
		}
		w, _ := c.MeasureText(0, ui.Span{Text: tick.Label, Size: t.Rem(.78)})
		widest = max(widest, w)
	}
	step := int(math.Ceil(float64((widest + t.Space(1)) * float32(len(ticks)) / room)))
	if step <= 1 {
		return ticks
	}
	out := make([]chart.Tick, 0, len(ticks)/step+1)
	for i := 0; i < len(ticks); i += step {
		out = append(out, ticks[i])
	}
	return out
}

func (p *passContext) renderChartLegend(c *ui.Context, series []resolvedSeries) {
	t := c.Theme()
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(3)).AlignItems(ui.Center).Children(func() {
		for _, s := range series {
			ui.Row(c).Gap(t.Space(1.25)).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(t.Rem(0.65), t.Rem(0.65)).Radius(t.Rem(0.2)).Background(s.color)
				ui.Text(c, s.name).FontSize(t.Rem(0.85)).TextColor(t.TextMuted)
			})
		}
	})
}

func (p *passContext) chartSelectionPtr(comp proto.Component, scope string) *int {
	key := widgetKey{comp.ID, scope, comp.Component}
	sel, _ := p.st.widgets[key].(*int)
	if sel == nil {
		v := -1
		sel = &v
		p.st.widgets[key] = sel
	}
	return sel
}
