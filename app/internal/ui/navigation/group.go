// Package navigation shares selection and hover feedback across PicoBot's navigation controls.
package navigation

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
)

var (
	// SidebarSpring animates desktop sidebar collapse and expansion without bounce.
	SidebarSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond}}
	// NavSlide animates directional back/forward and page transitions.
	NavSlide           = ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseOut}
	titleBarButtonEase = ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut}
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

// DrawIcon keeps the rail and menu icons on the same press feedback.
// The button retains its full hit area while the icon scales.
func DrawIcon(c *ui.Context, button ui.Element, icon string, ink ui.Color) ui.Element {
	const iconPressScale = 0.88
	return motion.PressScale(button, icons.Draw(c, icon, c.Theme().Space(4.5), ink), iconPressScale)
}

// CircleIconButton is the shell's menu and back control.
func CircleIconButton(c *ui.Context, p theme.Palette, icon, label string) ui.Element {
	btn := ui.ButtonBase(c).Size(theme.CircleSize, theme.CircleSize).Radius(theme.PillRadius).
		Background(p.Surface).Border(1, p.LineStrong).Shadow(0, 1, 3, 0, p.Shadow).
		Center().Label(label).Tooltip(label)
	btn.Children(func() {
		DrawIcon(c, btn, icon, p.Text)
	})
	return btn
}

// WindowInset leaves a drag margin below the title bar's traffic lights.
func WindowInset(c *ui.Context) float32 {
	return c.TitleBar().Bottom + c.Theme().Space(2)
}

// TitleBarBand returns the height of the desktop title bar band.
func TitleBarBand(bar ui.TitleBar) float32 {
	return max(bar.Height, float32(theme.TopBarHeight))
}

// TitleBarLeftPad clears the traffic lights on macOS and aligns with the
// sidebar gutter elsewhere.
func TitleBarLeftPad(c *ui.Context, bar ui.TitleBar) float32 {
	t := c.Theme()
	if bar.Left > 0 {
		return bar.Left + t.Space(2.5)
	}
	return t.Space(4.75)
}

// TitleBarControls configures the desktop title bar sidebar toggle and
// back/forward navigation buttons.
type TitleBarControls struct {
	ShowSidebarToggle bool
	SidebarCollapsed  bool
	SidebarLabel      string
	OnToggleSidebar   func()

	BackLabel    string
	BackDisabled bool
	OnBack       func()

	ForwardLabel    string
	ForwardDisabled bool
	OnForward       func()
}

func titleBarIconButton(c *ui.Context, p theme.Palette, key, icon, label string, sc Shortcut, disabled, active bool) bool {
	t := c.Theme()
	btn := ui.ButtonBase(c.Key(key)).Size(t.Space(7.5), t.Space(7.5)).Radius(t.Space(2)).
		Center().Disabled(disabled).Label(label).Background(ui.Transparent).
		Transition(ui.ElementTransition{Colors: true, Animation: &titleBarButtonEase})
	sc.Decorate(btn, label, true)
	if !disabled {
		btn.Cursor(ui.CursorPointer)
		if btn.Hovered() || btn.Pressed() || active {
			btn.Background(p.Surface2)
		}
	}
	targetInk := p.Text
	if disabled {
		targetInk = p.TextMuted.Alpha(.38)
	}
	ink := btn.AnimateColor("ink", targetInk, titleBarButtonEase)
	btn.Children(func() {
		if disabled {
			icons.Draw(c, icon, t.Space(4.5), ink)
		} else {
			DrawIcon(c, btn, icon, ink)
		}
	})
	return !disabled && btn.Clicked()
}

// TitleBarNav renders the shared desktop title bar navigation controls
// ([sidebar toggle] [<] [>]) aligned with the window traffic lights.
func TitleBarNav(c *ui.Context, p theme.Palette, opts TitleBarControls) {
	t := c.Theme()
	ui.Row(c.Key("titlebar-nav")).AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		if opts.ShowSidebarToggle {
			if titleBarIconButton(c, p, "toggle-sidebar", "sidebar-left", opts.SidebarLabel, ShortcutToggleSidebar, false, opts.SidebarCollapsed) && opts.OnToggleSidebar != nil {
				opts.OnToggleSidebar()
			}
		}
		ui.Row(c.Key("titlebar-history")).AlignItems(ui.Center).Gap(t.Space(.5)).Children(func() {
			if titleBarIconButton(c, p, "back", "chev-l", opts.BackLabel, ShortcutBack, opts.BackDisabled, false) && opts.OnBack != nil {
				opts.OnBack()
			}
			if titleBarIconButton(c, p, "forward", "chev-r", opts.ForwardLabel, ShortcutForward, opts.ForwardDisabled, false) && opts.OnForward != nil {
				opts.OnForward()
			}
		})
	})
}
