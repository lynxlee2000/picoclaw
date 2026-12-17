package a2ui

import (
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/netimage"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

// Single-line headings share typography with the legacy h1..h5 variants.
// Keep multiline documents together so Markdown can lay out the blocks.
func textHeading(text, variant string) (string, int) {
	if len(variant) == 2 && variant[0] == 'h' && variant[1] >= '1' && variant[1] <= '5' {
		return text, int(variant[1] - '0')
	}
	if markdownHeading(text) && !strings.Contains(text, "\n") {
		rest := strings.TrimLeft(text, "#")
		return strings.TrimSpace(rest), len(text) - len(rest)
	}
	return text, 0
}

func markdownHeading(text string) bool {
	rest := strings.TrimLeft(text, "#")
	n := len(text) - len(rest)
	return n > 0 && n <= 5 && strings.HasPrefix(rest, " ")
}

// Classify once per text change with the same parser as markdown.View.
// Plain labels and single bold values keep their intrinsic width in a row.
type cardText struct {
	source, value string
	rich, strong  bool
}

func parseCardText(source string) *cardText {
	result := &cardText{source: source, value: source}
	doc := parser.Parse(source)
	if doc.Len() <= 1 {
		return result
	}
	if doc.Len() == 2 && doc.Block(1).Kind == parser.Paragraph {
		in := doc.Inlines(1)
		if len(in) == 1 && in[0].Kind == parser.Text {
			result.value = in[0].Text
			return result
		}
		if len(in) == 2 && in[0].Kind == parser.Strong && in[1].Kind == parser.Text {
			result.strong = true
			result.value = in[1].Text
			return result
		}
	}
	result.rich = true
	return result
}

func (p *passContext) renderText(c *ui.Context, comp proto.Component, scope string) {
	variant, _ := comp.Props["variant"].(string)
	source := p.surf.ResolveString(comp.Props["text"], scope)
	text, level := textHeading(source, variant)
	t := c.Theme()
	key := widgetKey{comp.ID, scope, comp.Component}
	parsed, _ := p.st.widgets[key].(*cardText)
	if parsed == nil || parsed.source != text {
		parsed = parseCardText(text)
		p.st.widgets[key] = parsed
	}
	strong := parsed.strong
	text = parsed.value
	if parsed.rich && !p.inButton {
		block := ui.Column(c.Key(p.key(comp.ID, scope, "md"))).MinWidth(0)
		p.applyWeight(block, comp)
		p.applyAccessibility(block, comp, scope)
		block.Children(func() {
			if p.opts.Streaming {
				markdown.Stream(c, source, p.opts.Markdown)
			} else {
				markdown.View(c, source, p.opts.Markdown)
			}
		})
		return
	}
	el := ui.Text(c.Key(p.key(comp.ID, scope, "text")), text).MinWidth(0).Shrink(1)
	if !p.inButton {
		el.Selectable()
	}
	switch {
	case level > 0:
		el.FontSize(t.Rem(p.design.heading[level])).LineHeight(1.24).FontWeight(650).Role(ui.RoleHeading).Level(level)
	case variant == "caption":
		el.FontSize(p.design.caption).LineHeight(1.4).TextColor(t.TextMuted)
	default:
		el.LineHeight(1.4)
	}
	if strong {
		el.FontWeight(650)
	}
	p.applyWeight(el, comp)
	p.applyAccessibility(el, comp, scope)
}

func httpURL(raw string) string {
	link := proto.LinkURL(raw)
	if lower := strings.ToLower(link); strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return link
	}
	return ""
}

func (p *passContext) image(c *ui.Context, comp proto.Component, scope string, coverRadius float32) {
	raw := strings.TrimSpace(p.surf.ResolveString(comp.Props["url"], scope))
	desc := strings.TrimSpace(p.surf.ResolveString(comp.Props["description"], scope))
	variant, _ := comp.Props["variant"].(string)
	fit := ui.Cover
	switch comp.Props["fit"] {
	case "contain":
		fit = ui.Contain
	case "fill":
		fit = ui.FillBox
	case "scaleDown":
		fit = ui.ScaleDown
	case "none":
		fit = ui.NaturalSize
	}
	t := c.Theme()
	maxSide := 1536
	switch variant {
	case "icon", "avatar":
		maxSide = 160
	case "smallFeature":
		maxSide = 384
	}
	var src ui.ImageSource
	var err error
	if p.opts.ImageSource != nil {
		src = p.opts.ImageSource(raw)
	} else if address := httpURL(raw); address != "" {
		src, err = netimage.Load(c, address, netimage.Options{MaxSide: maxSide})
	}
	key := c.Key(p.key(comp.ID, scope, "img"))
	var img ui.Element
	switch {
	case src != nil:
		img = ui.Image(key, src).Fit(fit)
	case variant == "avatar":
		img = ui.Avatar(key, desc, nil)
	default:
		img = ui.Box(key).Background(t.SurfaceHover).Center().Gap(t.Space(1)).Children(func() {
			ui.Icon(c, lookupCatalogIcon("photo")).FontSize(t.Rem(1.3)).TextColor(t.TextMuted)
			if (raw == "" || err != nil) && desc != "" && variant != "smallFeature" && variant != "icon" {
				ui.Text(c, desc).FontSize(t.Rem(.85)).TextColor(t.TextMuted).SingleLine()
			}
		})
	}
	img.Role(ui.RoleImage).Radius(t.Radius).Shrink(0)
	switch variant {
	case "icon":
		img.Size(t.Rem(1.6), t.Rem(1.6)).Radius(t.Radius / 3)
	case "avatar":
		img.Size(t.Rem(2.7), t.Rem(2.7)).Radius(t.Rem(1.35))
	case "smallFeature":
		side := t.Rem(5.75)
		if p.design.compact {
			side = t.Rem(4.5)
		}
		img.Size(side, side)
	case "largeFeature":
		img.FillWidth().AspectRatio(1.78).MaxHeight(t.Rem(20))
	case "header":
		img.FillWidth().AspectRatio(2.45).MaxHeight(t.Rem(15))
		if coverRadius > 0 {
			img.Radius(coverRadius, coverRadius, 0, 0)
		}
	default:
		img.FillWidth().AspectRatio(1.65).MaxHeight(t.Rem(13))
	}
	if desc != "" {
		img.Label(desc)
	}
	p.applyWeight(img, comp)
	p.applyAccessibility(img, comp, scope)
}

