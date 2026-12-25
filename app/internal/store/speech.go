package store

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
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
	Current         protocol.AudioStatus
	CancelDownload  bool
	ConfirmDownload bool
}

type SpeechUpdate struct {
	Status            protocol.AudioStatus
	Problem           SpeechProblem
	Waiting           bool
	CanCancelDownload bool
	ReadyToRecord     bool
	NeedsConfirmation bool
}

func speechTransition(status string) bool {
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
	var callerCanceled atomic.Bool
	stop := func() {
		callerCanceled.Store(true)
		cancel()
	}
	active := func() bool {
		return !callerCanceled.Load() && parent.Err() == nil && s.ctx.Err() == nil
	}
	dispatch := func(fn func()) {
		if d := s.dispatchFn(); d != nil {
			d(fn)
		} else {
			fn()
		}
	}
	go func() {
		defer cancel()
		publish := func(update SpeechUpdate) {
			dispatch(func() {
				if !active() {
					return
				}
				current, err := s.gateway(ref.ID)
				if err == nil && current.connection == ref {
					receive(update)
				}
			})
		}
		publishFinal := func(update SpeechUpdate) {
			dispatch(func() {
				if !active() {
					return
				}
				current, err := s.gateway(ref.ID)
				if err == nil && current.connection == ref {
					receive(update)
					return
				}
				receive(SpeechUpdate{Status: update.Status, Problem: SpeechFailed})
			})
		}
		g, work, release, err := s.connection(ctx, ref)
		if err != nil {
			if !callerCanceled.Load() && parent.Err() == nil {
				publishFinal(SpeechUpdate{Status: req.Current, Problem: speechProblem(err)})
			}
			return
		}
		defer release()
		update := runSpeech(work, g, req, publish)
		if work.Err() == nil {
			publishFinal(update)
		} else if !callerCanceled.Load() && parent.Err() == nil {
			publishFinal(SpeechUpdate{Status: update.Status, Problem: speechProblem(work.Err())})
		}
	}()
	return stop
}

func runSpeech(ctx context.Context, g *client.GatewayClient, req SpeechRequest, progress func(SpeechUpdate)) SpeechUpdate {
	status := req.Current
	expected := status.Provider
	revision := status.SelectionRevision
	var err error
	if req.CancelDownload {
		_, err = g.AudioAction(ctx, status.ID, "cancel")
	}

	// A tap may start or join each job once. Never restart a failed or
	// canceled shared download until the user asks again.
	var requestedDownload, requestedLoad bool
	for err == nil && ctx.Err() == nil {
		var latest protocol.AudioStatus
		latest, err = g.AudioStatus(ctx)
		if err != nil {
			break
		}
		status = latest
		// Never switch providers between the microphone tap and recording.
		if expected != "" && status.Provider != expected || revision != "" && revision != status.SelectionRevision {
			return SpeechUpdate{Status: status, Problem: SpeechProviderChanged}
		}
		expected = status.Provider
		revision = status.SelectionRevision
		if status.Provider == "local" && speechTransition(status.Status) {
			requestedDownload = requestedDownload || status.Status == "downloading"
			requestedLoad = requestedLoad || status.Status == "loading"
			progress(SpeechUpdate{Status: status, Waiting: true,
				CanCancelDownload: status.CanManage && requestedDownload && !requestedLoad && !req.CancelDownload})
			delay := 300 * time.Millisecond
			if status.Status == "downloading" {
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
		case req.CancelDownload:
		case status.Provider == "cloud":
			if status.Available {
				result.ReadyToRecord = true
			} else {
				result.Problem = SpeechUnavailable
			}
		case status.Provider != "local":
			result.Problem = SpeechFailed
		case status.Status == "unsupported":
		case !status.Installed:
			if !status.CanManage {
				result.Problem = SpeechAdminRequired
			} else if !req.ConfirmDownload && !requestedDownload {
				result.NeedsConfirmation = true
			} else if !requestedDownload && !requestedLoad {
				requestedDownload = true
				_, err = g.AudioAction(ctx, status.ID, "download")
				continue
			}
		case status.Status == "failed" && requestedLoad:
		case !status.Loaded && status.CanManage:
			if requestedLoad {
				result.Problem = SpeechLoadFailed
				break
			}
			requestedLoad = true
			progress(SpeechUpdate{Status: status, Waiting: true})
			_, err = g.AudioAction(ctx, status.ID, "load")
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
func (s *AppStore) Transcribe(ctx context.Context, ref GatewayRef, recording []byte, provider, selection string, receive func(string, SpeechProblem)) {
	go func() {
		g, work, release, err := s.connection(ctx, ref)
		if err != nil {
			if ctx.Err() == nil {
				s.dispatchUI(ctx, func() { receive("", speechProblem(err)) })
			}
			return
		}
		defer release()
		text, err := g.Transcribe(work, recording, provider, selection)
		if work.Err() == nil {
			s.dispatchResult(ctx, ref, func() { receive(text, speechProblem(err)) })
		} else if ctx.Err() == nil {
			s.dispatchUI(ctx, func() { receive("", speechProblem(work.Err())) })
		}
	}()
}
