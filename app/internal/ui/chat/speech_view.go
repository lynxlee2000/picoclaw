package chat

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (p *Pane) speechDialog(c *ui.Context, l locales.Messages) {
	s := p.speech
	if s == nil {
		return
	}
	t := c.Theme()
	w, h := c.Size()
	top, right, bottom, left := c.SafeArea()
	pad := t.Space(3)
	resume := s.model.DownloadedBytes > 0 && s.model.DownloadedBytes < s.model.TotalBytes
	canInstall := !s.model.Installed && s.status.CanManage && s.model.Status != "unsupported"
	title := l.SpeechEnable()
	if s.settings || s.model.ID == "" || s.status.Provider == "cloud" || s.model.Status == "unsupported" {
		title = l.SpeechTitle()
	}
	// Keep both the actions and the scrollable body above a mobile keyboard.
	ui.DialogBase(c.Key("speech"), &s.open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, .42)).Padding(top, right, bottom, left)
		panel.Label(title).Width(min(w-left-right-2*pad, t.Rem(31))).MaxHeight(h-top-bottom-2*pad).
			Padding(t.Space(4)).Gap(pad).Radius(t.Radius+t.Space(1)).Background(t.Background).Border(1, t.Border)
		ui.Text(c, title).Bold().FontSize(t.Rem(1.2))
		ui.Scroll(c.Key("speech-body")).FillWidth().MinHeight(0).Shrink(1).Gap(t.Space(2)).Children(func() {
			if s.settings && s.form != nil {
				p.speechSettings(c, s, l)
			} else if s.model.ID != "" && s.status.Provider == "local" {
				speechNote(c, s.location)
				if !s.busy && s.problem == "" && canInstall {
					prompt := l.SpeechConfirm(speechSize(s.model.TotalBytes))
					if resume {
						prompt = l.SpeechRemaining(speechSize(s.model.TotalBytes - s.model.DownloadedBytes))
					}
					ui.Text(c, prompt).FillWidth()
				}
				speechProgress(c, s.model, l)
				if s.busy && s.model.Status == "downloading" && s.status.CanManage {
					speechNote(c, l.SpeechCancelNote())
				}
			} else if s.busy {
				ui.Progress(c, -1).Label(l.SpeechChecking())
				speechNote(c, l.SpeechChecking())
			}
			if s.problem != "" {
				ui.Text(c, s.problem).FillWidth().TextColor(t.Danger).Role(ui.RoleStatus)
			}
			if s.result != "" {
				ui.Text(c, s.result).FillWidth().Role(ui.RoleStatus)
			}
		})
		ui.Row(c.Key("speech-actions")).FillWidth().Wrap().Justify(ui.End).Gap(t.Space(2)).Children(func() {
			closeLabel := l.ChatCancel()
			if s.settings || s.busy || s.model.Status == "unsupported" {
				closeLabel = l.SpeechClose()
			}
			if ui.Button(c.Key("close"), closeLabel).Clicked() {
				s.open = false
				return
			}
			if s.busy {
				if (s.model.Status == "downloading" || (s.model.Status == "verifying" && s.action == "download")) && s.status.CanManage && s.action != "cancel" {
					if ui.Button(c, l.SpeechCancelDownload()).Clicked() {
						p.requestSpeech(s, l, "cancel")
					}
				}
				return
			}
			if s.settings && s.form != nil {
				if s.status.CanManage && p.recording == nil {
					dirty := s.form.value(s.status.Settings.Model) != s.status.Settings
					if ui.PrimaryButton(c, l.SpeechSave()).Disabled(!dirty).Clicked() {
						p.requestSpeech(s, l, "save")
					}
				}
				return
			}
			switch {
			case s.problem != "":
				if ui.Button(c, l.ChatRetry()).Clicked() {
					p.requestSpeech(s, l, "")
				}
			case canInstall:
				label := l.SpeechInstall()
				if resume {
					label = l.SpeechResume()
				}
				if ui.PrimaryButton(c, label).Clicked() {
					p.requestSpeech(s, l, "download")
				}
			case s.model.Status == "failed" && s.status.CanManage:
				if ui.Button(c, l.ChatRetry()).Clicked() {
					p.requestSpeech(s, l, "load")
				}
			}
		})
	})
	if !s.open {
		p.CancelVoice()
		return
	}
	if ui.AlertDialogWith(c.Key("delete-speech"), &s.deleting, l.SpeechDeleteTitle(), l.SpeechDeleteNote(),
		ui.AlertButton{Label: l.ChatCancel()}, ui.AlertButton{Label: l.SpeechDelete(), Destructive: true}) == 1 {
		p.requestSpeech(s, l, "delete")
	}
}

func speechSize(n int64) string {
	if n > 0 && n < 1<<20 {
		return fmt.Sprintf("%.0f KiB", float64(n)/1024)
	}
	return fmt.Sprintf("%.0f MiB", float64(n)/(1<<20))
}

func speechNote(c *ui.Context, text string) {
	t := c.Theme()
	ui.Text(c, text).FillWidth().TextColor(t.TextMuted).FontSize(t.Rem(.92))
}