var pathData = regexp.MustCompile(`^[MmLlHhVvCcSsQqTtAaZz0-9Ee.,+\s-]+$`)

func (p *passContext) renderIcon(c *ui.Context, comp proto.Component, scope string) {
	t := c.Theme()
	value := p.surf.ResolveValue(comp.Props["name"], scope)
	raw, _ := value.(string)
	name := iconName(raw)
	if glyph := weatherGlyphs[name]; glyph != nil {
		size := t.Rem(2.25)
		if p.inButton {
			size = t.Rem(1.16)
		}
		el := ui.Image(c.Key(p.key(comp.ID, scope, "weather-icon")), glyph).Size(size, size).Fit(ui.Contain).Shrink(0)
		p.applyWeight(el, comp)
		p.applyAccessibility(el, comp, scope)
		return
	}
	svg := lookupCatalogIcon(name)
	if v, ok := value.(map[string]any); ok {
		path := p.surf.ResolveString(v["svgPath"], scope)
		if len(path) > 0 && len(path) <= 4096 && pathData.MatchString(path) {
			if parsed := p.st.cachedSVG(path); parsed != nil {
				svg = parsed
			}
		}
	}
	if svg == nil {
		if desc := p.surf.ResolveString(comp.Props["description"], scope); desc != "" {
			ui.Text(c, desc).TextColor(t.TextMuted).Shrink(1)
		}
		return
	}
	el := ui.Icon(c.Key(p.key(comp.ID, scope, "icon")), svg).FontSize(t.Rem(1.16)).Shrink(0)
	if !p.inButton {
		col := t.Accent
		switch name {
		case "check", "checkCircle":
			col = t.Success
		case "star", "starHalf", "warning":
			col = t.Warning
		case "favorite", "error":
			col = t.Danger
		case "locationOn", "calendarToday", "event", "person":
			col = t.TextMuted
		}
		el.TextColor(col)
	}
	p.applyWeight(el, comp)
	p.applyAccessibility(el, comp, scope)
}

// Metrics are part of PicoClaw's catalog. They are groups of native text and
// icon elements, with tabular digits to keep live updates aligned.
func (p *passContext) renderMetric(c *ui.Context, comp proto.Component, scope string) {
	t := c.Theme()
	resolve := func(key string) string { return strings.TrimSpace(p.surf.ResolveString(comp.Props[key], scope)) }
	tone := toneColor(t, resolve("tone"))
	el := ui.Column(c.Key(p.key(comp.ID, scope, "metric"))).FillWidth().MinWidth(0).Gap(t.Space(1.5)).
		Radius(p.design.tileRadius).Padding(p.design.tileInset).
		Gradient(t.Surface.Mix(tone, .10), t.Surface.Mix(tone, .045), 120).
		Border(1, tone.Alpha(.12))
	p.applyWeight(el, comp)
	p.applyAccessibility(el, comp, scope)
	el.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
			// A missing decorative icon must not look like an info action.
			name := iconName(resolve("icon"))
			if svg := catalogIcons[name]; svg != nil {
				ui.Icon(c, svg).TextColor(tone).FontSize(t.Rem(1.05)).Shrink(0).AccessHidden(true)
			} else if img := weatherGlyphs[name]; img != nil {
				ui.Image(c, img).Size(t.Rem(1.25), t.Rem(1.25)).Fit(ui.Contain).AccessHidden(true)
			}
			ui.Text(c, resolve("label")).FontSize(p.design.caption).FontWeight(550).TextColor(t.TextMuted).MinWidth(0).Shrink(1)
		})
		value := resolve("value")
		size := p.design.metric
		room := el.LayoutBounds().W - 2*(p.design.tileInset+1)
		if room > 0 && len(value) <= 128 {
			need, _ := c.MeasureText(0, ui.Span{Text: value, Size: size, Weight: 650, Features: "tnum"})
			if need > room {
				size = max(t.Rem(1.1), size*(room-1)/need)
			}
		}
		ui.Row(c).AlignItems(ui.Baseline).Wrap().Gap(t.Space(1)).Children(func() {
			ui.Text(c, value).FontSize(size).FontWeight(650).FontFeatures("tnum").MaxWidthPercent(100).Tooltip(value)
			if unit := resolve("unit"); unit != "" {
				ui.Text(c, unit).FontSize(t.Rem(.86)).TextColor(t.TextMuted)
			}
		})
		if detail := resolve("detail"); detail != "" {
			ui.Text(c, detail).FontSize(t.Rem(.82)).FontWeight(500).TextColor(tone)
		}
	})
}

func toneColor(t *ui.Theme, tone string) ui.Color {
	var col ui.Color
	switch tone {
	case "success":
		col = t.Success
	case "warning":
		col = t.Warning
	case "danger":
		col = t.Danger
	case "accent":
		col = t.Accent
	default:
		return t.TextMuted
	}
	if t.Dark {
		return col.Mix(t.Text, .22)
	}
	return col.Mix(t.Text, .25)
}
