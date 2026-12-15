package voice

import (
	"encoding/binary"
	"math"
	"testing"
)

func sinePCM16(samples int, amplitude float64) []byte {
	out := make([]byte, samples*2)
	for i := range samples {
		v := amplitude * math.Sin(2*math.Pi*440*float64(i)/16000)
		s := int16(max(-32768, min(32767, math.Round(v*32767))))
		binary.LittleEndian.PutUint16(out[i*2:], uint16(s))
	}
	return out
}

func TestLevelTrackerSilenceAndDynamicRange(t *testing.T) {
	run := func(amp float64) float32 {
		var got []float32
		tr := levelTracker{emit: func(v float32) { got = append(got, v) }}
		tr.write(sinePCM16(levelChunkSamples*2, amp))
		if len(got) != 2 {
			t.Fatalf("amp=%v emitted %d chunks, want 2", amp, len(got))
		}
		return got[0]
	}

	silent := run(0)
	floor := run(0.002)
	soft := run(0.03)
	normal := run(0.15)
	loud := run(0.6)

	if silent != 0 || floor != 0 {
		t.Fatalf("expected silence below noise floor to map to 0, got silent=%v floor=%v", silent, floor)
	}
	if !(soft > 0 && soft < normal && normal < loud && loud <= 1) {
		t.Fatalf("expected monotonic levels, got soft=%v normal=%v loud=%v", soft, normal, loud)
	}
}

func TestLevelTrackerChunkInvariance(t *testing.T) {
	pcm := sinePCM16(levelChunkSamples*5+123, 0.2)
	var whole, split []float32
	t1 := levelTracker{emit: func(v float32) { whole = append(whole, v) }}
	t1.write(pcm)

	t2 := levelTracker{emit: func(v float32) { split = append(split, v) }}
	for off := 0; off < len(pcm); off += 200 {
		t2.write(pcm[off:min(len(pcm), off+200)])
	}

	if len(whole) != 5 || len(split) != len(whole) {
		t.Fatalf("emitted lengths differ: whole=%d split=%d", len(whole), len(split))
	}
	for i := range whole {
		if math.Abs(float64(whole[i]-split[i])) > 1e-6 {
			t.Fatalf("sample %d mismatch: whole=%v split=%v", i, whole[i], split[i])
		}
	}
}
