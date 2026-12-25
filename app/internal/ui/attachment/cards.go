package attachment

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
)

var (
	overlayScrim = ui.RGBA(23, 23, 26, 0.68)
	overlayHover = ui.RGBA(255, 255, 255, 0.16)
	overlayInk   = ui.Hex("#ffffff")
)

// ImageCardProps describes an inline assistant image card.
type ImageCardProps struct {
	Label      string
	Picture    Picture
	Failed     bool
	AlwaysShow bool
	SaveLabel  string
	LoadLabel  string
	ErrorLabel string
	RetryLabel string
	OnOpen     func()
	OnSave     func()
	OnRetry    func()
}

// ImageCard renders a loaded image with a hover/touch save overlay, an inline
// error state with retry, or a loading skeleton.
func ImageCard(c *ui.Context, props ImageCardProps) {
	t := c.Theme()
	if props.Picture.Valid() {
		w, h := props.Picture.Size()
		if w > 0 && h > 0 {
			ratio := float32(w) / float32(h)
			width := min(float32(w), t.Rem(28), t.Rem(20)*ratio)
			frame := ui.Box(c).AlignSelf(ui.Start).Width(width).MaxWidthPercent(100).AspectRatio(ratio).
				Radius(t.Radius).Clip()
			frame.Children(func() {
				btn := ui.ButtonBase(c.Key("open")).Fill().Label(props.Label).Tooltip(props.Label).Cursor(ui.CursorPointer)
				btn.Children(func() {
					pic := props.Picture.Element(c).Label(props.Label).Fill().Fit(ui.Contain)
					motion.PressScale(btn, pic, 0.985)
				})
				if btn.Clicked() && props.OnOpen != nil {
					props.OnOpen()
				}
				if props.OnSave != nil && props.SaveLabel != "" {
					overlay := ui.Row(c.Key("save-overlay")).Absolute().Top(t.Space(2)).End(t.Space(2)).
						AlignItems(ui.Center).Padding(t.Space(.5)).
						Radius(t.Space(2)).Background(overlayScrim)
					targetOpacity := float32(1)
					if !props.AlwaysShow && !frame.Hovered() && !frame.FocusWithin() {
						targetOpacity = 0
					}
					overlay.Opacity(overlay.AnimateTo("vis", targetOpacity, motion.ControlEase))
					overlay.Children(func() {
						if overlayIconButton(c.Key("save"), "download", props.SaveLabel) {
							props.OnSave()
						}
					})
				}
			})
			return
		}
	}
	if props.Failed {
		ui.Row(c).AlignSelf(ui.Start).AlignItems(ui.Center).Gap(t.Space(2.5)).
			Padding(t.Space(2.5), t.Space(3)).Radius(t.Radius).
			Background(theme.Tint(t.Danger, 0.06)).Border(1, theme.Tint(t.Danger, 0.22)).Children(func() {
			icons.Draw(c, "warning", t.Space(4.5), t.Danger)
			ui.Column(c).Gap(t.Space(.5)).Children(func() {
				ui.Text(c, props.Label).Bold().FontSize(t.Rem(.9)).SingleLine().Ellipsis("…")
				ui.Text(c, props.ErrorLabel).FontSize(t.Rem(.82)).TextColor(t.Danger)
			})
			if props.OnRetry != nil && ui.Button(c.Key("retry"), props.RetryLabel).Clicked() {
				props.OnRetry()
			}
		})
		return
	}
	ui.Column(c).AlignSelf(ui.Start).Width(t.Rem(20)).Height(t.Rem(12.5)).Center().Gap(t.Space(2)).
		Radius(t.Radius).Background(t.SurfaceHover).Border(1, t.Border).Children(func() {
		loading.Ring(c, loading.Options{Size: t.Rem(1.25), Color: t.TextMuted}).Label(props.LoadLabel)
		ui.Text(c, props.LoadLabel).FontSize(t.Rem(.82)).TextColor(t.TextMuted)
	})
}

// FileCardProps describes a downloadable or previewable file attachment card.
type FileCardProps struct {
	Title        string
	Subtitle     string
	PreviewLabel string
	SaveLabel    string
	OnPreview    func()
	OnSave       func()
}

