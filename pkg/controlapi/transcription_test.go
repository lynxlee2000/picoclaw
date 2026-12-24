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
	headers.Set(protocol.AudioSelectionHeader, getAudio(t, cp, headers).SelectionRevision)
	if !strings.Contains(request(recording, 503), "asr_unavailable") {
		t.Fatal("expected ASR configuration error")
	}
	stub := &dictationStub{text: "你好"}
	opts.Agent.SetTranscriber(stub)
	headers.Del(protocol.AudioProviderHeader)
	request(recording, 409)
	headers.Set(protocol.AudioProviderHeader, "cloud")
	headers.Set(protocol.AudioSelectionHeader, getAudio(t, cp, headers).SelectionRevision)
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

type pinnedStub struct {
	dictationStub
	account    string
	generation uint64
}

func (s *pinnedStub) Target() (string, string, uint64) { return "whisper", s.account, s.generation }

func TestRecordingCannotFollowAnotherCloudAccount(t *testing.T) {
	opts := controlOptions(t, testProvider{}, nil)
	a := &pinnedStub{dictationStub: dictationStub{text: "a"}, account: "a", generation: 1}
	b := &pinnedStub{dictationStub: dictationStub{text: "b"}, account: "b", generation: 1}
	opts.Agent.SetTranscriber(a)
	cp := registerControlTest(t, opts)
	h := localControlHeaders()
	st := getAudio(t, cp, h)
	if st.Provider != "cloud" || st.AccountID != "a" || st.SelectionRevision == "" {
		t.Fatal("missing selected cloud identity")
	}
	h.Set("Content-Type", "audio/wav")
	h.Set(protocol.AudioProviderHeader, "cloud")
	recording := string(wav.Encode([]byte{1, 2}))
	controlRequest(t, cp, "POST", protocol.TranscriptionRoute, recording, h, 409)
	h.Set(protocol.AudioSelectionHeader, st.SelectionRevision)
	opts.Agent.SetTranscriber(b)
	controlRequest(t, cp, "POST", protocol.TranscriptionRoute, recording, h, 409)
	rotated := &pinnedStub{account: "a", generation: 2}
	opts.Agent.SetTranscriber(rotated)
	controlRequest(t, cp, "POST", protocol.TranscriptionRoute, recording, h, 409)
	if a.path != "" || b.path != "" || rotated.path != "" {
		t.Fatal("recording forwarded after the destination changed")
	}
}
