package asr

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
)

// ElevenLabsSupportedModelID is kept as an audio-facing alias for the
// provider-owned model ID.
func ElevenLabsSupportedModelID() string {
	return providers.ElevenLabsTranscriptionModelID
}

type Transcriber interface {
	Name() string
	Transcribe(ctx context.Context, audioFilePath string) (*TranscriptionResponse, error)
}

type TranscriptionResponse struct {
	Text     string  `json:"text"`
	Language string  `json:"language,omitempty"`
	Duration float64 `json:"duration,omitempty"`
}

func usableTranscriptionConfig(mc *config.ModelConfig) *config.ModelConfig {
	if mc == nil {
		return nil
	}
	if mc.Account != nil {
		if providers.UseProblem(mc, config.PurposeASR) != "" {
			return nil
		}
		return mc
	}
	// Selection is read-only. A missing primary key may coexist with a usable secondary.
	for _, k := range mc.APIKeys {
		if k != nil && strings.TrimSpace(k.String()) != "" {
			copy := *mc
			copy.APIKeys = config.SecureStrings{k}
			return &copy
		}
	}
	protocol, _ := providers.ExtractProtocol(mc)
	if mc.AuthMethod == "none" || providers.IsEmptyAPIKeyAllowedForProtocol(protocol) {
		return mc
	}
	return nil
}

func transcriberFromModelConfig(mc *config.ModelConfig, explicit bool) Transcriber {
	mc = usableTranscriptionConfig(mc)
	if mc == nil {
		return nil
	}
	protocol, modelID := providers.ExtractProtocol(mc)
	switch providers.TranscriptionAdapter(protocol, modelID) {
	case "elevenlabs":
		if mc.APIKey() != "" {
			if tr := newElevenLabsTranscriber(mc.APIKey(), mc.APIBase, modelID, mc.Proxy); tr != nil {
				if mc.RequestTimeout > 0 {
					tr.httpClient.Timeout = time.Duration(mc.RequestTimeout) * time.Second
				}
				return tr
			}
		}
	case "whisper":
		if tr := NewWhisperTranscriber(mc); tr != nil {
			return tr
		}
	case "audio-model":
		if explicit || mc.Account != nil {
			if tr := NewAudioModelTranscriber(mc); tr != nil {
				return tr
			}
		}
	}
	return nil
}

// DetectTranscriber never switches accounts for an explicit selection. Only
// the Gateway's local dictation path may handle an unavailable auto selection.
func DetectTranscriber(cfg *config.Config) Transcriber {
	_, tr := SelectTranscriber(cfg)
	return tr
}

type boundTranscriber struct {
	model   *config.ModelConfig
	clients []Transcriber
}

func (t *boundTranscriber) Name() string { return t.clients[0].Name() }
func (t *boundTranscriber) Target() (string, string, uint64) {
	return t.model.ModelName, t.model.Account.ID, t.model.Account.Generation
}
func (t *boundTranscriber) Transcribe(ctx context.Context, path string) (*TranscriptionResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := t.model.CheckBinding(config.PurposeASR); err != nil {
		return nil, err
	}
	if len(t.clients) == 0 {
		return nil, errors.New("asr_unavailable")
	}
	tr := t.clients[t.model.Account.Next(len(t.clients))]
	return tr.Transcribe(ctx, path)
}

func newBoundTranscriber(mc *config.ModelConfig, explicit bool) Transcriber {
	if usableTranscriptionConfig(mc) == nil {
		return nil
	}
	protocol, modelID := providers.ExtractProtocol(mc)
	adapter := providers.TranscriptionAdapter(protocol, modelID)
	if adapter == "audio-model" || len(mc.APIKeys) < 2 {
		tr := transcriberFromModelConfig(mc, explicit)
		if tr == nil {
			return nil
		}
		return &boundTranscriber{model: mc, clients: []Transcriber{tr}}
	}
	clients := make([]Transcriber, 0, len(mc.APIKeys))
	var sharedHTTP *http.Client
	for _, key := range mc.APIKeys {
		if key == nil || strings.TrimSpace(key.String()) == "" {
			continue
		}
		slotMC := *mc
		slotMC.APIKeys = config.SecureStrings{key}
		tr := transcriberFromModelConfig(&slotMC, explicit)
		if tr == nil {
			continue
		}
		switch typed := tr.(type) {
		case *WhisperTranscriber:
			if sharedHTTP == nil {
				sharedHTTP = typed.httpClient
			} else {
				typed.httpClient = sharedHTTP
			}
		case *ElevenLabsTranscriber:
			if sharedHTTP == nil {
				sharedHTTP = typed.httpClient
			} else {
				typed.httpClient = sharedHTTP
			}
		}
		clients = append(clients, tr)
	}
	if len(clients) == 0 {
		return nil
	}
	return &boundTranscriber{model: mc, clients: clients}
}

// SelectTranscriber returns the actual model so an auto choice can be pinned before capture.
func SelectTranscriber(cfg *config.Config) (*config.ModelConfig, Transcriber) {
	if cfg == nil || cfg.Voice.Provider == "local" {
		return nil, nil
	}
	name := strings.TrimSpace(cfg.Voice.ModelName)
	for _, mc := range cfg.ModelList {
		if mc == nil || (name != "" && name != mc.ModelName) {
			continue
		}
		if mc.Account != nil {
			if tr := newBoundTranscriber(mc, name != ""); tr != nil {
				return mc, tr
			}
			continue
		}
		if tr := transcriberFromModelConfig(mc, name != ""); tr != nil {
			return mc, tr
		}
	}
	return nil, nil
}
