package a2ui

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/locales"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

// Scenes are ordinary catalog components. A root scene provides its own
// surface. Embedded scenes share the containing card's padding and border.
func (p *passContext) renderScene(c *ui.Context, comp proto.Component, scope string, depth int) {
	scene, err := p.surf.ResolveScene(comp, scope)
	if err != nil {
		return
	}
	t := c.Theme()
	frame := ui.Column(c.Key(p.key(comp.ID, scope, "scene"))).FillWidth().MinWidth(0)
	if depth == 0 {
		p.design.frame(frame, t, false)
	}
	p.applyWeight(frame, comp)
	p.applyAccessibility(frame, comp, scope)
	pad := p.design.inset
	if depth > 0 {
		pad = 0
	}
	frame.Children(func() {
		if scene.Cover != "" {
			radius := float32(0)
			if depth == 0 {
				radius = p.design.radius - 1
			}
			p.image(c, proto.Component{ID: comp.ID, Props: map[string]any{"url": scene.Cover, "description": scene.Title, "variant": "header"}}, scope, radius)
		}
		if comp.Component == proto.Weather {
			hasBody := len(scene.Details) > 0 || len(scene.Forecast) > 0 || scene.Note != ""
			p.weatherHeader(c, scene, depth == 0 && scene.Cover == "", hasBody)
			if !hasBody {
				return
			}
		}
		body := ui.Column(c).FillWidth().MinWidth(0).Padding(pad).Gap(p.design.sectionGap)
		if depth > 0 && comp.Component == proto.Weather {
			body.PaddingTop(p.design.itemGap)
		}
		body.Children(func() {
			if comp.Component != proto.Weather {
				ui.Column(c).Gap(t.Space(1)).Children(func() {
					ui.Text(c, scene.Title).Role(ui.RoleHeading).Level(2).FontSize(t.Rem(p.design.heading[2])).FontWeight(650).LineHeight(1.25)
					sceneCaption(c, scene.Subtitle)
				})
			}
			switch comp.Component {
			case proto.Weather:
				p.weatherBody(c, scene)
			case proto.ProductComparison:
				p.productGrid(c, comp, scope, scene)
			case proto.TravelPlan:
				p.travelDays(c, comp, scope, scene.Days)
			case proto.DataDashboard:
				p.dashboard(c, comp, scope, scene)
			}
			sceneCaption(c, scene.Note)
		})
	})
}

func sceneCaption(c *ui.Context, text string) {
	if text != "" {
		t := c.Theme()
		ui.Text(c, text).FontSize(t.Rem(.87)).LineHeight(1.42).TextColor(t.TextMuted).Selectable()
	}
}

// Use a finite column width even for a scene nested in a split chat pane.
// A final single item gets the whole last row.
func (p *passContext) sceneGrid(c *ui.Context, n, limit int, minRem float32, cell func(int)) {
	if n == 0 {
		return
	}
	t := c.Theme()
	gap := p.design.itemGap
	grid := ui.Grid(c).FillWidth().MinWidth(0).Gap(gap)
	cols := gridColumns(availableWidth(c, grid), gap, t.Rem(minRem), n, limit)
	grid.Columns(cols).Children(func() {
		for i := range n {
			col := ui.Column(c.Key(i)).FillWidth().MinWidth(0)
			if cols > 1 && i == n-1 && i%cols == 0 {
				col.ColumnSpan(-1)
			}
			col.Children(func() { cell(i) })
		}
	})
}