// FileCard renders an assistant-ui style attachment card with an icon tile,
// title/subtitle stack, and compact icon actions.
func FileCard(c *ui.Context, props FileCardProps) {
	t := c.Theme()
	ui.Row(c).FillWidth().MaxWidth(t.Rem(28)).AlignItems(ui.Center).Gap(t.Space(2.5)).
		Padding(t.Space(2.5)).Radius(t.Radius).
		Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Box(c).Size(t.Space(10), t.Space(10)).Shrink(0).Radius(t.Space(2.5)).
			Background(t.SurfaceHover).Center().Children(func() {
			icons.Draw(c, "file", t.Space(4.75), t.TextMuted)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
			ui.Text(c, props.Title).Bold().FontSize(t.Rem(.9)).SingleLine().Ellipsis("…").Tooltip(props.Title)
			if props.Subtitle != "" {
				ui.Text(c, props.Subtitle).FontSize(t.Rem(.78)).TextColor(t.TextMuted).SingleLine().Ellipsis("…").Tooltip(props.Subtitle)
			}
		})
		if props.OnPreview != nil || props.OnSave != nil {
			ui.Row(c).AlignItems(ui.Center).Gap(t.Space(.5)).Shrink(0).Children(func() {
				if props.OnPreview != nil && message.Action(c.Key("preview"), "expand", props.PreviewLabel, false) {
					props.OnPreview()
				}
				if props.OnSave != nil && message.Action(c.Key("save"), "download", props.SaveLabel, false) {
					props.OnSave()
				}
			})
		}
	})
}

// AudioCardProps describes an inline audio/voice message player card.
type AudioCardProps struct {
	Title      string
	Loading    bool
	Failed     bool
	Playing    bool
	Position   time.Duration
	Duration   time.Duration
	PlayLabel  string
	PauseLabel string
	LoadLabel  string
	ErrorLabel string
	SaveLabel  string
	OnToggle   func()
	OnSave     func()
}

// AudioCard renders an inline audio player card with play/pause control,
// playback progress, optional timestamp, and save action.
func AudioCard(c *ui.Context, props AudioCardProps) {
	t := c.Theme()
	if props.Playing {
		c.After(100 * time.Millisecond)
	}
	progress := 0.0
	if props.Duration > 0 {
		progress = min(max(float64(props.Position)/float64(props.Duration), 0), 1)
	}
	ui.Row(c).FillWidth().MaxWidth(t.Rem(28)).AlignItems(ui.Center).Gap(t.Space(2.5)).
		Padding(t.Space(2.5), t.Space(3)).Radius(t.Radius).
		Background(t.Surface).Border(1, t.Border).Children(func() {
		size := t.Space(9)
		if props.Loading {
			ui.Box(c).Size(size, size).Shrink(0).Radius(theme.PillRadius).
				Background(t.SurfaceHover).Center().Children(func() {
				loading.Ring(c, loading.Options{Size: t.Rem(1.15), Color: t.TextMuted}).Label(props.LoadLabel)
			})
		} else {
			iconName, btnLabel := "play", props.PlayLabel
			if props.Playing {
				iconName, btnLabel = "pause", props.PauseLabel
			}
			btn := ui.ButtonBase(c.Key("toggle")).Label(btnLabel).Tooltip(btnLabel).
				Size(size, size).Shrink(0).Radius(theme.PillRadius).Center().
				Background(t.Accent).Cursor(ui.CursorPointer).
				Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
			if btn.Hovered() || btn.Pressed() {
				btn.Background(t.AccentHover)
			}
			btn.Children(func() {
				icon := icons.Draw(c, iconName, t.Space(4), t.AccentText).ContentTransition(motion.IconSwapTransition)
				motion.PressScale(btn, icon, 0.86)
			})
			if btn.Clicked() && props.OnToggle != nil {
				props.OnToggle()
			}
		}
		ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(1.25)).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
				ui.Text(c, props.Title).Bold().FontSize(t.Rem(.88)).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").Tooltip(props.Title)
				if props.Duration > 0 {
					ui.Text(c, fmt.Sprintf("%s / %s", formatClock(props.Position), formatClock(props.Duration))).
						Font("monospace").FontFeatures("tnum").FontSize(t.Rem(.76)).TextColor(t.TextMuted).Shrink(0).
						ContentTransition(motion.NumericTransition)
				}
			})
			switch {
			case props.Failed:
				ui.Text(c, props.ErrorLabel).FontSize(t.Rem(.8)).TextColor(t.Danger)
			case props.Loading:
				ui.Progress(c, -1).FillWidth().Label(props.LoadLabel)
			default:
				ui.Progress(c, progress).FillWidth().Label(props.Title)
			}
		})
		if props.OnSave != nil && props.SaveLabel != "" {
			if message.Action(c.Key("save"), "download", props.SaveLabel, false) {
				props.OnSave()
			}
		}
	})
}

func overlayIconButton(c *ui.Context, iconName, label string) bool {
	t := c.Theme()
	size := t.Space(7)
	b := message.ActionFocus(ui.ButtonBase(c).Label(label).Tooltip(label)).Size(size, size).
		Center().Radius(t.Space(1.5)).Cursor(ui.CursorPointer).Background(ui.Transparent).
		Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
	if b.Hovered() || b.Pressed() {
		b.Background(overlayHover)
	}
	b.Children(func() {
		motion.PressScale(b, icons.Draw(c, iconName, t.Space(3.75), overlayInk), 0.86)
	})
	return b.Clicked()
}

func formatClock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	secs := int(d / time.Second)
	return fmt.Sprintf("%02d:%02d", secs/60, secs%60)
}
