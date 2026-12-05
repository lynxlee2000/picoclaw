package store

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/mp3"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func EncodeAttachment(path string) (*protocol.Attachment, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("choose a regular file")
	}
	const maxBytes = 16 << 20
	if info.Size() > maxBytes {
		return nil, errors.New("attachment exceeds 16 MiB")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, errors.New("attachment exceeds 16 MiB")
	}
	contentType, _, _ := mime.ParseMediaType(mime.TypeByExtension(filepath.Ext(path)))
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	kind := "file"
	switch {
	case strings.HasPrefix(contentType, "image/"):
		kind = "image"
	case strings.HasPrefix(contentType, "audio/"):
		kind = "audio"
	}
	return &protocol.Attachment{Type: kind, Filename: filepath.Base(path),
		URL: "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(data)}, nil
}

type AudioController struct {
	mu     sync.Mutex
	player *audio.Player
}

// Play opens and starts data, replacing the current playback after decoding.
func (a *AudioController) Play(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	player, err := audio.OpenStream(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if a.player != nil {
		a.player.Close()
	}
	a.player = player
	player.Play()
	return nil
}

func (a *AudioController) Playing() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.player != nil && a.player.Playing()
}

func (a *AudioController) Pause() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.player != nil {
		a.player.Pause()
	}
}

func (a *AudioController) Resume() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.player != nil {
		a.player.Play()
	}
}

func (a *AudioController) Stop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.player != nil {
		a.player.Close()
		a.player = nil
	}
}
