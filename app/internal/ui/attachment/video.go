package attachment

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
)

var videoStageBg = ui.Hex("#0d0e11")

type videoScrubState struct {
	dragging   bool
	wasPlaying bool
	value      float64
	lastSeek   float64
	lastSeekAt time.Time
}

// OpenVideo opens encoded video bytes with MyGo's native system media framework.
func OpenVideo(data []byte) (*ui.VideoPlayer, error) {
	return video.OpenData(data)
}

// VideoControlsLabels holds localized labels for inline and modal video playback controls.
type VideoControlsLabels struct {
	Play        string
	Pause       string
	Mute        string
	Unmute      string
	Seek        string
	Loading     string
	Unavailable string
	Retry       string
}

// VideoCardProps describes an inline assistant video attachment card.
type VideoCardProps struct {
	Title        string
	Subtitle     string
	Loading      bool
	Failed       bool
	Active       bool
	AlwaysShow   bool
	Player       *ui.VideoPlayer
	PreviewLabel string
	SaveLabel    string
	Controls     VideoControlsLabels
	OnPlay       func()
	OnPreview    func()
	OnSave       func()
}

// VideoCard renders an inline video card in the conversation timeline. Once its
// first frame is ready it shows the paused poster frame with a centered play
// overlay; clicking plays in-place with floating corner actions and a single
// overlaid transport bar so no extra footer rows are added below the video.
func VideoCard(c *ui.Context, props VideoCardProps) {
	t := c.Theme()

	// 1. Failed to fetch or decode.
	if props.Failed || (props.Player != nil && props.Player.Err() != nil) {
		ui.Row(c).FillWidth().MaxWidth(t.Rem(28)).AlignItems(ui.Center).Gap(t.Space(2.5)).
			Padding(t.Space(2.5), t.Space(3)).Radius(t.Radius).
			Background(theme.Tint(t.Danger, 0.06)).Border(1, theme.Tint(t.Danger, 0.22)).Children(func() {
			icons.Draw(c, "warning", t.Space(4.5), t.Danger)
			ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
				ui.Text(c, props.Title).Bold().FontSize(t.Rem(.9)).SingleLine().Ellipsis("…").Tooltip(props.Title)
				ui.Text(c, props.Controls.Unavailable).FontSize(t.Rem(.82)).TextColor(t.Danger)
			})
			if props.OnPlay != nil && props.Controls.Retry != "" {
				if ui.Button(c.Key("retry"), props.Controls.Retry).Clicked() {
					props.OnPlay()
				}
			}
			if props.OnSave != nil && props.SaveLabel != "" {
				if message.Action(c.Key("save"), "download", props.SaveLabel, false) {
					props.OnSave()
				}
			}
		})
		return
	}

	// 2. Active inline playback mode: video fills the card; expand/save stay in
	// the top-right corner and transport controls overlay the bottom edge.
	if props.Active && props.Player != nil {
		p := props.Player
		width, ratio := videoPosterBox(c, p)
		frame := ui.Box(c).AlignSelf(ui.Start).Width(max(width, t.Rem(20))).MaxWidthPercent(100).
			AspectRatio(ratio).MaxHeight(t.Rem(20)).Radius(t.Radius).
			Background(videoStageBg).Border(1, t.Border).Clip()
		frame.Children(func() {
			surface := ui.ButtonBase(c.Key("surface")).Fill().Label(props.Title).Tooltip(props.Title).Cursor(ui.CursorPointer)
			surface.Children(func() {
				ui.Video(c, p).Label(props.Title).Fill().Fit(ui.Contain)
				switch {
				case !p.Ready() || p.Buffering():
					ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Gap(t.Space(1.5)).Children(func() {
						loading.Ring(c, loading.Options{Size: t.Rem(1.25), Color: overlayInk}).Label(props.Controls.Loading)
						if props.Controls.Loading != "" {
							ui.Text(c, props.Controls.Loading).FontSize(t.Rem(.8)).TextColor(overlayInk)
						}
					})
				case !p.Playing():
					ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Children(func() {
						ui.Box(c).Size(t.Space(12), t.Space(12)).Radius(theme.PillRadius).
							Background(overlayScrim).Center().Children(func() {
							icons.Draw(c, "play", t.Space(5), overlayInk)
						})
					})
				}
			})
			if surface.Clicked() {
				if p.Playing() {
					p.Pause()
				} else {
					p.Play()
				}
			}

			videoCornerOverlay(c, frame, props)

			bar := ui.Row(c.Key("controls")).Absolute().Bottom(t.Space(2)).Start(t.Space(2)).End(t.Space(2)).
				AlignItems(ui.Center).Gap(t.Space(1.5)).Padding(t.Space(1), t.Space(2)).
				Radius(t.Space(2.5)).Background(overlayScrim)
			scrub := ui.Local(bar, "scrub", func() videoScrubState { return videoScrubState{} })
			if !props.AlwaysShow && p.Playing() && !frame.Hovered() && !frame.FocusWithin() && !scrub.dragging {
				bar.Opacity(0)
			}
			bar.Children(func() {
				videoTransportControls(c, p, props.Controls, scrub, true)
			})
		})
		return
	}

	// 3. Ready first-frame poster cover (paused on frame 0; click to play in-place).
	if props.Player != nil && props.Player.Ready() {
		p := props.Player
		width, ratio := videoPosterBox(c, p)
		frame := ui.Box(c).AlignSelf(ui.Start).Width(width).MaxWidthPercent(100).AspectRatio(ratio).
			Radius(t.Radius).Background(videoStageBg).Border(1, t.Border).Clip()
		frame.Children(func() {
			btn := ui.ButtonBase(c.Key("play")).Fill().Label(props.Controls.Play).Tooltip(props.Title).Cursor(ui.CursorPointer)
			btn.Children(func() {
				ui.Video(c, p).Label(props.Title).Fill().Fit(ui.Contain)
				playBg := overlayScrim
				if btn.Hovered() || btn.Pressed() {
					playBg = t.Accent
				}
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Children(func() {
					ui.Box(c).Size(t.Space(12), t.Space(12)).Radius(theme.PillRadius).
						Background(playBg).Center().Children(func() {
						icons.Draw(c, "play", t.Space(5), overlayInk)
					})
				})
			})
			if btn.Clicked() && props.OnPlay != nil {
				props.OnPlay()
			}

			// Bottom-left title & duration badge.
			ui.Row(c).Absolute().Bottom(t.Space(2)).Start(t.Space(2)).End(t.Space(2)).
				AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).MaxWidthPercent(100).
					Padding(t.Space(.75), t.Space(2)).Radius(t.Space(2)).Background(overlayScrim).Children(func() {
					ui.Text(c, props.Title).FontSize(t.Rem(.78)).TextColor(overlayInk).
						Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
					if dur := p.Duration(); dur > 0 {
						ui.Text(c, formatClock(dur)).Font("monospace").FontFeatures("tnum").
							FontSize(t.Rem(.74)).TextColor(overlayInk).Shrink(0)
					}
				})
			})

			videoCornerOverlay(c, frame, props)
		})
		return
	}

	// 4. Loading first frame (keep ui.Video mounted if player exists so the engine
	// can deliver its first frame and wake the window) or unloaded placeholder.
	frame := ui.Box(c).AlignSelf(ui.Start).Width(t.Rem(20)).Height(t.Rem(12.5)).MaxWidthPercent(100).
		Radius(t.Radius).Background(t.SurfaceHover).Border(1, t.Border).Center().Clip()
	frame.Children(func() {
		if props.Player != nil {
			ui.Video(c, props.Player).Label(props.Title).Fill().Fit(ui.Contain)
		}
		if props.Loading || props.Player != nil {
			ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Gap(t.Space(1.5)).Padding(t.Space(3)).Children(func() {
				loading.Ring(c, loading.Options{Size: t.Rem(1.25), Color: t.TextMuted}).Label(props.Controls.Loading)
				ui.Text(c, props.Title).Bold().FontSize(t.Rem(.85)).SingleLine().Ellipsis("…").Tooltip(props.Title)
				if props.Controls.Loading != "" {
					ui.Text(c, props.Controls.Loading).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				}
			})
		} else {
			btn := ui.ButtonBase(c.Key("play")).Fill().Label(props.Controls.Play).Tooltip(props.Title).Cursor(ui.CursorPointer)
			btn.Children(func() {
				ui.Column(c).Fill().Center().Gap(t.Space(2)).Padding(t.Space(3)).Children(func() {
					playBg := t.Accent
					if btn.Hovered() || btn.Pressed() {
						playBg = t.AccentHover
					}
					ui.Box(c).Size(t.Space(11), t.Space(11)).Radius(theme.PillRadius).
						Background(playBg).Center().Children(func() {
						icons.Draw(c, "play", t.Space(4.75), t.AccentText)
					})
					ui.Text(c, props.Title).Bold().FontSize(t.Rem(.85)).SingleLine().Ellipsis("…").Tooltip(props.Title)
					if props.Subtitle != "" {
						ui.Text(c, props.Subtitle).FontSize(t.Rem(.76)).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
					}
				})
			})
			if btn.Clicked() && props.OnPlay != nil {
				props.OnPlay()
			}
		}
		videoCornerOverlay(c, frame, props)
	})
}