func (p *passContext) productGrid(c *ui.Context, comp proto.Component, scope string, scene proto.Scene) {
	t := c.Theme()
	l := locales.In(c.Locale())
	action, selectable := proto.ParseAction(comp.Props["action"])
	p.sceneGrid(c, len(scene.Products), 3, 12, func(i int) {
		item := scene.Products[i]
		tile := ui.Column(c).FillWidth().Grow(1).MinWidth(0).Padding(p.design.tileInset).Gap(p.design.itemGap).
			Radius(p.design.tileRadius).Background(t.Surface).Border(1, t.Border)
		if item.Recommended {
			tile.Background(t.Surface.Mix(t.Accent, .055)).Border(1, t.Accent.Alpha(.55))
		}
		tile.Children(func() {
			if item.Image != "" {
				p.image(c, proto.Component{ID: comp.ID, Props: map[string]any{"url": item.Image, "description": item.Name}}, scope, 0)
			}
			tag := item.Badge
			if item.Recommended {
				tag = cmp.Or(tag, l.CardRecommended())
			}
			if tag != "" {
				tone := t.TextMuted
				if item.Recommended {
					tone = t.Accent
				}
				ui.Badge(c, tag).AlignSelf(ui.Start).MaxWidthPercent(100).Padding(t.Space(.75), t.Space(2)).
					FontSize(t.Rem(.8)).TextColor(tone).Background(tone.Alpha(.12))
			}
			ui.Text(c, item.Name).FontWeight(650).FontSize(t.Rem(1.12)).Role(ui.RoleHeading).Level(3)
			if item.Price != "" {
				ui.Text(c, item.Price).FontWeight(650).FontFeatures("tnum").FontSize(t.Rem(1.32))
			}
			if len(item.Specs) > 0 {
				ui.Divider(c)
				for _, spec := range item.Specs {
					ui.Row(c).AlignItems(ui.Start).Gap(t.Space(1.5)).Children(func() {
						ui.Text(c, spec.Label).TextColor(t.TextMuted).FontSize(t.Rem(.87)).MaxWidthPercent(48).MinWidth(0)
						ui.Text(c, spec.Value).FontSize(t.Rem(.9)).FontWeight(550).TextAlign(ui.End).MinWidth(0).Grow(1)
					})
				}
			}
			sceneCaption(c, item.Summary)
			if selectable && action.Event != nil {
				ui.Spacer(c)
				label := cmp.Or(scene.SelectLabel, l.CardChoose())
				button := ui.Button
				if item.Recommended {
					button = ui.PrimaryButton
				}
				btn := button(c.Key(item.ID), label).Label(label + " " + item.Name).FillWidth().MinHeight(t.Rem(2.65)).Radius(t.Radius * .8)
				if item.Recommended && t.Dark {
					btn.TextColor(t.Background)
				}
				btn.Disabled(p.opts.Pending).Busy(p.opts.Pending)
				if btn.Clicked() {
					p.dispatchAction(comp.ID, &proto.Action{Event: item.Selection(action.Event)}, scope)
				}
			}
		})
	})
}

// Keep the selected day or panel with the card, including while a virtual
// chat row is offscreen. Retain the label across insertions or reordering.
type sceneSelection struct {
	index  int
	labels []string
}

func (p *passContext) sceneTabs(c *ui.Context, comp proto.Component, scope string, labels []string) int {
	key := widgetKey{comp.ID, scope, comp.Component}
	state, _ := p.st.widgets[key].(*sceneSelection)
	if state == nil {
		state = &sceneSelection{}
		p.st.widgets[key] = state
	}
	if !slices.Equal(labels, state.labels) {
		if state.index >= 0 && state.index < len(state.labels) {
			state.index = max(0, slices.Index(labels, state.labels[state.index]))
		}
		state.labels = labels
	}
	ui.ScrollHorizontal(c.Key(p.key(comp.ID, scope, "scene-tabs"))).FillWidth().Children(func() {
		ui.Tabs(c, &state.index, labels...)
	})
	return state.index
}

