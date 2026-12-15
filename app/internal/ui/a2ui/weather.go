package a2ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/locales"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

// Local vector assets keep forecasts legible offline. Only the named
// conditions below select an illustration; the model never supplies markup.
func weatherSVG(parts string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 96 96" width="96" height="96">` + parts + `</svg>`))
}

const (
	sunGlyph   = `<circle cx="48" cy="48" r="25" fill="#ffb431"/><path d="M48 6v9M48 81v9M6 48h9M81 48h9M18 18l6 6M72 72l6 6M18 78l6-6M72 24l6-6" stroke="#f8a61a" stroke-width="6" stroke-linecap="round"/>`
	cloudGlyph = `<path d="M24 65a17 17 0 0 1-2-34 25 25 0 0 1 48 3 16 16 0 1 1 2 31Z" fill="#c6dcf1" stroke="#89add5" stroke-width="2"/><path d="M48 66a12 12 0 1 1 0-24 18 18 0 0 1 33 4 10 10 0 0 1-1 20Z" fill="#f6fbff" stroke="#acc9e4" stroke-width="2"/>`
)

var weatherGlyphs = map[string]*ui.SVG{
	"sun":          weatherSVG(sunGlyph),
	"cloud":        weatherSVG(`<g transform="translate(0 8)">` + cloudGlyph + `</g>`),
	"partlyCloudy": weatherSVG(`<g transform="translate(17 -2) scale(.74)">` + sunGlyph + `</g><g transform="translate(0 16)">` + cloudGlyph + `</g>`),
	"rain":         weatherSVG(cloudGlyph + `<path d="M28 74l-5 10M47 74l-6 13M66 74l-5 10" stroke="#348ce8" stroke-width="6" stroke-linecap="round"/>`),
	"storm":        weatherSVG(cloudGlyph + `<path d="M48 51 31 76h13l-3 18 24-30H51l7-13Z" fill="#ffae20"/>`),
	"snow":         weatherSVG(cloudGlyph + `<g fill="#64b2ea"><circle cx="26" cy="78" r="5"/><circle cx="47" cy="85" r="5"/><circle cx="68" cy="78" r="5"/></g>`),
	"wind":         weatherSVG(`<path d="M11 32h39a10 10 0 1 0-10-10M6 48h69a11 11 0 1 0-11-11M20 64h39a10 10 0 1 1-10 10" fill="none" stroke="#65acd9" stroke-width="6" stroke-linecap="round"/>`),
	"fog":          weatherSVG(cloudGlyph + `<path d="M22 75h54M32 85h32" stroke="#88abc8" stroke-width="5" stroke-linecap="round"/>`),
	"night":        weatherSVG(`<path d="M78 62A35 35 0 0 1 36 13a36 36 0 1 0 42 49Z" fill="#ffc958"/><path d="m68 9 4 12 12 4-12 4-4 12-4-12-12-4 12-4Z" fill="#e6b344"/>`),
}
var (
	rainDrop = parseGlyph(`<path d="M12 2C8 8 5 11 5 15a7 7 0 0 0 14 0c0-4-3-7-7-13Z"/><path d="M9 15a3 3 0 0 0 3 3"/>`)
	breeze   = parseGlyph(`<path d="M4 7h9a2 2 0 1 0-2-2M2 12h17a2 2 0 1 0-2-2M5 17h9a2 2 0 1 1-2 2"/>`)
)

// A short condition is often the only description provided by a model.
// Prefer its explicit icon and avoid guessing from a temperature or chance of rain.
func weatherIcon(f proto.Forecast) string {
	if name := iconName(f.Icon); weatherGlyphs[name] != nil {
		return name
	}
	switch strings.ToLower(f.Condition) {
	case "晴", "晴天", "sunny", "clear":
		return "sun"
	case "晴间多云", "partly cloudy":
		return "partlyCloudy"
	case "阴", "阴天", "多云", "cloudy", "overcast":
		return "cloud"
	case "雨", "小雨", "中雨", "大雨", "阵雨", "rain", "rainy", "showers":
		return "rain"
	case "雷雨", "雷阵雨", "thunderstorm", "storm":
		return "storm"
	case "雪", "小雪", "中雪", "大雪", "snow", "snowy":
		return "snow"
	case "雾", "大雾", "fog", "foggy":
		return "fog"
	case "大风", "windy":
		return "wind"
	}
	return ""
}

