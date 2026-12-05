// Package theme defines the minimal surface and geometry tokens for the app shell.
package theme

import "github.com/egoist/mygo/ui"

// Mode chooses between following the OS appearance or pinning light/dark.
type Mode uint8

const (
	ModeSystem Mode = iota
	ModeLight
	ModeDark
)

// Structural shell dimensions (in DIPs).
const (
	RailWidth    = 52
	RailBtnSize  = 36
	TopBarHeight = 40
	LeftWidth    = 220
	RightWidth   = 280
	NarrowWidth  = 1024
	CircleSize   = 40
	PillRadius   = 999
)

type Palette struct {
	Bg         ui.Color
	Surface    ui.Color
	Surface2   ui.Color
	Line       ui.Color
	LineStrong ui.Color
	Text       ui.Color
	TextMuted  ui.Color
	Brand      ui.Color
	Brand2     ui.Color
	Shadow     ui.Color
}

func Build(dark bool) (*ui.Theme, Palette) {
	h := ui.Hex
	p := Palette{
		Bg:         h("#fcfcfd"),
		Surface:    h("#ffffff"),
		Surface2:   h("#f2f2f4"),
		Line:       ui.RGBA(23, 23, 26, 0.08),
		LineStrong: ui.RGBA(23, 23, 26, 0.14),
		Text:       h("#17171a"),
		TextMuted:  h("#686b76"),
		Brand:      h("#1f4f9e"),
		Brand2:     h("#2f9fe0"),
		Shadow:     ui.RGBA(23, 23, 26, 0.06),
	}
	t := ui.LightTheme()
	if dark {
		t = ui.DarkTheme()
		p = Palette{
			Bg:         h("#17171a"),
			Surface:    h("#1f1f24"),
			Surface2:   h("#27272d"),
			Line:       ui.RGBA(255, 255, 255, 0.08),
			LineStrong: ui.RGBA(255, 255, 255, 0.16),
			Text:       h("#f4f4f6"),
			TextMuted:  h("#9ca0ac"),
			Brand:      h("#6aa9ef"),
			Brand2:     h("#45b2ee"),
			Shadow:     ui.RGBA(0, 0, 0, 0.32),
		}
	}
	t.Background, t.Surface, t.SurfaceHover, t.SurfacePressed = p.Bg, p.Surface, p.Surface2, p.Surface2
	t.Text, t.TextMuted, t.Border = p.Text, p.TextMuted, p.LineStrong
	t.Accent, t.AccentHover, t.AccentPressed, t.Focus = p.Brand, p.Brand2, p.Brand, p.Brand2
	t.InactiveAccent, t.AccentText = p.Brand, h("#ffffff")
	t.FontSize, t.Radius, t.Spacing = 15, 12, 4
	return t, p
}

func Tint(c ui.Color, alpha float32) ui.Color { return ui.RGBA(c.R, c.G, c.B, alpha) }
