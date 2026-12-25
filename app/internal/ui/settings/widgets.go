package settings

import (
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
)

// Keep the native button's focus, keyboard, press and disabled behavior.
// The icon and label inherit the same foreground, including primary actions.
func withIcon(c *ui.Context, b ui.Element, glyph, label string) ui.Element {
	t := c.Theme()
	return b.Label(label).Gap(t.Space(1.5)).Radius(t.Space(2.25)).MinHeight(t.Space(8.5)).PaddingX(t.Space(2.5)).Children(func() {
		motion.PressScale(b, ui.Icon(c, icons.SVG(glyph)).Size(t.Space(4.25), t.Space(4.25)), 0.88)
		ui.Text(c, label).SingleLine().FontSize(t.Rem(.92))
	})
}

func (v *View) filterBar(c *ui.Context, label string, actions func()) ui.Element {
	t := c.Theme()
	var search ui.Element
	expanded := v.compact && v.page != Accounts
	bar := ui.Row(c).FillWidth().Gap(t.Space(2.5)).AlignItems(ui.Center)
	if expanded {
		bar.Column()
	}
	bar.Children(func() {
		search = ui.SearchField(c.Key("filter"), &v.filter).Bind(&v.filterInput).Label(label).Placeholder(label).
			Height(t.Space(10.5)).PaddingX(t.Space(3)).Radius(t.Space(2.5))
		if expanded {
			search.FillWidth()
		} else {
			search.Grow(1).MinWidth(0)
		}
		buttons := ui.Row(c).AlignItems(ui.Center).Gap(t.Space(2.5))
		if expanded {
			buttons.AlignSelf(ui.End).MaxWidthPercent(100).Wrap().Justify(ui.End)
		}
		buttons.Children(actions)
	})
	return search
}

func (v *View) more(c *ui.Context, name string, menu func(*ui.Menu)) {
	message.ActionButton(c.Key("more"), "more", v.t("More"), message.ActionOptions{Disabled: v.busy}).
		Description(name).PopoverMenuButton(menu)
}

func (v *View) badge(c *ui.Context, label string) ui.Element {
	t := c.Theme()
	return ui.Badge(c, label).Padding(t.Space(.6), t.Space(1.75)).Radius(t.Space(1.5)).
		Background(v.palette.Surface2).TextColor(t.TextMuted)
}

func (v *View) tile(c *ui.Context, glyph string, size float32) {
	ink := v.palette.Brand
	switch glyph {
	case "folder":
		ink = c.Theme().Success
	case "terminal":
		ink = v.palette.Text
	}
	ui.Box(c).Size(size, size).Shrink(0).Radius(size * .3).Center().Background(ink.Alpha(.11)).Children(func() {
		icons.Draw(c, glyph, size*.55, ink)
	})
}

func (v *View) providerTile(c *ui.Context, base, protocol string, size float32) {
	key, endpointMark := icons.ProviderMark(base)
	var mark ui.ImageSource
	if endpointMark != nil {
		mark = endpointMark
	} else {
		key, mark = icons.ProtocolMark(protocol)
	}
	if mark == nil {
		v.brandInitial(c, protocol, size)
		return
	}
	p := v.palette
	ink, bg := p.Text, p.Surface2
	if c.Theme().Dark {
		switch key {
		case "openai":
			ink, bg = ui.Hex("#4fd1b5"), ui.Hex("#0d3b32")
		case "anthropic":
			ink, bg = ui.Hex("#f29e7e"), ui.Hex("#3d2219")
		case "deepseek":
			ink, bg = ui.Hex("#93b4ff"), ui.Hex("#1e2a4a")
		case "openrouter":
			ink, bg = ui.Hex("#e5e7eb"), ui.Hex("#2a2f42")
		}
	} else {
		switch key {
		case "openai":
			ink, bg = ui.Hex("#087b65"), ui.Hex("#e0f6ef")
		case "anthropic":
			ink, bg = ui.Hex("#b5512c"), ui.Hex("#ffebe1")
		case "deepseek":
			bg = ui.Hex("#e8efff")
		case "openrouter":
			ink, bg = ui.Hex("#ffffff"), ui.Hex("#222635")
		}
	}
	ui.Box(c).Size(size, size).Shrink(0).Radius(size * .3).Center().Background(bg).Children(func() {
		ui.Image(c, mark).Size(size*.6, size*.6).TextColor(ink)
	})
}

