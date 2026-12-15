// Package navigation shares selection and hover feedback across PicoBot's navigation controls.
package navigation

import (
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
)

// Style applies the item's state and returns its foreground for custom icons.
type Style func(item ui.Element, selected bool) ui.Color

// Group keeps the native ButtonBase and SidebarItem input behavior. MyGo
// v0.11.1 paints each SidebarItem's hover separately, so suppress that fill
// inside the group and let one highlight move between unselected items.
func Group(c *ui.Context, p theme.Palette, build func(Style)) ui.Element {
	t := *c.Theme()
	t.SurfaceHover = ui.Transparent
	group := ui.Themed(c, &t).Background(ui.Transparent).Shrink(0)
	radius := t.Space(2.5)
	motion.HoverHighlight(c, group, motion.HighlightStyle{Color: p.Surface2, Radius: radius}, func(track func(ui.Element)) {
		build(func(item ui.Element, selected bool) ui.Color {
			// Reserve the border on every row so selection never moves its label.
			item.Radius(radius).Border(1, ui.Transparent)
			color := p.Text
			if selected {
				item.Background(p.Surface2).BorderColor(p.LineStrong).Shadow(0, 1, 3, 0, p.Shadow)
			} else {
				track(item)
				if !item.Hovered() {
					color = p.TextMuted
				}
			}
			item.TextColor(color)
			return color
		})
	})
	return group
}
