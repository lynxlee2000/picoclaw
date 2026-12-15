package wav

import (
	"bytes"
	"testing"
)

func TestCanonicalWAV(t *testing.T) {
	pcm := []byte{0, 128, 0, 0, 255, 127}
	data := Encode(pcm)
	got := Samples(data)
	if !bytes.Equal(PCM16(data), pcm) || len(got) != 3 || got[0] != -1 || got[1] != 0 || got[2] != 32767.0/32768 {
		t.Fatal(got)
	}
	for _, bad := range [][]byte{nil, Encode(nil), Encode([]byte{1}), data[:len(data)-2], Encode(make([]byte, MaxBytes))} {
		if Valid(bad) || len(Samples(bad)) != 0 {
			t.Fatalf("accepted invalid recording of %d bytes", len(bad))
		}
	}
	data[22] = 2
	if Valid(data) {
		t.Fatal("accepted stereo")
	}
}
