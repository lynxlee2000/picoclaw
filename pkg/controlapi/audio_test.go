package controlapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/audio/asr/local"
	"github.com/sipeed/picoclaw/pkg/audio/wav"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/gateway"
)

func getAudio(t *testing.T, cp *gateway.ControlPlane, headers http.Header) protocol.AudioStatus {
	t.Helper()
	var v protocol.AudioStatus
	w := controlRequest(t, cp, "GET", protocol.AudioStatusRoute, "", headers, 200)
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestLocalAudioAPIAndScopes(t *testing.T) {
	opts := controlOptions(t, testProvider{}, nil)
	_, reader := issueReadOnlyDevice(t, opts.Home)
	records, err := openDevices(filepath.Join(opts.Home, "control-tokens.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, chat, err := records.issue("Dictation", "test")
	if err != nil {
		t.Fatal(err)
	}
	records.devices[len(records.devices)-1].Scopes = []string{"chat"}
	if err = records.save(records.devices); err != nil {
		t.Fatal(err)
	}
	cp := registerControlTest(t, opts)
	admin := localControlHeaders()
	read := http.Header{"Authorization": {"Bearer " + reader}}
	speak := http.Header{"Authorization": {"Bearer " + chat}}
	controlRequest(t, cp, "GET", protocol.AudioStatusRoute, "", nil, 401)
	if getAudio(t, cp, read).CanManage || getAudio(t, cp, speak).CanManage {
		t.Fatal("unexpected model management access")
	}
	st := getAudio(t, cp, admin)
	if st.Provider != "local" || !st.CanManage || st.Engine != "transcribe.cpp" || st.ID != config.DefaultSpeechModel ||
		st.Available || st.Installed || st.Loaded || st.Settings.IdleTimeoutSeconds != 300 || !st.Settings.VADEnabled {
		t.Fatal(st)
	}
	models := controlRequest(t, cp, "GET", protocol.AudioModelsRoute, "", read, 200)
	var list []protocol.AudioModelEntry
	if err = json.Unmarshal(models.Body.Bytes(), &list); err != nil || len(list) != 1 || !list[0].Recommended ||
		!slices.Contains(
			list[0].Languages,
			"zh",
		) || !slices.Contains(list[0].Languages, "en") || strings.Contains(models.Body.String(), opts.Home) {
		t.Fatal(models.Body.String())
	}
	base := protocol.AudioModelsRoute + "/" + st.ID
	for _, headers := range []http.Header{read, speak} {
		for _, op := range []string{"download", "cancel", "load", "unload"} {
			controlRequest(t, cp, "POST", base+"/"+op, "", headers, 401)
		}
		controlRequest(t, cp, "DELETE", base, "", headers, 401)
		controlRequest(t, cp, "PATCH", "/v1/config", `{"voice":{"provider":"local"}}`, headers, 401)
	}
	controlRequest(t, cp, "POST", protocol.AudioModelsRoute+"/unknown/download", "", admin, 404)
	controlRequest(t, cp, "POST", protocol.AudioModelsRoute+"/..%2Fother/download", "", admin, 404)
	controlRequest(t, cp, "POST", base+"/download?url=https://example.org", "", admin, 400)
	controlRequest(t, cp, "POST", base+"/download", `{"path":"/tmp/file"}`, admin, 400)
	controlRequest(t, cp, "POST", base+"/anything", "", admin, 404)
	if st.Status == local.Unsupported {
		controlRequest(t, cp, "POST", base+"/download", "", admin, 501)
	} else {
		if st.Status != local.NotInstalled || st.TotalBytes < st.Size {
			t.Fatal(st)
		}
		controlRequest(t, cp, "POST", base+"/load", "", admin, 409)
		controlRequest(t, cp, "POST", base+"/cancel", "", admin, 200)
		controlRequest(t, cp, "POST", base+"/unload", "", admin, 200)
		controlRequest(t, cp, "DELETE", base, "", admin, 200)
	}
	if _, err := os.Stat(filepath.Join(opts.Home, "speech")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("status or rejected request created files")
	}
}

func TestAudioProviderSelectionAndPrivacy(t *testing.T) {
	for _, tc := range []struct {
		mode      string
		cloud     bool
		want      string
		available bool
	}{
		{"auto", true, "cloud", true},
		{"auto", false, "local", false},
		{"local", true, "local", false},
		{"cloud", false, "cloud", false},
		{"cloud", true, "cloud", true},
	} {
		t.Run(tc.mode+"-"+tc.want, func(t *testing.T) {
			opts := controlOptions(t, testProvider{}, func(cfg *config.Config) { cfg.Voice.Provider = tc.mode })
			stub := &dictationStub{text: "cloud"}
			if tc.cloud {
				opts.Agent.SetTranscriber(stub)
			}
			cp := registerControlTest(t, opts)
			headers := localControlHeaders()
			status := getAudio(t, cp, headers)
			if status.Provider != tc.want || status.Available != tc.available ||
				status.LocalModel().ID != config.DefaultSpeechModel {
				t.Fatal(status)
			}
			headers.Set("Content-Type", "audio/wav")
			headers.Set(protocol.AudioProviderHeader, "local")
			headers.Set(protocol.AudioSelectionHeader, status.SelectionRevision)
			recording := string(wav.Encode([]byte{0, 1}))
			code := 409
			if tc.want == "local" {
				code = 503
			}
			controlRequest(t, cp, "POST", protocol.TranscriptionRoute, recording, headers, code)
			if stub.path != "" {
				t.Fatal("local audio reached the cloud")
			}
			if tc.available {
				headers.Set(protocol.AudioProviderHeader, "cloud")
				controlRequest(t, cp, "POST", protocol.TranscriptionRoute, recording, headers, 200)
				if stub.path == "" {
					t.Fatal("cloud not used")
				}
			}
		})
	}
}

func TestVoicePatchPreservesCloudSettings(t *testing.T) {
	opts := controlOptions(t, testProvider{}, func(cfg *config.Config) {
		cfg.Voice.ModelName = "existing"
		cfg.Voice.TTSModelName = "existing-tts"
		cfg.Voice.Local.DownloadMirror = "https://trusted.example/models"
	})
	cp := registerControlTest(t, opts)
	headers := editHeaders(t, cp)
	for _, body := range []string{
		`{"voice":{"local":{"download_mirror":"https://client.example"}}}`,
		`{"voice":{"provider":"invalid"}}`, `{"voice":{"local":{"model":"../../local"}}}`,
		`{"voice":{"local":{"idle_timeout_seconds":0}}}`, `{"voice":{"local":{"idle_timeout_seconds":86401}}}`, `{"voice":{"local":{"idle_timeout_seconds":1.5}}}`, `{"voice":{"local":{"device":"bad"}}}`, `{"voice":{"local":{"idle_timeout_seconds":-1}}}`,
	} {
		controlRequest(t, cp, "PATCH", "/v1/config", body, headers, 400)
	}
	controlRequest(
		t,
		cp,
		"PATCH",
		"/v1/config",
		`{"voice":{"provider":"local","local":{"device":"cpu","vad_enabled":false,"idle_timeout_seconds":60}}}`,
		headers,
		200,
	)
	cfg, err := config.LoadConfig(opts.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	v := cfg.Voice.Effective()
	if v.Provider != "local" || v.ModelName != "existing" || v.TTSModelName != "existing-tts" ||
		v.Local.DownloadMirror != "https://trusted.example/models" ||
		v.Local.Device != "cpu" ||
		*v.Local.VADEnabled ||
		v.Local.IdleTimeoutSeconds != 60 {
		t.Fatal(v)
	}
}
