package voice

import (
	"encoding/binary"
	"math"

	"github.com/sipeed/picoclaw/pkg/audio/wav"
)

const (
	// Emit one amplitude sample every ~33 ms (30 Hz) regardless of OS audio buffer size.
	levelChunkSamples = wav.Rate / 30
	levelFloorDB      = -46.0
	levelCeilDB       = -8.0
	levelRangeDB      = levelCeilDB - levelFloorDB
)

type levelTracker struct {
	emit  func(float32)
	sumSq float64
	count int
}

func (t *levelTracker) write(pcm []byte) {
	for i := 0; i+1 < len(pcm); i += 2 {
		s := float64(int16(binary.LittleEndian.Uint16(pcm[i:]))) / 32768.0
		t.sumSq += s * s
		t.count++
		if t.count >= levelChunkSamples {
			level := normalizeRMS(math.Sqrt(t.sumSq / float64(t.count)))
			t.sumSq = 0
			t.count = 0
			if t.emit != nil {
				t.emit(level)
			}
		}
	}
}

func normalizeRMS(rms float64) float32 {
	if rms <= 1e-6 {
		return 0
	}
	db := 20 * math.Log10(rms)
	norm := (db - levelFloorDB) / levelRangeDB
	if norm <= 0 {
		return 0
	}
	if norm >= 1 {
		return 1
	}
	return float32(math.Pow(norm, 1.15))
}
