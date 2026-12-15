//go:build !race

// PicoClaw - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 PicoClaw contributors

package redact

import "testing"

// The race detector randomly discards sync.Pool entries used by regexp.
// Measure allocations in ordinary builds. Both builds check the same inputs
// for unchanged text in redact_test.go.
func TestTextCleanLinesDoNotAllocate(t *testing.T) {
	SetSecrets(nil)
	for _, in := range cleanLogLines() {
		if allocs := testing.AllocsPerRun(50, func() { _ = Text(in) }); allocs != 0 {
			t.Errorf("Text(%q) allocates %v times, want 0", in, allocs)
		}
	}
}

func TestContentDoesNotAllocateWithoutAHit(t *testing.T) {
	for _, prefix := range cleanStreamPrefixes(t) {
		if allocs := testing.AllocsPerRun(50, func() { _ = Content(prefix) }); allocs != 0 {
			t.Errorf("Content on %d clean bytes allocates %v times, want 0", len(prefix), allocs)
		}
	}
}
