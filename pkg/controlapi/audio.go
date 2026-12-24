package controlapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/sipeed/picoclaw/pkg/audio/asr"
	"github.com/sipeed/picoclaw/pkg/audio/asr/local"
	"github.com/sipeed/picoclaw/pkg/audio/wav"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/events"
)

func speechOptions(cfg *config.Config) local.Options {
	v := cfg.Voice.Effective().Local
	return local.Options{
		Model: v.Model, Device: v.Device, VAD: *v.VADEnabled,
		Idle: time.Duration(v.IdleTimeoutSeconds) * time.Second, Mirror: v.DownloadMirror, Proxy: cfg.Tools.Web.Proxy,
	}
}

func (s *server) mountAudio(ctx context.Context, mux *http.ServeMux) {
	home := s.options.Home
	if home == "" {
		home = config.GetHome()
	}
	s.speech = local.New(ctx, home, speechOptions(s.options.Agent.GetConfig()), func(state local.State) {
		s.publish(events.KindAudioModelUpdated, protocol.AudioModel(state))
	})
	mux.HandleFunc("POST "+protocol.TranscriptionRoute, s.transcribe)
	mux.HandleFunc("GET "+protocol.AudioStatusRoute, s.audioStatus)
	mux.HandleFunc("GET "+protocol.AudioModelsRoute, func(w http.ResponseWriter, _ *http.Request) {
		models := s.speech.Models()
		entries := make([]protocol.AudioModelEntry, len(models))
		for i, m := range models {
			entries[i] = protocol.AudioModelEntry{
				AudioModel: protocol.AudioModel(m.State), License: m.License,
				Languages: m.Languages, Recommended: m.Recommended,
			}
		}
		respond(w, http.StatusOK, entries)
	})
	mux.HandleFunc("POST "+protocol.AudioModelsRoute+"/{id}/{action}", s.manageAudio)
	mux.HandleFunc("DELETE "+protocol.AudioModelsRoute+"/{id}", s.manageAudio)
}

// Capture provider selection and availability once per request. Never fall
// back to a cloud provider after accepting a local recording.
type dictationSource struct {
	status     protocol.AudioStatus
	transcribe func(context.Context, []byte) (*asr.TranscriptionResponse, error)
}

func (s *server) dictationProvider() (source dictationSource) {
	v, cloud := s.options.Agent.DictationRuntime()
	var generation uint64
	defer func() {
		st := &source.status
		st.Settings = protocol.AudioSettings{Provider: v.Provider, CloudModel: v.ModelName, Model: v.Local.Model, Device: v.Local.Device, IdleTimeoutSeconds: v.Local.IdleTimeoutSeconds, VADEnabled: *v.Local.VADEnabled}
		st.SelectionRevision = tokenHash(fmt.Sprintf("%s/%s/%s/%s/%s/%d", s.id, v.Provider, st.Provider, st.AccountID, st.ID, generation))
	}()
	model := protocol.AudioModel(s.speech.Status())
	if v.Provider == "local" || (v.Provider == "auto" && cloud == nil) {
		source = dictationSource{status: protocol.AudioStatus{Provider: "local", AudioModel: model}}
		// Avoid holding a recording in the queue behind a long download.
		if model.Installed || model.Status == local.Verifying {
			source.transcribe = s.transcribeLocal
		}
		return source
	}
	source = dictationSource{status: protocol.AudioStatus{Provider: "cloud", Local: &model}}
	source.status.ID = v.ModelName
	if tr, ok := cloud.(interface {
		Target() (string, string, uint64)
	}); ok {
		source.status.ID, source.status.AccountID, generation = tr.Target()
	}
	if cloud == nil {
		source.status.Status, source.status.Error = "failed", "asr_unavailable"
	} else {
		source.status.Name, source.status.Engine = cloud.Name(), cloud.Name()
		source.status.Status, source.status.Available = "ready", true
		source.transcribe = func(ctx context.Context, data []byte) (*asr.TranscriptionResponse, error) {
			return transcribeFile(ctx, cloud, data)
		}
	}
	return source
}

func (s *server) transcribeLocal(ctx context.Context, data []byte) (*asr.TranscriptionResponse, error) {
	samples := wav.Samples(data)
	text, language, err := s.speech.Recognize(ctx, samples)
	if err != nil {
		return nil, err
	}
	return &asr.TranscriptionResponse{Text: text, Language: language, Duration: float64(len(samples)) / wav.Rate}, nil
}

func (s *server) audioStatus(w http.ResponseWriter, r *http.Request) {
	status := s.dictationProvider().status
	status.CanManage = hasScope(principalFrom(r).Device, "admin")
	respond(w, http.StatusOK, status)
}

func (s *server) manageAudio(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("id") != s.speech.Status().ID {
		problem(w, http.StatusNotFound, "unknown_model")
		return
	}
	if r.ContentLength != 0 || r.URL.RawQuery != "" {
		problem(w, http.StatusBadRequest, "unexpected_model_parameters")
		return
	}
	var err error
	status := http.StatusOK
	switch {
	case r.Method == http.MethodDelete:
		err = s.speech.Delete()
	case r.PathValue("action") == "download":
		err = s.speech.Download()
		status = http.StatusAccepted
	case r.PathValue("action") == "load":
		err = s.speech.Load()
		status = http.StatusAccepted
	case r.PathValue("action") == "cancel":
		s.speech.Cancel()
	case r.PathValue("action") == "unload":
		err = s.speech.Unload()
	default:
		problem(w, http.StatusNotFound, "unknown_model_action")
		return
	}
	switch {
	case errors.Is(err, local.ErrNotInstalled):
		problem(w, http.StatusConflict, "model_not_installed")
	case errors.Is(err, local.ErrBusy):
		problem(w, http.StatusConflict, "model_busy")
	case errors.Is(err, errors.ErrUnsupported):
		problem(w, http.StatusNotImplemented, "unsupported_platform")
	case err != nil:
		problem(w, http.StatusInternalServerError, "model_operation_failed")
	default:
		respond(w, status, protocol.AudioModel(s.speech.Status()))
	}
}
