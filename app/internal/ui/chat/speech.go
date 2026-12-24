package chat

import (
	"context"
	"strings"

	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// A collapsed download still reports progress but cannot start the microphone.
type speechPanel struct {
	open, busy, canCancelDownload bool
	askDownload, confirmed        bool
	cancel                        context.CancelFunc
	status                        protocol.AudioStatus
}

// CancelVoice also clears pending microphone activation when the window
// is hidden, minimized or switched to another conversation.
func (p *Pane) CancelVoice() {
	p.CancelRecording()
	p.clearVoiceHint()
	if s := p.speech; s != nil {
		if s.cancel != nil {
			s.cancel()
		}
		p.speech = nil
	}
}

func (p *Pane) beginSpeech(l locales.Messages) {
	if !p.gateway.Available() || p.recording != nil || p.speech != nil {
		return
	}
	p.clearVoiceHint()
	s := &speechPanel{open: true}
	p.speech = s
	p.requestSpeech(s, l, false)
}

// A pushed event updates the progress bar immediately. Always recheck the
// authenticated status before opening the microphone, including on reconnect.
func (p *Pane) syncSpeech(snapshot store.Snapshot) {
	var model *protocol.AudioModel
	for _, g := range snapshot.Gateways {
		if g.ID == snapshot.ActiveGatewayID {
			model = g.Audio
			break
		}
	}
	if model == p.audioEvent {
		return
	}
	p.audioEvent = model
	if s := p.speech; model != nil && s != nil && s.status.Provider == "local" && s.status.ID == model.ID {
		s.status.AudioModel = *model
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

func (p *Pane) requestSpeech(s *speechPanel, l locales.Messages, cancelDownload bool) {
	if s.cancel != nil {
		s.cancel()
	}
	s.busy, s.canCancelDownload = true, false
	req := store.SpeechRequest{Current: s.status, CancelDownload: cancelDownload, ConfirmDownload: s.confirmed}
	s.cancel = p.store.RequestSpeech(p.ctx, p.gateway, req, func(update store.SpeechUpdate) {
		if p.speech != s {
			return
		}
		s.busy, s.canCancelDownload = update.Waiting, update.CanCancelDownload
		s.status = update.Status
		if s.busy {
			return
		}
		if update.NeedsConfirmation && s.open && !cancelDownload {
			s.askDownload = true
			return
		}
		if update.ReadyToRecord && s.open && !cancelDownload {
			p.CancelVoice()
			p.startRecording(l, s.status.Provider, s.status.SelectionRevision)
			return
		}
		msg := speechError(l, update.Problem, l.SpeechError())
		if msg == "" && (s.status.Status == "failed" || s.status.Status == "unsupported") {
			msg = speechState(s.status.AudioModel, l)
		}
		p.CancelVoice()
		if msg != "" && (!cancelDownload || update.Problem != store.SpeechOK) {
			p.notify(msg)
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
