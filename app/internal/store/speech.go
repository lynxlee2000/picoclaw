package store

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type SpeechProblem uint8

const (
	SpeechOK SpeechProblem = iota
	SpeechFailed
	SpeechUnavailable
	SpeechUnsupported
	SpeechAdminRequired
	SpeechBusy
	SpeechProviderChanged
	SpeechEmpty
	SpeechLoadFailed
)

func speechProblem(err error) SpeechProblem {
	if err == nil {
		return SpeechOK
	}
	api, ok := errors.AsType[*client.APIError](err)
	if !ok {
		return SpeechFailed
	}
	switch api.Code {
	case "asr_unavailable":
		return SpeechUnavailable
	case "no_speech":
		return SpeechEmpty
	case "asr_provider_changed":
		return SpeechProviderChanged
	case "model_busy":
		return SpeechBusy
	}
	switch api.Status {
	case http.StatusNotFound:
		return SpeechUnsupported
	case http.StatusForbidden, http.StatusUnauthorized:
		return SpeechAdminRequired
	}
	return SpeechFailed
}

type SpeechRequest struct {
	Action   string
	ModelID  string
	Settings bool
	Current  protocol.AudioStatus
	Desired  protocol.AudioSettings
}

type SpeechUpdate struct {
	Status        protocol.AudioStatus
	Problem       SpeechProblem
	Waiting       bool
	ReadyToRecord bool
}

func SpeechTransition(status string) bool {
	switch status {
	case "downloading", "verifying", "loading", "unloading":
		return true
	}
	return false
}

// RequestSpeech runs a model operation and follows it until it settles.
// Closing the UI cancels observation only. A shared download is canceled
// exclusively by the explicit cancel action.
func (s *AppStore) RequestSpeech(parent context.Context, ref GatewayRef, req SpeechRequest, receive func(SpeechUpdate)) context.CancelFunc {
	ctx, cancel := context.WithCancel(parent)
	go func() {
		publish := func(update SpeechUpdate) {
			s.dispatchResult(ctx, ref, func() { receive(update) })
		}
		publishFinal := func(update SpeechUpdate) {
			s.dispatchResult(ctx, ref, func() {
				defer cancel()
				receive(update)
			})
		}
		g, work, release, err := s.connection(ctx, ref)
		if err != nil {
			if ctx.Err() == nil {
				publishFinal(SpeechUpdate{Status: req.Current, Problem: speechProblem(err)})
			} else {
				cancel()
			}
			return
		}
		defer release()
		update := runSpeech(work, g, req, publish)
		if work.Err() == nil {
			publishFinal(update)
		} else if ctx.Err() == nil {
			publishFinal(SpeechUpdate{Status: update.Status, Problem: speechProblem(work.Err())})
		} else {
			cancel()
		}
	}()
	return cancel
}

func runSpeech(ctx context.Context, g *client.GatewayClient, req SpeechRequest, progress func(SpeechUpdate)) SpeechUpdate {
	status := req.Current
	expected := status.Provider
	settingsChange := req.Action == "save" || req.Action == "use"
	var err error
	switch req.Action {
	case "save", "use":
		if req.Action == "use" {
			req.Desired = status.Settings
			req.Desired.Provider, req.Desired.Model = "local", req.ModelID
		}
		err = g.UpdateAudioSettings(ctx, status.Settings, req.Desired)
	case "":
	default:
		_, err = g.AudioAction(ctx, req.ModelID, req.Action)
	}

	// Notifications are hints. Always confirm the effective provider over
	// the authenticated API before enabling the microphone.
	deadline := time.Now().Add(30 * time.Second)
	requestedLoad := req.Action == "load"
	for err == nil && ctx.Err() == nil {
		var latest protocol.AudioStatus
		latest, err = g.AudioStatus(ctx)
		if err != nil {
			break
		}
		status = latest
		model := status.LocalModel()
		applying := settingsChange && status.Settings != req.Desired
		if applying && time.Now().After(deadline) {
			return SpeechUpdate{Status: status, Problem: SpeechFailed}
		}
		if !req.Settings && expected != "" && status.Provider != expected {
			return SpeechUpdate{Status: status, Problem: SpeechProviderChanged}
		}
		expected = status.Provider
		if applying || (req.Settings || status.Provider == "local") && SpeechTransition(model.Status) {
			progress(SpeechUpdate{Status: status, Waiting: true})
			delay := 300 * time.Millisecond
			if model.Status == "downloading" {
				delay = time.Second
			}
			select {
			case <-ctx.Done():
				return SpeechUpdate{}
			case <-time.After(delay):
			}
			continue
		}
		result := SpeechUpdate{Status: status}
		switch {
		case req.Settings || req.Action == "cancel":
		case status.Provider == "cloud":
			if status.Available {
				result.ReadyToRecord = true
			} else {
				result.Problem = SpeechUnavailable
			}
		case status.Provider != "local":
			result.Problem = SpeechFailed
		case status.Status == "unsupported" || status.Status == "failed":
		case !status.Installed:
			if !status.CanManage {
				result.Problem = SpeechAdminRequired
			}
		case !status.Loaded && status.CanManage:
			if requestedLoad {
				result.Problem = SpeechLoadFailed
				break
			}
			requestedLoad = true
			progress(SpeechUpdate{Status: status, Waiting: true})
			_, err = g.AudioAction(ctx, model.ID, "load")
			continue
		case !status.Available:
			result.Problem = SpeechUnavailable
		default:
			result.ReadyToRecord = true
		}
		return result
	}
	return SpeechUpdate{Status: status, Problem: speechProblem(err)}
}

// Transcribe keeps retries bound to the original Gateway and provider.
func (s *AppStore) Transcribe(ctx context.Context, ref GatewayRef, recording []byte, provider string, receive func(string, SpeechProblem)) {
	go func() {
		g, work, release, err := s.connection(ctx, ref)
		if err != nil {
			if ctx.Err() == nil {
				s.dispatchResult(ctx, ref, func() { receive("", speechProblem(err)) })
			}
			return
		}
		defer release()
		text, err := g.Transcribe(work, recording, provider)
		if work.Err() == nil {
			s.dispatchResult(ctx, ref, func() { receive(text, speechProblem(err)) })
		} else if ctx.Err() == nil {
			s.dispatchResult(ctx, ref, func() { receive("", speechProblem(work.Err())) })
		}
	}()
}
