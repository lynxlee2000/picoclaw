package protocol

const (
	TranscriptionRoute   = "/v1/audio/transcriptions"
	AudioStatusRoute     = "/v1/audio/status"
	AudioModelsRoute     = "/v1/audio/models"
	AudioProviderHeader  = "X-PicoClaw-ASR-Provider"
	AudioSelectionHeader = "X-PicoClaw-ASR-Selection"
	AudioModelEvent      = "audio.model.updated"
)

// AudioModel is also the payload of audio.model.updated. It never contains
// host paths, remote addresses, credentials, or recording data.
type AudioModel struct {
	ID              string  `json:"model"`
	Name            string  `json:"name"`
	Engine          string  `json:"engine"`
	Version         string  `json:"engine_version,omitempty"`
	Revision        string  `json:"revision,omitempty"`
	Filename        string  `json:"filename,omitempty"`
	Size            int64   `json:"size,omitempty"`
	SHA256          string  `json:"sha256,omitempty"`
	Status          string  `json:"status"`
	Error           string  `json:"error,omitempty"`
	Progress        float64 `json:"progress"`
	DownloadedBytes int64   `json:"downloaded_bytes"`
	TotalBytes      int64   `json:"total_bytes"`
	BytesPerSecond  int64   `json:"bytes_per_second"`
	Device          string  `json:"device,omitempty"`
	Installed       bool    `json:"installed"`
	Loaded          bool    `json:"loaded"`
	Available       bool    `json:"available"`
}

// AudioModelEntry adds the catalog metadata needed by model pickers.
type AudioModelEntry struct {
	AudioModel
	License     string   `json:"license"`
	Languages   []string `json:"languages"`
	Recommended bool     `json:"recommended"`
}

// AudioSettings is the subset of Gateway voice settings editable in PicoBot.
type AudioSettings struct {
	CloudModel         string `json:"model_name"`
	Provider           string `json:"provider"`
	Model              string `json:"model"`
	Device             string `json:"device"`
	VADEnabled         bool   `json:"vad_enabled"`
	IdleTimeoutSeconds int    `json:"idle_timeout_seconds"`
}

type AudioStatus struct {
	SelectionRevision string `json:"selection_revision"`
	AccountID         string `json:"provider_id,omitempty"`
	AudioModel
	Provider  string        `json:"provider"`
	Settings  AudioSettings `json:"settings"`
	CanManage bool          `json:"can_manage"`
	// When the active provider is cloud, its local alternative is separate.
	Local *AudioModel `json:"local,omitempty"`
}

func (s AudioStatus) LocalModel() AudioModel {
	if s.Local != nil {
		return *s.Local
	}
	return s.AudioModel
}

// AudioConfigPatch is the voice subset of PATCH /v1/config. Pointers
// distinguish an explicit false from a setting the client did not edit.
type AudioConfigPatch struct {
	Voice struct {
		Provider   *string `json:"provider,omitempty"`
		CloudModel *string `json:"model_name,omitempty"`
		Local      struct {
			Model              *string `json:"model,omitempty"`
			Device             *string `json:"device,omitempty"`
			IdleTimeoutSeconds *int    `json:"idle_timeout_seconds,omitempty"`
			VADEnabled         *bool   `json:"vad_enabled,omitempty"`
		} `json:"local,omitzero"`
	} `json:"voice"`
}

func (next AudioSettings) PatchFrom(before AudioSettings) AudioConfigPatch {
	var patch AudioConfigPatch
	if before.CloudModel != next.CloudModel {
		patch.Voice.CloudModel = &next.CloudModel
	}
	if before.Provider != next.Provider {
		patch.Voice.Provider = &next.Provider
	}

	local := &patch.Voice.Local
	if before.Model != next.Model {
		local.Model = &next.Model
	}
	if before.Device != next.Device {
		local.Device = &next.Device
	}
	if before.IdleTimeoutSeconds != next.IdleTimeoutSeconds {
		local.IdleTimeoutSeconds = &next.IdleTimeoutSeconds
	}
	if before.VADEnabled != next.VADEnabled {
		local.VADEnabled = &next.VADEnabled
	}
	return patch
}