func weatherStat(c *ui.Context, icon *ui.SVG, label, value string) {
	if value == "" {
		return
	}
	t := c.Theme()
	ui.Row(c).Gap(t.Space(1)).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icon).FontSize(t.Rem(.95)).TextColor(t.Accent).Label(label).Tooltip(label)
		ui.Text(c, value).FontSize(t.Rem(.86)).FontFeatures("tnum").Shrink(1).MinWidth(0)
	})
}

func (p *passContext) weatherHeader(c *ui.Context, scene proto.Scene, root, hasBody bool) {
	t := c.Theme()
	l := locales.In(c.Locale())
	now := scene.Current
	accent := ui.Hex("#55a6f5")
	icon := weatherIcon(now)
	switch icon {
	case "sun", "partlyCloudy":
		accent = ui.Hex("#edb04b")
	case "night", "storm":
		accent = ui.Hex("#818cf8")
	}
	radius := p.design.tileRadius
	if root {
		radius = p.design.radius - 1
	}
	header := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(3)).Padding(p.design.inset).
		Gradient(t.Surface.Mix(t.Accent, .08), t.Surface.Mix(accent, .24), 110).Radius(radius)
	if root && hasBody {
		header.Radius(radius, radius, 0, 0)
	}
	header.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(1.25)).Children(func() {
			ui.Row(c).Gap(t.Space(1.25)).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lookupCatalogIcon("locationOn")).TextColor(t.Accent)
				ui.Text(c, scene.Title).FontWeight(650).FontSize(t.Rem(1.28)).Shrink(1).MinWidth(0).Role(ui.RoleHeading).Level(2)
			})
			sceneCaption(c, scene.Subtitle)
			if now.Temperature != "" || now.Condition != "" {
				ui.Row(c).Wrap().AlignItems(ui.Baseline).Gap(t.Space(2)).Children(func() {
					if now.Temperature != "" {
						ui.Text(c, now.Temperature).FontSize(t.Rem(2.25)).FontWeight(600).MaxWidthPercent(100)
					}
					if now.Condition != "" {
						ui.Text(c, now.Condition).FontWeight(550).MaxWidthPercent(100)
					}
				})
			}
			if now.Rain != "" || now.Wind != "" {
				ui.Row(c).Wrap().Gap(t.Space(3)).Children(func() {
					weatherStat(c, rainDrop, l.CardPrecipitation(), now.Rain)
					weatherStat(c, breeze, l.CardWind(), now.Wind)
				})
			}
		})
		if img := weatherGlyphs[icon]; img != nil {
			size := t.Rem(6.25)
			if p.design.compact {
				size = t.Rem(4.4)
			}
			ui.Image(c, img).Size(size, size).Fit(ui.Contain).AccessHidden(true)
		}
	})
}

func (p *passContext) weatherBody(c *ui.Context, scene proto.Scene) {
	t := c.Theme()
	l := locales.In(c.Locale())
	p.sceneGrid(c, len(scene.Details), 4, 7, func(i int) {
		f := scene.Details[i]
		sceneCaption(c, f.Label)
		ui.Text(c, f.Value).FontSize(t.Rem(1.06)).FontWeight(600).FontFeatures("tnum")
	})
	if len(scene.Forecast) == 0 {
		return
	}
	ui.Column(c).Gap(t.Space(2)).Children(func() {
		ui.Text(c, l.CardForecast()).FontWeight(600).Role(ui.RoleHeading).Level(3)
		p.sceneGrid(c, len(scene.Forecast), 7, 5.6, func(i int) {
			f := scene.Forecast[i]
			tile := ui.Column(c).Grow(1).FillWidth().MinWidth(0).Gap(t.Space(1.5)).Padding(p.design.itemGap).Radius(p.design.tileRadius).
				Background(t.SurfaceHover)
			if f.Highlight {
				tile.Background(t.Surface.Mix(t.Accent, .1)).Border(1, t.Accent.Alpha(.4))
			}
			tile.Children(func() {
				label := ui.Text(c, f.Label).FontSize(t.Rem(.9)).FontWeight(550)
				if f.Highlight {
					label.TextColor(t.Accent)
				}
				if img := weatherGlyphs[weatherIcon(f)]; img != nil {
					ui.Image(c, img).Size(t.Rem(2.35), t.Rem(2.35)).Fit(ui.Contain).AccessHidden(true)
				}
				if f.Temperature != "" {
					ui.Text(c, f.Temperature).FontSize(t.Rem(1.15)).FontWeight(650).FontFeatures("tnum")
				}
				sceneCaption(c, f.Condition)
				weatherStat(c, rainDrop, l.CardPrecipitation(), f.Rain)
				weatherStat(c, breeze, l.CardWind(), f.Wind)
			})
		})
	})
}
