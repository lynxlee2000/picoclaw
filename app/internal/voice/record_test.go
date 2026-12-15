//go:build cgo

package voice

import (
	"bytes"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/sipeed/picoclaw/pkg/audio/wav"
)

func TestWaveRoundTrip(t *testing.T) {
	pcm := make([]byte, rate*2)
	data := wav.Encode(pcm)
	player, err := audio.OpenStream(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if player.Duration() != time.Second {
		t.Fatalf("duration = %v", player.Duration())
	}
}
