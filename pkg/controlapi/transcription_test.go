package controlapi

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/audio/asr"
	"github.com/sipeed/picoclaw/pkg/audio/wav"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type dictationStub struct {
	path, text string
	err        error
}

func (*dictationStub) Name() string { return "dictation-test" }
func (s *dictationStub) Transcribe(ctx context.Context, path string) (*asr.TranscriptionResponse, error) {
	s.path = path
	b, err := os.ReadFile(path)
	if err != nil || !wav.Valid(b) {
		return nil, errors.New("bad recording")
	}
	return &asr.TranscriptionResponse{Text: s.text, Language: "zh"}, s.err
}

func TestDictation(t *testing.T) {
	opts := controlOptions(t, testProvider{}, nil)
	_, token := issueReadOnlyDevice(t, opts.Home)
	cp := registerControlTest(t, opts)
	const route = protocol.TranscriptionRoute
	recording := string(wav.Encode([]byte{1, 2}))
	headers := localControlHeaders()
	headers.Set("Content-Type", "audio/wav")
	request := func(body string, status int) string {
		return controlRequest(t, cp, "POST", route, body, headers, status).Body.String()
	}
	controlRequest(t, cp, "POST", route, recording, nil, 401)
	controlRequest(t, cp, "POST", route, recording, http.Header{"Authorization": {"Bearer " + token}}, 401)
	headers.Set(protocol.AudioProviderHeader, "local")
	if !strings.Contains(request(recording, 503), "asr_unavailable") {
		t.Fatal("expected ASR configuration error")
	}
	stub := &dictationStub{text: "你好"}
	opts.Agent.SetTranscriber(stub)
	headers.Del(protocol.AudioProviderHeader)
	request(recording, 409)
	headers.Set(protocol.AudioProviderHeader, "cloud")
	controlRequest(t, cp, "POST", route, recording, localControlHeaders(), 415)
	request("garbage", 400)
	request(recording[:len(recording)-2], 400)
	request(strings.Repeat("a", int(wav.MaxBytes)+1), 413)
	if stub.path != "" {
		t.Fatal("invalid audio reached provider")
	}
	if body := request(recording, 200); !strings.Contains(body, `"text":"你好"`) {
		t.Fatal(body)
	}
	if _, err := os.Stat(stub.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("recording was retained")
	}
	stub.text = "   "
	request(recording, 422)
	stub.err = errors.New("private details")
	if strings.Contains(request(recording, 502), "private details") {
		t.Fatal("upstream error leaked")
	}
	if _, err := os.Stat(stub.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed recording was retained")
	}
}