func videoAspectRatio(p *ui.VideoPlayer) float32 {
	if w, h := p.Size(); w > 0 && h > 0 {
		return min(max(float32(w)/float32(h), 0.75), 21.0/9.0)
	}
	return 16.0 / 9.0
}

func videoPosterBox(c *ui.Context, p *ui.VideoPlayer) (width, ratio float32) {
	t := c.Theme()
	ratio = videoAspectRatio(p)
	if w, h := p.Size(); w > 0 && h > 0 {
		naturalRatio := float32(w) / float32(h)
		ratio = min(max(naturalRatio, 0.75), 21.0/9.0)
		width = max(t.Rem(14), min(float32(w), t.Rem(28), t.Rem(20)*ratio))
		return width, ratio
	}
	return t.Rem(22), ratio
}

func videoCornerOverlay(c *ui.Context, frame ui.Element, props VideoCardProps) {
	hasPreview := props.OnPreview != nil && props.PreviewLabel != ""
	hasSave := props.OnSave != nil && props.SaveLabel != ""
	if !hasPreview && !hasSave {
		return
	}
	t := c.Theme()
	overlay := ui.Row(c).Absolute().Top(t.Space(2)).End(t.Space(2)).
		AlignItems(ui.Center).Gap(t.Space(.5)).Padding(t.Space(.5)).
		Radius(t.Space(2)).Background(overlayScrim)
	if !props.AlwaysShow && !frame.Hovered() && !frame.FocusWithin() {
		overlay.Opacity(0)
	}
	overlay.Children(func() {
		if hasPreview && overlayIconButton(c.Key("preview"), "expand", props.PreviewLabel) {
			props.OnPreview()
		}
		if hasSave && overlayIconButton(c.Key("save"), "download", props.SaveLabel) {
			props.OnSave()
		}
	})
}

