package config

import modeltypes "github.com/sipeed/picoclaw/pkg/modelregistry/types"

const (
	PurposeChat   = modeltypes.PurposeChat
	PurposeVision = modeltypes.PurposeVision
	PurposeImage  = modeltypes.PurposeImage
	PurposeASR    = modeltypes.PurposeASR
	PurposeTTS    = modeltypes.PurposeTTS
	PurposeVideo  = modeltypes.PurposeVideo
)

func ModelPurposes() []string { return modeltypes.ModelPurposes() }

type (
	Modalities      = modeltypes.Modalities
	PurposeEvidence = modeltypes.PurposeEvidence
)
