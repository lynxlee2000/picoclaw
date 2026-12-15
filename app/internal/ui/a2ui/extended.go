package a2ui

import (
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

func (p *passContext) renderProgress(c *ui.Context, comp proto.Component, scope string) {
	t := c.Theme()
	label := strings.TrimSpace(p.surf.ResolveString(comp.Props["label"], scope))
	val, hasVal := p.surf.ResolveNumber(comp.Props["value"], scope)
	maxV, hasMax := p.surf.ResolveNumber(comp.Props["max"], scope)
	showValue, _ := comp.Props["showValue"].(bool)

	frac := -1.0
	if hasVal && val >= 0 {
		if !hasMax || maxV <= 0 {
			if val <= 1 {
				maxV = 1
			} else {
				maxV = 100
			}
		}
		frac = math.Max(0, math.Min(1, val/maxV))
	}

	col := ui.Column(c.Key(p.key(comp.ID, scope, "progress-wrap"))).FillWidth().Gap(t.Space(1))
	p.applyWeight(col, comp)
	col.Children(func() {
		if label != "" || (showValue && frac >= 0) {
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				if label != "" {
					ui.Text(c, label).FontSize(t.Rem(0.9))
				}
				if showValue && frac >= 0 {
					ui.Text(c, formatChartValue(math.Round(frac*1000)/10, "%")).FontSize(t.Rem(0.85)).TextColor(t.TextMuted)
				}
			})
		}
		bar := ui.Progress(c.Key(p.key(comp.ID, scope, "progress")), frac).FillWidth()
		if label != "" {
			bar.Label(label)
		}
		p.applyAccessibility(bar, comp, scope)
	})
}

func (p *passContext) renderMeter(c *ui.Context, comp proto.Component, scope string) {
	t := c.Theme()
	label := strings.TrimSpace(p.surf.ResolveString(comp.Props["label"], scope))
	unit := strings.TrimSpace(p.surf.ResolveString(comp.Props["unit"], scope))
	val, _ := p.surf.ResolveNumber(comp.Props["value"], scope)
	minV, _ := p.surf.ResolveNumber(comp.Props["min"], scope)
	maxV, hasMax := p.surf.ResolveNumber(comp.Props["max"], scope)
	if !hasMax || maxV <= minV {
		maxV = minV + 100
	}

	var levels *ui.MeterLevels
	warnV, hasWarn := p.surf.ResolveNumber(comp.Props["warning"], scope)
	critV, hasCrit := p.surf.ResolveNumber(comp.Props["critical"], scope)
	switch {
	case hasWarn && hasCrit:
		// Both thresholds communicate direction, including low-is-bad meters.
		levels = &ui.MeterLevels{Warning: warnV, Critical: critV}
	case hasWarn && val >= warnV:
		levels = &ui.MeterLevels{NormalColor: t.Warning}
	case hasCrit && val >= critV:
		levels = &ui.MeterLevels{NormalColor: t.Danger}
	}

	col := ui.Column(c.Key(p.key(comp.ID, scope, "meter-wrap"))).FillWidth().Gap(t.Space(1))
	p.applyWeight(col, comp)
	col.Children(func() {
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			if label != "" {
				ui.Text(c, label).FontSize(t.Rem(0.9))
			}
			ui.Text(c, formatChartValue(val, unit)).FontSize(t.Rem(0.85)).TextColor(t.TextMuted)
		})
		m := ui.Meter(c.Key(p.key(comp.ID, scope, "meter")), val, minV, maxV, levels).FillWidth()
		if label != "" {
			m.Label(label)
		}
		p.applyAccessibility(m, comp, scope)
	})
}

func (p *passContext) renderBadge(c *ui.Context, comp proto.Component, scope string, inRow bool) {
	t := c.Theme()
	text := p.surf.ResolveString(comp.Props["text"], scope)
	tone := toneColor(t, p.surf.ResolveString(comp.Props["tone"], scope))
	// Keep the pill intrinsic, even in a stretched column. Its outer row
	// follows the parent's alignment (for example a centered icon group).
	wrap := ui.Row(c.Key(p.key(comp.ID, scope, "badge"))).MaxWidthPercent(100).AlignItems(ui.Center)
	if inRow {
		wrap.AlignSelf(ui.Center)
	}
	p.applyWeight(wrap, comp)
	wrap.Children(func() {
		b := ui.Badge(c, text).FontSize(t.Rem(.81)).FontWeight(550).Padding(t.Space(.75), t.Space(2)).
			MaxWidthPercent(100).Background(t.Surface.Mix(tone, .12)).TextColor(tone)
		p.applyAccessibility(b, comp, scope)
	})
}

func (p *passContext) renderCollapsible(c *ui.Context, comp proto.Component, scope string, depth int) {
	title := p.surf.ResolveString(comp.Props["title"], scope)
	bindPath, hasBind := p.surf.BindingPath(comp.Props["open"], scope)
	key := widgetKey{comp.ID, scope, comp.Component}

	bs, _ := p.st.widgets[key].(*boolFieldState)
	if bs == nil {
		initial := p.surf.ResolveBool(comp.Props["open"], scope)
		bs = &boolFieldState{val: initial, lastSynced: initial, epoch: p.st.dataEpoch}
		p.st.widgets[key] = bs
	} else if bs.epoch != p.st.dataEpoch && comp.Props["open"] != nil {
		initial := p.surf.ResolveBool(comp.Props["open"], scope)
		bs.val, bs.lastSynced, bs.epoch = initial, initial, p.st.dataEpoch
	}

	el := ui.Collapsible(c.Key(p.key(comp.ID, scope, "collapsible")), title, &bs.val, func() {
		if childID, ok := comp.Props["child"].(string); ok && childID != "" {
			p.renderComponent(c, childID, scope, depth+1, false, nil)
		}
	}).FillWidth()
	if el.Changed() && bs.val != bs.lastSynced {
		bs.lastSynced = bs.val
		if hasBind {
			p.st.edit(bindPath, bs.val)
		}
	}
	p.applyWeight(el, comp)
	p.applyAccessibility(el, comp, scope)
}
