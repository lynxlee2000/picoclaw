package config

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/sipeed/picoclaw/pkg/config/schema"
)

const DefaultSpeechModel = schema.DefaultSpeechModel

type LocalVoiceConfig struct {
	Model              string `json:"model,omitempty"                env:"PICOCLAW_VOICE_LOCAL_MODEL"`
	Device             string `json:"device,omitempty"               env:"PICOCLAW_VOICE_LOCAL_DEVICE"`
	IdleTimeoutSeconds int    `json:"idle_timeout_seconds,omitempty" env:"PICOCLAW_VOICE_LOCAL_IDLE_TIMEOUT_SECONDS"`
	VADEnabled         *bool  `json:"vad_enabled,omitempty"          env:"PICOCLAW_VOICE_LOCAL_VAD_ENABLED"`
	DownloadMirror     string `json:"download_mirror,omitempty"      env:"PICOCLAW_VOICE_LOCAL_DOWNLOAD_MIRROR"`
}

// UnmarshalJSON distinguishes an absent timeout from an explicit zero.
// Generic file and launcher edits must go through the same bounds check
// before Effective supplies defaults.
func (v *LocalVoiceConfig) UnmarshalJSON(data []byte) error {
	type fields LocalVoiceConfig
	next := fields(*v)
	var input struct {
		*fields
		Timeout json.RawMessage `json:"idle_timeout_seconds"`
	}
	input.fields = &next
	if err := json.Unmarshal(data, &input); err != nil {
		return err
	}
	if len(input.Timeout) != 0 {
		var n int
		if json.Unmarshal(input.Timeout, &n) != nil || n < 1 || n > 86400 {
			return errors.New("voice.local.idle_timeout_seconds must be an integer between 1 and 86400")
		}
		next.IdleTimeoutSeconds = n
	}
	*v = LocalVoiceConfig(next)
	return nil
}

// Effective applies the automatic, local-device and VAD defaults.
func (v VoiceConfig) Effective() VoiceConfig {
	if v.Provider == "" {
		v.Provider = "auto"
	}
	if v.Local.Model == "" {
		v.Local.Model = DefaultSpeechModel
	}
	if v.Local.Device == "" {
		v.Local.Device = "auto"
	}
	if v.Local.IdleTimeoutSeconds == 0 {
		v.Local.IdleTimeoutSeconds = 300
	}
	if v.Local.VADEnabled == nil {
		v.Local.VADEnabled = new(true)
	}
	return v
}

func (v VoiceConfig) Validate() error {
	v = v.Effective()
	switch v.Provider {
	case "auto", "local", "cloud":
	default:
		return errors.New("voice.provider must be auto, local or cloud")
	}
	switch v.Local.Device {
	case "auto", "cpu", "gpu":
	default:
		return errors.New("voice.local.device must be auto, cpu or gpu")
	}
	if v.Local.Model != DefaultSpeechModel {
		return errors.New("unknown voice.local.model")
	}
	if v.Local.IdleTimeoutSeconds < 1 || v.Local.IdleTimeoutSeconds > 86400 {
		return errors.New("voice.local.idle_timeout_seconds must be between 1 and 86400")
	}
	if mirror := v.Local.DownloadMirror; mirror != "" {
		u, err := url.Parse(mirror)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
			u.RawQuery != "" || u.ForceQuery || strings.Contains(mirror, "#") {
			return errors.New(
				"voice.local.download_mirror must be an HTTPS base URL without credentials, query or fragment",
			)
		}
	}
	return nil
}
