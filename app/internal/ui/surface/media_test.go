package surface

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/sipeed/picoclaw/pkg/audio/wav"
)

func TestAudioUsesStreamDecoder(t *testing.T) {
	data := wav.Encode(make([]byte, 16000*2))
	p := openMedia(t.Context(), "/pico/media/clip", func(_ context.Context, _ string) ([]byte, error) { return data, nil }, true)
	if p == nil {
		t.Fatal("missing audio player")
	}
	defer p.Close()
	if _, ok := p.(*audio.Player); !ok || p.Duration() != time.Second {
		t.Fatalf("decoded as %T, duration %v", p, p.Duration())
	}
	p.Seek(time.Second / 2)
	if p.Position() != time.Second/2 {
		t.Fatal(p.Position())
	}
}