func videoViewerBody(c *ui.Context, label string, p *ui.VideoPlayer, labels VideoControlsLabels) {
	t := c.Theme()
	ui.Column(c).Grow(1).MinHeight(0).FillWidth().Gap(t.Space(2)).Children(func() {
		ui.Box(c).Grow(1).MinHeight(0).FillWidth().Radius(t.Radius).
			Background(videoStageBg).Center().Clip().Children(func() {
			ui.Video(c, p).Label(label).Fill().Fit(ui.Contain)
			if !p.Ready() || p.Buffering() {
				ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Gap(t.Space(1.5)).Children(func() {
					loading.Ring(c, loading.Options{Size: t.Rem(1.35), Color: overlayInk}).Label(labels.Loading)
					if labels.Loading != "" {
						ui.Text(c, labels.Loading).FontSize(t.Rem(.85)).TextColor(overlayInk)
					}
				})
			}
		})
		row := ui.Row(c.Key("controls")).FillWidth().AlignItems(ui.Center).Gap(t.Space(2))
		scrub := ui.Local(row, "scrub", func() videoScrubState { return videoScrubState{} })
		row.Children(func() {
			videoTransportControls(c, p, labels, scrub, false)
		})
	})
}

func clampSeekDuration(seconds float64, dur time.Duration) time.Duration {
	if seconds <= 0 {
		return 0
	}
	target := time.Duration(seconds * float64(time.Second))
	if dur > 0 && target > dur {
		return dur
	}
	return target
}

