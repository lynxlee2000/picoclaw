// Package wav encodes and checks the bounded mono PCM16 format used for dictation.
package wav

import (
	"bytes"
	"encoding/binary"
	"time"
)

// Dictation uses a single canonical WAV format: mono signed 16-bit PCM.
const (
	Rate          = 16000
	Limit         = 5 * time.Minute
	wavHeaderSize = 44
	MaxBytes      = wavHeaderSize + 2*Rate*int64(Limit/time.Second)
)

func dictationHeader(size int) [wavHeaderSize]byte {
	var h [wavHeaderSize]byte
	copy(h[:], "RIFF")
	put := binary.LittleEndian.PutUint32
	put(h[4:], uint32(size-8))
	copy(h[8:], "WAVEfmt ")
	put(h[16:], 16)
	h[20], h[22] = 1, 1
	put(h[24:], Rate)
	put(h[28:], Rate*2)
	h[32], h[34] = 2, 16
	copy(h[36:], "data")
	put(h[40:], uint32(size-wavHeaderSize))
	return h
}

func Encode(pcm []byte) []byte {
	h := dictationHeader(wavHeaderSize + len(pcm))
	return append(h[:], pcm...)
}

func Valid(data []byte) bool {
	if len(data) <= wavHeaderSize || len(data)%2 != 0 || int64(len(data)) > MaxBytes {
		return false
	}
	h := dictationHeader(len(data))
	return bytes.Equal(data[:wavHeaderSize], h[:])
}

// PCM16 returns the validated mono PCM16 samples without copying.
func PCM16(data []byte) []byte {
	if !Valid(data) {
		return nil
	}
	return data[wavHeaderSize:]
}

// Samples converts validated PCM16 data into normalized mono samples.
func Samples(data []byte) []float32 {
	pcm := PCM16(data)
	samples := make([]float32, len(pcm)/2)
	for i := range samples {
		samples[i] = float32(int16(binary.LittleEndian.Uint16(pcm[2*i:]))) / 32768
	}
	return samples
}
