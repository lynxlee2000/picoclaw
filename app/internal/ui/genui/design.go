package genui

import (
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"strings"

	"github.com/egoist/mygo/ui"
)

func (r renderer) color(name string) ui.Color {
	t := r.t
	switch name {
	case "brand":
		return t.Accent
	case "muted":
		return t.TextMuted
	case "success":
		return t.Success
	case "danger":
		return t.Danger
	case "warning":
		return t.Warning
	case "default":
		return t.Text
	}
	s := map[string]string{"blue": "#2563EB", "emerald": "#058361", "amber": "#B65D08", "rose": "#CF345D", "violet": "#7743D8", "slate": "#52647A"}[name]
	if s == "" {
		return r.accent
	}
	a := ui.Hex(s)
	if t.Dark {
		return a.Mix(t.Text, .42)
	}
	return a
}
func (r renderer) surface(e ui.Element, k string) {
	t, a := r.t, r.accent
	e.Radius(t.Radius * 1.45)
	line := t.Border
	if t.Dark && k != "plain" {
		line = line.Mix(t.Text, .08)
		e.InsetShadow(0, 1, 1, 0, t.Text.Alpha(.065))
	}
	switch k {
	case "plain":
		return
	case "tinted":
		e.Background(t.Surface.Mix(a, .09)).Border(1, a.Alpha(.13))
	case "hero":
		e.Gradient(t.Surface.Mix(a, .24), t.Surface.Mix(a, .04), 135).Border(1, a.Alpha(.18))
	case "outlined":
		e.Border(1, a.Alpha(.4))
	default:
		e.Background(t.Surface).Border(1, line)
		if t.Dark {
			e.Gradient(t.Surface.Mix(t.Text, .035), t.Surface, 180)
		}
	}
}
func (r renderer) badge(c *ui.Context, text, style string, a ui.Color) {
	e := ui.Text(c, text).FontSize(r.t.Rem(.82)).FontWeight(600).Padding(4, 9).Radius(50).TextColor(a)
	switch style {
	case "solid":
		fg := ui.Hex("#ffffff")
		if int(a.R)*3+int(a.G)*6+int(a.B) > 1450 {
			fg = ui.Hex("#101318")
		}
		e.Background(a).TextColor(fg)
	case "outline":
		e.Border(1, a.Alpha(.5))
	default:
		e.Background(a.Alpha(.12))
	}
}
func (n *node) label(k string) string {
	if icons.Known(n.s("icon")) {
		return n.s(k)
	}
	return strings.TrimSpace(n.s("icon") + " " + n.s(k))
}
func align(k string) ui.Align {
	switch k {
	case "center":
		return ui.Center
	case "end":
		return ui.End
	case "stretch":
		return ui.Stretch
	case "between", "space-between":
		return ui.SpaceBetween
	case "around", "space-around":
		return ui.SpaceAround
	case "evenly", "space-evenly":
		return ui.SpaceEvenly
	}
	return ui.Start
}
func (r renderer) space(k string) float32 {
	v, ok := map[string]float32{"none": 0, "xs": 1, "sm": 2, "md": 3, "lg": 5}[k]
	if !ok {
		v = 2.5
	}
	return r.t.Space(v)
}

func drawIcon(c *ui.Context, name string, color ui.Color) {
	if icons.Known(name) {
		icons.Draw(c, name, c.Theme().Rem(1.1), color).Shrink(0)
	}
}
