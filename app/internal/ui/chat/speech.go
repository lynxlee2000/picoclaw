package chat

import (
	"context"
	"slices"
	"strings"

	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// A panel is bound to the current conversation, like a recording. Closing
// it stops this client's preflight but leaves any shared download running.
type speechPanel struct {
	open, settings, deleting, busy    bool
	cancel                            context.CancelFunc
	status                            protocol.AudioStatus
	model                             protocol.AudioModel
	lastEvent                         *protocol.AudioModel
	form                              *speechForm
	location, problem, result, action string
}

type speechForm struct {
	mode, device, idle int
	vad                bool
	times              []int
}

var speechModes = []string{"auto", "local", "cloud"}
var speechDevices = []string{"auto", "cpu", "gpu"}

func newSpeechForm(v protocol.AudioSettings) *speechForm {
	times := []int{60, 300, 900}
	if !slices.Contains(times, v.IdleTimeoutSeconds) {
		times = append(times, v.IdleTimeoutSeconds)
	}
	return &speechForm{mode: max(0, slices.Index(speechModes, v.Provider)), device: max(0, slices.Index(speechDevices, v.Device)),
		times: times, idle: slices.Index(times, v.IdleTimeoutSeconds), vad: v.VADEnabled}
}

func (f *speechForm) value(model string) protocol.AudioSettings {
	return protocol.AudioSettings{Provider: speechModes[f.mode], Model: model, Device: speechDevices[f.device], VADEnabled: f.vad, IdleTimeoutSeconds: f.times[f.idle]}
}

// CancelVoice also clears pending microphone activation when the window
// is hidden, minimized or switched to another conversation.
func (p *Pane) CancelVoice() {
	p.CancelRecording()
	if s := p.speech; s != nil {
		if s.cancel != nil {
			s.cancel()
		}
		p.speech = nil
	}
}

func (p *Pane) beginSpeech(l locales.Messages, settings bool) {
	if !p.gateway.Available() || p.recording != nil || p.speech != nil {
		return
	}
	location := l.SpeechHere()
	if p.current.gateway != "local" {
		location = l.SpeechRemote(p.gateway.Host)
	}
	s := &speechPanel{open: true, settings: settings, location: l.SpeechLocation(location)}
	p.speech = s
	p.syncSpeech(p.snapshot)
	p.requestSpeech(s, l, "")
}

// A pushed event updates the progress bar immediately. Always recheck the
// authenticated status before opening the microphone, including on reconnect.
func (p *Pane) syncSpeech(snapshot store.Snapshot) {
	s := p.speech
	if s == nil {
		return
	}
	for _, g := range snapshot.Gateways {
		if g.ID == snapshot.ActiveGatewayID && g.Audio != nil && g.Audio != s.lastEvent {
			s.lastEvent = g.Audio
			if s.model.ID == g.Audio.ID {
				s.model = *g.Audio
				if s.status.Provider == "local" {
					s.status.AudioModel = s.model
				}
			}
		}
	}
}

func speechError(l locales.Messages, problem store.SpeechProblem, fallback string) string {
	switch problem {
	case store.SpeechOK:
		return ""
	case store.SpeechUnavailable:
		return l.ChatASRUnavailable()
	case store.SpeechUnsupported:
		return l.ChatASRUnsupported()
	case store.SpeechAdminRequired:
		return l.SpeechAdmin()
	case store.SpeechBusy:
		return l.SpeechBusy()
	case store.SpeechProviderChanged:
		return l.SpeechChanged()
	case store.SpeechEmpty:
		return l.ChatNoSpeech()
	case store.SpeechLoadFailed:
		return l.SpeechLoadError()
	default:
		return fallback
	}
}

func (p *Pane) requestSpeech(s *speechPanel, l locales.Messages, action string) {
	if s.cancel != nil {
		s.cancel()
	}
	s.busy, s.problem, s.result, s.action = true, "", "", action
	req := store.SpeechRequest{Action: action, Settings: s.settings, ModelID: s.model.ID, Current: s.status}
	if action == "save" {
		req.Desired = s.form.value(s.status.Settings.Model)
	}
	s.cancel = p.store.RequestSpeech(p.ctx, p.gateway, req, func(update store.SpeechUpdate) {
		if p.speech != s {
			return
		}
		s.busy = update.Waiting
		s.problem = speechError(l, update.Problem, l.SpeechError())
		s.status, s.model = update.Status, update.Status.LocalModel()
		if update.Problem != store.SpeechOK {
			return
		}
		if s.settings {
			saved := !s.busy && (action == "save" || action == "use")
			if s.form == nil || saved {
				s.form = newSpeechForm(s.status.Settings)
			}
			if saved {
				s.result = l.SpeechSaved()
			}
			return
		}
		if update.ReadyToRecord {
			p.CancelVoice()
			p.startRecording(l, s.status.Provider, "")
		} else if action == "cancel" && !s.busy && s.status.Installed {
			p.CancelVoice()
		}
	})
}

func speechState(m protocol.AudioModel, l locales.Messages) string {
	switch m.Status {
	case "not_installed":
		return l.SpeechNotInstalled()
	case "installed":
		return l.SpeechInstalled()
	case "verifying":
		return l.SpeechVerifying()
	case "loading":
		return l.SpeechLoading()
	case "unloading":
		return l.SpeechUnloading()
	case "unsupported":
		if m.Error == "native_runtime_not_built" {
			return l.SpeechStatic()
		}
		return l.SpeechPlatform()
	case "ready":
		if m.Device != "" {
			return l.SpeechReady() + " · " + strings.ToUpper(m.Device)
		}
		return l.SpeechReady()
	case "failed":
		switch m.Error {
		case "checksum_mismatch":
			return l.SpeechChecksum()
		case "insufficient_space":
			return l.SpeechSpace()
		case "download_failed":
			return l.SpeechDownloadError()
		case "storage_failed":
			return l.SpeechStorage()
		case "load_failed", "inference_failed":
			return l.SpeechLoadError()
		}
		return l.SpeechError()
	}
	return l.SpeechChecking()
}
