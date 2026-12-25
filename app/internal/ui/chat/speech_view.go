package chat

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/composer"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

const voiceHintDuration = 2500 * time.Millisecond

var voiceHintFade = ui.Animation{Duration: 180 * time.Millisecond}

func speechDownloading(m *protocol.AudioModel) bool {
	return m != nil && m.Status == "downloading"
}

func speechPreparing(m *protocol.AudioModel) bool {
	if m == nil {
		return false
	}
	switch m.Status {
	case "verifying", "loading", "unloading":
		return true
	}
	return false
}

func (p *Pane) speechButton(c *ui.Context, l locales.Messages, size float32) {
	t := c.Theme()
	s := p.speech
	m := p.audioEvent
	if s != nil {
		m = &s.status.AudioModel
	}
	progress := -1.0
	var label, percent string
	if speechDownloading(m) {
		progress = min(max(m.Progress, 0), 1)
		percent = fmt.Sprintf("%.1f%%", 100*progress)
		label = l.SpeechDownloading(percent)
	}

	showingDownload := s != nil && s.open && s.busy && speechDownloading(m)
	preparing := s != nil && s.open && s.busy && speechPreparing(m)
	controls := ui.Row(c.Key("speech")).Gap(t.Space(1.5)).Shrink(1).MinWidth(size)
	if showingDownload && (controls.PressedOutside() || (!p.input.PickerOpen() && controls.OverlayShortcut(0, ui.KeyEscape))) {
		s.open = false
		showingDownload = false
	}
	var mic ui.Element
	controls.Children(func() {
		if showingDownload {
			if !p.phone {
				icons.Draw(c, "download", t.Space(4), t.TextMuted)
			}
			ui.Progress(c, progress).Label(label).Width(t.Rem(5)).Height(t.Space(1)).Shrink(1).MinWidth(0)
			ui.Text(c, percent).SingleLine().Shrink(0).
				FontSize(t.Rem(.85)).FontFeatures("tnum").TextColor(t.TextMuted)
			if s.canCancelDownload && actionButton(c, "x", l.SpeechCancelDownload(), size, false, false).Clicked() {
				p.requestSpeech(s, l, true)
			}
		}
		if preparing {
			mic = spinnerButton(c, speechState(*m, l), size)
			return
		}
		tooltip := l.ChatRecord()
		if p.voiceHint != "" {
			tooltip = ""
		}
		mic = actionButtonWithTooltip(c, "mic", l.ChatRecord(), tooltip, size, false, false)
		if progress >= 0 {
			mic.Label(l.ChatRecord() + " · " + label).Tooltip(label).Background(t.Accent.Alpha(.08))
			composer.ProgressRing(c, mic, progress, t.Accent)
		}
	})
	if !preparing {
		p.voiceHintOverlay(c, mic)
	}
	if !preparing && mic.Clicked() {
		if s == nil {
			p.beginSpeech(l)
		} else if speechDownloading(m) {
			s.open = !s.open
		}
	}
	if s != nil && s.askDownload {
		size := l.SpeechUnknownSize()
		if n := max(m.TotalBytes, m.Size); n > 0 {
			size = fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
		}
		switch ui.AlertDialog(c.Key("speech-download"), &s.askDownload, l.SpeechInstallTitle(), l.SpeechInstallText(m.Name, size), l.ChatCancel(), l.SpeechInstall()) {
		case 1:
			s.confirmed = true
			p.requestSpeech(s, l, false)
		case 0, ui.AlertDismissed:
			p.CancelVoice()
		}
	}
	if s != nil && !s.open && (!s.busy || !speechDownloading(m)) {
		p.CancelVoice()
	}
}

func (p *Pane) voiceHintOverlay(c *ui.Context, anchor ui.Element) {
	if p.voiceHint == "" {
		return
	}
	now := c.Now()
	if p.voiceHintUntil.IsZero() {
		p.voiceHintUntil = now.Add(voiceHintDuration)
	}
	left := p.voiceHintUntil.Sub(now)
	if left <= 0 {
		p.clearVoiceHint()
		return
	}
	c.After(left)
	t := c.Theme()
	fill, shadow := t.Surface, ui.RGBA(23, 23, 26, 0.14)
	if t.Dark {
		fill, shadow = t.SurfaceHover, ui.RGBA(0, 0, 0, 0.42)
	}
	ui.Overlay(c, func() {
		ui.Box(c.Key("voice-hint")).Absolute().IgnoreInput(true).Role(ui.RoleStatus).
			AttachTo(anchor, ui.AnchorTop, ui.AnchorBottom).MarginBottom(t.Space(1.5)).
			MaxWidth(t.Space(80)).Padding(t.Space(1.25), t.Space(2.5)).Radius(theme.PillRadius).
			Material(glass.Blur{Radius: 12}).
			Background(fill.Alpha(0.92)).Border(0.5, t.Border).
			Shadow(0, 4, 14, -2, shadow).
			Transition(ui.ElementTransition{
				Animation: &voiceHintFade,
				Enter:     &ui.Motion{Y: 4},
				Exit:      &ui.Motion{},
			}).Children(func() {
			ui.Text(c, p.voiceHint).FontSize(t.FontSize - 1.5).FontWeight(500).TextColor(t.Text).SingleLine()
		})
	})
}