func videoTransportControls(c *ui.Context, p *ui.VideoPlayer, labels VideoControlsLabels, scrub *videoScrubState, overlay bool) {
	t := c.Theme()
	if p.Playing() && !scrub.dragging {
		c.After(200 * time.Millisecond)
	}

	iconName, btnLabel := "play", labels.Play
	if p.Playing() || (scrub.dragging && scrub.wasPlaying) {
		iconName, btnLabel = "pause", labels.Pause
	}
	if overlay {
		if overlayIconButton(c.Key("toggle"), iconName, btnLabel) {
			if p.Playing() {
				p.Pause()
			} else {
				p.Play()
			}
		}
	} else {
		toggleSize := t.Space(8)
		toggle := ui.ButtonBase(c.Key("toggle")).Label(btnLabel).Tooltip(btnLabel).
			Size(toggleSize, toggleSize).Shrink(0).Radius(theme.PillRadius).Center().
			Background(t.Accent).Cursor(ui.CursorPointer)
		if toggle.Hovered() || toggle.Pressed() {
			toggle.Background(t.AccentHover)
		}
		toggle.Children(func() { icons.Draw(c, iconName, t.Space(3.75), t.AccentText) })
		if toggle.Clicked() {
			if p.Playing() {
				p.Pause()
			} else {
				p.Play()
			}
		}
	}

	pos, dur := p.Position(), p.Duration()
	if dur > 0 {
		if !scrub.dragging {
			scrub.value = pos.Seconds()
		}
		maxSec := max(dur.Seconds(), 0.001)
		slider := ui.Slider(c.Key("seek"), &scrub.value, 0, maxSec).
			Grow(1).MinWidth(0).Label(labels.Seek)
		pressed := slider.Pressed()
		changed := slider.Changed()
		switch {
		case pressed && !scrub.dragging:
			scrub.dragging = true
			scrub.wasPlaying = p.Playing()
			if scrub.wasPlaying {
				p.Pause()
			}
			if changed {
				scrub.lastSeek = scrub.value
				scrub.lastSeekAt = time.Now()
				p.Seek(clampSeekDuration(scrub.value, dur))
			}
		case pressed && scrub.dragging:
			if changed && math.Abs(scrub.value-scrub.lastSeek) >= 0.2 && time.Since(scrub.lastSeekAt) >= 120*time.Millisecond {
				scrub.lastSeek = scrub.value
				scrub.lastSeekAt = time.Now()
				p.Seek(clampSeekDuration(scrub.value, dur))
			}
		case !pressed && scrub.dragging:
			wasPlaying := scrub.wasPlaying
			scrub.dragging = false
			scrub.wasPlaying = false
			if slider.PressCanceled() {
				if wasPlaying {
					p.Play()
				}
			} else {
				target := clampSeekDuration(scrub.value, dur)
				p.Seek(target)
				if wasPlaying && target < dur {
					p.Play()
				}
			}
		case changed:
			// Keyboard seek (arrows/Home/End) or single-frame jump.
			wasPlaying := p.Playing()
			target := clampSeekDuration(scrub.value, dur)
			p.Seek(target)
			if wasPlaying && target < dur {
				p.Play()
			}
		}

		displayPos := pos
		if scrub.dragging {
			displayPos = clampSeekDuration(scrub.value, dur)
		}
		clockColor := t.TextMuted
		if overlay {
			clockColor = overlayInk
		}
		ui.Text(c, fmt.Sprintf("%s / %s", formatClock(displayPos), formatClock(dur))).
			Font("monospace").FontFeatures("tnum").FontSize(t.Rem(.76)).
			TextColor(clockColor).Shrink(0)
	} else {
		ui.Spacer(c)
	}

	muteIcon, muteLabel := "volume", labels.Mute
	if p.Muted() {
		muteIcon, muteLabel = "volume-off", labels.Unmute
	}
	if overlay {
		if overlayIconButton(c.Key("mute"), muteIcon, muteLabel) {
			p.SetMuted(!p.Muted())
		}
	} else if message.Action(c.Key("mute"), muteIcon, muteLabel, false) {
		p.SetMuted(!p.Muted())
	}
}