func (p *passContext) travelDays(c *ui.Context, comp proto.Component, scope string, days []proto.TravelDay) {
	if len(days) == 0 {
		return
	}
	t := c.Theme()
	active := 0
	if len(days) > 1 {
		labels := make([]string, len(days))
		for i, day := range days {
			labels[i] = day.Label
		}
		active = p.sceneTabs(c, comp, scope, labels)
	} else {
		ui.Text(c, days[0].Label).FontWeight(600).TextColor(t.Accent)
	}
	day := days[active]
	ui.Column(c.Key(active)).FillWidth().Children(func() {
		for i, stop := range day.Stops {
			ui.Row(c.Key(i)).FillWidth().AlignItems(ui.Stretch).Gap(t.Space(3)).Children(func() {
				ui.Column(c).AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
					ui.Badge(c, fmt.Sprintf("%02d", i+1)).FontFeatures("tnum").FontSize(t.Rem(.83)).
						Padding(t.Space(1), t.Space(2)).Background(t.Accent.Alpha(.12)).TextColor(t.Accent)
					if i < len(day.Stops)-1 {
						ui.Divider(c).AlignSelf(ui.Center).Width(t.Space(.5)).Grow(1).Background(t.Accent.Alpha(.18)).MarginBottom(t.Space(1))
					}
				})
				if stop.Image != "" {
					p.image(c, proto.Component{ID: comp.ID, Props: map[string]any{"url": stop.Image, "description": stop.Title, "variant": "smallFeature"}}, scope, 0)
				}
				body := ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(1))
				if i < len(day.Stops)-1 {
					body.PaddingBottom(t.Space(4.5))
				}
				body.Children(func() {
					ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).AlignItems(ui.Baseline).Children(func() {
						if stop.Time != "" {
							ui.Text(c, stop.Time).FontSize(t.Rem(.92)).FontWeight(600).TextColor(t.Accent).FontFeatures("tnum")
						}
						ui.Text(c, stop.Title).FontSize(t.Rem(1.07)).FontWeight(620).Role(ui.RoleHeading).Level(3).MaxWidthPercent(100)
						if stop.Cost != "" {
							ui.Text(c, stop.Cost).MarginStart(ui.Auto).FontWeight(550).FontSize(t.Rem(.92))
						}
					})
					if stop.Location != "" {
						ui.Row(c).Gap(t.Space(1)).TextColor(t.TextMuted).Children(func() {
							ui.Icon(c, lookupCatalogIcon("locationOn")).FontSize(t.Rem(.92))
							ui.Text(c, stop.Location).FontSize(t.Rem(.86)).MinWidth(0).Shrink(1)
						})
					}
					if stop.Detail != "" {
						ui.Text(c, stop.Detail).FontSize(t.Rem(.93)).LineHeight(1.45).Selectable()
					}
				})
			})
		}
	})
}

func (p *passContext) dashboard(c *ui.Context, comp proto.Component, scope string, scene proto.Scene) {
	p.sceneGrid(c, len(scene.Metrics), 4, 8, func(i int) {
		weight := 1.0
		p.renderMetric(c, proto.Component{ID: comp.ID, Component: "Metric", Weight: &weight, Props: scene.Metrics[i]}, scope)
	})
	if scene.Goal != nil {
		goal := maps.Clone(scene.Goal)
		if _, ok := goal["showValue"]; !ok {
			goal["showValue"] = true
		}
		p.renderProgress(c, proto.Component{ID: comp.ID, Component: "Progress", Props: goal}, scope)
	}
	if len(scene.Charts) == 0 {
		return
	}
	active := 0
	if len(scene.Charts) > 1 {
		labels := make([]string, len(scene.Charts))
		for i, ch := range scene.Charts {
			labels[i] = strings.TrimSpace(p.surf.ResolveString(ch["title"], scope))
		}
		active = p.sceneTabs(c, comp, scope, labels)
	}
	chart := proto.Component{ID: dashboardChartID(comp.ID, active), Component: "Chart", Props: scene.Charts[active]}
	ui.Column(c.Key(active)).FillWidth().Children(func() {
		p.renderChart(c, chart, scope, len(scene.Charts) > 1)
	})
}

func dashboardChartID(compID string, index int) string {
	return compID + "#chart:" + strconv.Itoa(index)
}
