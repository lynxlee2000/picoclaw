package asr

import (
	"context"
	"errors"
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
			if tr := NewElevenLabsTranscriber(mc.APIKey(), mc.APIBase, modelID); tr != nil {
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
	model  *config.ModelConfig
	single Transcriber
}

func (t *boundTranscriber) Name() string { return t.single.Name() }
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
	if len(t.model.APIKeys) < 2 {
		return t.single.Transcribe(ctx, path)
	}
	mc := *t.model
	mc.APIKeys = config.SecureStrings{mc.APIKeys[mc.Account.Next(len(mc.APIKeys))]}
	tr := transcriberFromModelConfig(&mc, true)
	if tr == nil {
		return nil, errors.New("asr_unavailable")
	}
	return tr.Transcribe(ctx, path)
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
		if tr := transcriberFromModelConfig(mc, name != ""); tr != nil {
			if mc.Account != nil {
				tr = &boundTranscriber{mc, tr}
			}
			return mc, tr
		}
	}
	return nil, nil
}
