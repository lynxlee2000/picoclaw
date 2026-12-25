package message

import (
	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
)

// MetricItem is one key-value row rendered inside MetricPopover.
type MetricItem struct {
	Label string
	Value string
	Color ui.Color
}

// MetricPopoverOptions configures a key-value metrics popover anchored to an element.
type MetricPopoverOptions struct {
	Title  string
	Header func(*ui.Context)
	Items  []MetricItem
	Anchor ui.Anchor
	Attach ui.Anchor
	Width  float32
}

// MetricPopover renders a flat, bordered metrics card anchored to trigger.
func MetricPopover(c *ui.Context, trigger ui.Element, open *bool, o MetricPopoverOptions) {
	t := c.Theme()
	width := o.Width
	if width <= 0 {
		width = t.Rem(16.5)
	}
	ui.PopoverBase(c, trigger, open, func(panel ui.Element) {
		panel.AttachTo(trigger, o.Anchor, o.Attach).MarginBottom(t.Space(2)).
			Width(width).Padding(t.Space(3)).Radius(t.Radius).
			Background(t.Surface).Border(1, t.Border).Gap(t.Space(1.25)).
			Transition(motion.PopoverTransition)
		if o.Title != "" {
			ui.Text(c, o.Title).FontSize(t.Rem(.9)).Bold().TextColor(t.Text)
		}
		if o.Header != nil {
			o.Header(c)
		}
		if len(o.Items) > 0 {
			if o.Title != "" || o.Header != nil {
				ui.Divider(c).MarginY(t.Space(.5))
			}
			MetricRows(c, o.Items)
		}
	})
}

// MetricRows renders key-value metric rows inside a popover or bottom sheet.
func MetricRows(c *ui.Context, items []MetricItem) {
	t := c.Theme()
	for _, item := range items {
		color := item.Color
		if color == (ui.Color{}) {
			color = t.Text
		}
		metricRow(c, item.Label, item.Value, color)
	}
}

func metricRow(c *ui.Context, key, value string, valueColor ui.Color) {
	t := c.Theme()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		ui.Text(c, key).FontSize(t.Rem(.82)).TextColor(t.TextMuted).Shrink(0)
		ui.Spacer(c)
		ui.Text(c, value).Font("monospace").FontSize(t.Rem(.82)).TextColor(valueColor).SingleLine().Ellipsis("…")
	})
}

// CompactionDivider renders a subtle centered timeline divider while compacting.
func CompactionDivider(c *ui.Context, label string) {
	t := c.Theme()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(3)).Padding(t.Space(1), 0).Role(ui.RoleStatus).Children(func() {
		ui.Box(c).Height(1).Grow(1).Background(t.Border)
		ui.Row(c).AlignItems(ui.Center).Gap(t.Space(2)).Shrink(0).Children(func() {
			loading.Ring(c, loading.Options{Size: t.Rem(.9), Color: t.TextMuted}).AccessHidden(true)
			ui.Text(c, label).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		})
		ui.Box(c).Height(1).Grow(1).Background(t.Border)
	})
}

// NoticeRow renders a quiet single-line inline status row with a leading icon.
func NoticeRow(c *ui.Context, icon string, iconColor ui.Color, text string) {
	t := c.Theme()
	ui.Row(c).AlignSelf(ui.Start).MaxWidthPercent(100).AlignItems(ui.Center).Gap(t.Space(1.5)).
		Padding(t.Space(1), 0).Children(func() {
		icons.Draw(c, icon, t.Rem(.94), iconColor).Shrink(0)
		ui.Text(c, text).FontSize(t.Rem(.85)).TextColor(t.TextMuted).Shrink(1).MinWidth(0).Selectable()
	})
}

// Disclosure renders a quiet borderless inline collapsible row with an indented
// left-ruled detail panel.
func Disclosure(c *ui.Context, open *bool, header func(progress float32), body func()) {
	t := c.Theme()
	ui.Column(c).FillWidth().Children(func() {
		fold := ui.CollapsibleBase(c, open)
		trigger := fold.Trigger.AlignSelf(ui.Start).MaxWidthPercent(100).AlignItems(ui.Center).
			Gap(t.Space(1.5)).Padding(t.Space(1), t.Space(1.5)).Radius(t.Space(2)).Cursor(ui.CursorPointer)
		if trigger.Hovered() {
			trigger.Background(t.SurfaceHover)
		}
		trigger.Children(func() {
			header(fold.Progress())
		})
		fold.Panel(func() {
			ui.Row(c).FillWidth().Padding(t.Space(1), 0, t.Space(1), t.Space(2)).Gap(t.Space(2.5)).Children(func() {
				ui.Box(c).Width(t.Space(.5)).AlignSelf(ui.Stretch).Radius(t.Space(.25)).Background(t.Border)
				ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(1)).Children(body)
			})
		})
	})
}

// ErrorBanner renders a soft dismissible error banner and returns true when dismissed.
func ErrorBanner(c *ui.Context, text, dismissLabel string) bool {
	t := c.Theme()
	dismissed := false
	ui.Row(c).FillWidth().Gap(t.Space(2)).AlignItems(ui.Center).
		Padding(t.Space(2), t.Space(3)).Radius(t.Radius).
		Background(theme.Tint(t.Danger, 0.08)).Border(1, theme.Tint(t.Danger, 0.22)).
		Transition(motion.CollapseSlotTransition).Children(func() {
		icons.Draw(c, "warning", t.Space(4.25), t.Danger).Shrink(0)
		ui.Text(c, text).TextColor(t.Danger).FontSize(t.Rem(.88)).Grow(1).MinWidth(0).Role(ui.RoleStatus)
		size := t.Space(6.5)
		btn := ActionFocus(ui.ButtonBase(c.Key("dismiss")).Label(dismissLabel).Tooltip(dismissLabel)).
			Size(size, size).Radius(size / 2).Center().Cursor(ui.CursorPointer)
		color := t.TextMuted
		if btn.Hovered() || btn.Focused() {
			btn.Background(t.SurfacePressed)
			color = t.Text
		}
		btn.Children(func() { icons.Draw(c, "x", t.Space(4.25), color) })
		if btn.Clicked() {
			dismissed = true
		}
	})
	return dismissed
}
