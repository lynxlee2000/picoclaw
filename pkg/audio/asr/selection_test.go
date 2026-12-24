package asr

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sipeed/picoclaw/pkg/config"
)

func TestP1WhisperAccountSelection(t *testing.T) {
	var first, second atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer account-b" && r.URL.Path == "/v1/audio/transcriptions" {
			second.Add(1)
		} else {
			first.Add(1)
		}
		fmt.Fprint(w, `{"text":"ok"}`)
	}))
	defer api.Close()
	a := &config.ModelConfig{ModelName: "a", Provider: "openai", Model: "whisper-1", APIBase: api.URL + "/v1", Enabled: true}
	b := *a
	b.ModelName = "b"
	b.APIKeys = config.SimpleSecureStrings("account-b")
	cfg := &config.Config{ModelList: config.SecureModelList{a, &b}}
	path := filepath.Join(t.TempDir(), "input.wav")
	if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	tr := DetectTranscriber(cfg)
	if tr == nil {
		t.Fatal("no eligible second account")
	}
	if _, err := tr.Transcribe(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if first.Load() != 0 || second.Load() != 1 {
		t.Fatalf("requests a=%d b=%d", first.Load(), second.Load())
	}
	for _, id := range []string{"a", "missing"} {
		cfg.Voice.ModelName = id
		if got := DetectTranscriber(cfg); got != nil {
			t.Errorf("explicit unavailable account %s selected %T; must not select any cloud transcriber", id, got)
		}
	}
	cfg.Voice.Provider = "local"
	cfg.Voice.ModelName = "b"
	if got := DetectTranscriber(cfg); got != nil {
		t.Error("local mode selected cloud")
	}
}

func TestP1WhisperAccountSelectionFromDisk(t *testing.T) {
	var valid, wrong atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-b" || r.URL.Path != "/v1/audio/transcriptions" {
			wrong.Add(1)
		} else {
			valid.Add(1)
		}
		w.WriteHeader(401)
		fmt.Fprint(w, "private remote payload")
	}))
	defer api.Close()
	home := t.TempDir()
	path := filepath.Join(home, "config.json")
	audioPath := filepath.Join(home, "test.wav")
	for file, value := range map[string]string{"blank": "   ", "valid": "test-b", "test.wav": "test"} {
		if err := os.WriteFile(filepath.Join(home, file), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.DefaultConfig()
	for i, id := range []string{"a", "b", "c"} {
		cfg.ModelRegistry.Providers = append(cfg.ModelRegistry.Providers, config.ProviderAccount{
			ID: "p_" + id, Protocol: "openai", Name: "same", AuthType: "api_key", APIBase: api.URL + "/v1",
		})
		cfg.ModelRegistry.Models = append(cfg.ModelRegistry.Models, config.RegisteredModel{
			ID: id, ProviderID: "p_" + id, UpstreamID: "gpt-4o-transcribe", Enabled: true,
			Upstream: config.PurposeEvidence{config.PurposeASR: i < 2, config.PurposeChat: i == 2},
		})
	}
	cfg.ProviderSecrets = map[string]config.ProviderSecret{
		"p_a": {Keys: []string{"file://missing", "file://blank"}},
		"p_b": {Keys: []string{"file://missing", "file://valid"}},
		"p_c": {Keys: []string{"file://valid"}},
	}
	if err := config.SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	selected, tr := SelectTranscriber(cfg)
	if tr == nil || tr.Name() != "whisper" || selected.ModelName != "b" {
		t.Fatal("did not select the usable account")
	}
	if _, err := tr.Transcribe(t.Context(), audioPath); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("failed to report a clean upstream error")
	}
	for _, id := range []string{"a", "c", "missing"} {
		cfg.Voice.ModelName = id
		if tr := DetectTranscriber(cfg); tr != nil {
			t.Fatalf("unexpected cloud selection %q", id)
		}
	}
	cfg.Voice.ModelName = "b"
	cfg.Voice.Provider = "local"
	if tr := DetectTranscriber(cfg); tr != nil {
		t.Fatal("local mode touched cloud")
	}
	cfg.Voice.Provider = "cloud"
	cfg.Voice.ModelName = ""
	cfg.ModelRegistry.Providers[1].Generation++
	delete(cfg.ProviderSecrets, "p_b")
	if err := config.SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Transcribe(t.Context(), audioPath); err == nil {
		t.Fatal("revoked credentials still usable")
	}
	cfg, err = config.LoadConfig(path)
	if err != nil || DetectTranscriber(cfg) != nil || valid.Load() != 1 || wrong.Load() != 0 {
		t.Fatalf("expected one cloud request and no fallback, valid=%d wrong=%d err=%v", valid.Load(), wrong.Load(), err)
	}
}
