package controlapi

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/audio/asr"
	"github.com/sipeed/picoclaw/pkg/audio/asr/local"
	"github.com/sipeed/picoclaw/pkg/audio/wav"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// Dictation never enters the message bus, session history or workspace.
func (s *server) transcribe(w http.ResponseWriter, r *http.Request) {
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "audio/wav" {
		problem(w, http.StatusUnsupportedMediaType, "expected_wav")
		return
	}
	source := s.dictationProvider()
	// Bind a recording to the provider shown before capture, including on
	// retries after a config reload. Never reroute local audio to a cloud API.
	if r.Header.Get(protocol.AudioProviderHeader) != source.status.Provider || r.Header.Get(protocol.AudioSelectionHeader) != source.status.SelectionRevision {
		problem(w, http.StatusConflict, "asr_provider_changed")
		return
	}
	if source.transcribe == nil {
		problem(w, http.StatusServiceUnavailable, "asr_unavailable")
		return
	}
	// The shared HTTP server normally ends writes after 30 seconds.
	// Give this request enough time for both upload and provider inference.
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Now().Add(155 * time.Second))
	data, err := io.ReadAll(r.Body)
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		problem(w, http.StatusRequestEntityTooLarge, "body_too_large")
		return
	}
	if err != nil || !wav.Valid(data) {
		problem(w, http.StatusBadRequest, "invalid_audio")
		return
	}
	if s.dictationProvider().status.SelectionRevision != source.status.SelectionRevision {
		problem(w, http.StatusConflict, "asr_provider_changed")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	result, err := source.transcribe(ctx, data)
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		problem(w, http.StatusGatewayTimeout, "transcription_timeout")
	case errors.Is(err, errAudioStorage):
		problem(w, http.StatusInternalServerError, "audio_storage_failed")
	case errors.Is(err, local.ErrBusy):
		problem(w, http.StatusTooManyRequests, "model_busy")
	case errors.Is(err, local.ErrNotInstalled), errors.Is(err, errors.ErrUnsupported), errors.Is(err, local.ErrLoad):
		problem(w, http.StatusServiceUnavailable, "asr_unavailable")
	case err != nil:
		problem(w, http.StatusBadGateway, "transcription_failed")
	case result == nil || strings.TrimSpace(result.Text) == "":
		problem(w, http.StatusUnprocessableEntity, "no_speech")
	default:
		respond(w, http.StatusOK, result)
	}
}

var errAudioStorage = errors.New("cannot stage audio")

// File-based cloud transcribers need a path. Local recordings stay in memory.
func transcribeFile(ctx context.Context, tr asr.Transcriber, data []byte) (*asr.TranscriptionResponse, error) {
	f, err := os.CreateTemp("", "picoclaw-dictation-*.wav")
	if err != nil {
		return nil, errAudioStorage
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return nil, errAudioStorage
	}
	return tr.Transcribe(ctx, f.Name())
}
