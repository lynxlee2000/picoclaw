package config

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestVoiceDefaultsAndValidation(t *testing.T) {
	var input VoiceConfig
	if err := json.Unmarshal(
		[]byte(`{"model_name":"my-asr","tts_model_name":"my-tts","echo_transcription":true}`),
		&input,
	); err != nil {
		t.Fatal(err)
	}
	v := input.Effective()
	if v.Provider != "auto" || v.ModelName != "my-asr" || v.TTSModelName != "my-tts" || !v.EchoTranscription ||
		v.Local.Model != DefaultSpeechModel || v.Local.Device != "auto" || v.Local.IdleTimeoutSeconds != 300 || !*v.Local.VADEnabled {
		t.Fatal(v)
	}
	for _, mirror := range []string{"file:///tmp/a", "http://localhost", "https://name:password@example.org", "https://foo/#url", "https://foo/?other=true", "bad"} {
		v.Local.DownloadMirror = mirror
		if v.Validate() == nil {
			t.Fatal("invalid mirror accepted", mirror)
		}
	}
	cfg := DefaultConfig()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PICOCLAW_VOICE_PROVIDER", "local")
	t.Setenv("PICOCLAW_VOICE_LOCAL_DEVICE", "cpu")
	t.Setenv("PICOCLAW_VOICE_LOCAL_VAD_ENABLED", "false")
	t.Setenv("PICOCLAW_VOICE_LOCAL_IDLE_TIMEOUT_SECONDS", "90")
	t.Setenv("PICOCLAW_VOICE_LOCAL_DOWNLOAD_MIRROR", "https://mirror.example/hf")
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	v = cfg.Voice.Effective()
	if v.Provider != "local" || v.Local.Device != "cpu" || *v.Local.VADEnabled || v.Local.IdleTimeoutSeconds != 90 ||
		v.Local.DownloadMirror != "https://mirror.example/hf" {
		t.Fatal(v)
	}
}

func TestVoiceExplicitTimeoutBounds(t *testing.T) {
	for _, test := range []struct {
		input     string
		effective int
	}{
		{`{}`, 300}, {`{"idle_timeout_seconds":1}`, 1}, {`{"idle_timeout_seconds":86400}`, 86400},
		{`{"idle_timeout_seconds":0}`, 0}, {`{"idle_timeout_seconds":86401}`, 0},
		{`{"idle_timeout_seconds":-1}`, 0}, {`{"idle_timeout_seconds":1.5}`, 0},
		{`{"idle_timeout_seconds":null}`, 0}, {`{"idle_timeout_seconds":"60"}`, 0},
	} {
		var v VoiceConfig
		err := json.Unmarshal([]byte(`{"local":`+test.input+`}`), &v)
		if test.effective == 0 {
			if err == nil {
				t.Errorf("accepted %s", test.input)
			}
		} else if err != nil || v.Effective().Local.IdleTimeoutSeconds != test.effective {
			t.Errorf("timeout %s: effective=%d err=%v", test.input, v.Effective().Local.IdleTimeoutSeconds, err)
		}
	}
}
