package config

import (
	"maps"
	"strings"
)

const (
	PurposeChat   = "chat"
	PurposeVision = "vision"
	PurposeImage  = "image_generation"
	PurposeASR    = "transcription"
	PurposeTTS    = "tts"
	PurposeVideo  = "video"
)

func ModelPurposes() []string {
	return []string{PurposeChat, PurposeVision, PurposeImage, PurposeASR, PurposeTTS, PurposeVideo}
}

// Modalities distinguishes a missing list from a provider's exhaustive list.
// Some providers explicitly advertise that a list is only partial.
type Modalities struct {
	Input          []string        `json:"input_modalities,omitempty"`
	Output         []string        `json:"output_modalities,omitempty"`
	InputComplete  *bool           `json:"input_modalities_complete,omitempty"`
	OutputComplete *bool           `json:"output_modalities_complete,omitempty"`
	Capabilities   map[string]bool `json:"capabilities,omitempty"`
}

// PurposeEvidence is a three-state set. An absent entry is unknown, not false.
type PurposeEvidence map[string]bool

func (e PurposeEvidence) Merge(other PurposeEvidence) PurposeEvidence {
	out := maps.Clone(e)
	if out == nil {
		out = PurposeEvidence{}
	}
	for k, v := range other {
		if old, known := out[k]; !known || old {
			out[k] = v
		}
	}
	return out
}

func (m Modalities) Evidence() PurposeEvidence {
	out := PurposeEvidence{}
	for _, p := range ModelPurposes() {
		if ok, exists := m.Capabilities[p]; exists {
			out[p] = ok
		}
	}
	test := func(items []string, complete *bool, modality, purpose string, positive bool) {
		if len(items) == 0 {
			return
		}
		for _, v := range items {
			if strings.EqualFold(strings.TrimSpace(v), modality) {
				if positive {
					out = out.Merge(PurposeEvidence{purpose: true})
				}
				return
			}
		}
		if complete == nil || *complete {
			out[purpose] = false
		}
	}
	test(m.Input, m.InputComplete, "image", PurposeVision, true)
	test(m.Input, m.InputComplete, "video", PurposeVideo, true)
	test(m.Input, m.InputComplete, "audio", PurposeASR, false)
	test(m.Output, m.OutputComplete, "image", PurposeImage, true)
	test(m.Output, m.OutputComplete, "audio", PurposeTTS, false)
	test(m.Output, m.OutputComplete, "text", PurposeChat, false)
	test(m.Output, m.OutputComplete, "text", PurposeASR, false)
	return out
}