func speechProgress(c *ui.Context, m protocol.AudioModel, l locales.Messages) {
	switch m.Status {
	case "downloading":
		label := l.SpeechDownloading(fmt.Sprintf("%.1f%%", 100*m.Progress))
		ui.Text(c, label).Role(ui.RoleStatus)
		ui.Progress(c, m.Progress).Label(label)
		detail := speechSize(m.DownloadedBytes) + " / " + speechSize(m.TotalBytes)
		if m.BytesPerSecond > 0 {
			detail += fmt.Sprintf("  ·  %.1f MiB/s", float64(m.BytesPerSecond)/(1<<20))
		}
		speechNote(c, detail)
	case "loading", "unloading", "verifying":
		label := speechState(m, l)
		ui.Text(c, label).Role(ui.RoleStatus)
		ui.Progress(c, -1).Label(label)
	case "failed", "unsupported":
		ui.Text(c, speechState(m, l)).TextColor(c.Theme().Danger).FillWidth().Role(ui.RoleStatus)
	default:
		speechNote(c, speechState(m, l))
	}
}

func (p *Pane) speechSettings(c *ui.Context, s *speechPanel, l locales.Messages) {
	t := c.Theme()
	f := s.form
	st, m := s.status, s.model
	blocked := s.busy || p.recording != nil || !st.CanManage
	ui.Text(c, l.SpeechProvider()).Bold()
	ui.Segmented(c.Key("speech-method"), &f.mode, l.SpeechAuto(), l.SpeechLocal(), l.SpeechCloud()).
		FillEqually().Disabled(blocked).Label(l.SpeechProvider())
	if f.mode == 0 {
		speechNote(c, l.SpeechAutoNote())
	}
	if f.mode == 2 || (f.mode == 0 && st.Provider == "cloud") {
		speechNote(c, l.SpeechCloudNote())
	}
	if st.Provider == "cloud" && !st.Available {
		speechNote(c, l.ChatASRUnavailable())
	} else {
		speechNote(c, l.SpeechActive(st.Name))
	}
	ui.Divider(c)
	ui.Text(c, m.Name+"  ·  "+speechSize(m.Size)).Bold().FillWidth()
	speechNote(c, s.location)
	speechProgress(c, m, l)
	if !st.CanManage {
		speechNote(c, l.SpeechAdmin())
	}
	dirty := f.value(st.Settings.Model) != st.Settings
	if st.CanManage && m.Status != "unsupported" && !s.busy {
		ui.Row(c.Key("model-actions")).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
			locked := blocked || dirty || store.SpeechTransition(m.Status)
			if !m.Installed {
				if ui.PrimaryButton(c, l.SpeechDownload()).Disabled(locked).Clicked() {
					p.requestSpeech(s, l, "download")
				}
				return
			}
			if st.Settings.Provider != "local" && ui.Button(c, l.SpeechUse()).Disabled(locked).Clicked() {
				p.requestSpeech(s, l, "use")
			}
			if m.Loaded {
				if ui.Button(c, l.SpeechUnload()).Disabled(locked).Clicked() {
					p.requestSpeech(s, l, "unload")
				}
			} else if ui.Button(c, l.SpeechLoad()).Disabled(locked).Clicked() {
				p.requestSpeech(s, l, "load")
			}
			if ui.Button(c, l.SpeechDelete()).Disabled(locked).Clicked() {
				s.deleting = true
			}
		})
	}
	if s.action == "save" && s.busy {
		speechNote(c, l.SpeechSaving())
	}
	ui.Divider(c)
	ui.Text(c, l.SpeechDevice()).Bold()
	ui.Segmented(c.Key("speech-device"), &f.device, l.SpeechAuto(), "CPU", "GPU").FillEqually().Disabled(blocked).Label(l.SpeechDevice())
	ui.Checkbox(c, &f.vad, l.SpeechVAD()).Disabled(blocked)
	ui.Text(c, l.SpeechIdle()).Bold()
	labels := make([]string, len(f.times))
	for i, n := range f.times {
		if n%60 == 0 {
			labels[i] = l.SpeechMinutes(strconv.Itoa(n / 60))
		} else {
			labels[i] = l.SpeechSeconds(strconv.Itoa(n))
		}
	}
	ui.Segmented(c.Key("speech-idle"), &f.idle, labels...).FillEqually().Disabled(blocked).Label(l.SpeechIdle())
	ui.Divider(c)
	if p.record == nil {
		speechNote(c, l.SpeechMicUnavailable())
		return
	}
	if p.recording != nil {
		if p.recording.problem != "" {
			ui.Text(c, p.recording.problem).FillWidth().TextColor(t.Danger).Role(ui.RoleStatus)
		}
		ui.Row(c.Key("test-input")).FillWidth().AlignItems(ui.Center).Children(func() { p.recordingControls(c, l, t.Space(11)) })
		return
	}
	ui.Row(c.Key("speech-tests")).FillWidth().Gap(t.Space(2)).Wrap().Children(func() {
		if ui.Button(c, l.SpeechTestMic()).Disabled(s.busy).Clicked() {
			s.result, s.problem = "", ""
			p.startRecording(l, "", "mic")
		}
		if ui.Button(c, l.SpeechTestASR()).Disabled(s.busy || dirty || !st.Available).Clicked() {
			s.result, s.problem = "", ""
			p.startRecording(l, st.Provider, "asr")
		}
	})
	speechNote(c, l.SpeechTestPrivacy())
}
