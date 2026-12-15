// PicoClaw - Ultra-lightweight personal AI agent
// Inspired by and based on nanobot: https://github.com/HKUDS/nanobot
// License: MIT
//
// Copyright (c) 2026 PicoClaw contributors

package channels

import "github.com/sipeed/picoclaw/pkg/transcript"

const MessageSplitMarker = transcript.MessageSplitMarker

// SplitByMarker uses the same rules as the persisted transcript.
func SplitByMarker(content string) []string {
	return transcript.SplitByMarker(content)
}