func (v *View) empty(c *ui.Context, glyph, label string, action func()) {
	t := c.Theme()
	v.panel(c).AlignItems(ui.Center).Gap(t.Space(3)).PaddingY(t.Space(10)).Children(func() {
		v.tile(c, glyph, t.Space(12))
		ui.Text(c, label).TextColor(t.TextMuted).LineHeight(1.5).TextAlign(ui.Center).FillWidth()
		if action != nil {
			action()
		}
	})
}

// Share the segmented control's track and sizing across modes and tabs.
func (v *View) segments(c *ui.Context, label string, selected *int, disabled bool, labels ...string) ui.Element {
	t := *c.Theme()
	t.Background = v.palette.Surface
	t.SurfacePressed = v.palette.LineStrong
	var control ui.Element
	ui.Themed(c, &t).FillWidth().Background(ui.Transparent).Children(func() {
		control = ui.Segmented(c, selected, labels...).Label(label).Disabled(disabled).FillEqually().
			Height(t.Space(11.25)).Padding(t.Space(1)).Border(0, ui.Transparent).Background(v.palette.Surface2).FontSize(t.Rem(.94))
	})
	return control
}

// Pin a failed read outside the virtualized rows, even when the first row
// is off screen. Retry only reads; it never repeats an earlier write.
func (v *View) refreshWarning(c *ui.Context) {
	t := c.Theme()
	ui.Row(c.Key("refresh-warning")).FillWidth().MaxWidth(890).AlignSelf(ui.Center).AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Children(func() { v.warning(c, v.t("RefreshFailed")) })
		if withIcon(c, ui.Button(c.Key("retry"), ""), "refresh", v.t("Retry")).Disabled(v.busy).Clicked() {
			v.reload()
		}
	})
}

type modalShellOptions struct {
	key            string
	open           *bool
	maxWidthRem    float32
	scrollKey      string
	scrollGap      float32
	scrollReserve  float32
	hideScrollbars bool
	blockDismiss   bool
	beforeHeader   func()
	header         func()
	body           func()
	footer         func()
	onDismissed    func(ui.Element)
}

// modalShell renders a SafeArea keyboard-avoiding modal dialog with a fixed
// header, scrollable body, fixed footer, and optional dismissal protection
// while a mutating or blocking request is in flight.
func (v *View) modalShell(c *ui.Context, opts modalShellOptions) ui.Element {
	t := c.Theme()
	width, height := c.Size()
	top, right, bottom, left := c.SafeArea()
	height = max(0, height-top-bottom)
	width = max(0, width-left-right)
	v.modalRevealFocused = v.modalVisibleHeight != height
	v.modalVisibleHeight = height

	maxWidthRem := opts.maxWidthRem
	if maxWidthRem <= 0 {
		maxWidthRem = 34
	}
	panelWidth := min(t.Rem(maxWidthRem), max(0, width-t.Space(6)))
	scrollReserve := opts.scrollReserve
	if scrollReserve <= 0 {
		scrollReserve = t.Space(45)
	}
	gap := opts.scrollGap
	if gap <= 0 {
		gap = t.Space(3)
	}

	openVal := *opts.open
	panel := ui.Modal(c.Key(opts.key), &openVal, func() {
		if opts.beforeHeader != nil {
			opts.beforeHeader()
		}
		if opts.header != nil {
			opts.header()
		}
		scroll := ui.Scroll(c.Key(opts.scrollKey)).FillWidth()
		if opts.hideScrollbars {
			scroll.Scrollbars(false)
		}
		scroll.Shrink(1).MinHeight(0).MaxHeight(max(t.Space(8), height-scrollReserve)).Gap(gap).Children(opts.body)
		if opts.footer != nil {
			opts.footer()
		}
	}).Width(panelWidth).Radius(t.Space(4.25)).Background(v.palette.Surface).
		MaxHeight(max(0, height-t.Space(6))).Translate((left-right)/2, (top-bottom)/2)
	if panel.Dismissed() {
		if opts.onDismissed != nil {
			opts.onDismissed(panel)
		} else if !opts.blockDismiss {
			*opts.open = false
		}
	}
	return panel
}
