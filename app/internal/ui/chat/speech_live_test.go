//go:build !ios && !android

package chat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/host"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
	"github.com/sipeed/picoclaw/pkg/audio/wav"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/pid"
)

// TestLiveLocalDictation is opt-in because it installs the real model. Run
// in a new process with PICOBOT_ASR_OFFLINE=1 and the same private test
// directory to test a restart under an OS network restriction.
func TestLiveLocalDictation(t *testing.T) {
	wavPath := os.Getenv("PICOBOT_ASR_WAV")
	if wavPath == "" {
		t.Skip("set PICOBOT_ASR_WAV to a mono 16 kHz PCM16 speech sample")
	}
	data, err := os.ReadFile(wavPath)
	if err != nil || !wav.Valid(data) {
		t.Fatalf("need a canonical dictation WAV: %v", err)
	}
	home := os.Getenv("PICOBOT_ASR_TEST_HOME")
	offline := os.Getenv("PICOBOT_ASR_OFFLINE") == "1"
	if home == "" {
		home = t.TempDir()
	}
	if !filepath.IsAbs(home) {
		t.Fatal("test home must be absolute")
	}
	marker := filepath.Join(home, ".picobot-dictation-test")
	if offline {
		if _, err := os.Stat(marker); err != nil {
			t.Fatal("offline test requires a previous test install")
		}
	} else {
		if err = os.MkdirAll(home, 0700); err != nil {
			t.Fatal(err)
		}
		if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
			t.Fatal("online test requires an empty dedicated home")
		}
		if err = os.WriteFile(marker, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(home, "config.json")
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, path)
	cfg := config.DefaultConfig()
	cfg.ModelRegistry = config.NewModelRegistry()
	cfg.Agents.Defaults.ModelName = ""
	cfg.Heartbeat.Enabled = false
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Gateway.Host = "127.0.0.1"
	cfg.Gateway.Port = listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	if err = config.SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	if exe := os.Getenv("PICOBOT_ASR_TEST_APP"); exe != "" {
		startTestBundle(t, exe, home)
	}

	h := host.New(nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := h.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	appStore := store.NewAppStore(t.Context(), nil, h)
	t.Cleanup(appStore.Close)
	f := &harness{updates: make(chan func(), 256)}
	appStore.Dispatch = func(fn func()) {
		select {
		case f.updates <- fn:
		case <-t.Context().Done():
		}
	}
	pane := New(appStore, shell.Mobile)
	t.Cleanup(pane.Close)
	f.pane = pane
	appStore.Notify = pane.Update
	var starts atomic.Int32
	// Only the hardware capture boundary is substituted, with the actual
	// spoken WAV. Use the production embedded Gateway and native library.
	pane.record = sampleRecorder(data, &starts)
	state := shell.New()
	pane.OpenModelSettings = state.ConfigureModels
	slots := shell.WithChat(state, pane)
	f.Tester = ui.NewTester(func(c *ui.Context) { shell.View(c, state, slots) }, 760, 530)
	f.SetLocale("zh-Hans")
	pane.Start()
	f.wait(t, func() bool { return pane.snapshot.ChatConnected && !pane.snapshot.ChatLoading && !pane.connecting })
	gw, err := h.ConnectLocal(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	initial, err := gw.AudioStatus(t.Context())
	if err != nil || initial.Provider != "local" || !initial.CanManage {
		t.Fatalf("unexpected provider %+v error %v", initial, err)
	}
	if !offline && initial.Status != "not_installed" {
		t.Fatal(initial.Status)
	}
	// Use a fresh draft on repeat visits so earlier successful sends cannot
	// satisfy the persistence check for this run.
	if offline {
		previous := pane.current.chat
		if err := appStore.NewChat(pane.current.gateway); err != nil {
			t.Fatal(err)
		}
		f.wait(t, func() bool {
			return pane.current.chat != previous && pane.snapshot.ChatConnected && !pane.snapshot.ChatLoading
		})
	}
	chatID := pane.current.chat
	before := len(pane.snapshot.Messages)
	f.click(t, "消息")
	f.Type("笔记")
	if !offline {
		if _, err = os.Stat(filepath.Join(home, "speech")); !errors.Is(err, os.ErrNotExist) || starts.Load() != 0 {
			t.Fatal("work before microphone tap")
		}
	}
	f.click(t, "录制语音")
	if !offline {
		f.wait(t, func() bool { return f.HasText("下载到网关") })
		if _, err = os.Stat(filepath.Join(home, "speech")); !errors.Is(err, os.ErrNotExist) || starts.Load() != 0 {
			t.Fatal("work before download confirmation")
		}
		f.click(t, "下载到网关")
	}
	start := time.Now()
	last, percent := "", -1
	for !f.HasText("转成文字") {
		f.Frame()
		if s := pane.speech; s != nil {
			m := s.status.AudioModel
			if m.Status == "failed" || offline && m.Status == "downloading" {
				t.Fatalf("preflight: %+v", m)
			}
			if last != m.Status || int(10*m.Progress) > percent {
				last, percent = m.Status, int(10*m.Progress)
				t.Logf("%v %s %d / %d bytes %.2f MiB/s", time.Since(start), last, m.DownloadedBytes, m.TotalBytes, float64(m.BytesPerSecond)/1048576)
				if percent == 5 {
					f.snapshot(t, "live-progress")
				}
			}
		}
		if time.Since(start) > 40*time.Minute {
			t.Fatal("setup timed out")
		}
		select {
		case fn := <-f.updates:
			fn()
		case <-time.After(50 * time.Millisecond):
		}
	}
	st, err := gw.AudioStatus(t.Context())
	if err != nil || !st.Loaded || st.Provider != "local" || !st.Available || starts.Load() != 1 {
		t.Fatalf("not ready %+v error %v", st, err)
	}
	t.Logf("setup %v %s, %d bytes, %s", time.Since(start), st.Engine, st.TotalBytes, st.Device)
	f.snapshot(t, "live-capture")
	t0 := time.Now()
	f.click(t, "转成文字")
	for pane.recording != nil && time.Since(t0) < 2*time.Minute {
		f.Frame()
		if len(pane.toasts) > 0 {
			t.Fatal(pane.toasts)
		}
		if pane.recording != nil {
			select {
			case fn := <-f.updates:
				fn()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	f.Frame()
	got := pane.input.Draft().String()
	t.Logf("transcribe and insert %v %q", time.Since(t0), got)
	if !strings.HasPrefix(got, "笔记") || len(got) <= len("笔记") || len(pane.snapshot.Messages) != before || pane.snapshot.Typing {
		t.Fatalf("dictation changed chat or draft incorrectly: %q", got)
	}
	if want := os.Getenv("PICOBOT_ASR_EXPECT"); want != "" && !strings.Contains(got, want) {
		t.Fatal("unexpected transcript")
	}
	f.snapshot(t, "live-draft")
	if offline {
		checkPairedDictation(t, gw, data, strings.TrimPrefix(got, "笔记"))
	}
	saved, err := gw.PicoSession(t.Context(), chatID)
	if err != nil || saved.Key != "" {
		t.Fatalf("dictation entered session history: %v %v", saved, err)
	}
	f.click(t, "消息")
	f.Key(0, ui.KeyEnd)
	f.Type("已核对")
	edited := pane.input.Draft().String()
	if !strings.Contains(edited, "已核对") || edited == got {
		t.Fatal(edited)
	}
	// Local speech works with an empty registry, but sending must wait for
	// an explicit default. Configure a loopback chat endpoint only after
	// dictation so there is no possible audio upload or paid request.
	f.Frame()
	if button, ok := f.AccessByRole(ui.RoleButton, "发送"); !ok || !button.Disabled {
		t.Fatal("send available before a default was selected")
	}
	installDictationChatTarget(t, gw)
	f.wait(t, func() bool {
		button, ok := f.AccessByRole(ui.RoleButton, "发送")
		return ok && !button.Disabled && pane.snapshot.ChatConnected && !pane.snapshot.ChatLoading
	})
	if pane.input.Draft().String() != edited || len(pane.snapshot.Messages) != before {
		t.Fatal("selecting the first chat model lost or sent the draft")
	}
	f.click(t, "发送")
	f.wait(t, func() bool {
		for _, m := range pane.snapshot.Messages {
			if m.Text == edited && m.Kind == "user" {
				return true
			}
		}
		return false
	})
	f.snapshot(t, "live-sent")
	// The local echo can arrive before the Gateway consumes the websocket
	// frame. Wait for a separate HTTP read before stopping the application.
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		saved, err = gw.PicoSession(t.Context(), chatID)
		if err != nil {
			t.Fatal(err)
		}
		if saved.Key != "" {
			detail, err := gw.GetSession(t.Context(), saved.Key, 10, nil)
			if err != nil {
				t.Fatal(err)
			}
			user, reply := false, false
			for _, m := range detail.Messages {
				if m.Role == "user" && m.Content == edited && len(m.Attachments) == 0 {
					user = true
				}
				if m.Role == "assistant" && m.Content == "dictation-ok" && user {
					reply = true
				}
			}
			if user && reply {
				t.Logf("read confirmed text and the local test reply from Gateway history %q", edited)
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("Gateway history did not contain the edited message and reply")
}

func installDictationChatTarget(t *testing.T, gw *client.GatewayClient) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			io.WriteString(w, `{"data":[{"id":"test/Chat","capabilities":{"chat":true},"input_modalities":["text"]}]}`)
		case "/v1/chat/completions":
			var in struct {
				Model  string `json:"model"`
				Stream bool   `json:"stream"`
			}
			if json.NewDecoder(r.Body).Decode(&in) != nil || in.Model != "test/Chat" {
				t.Error("unexpected chat target")
				w.WriteHeader(400)
				return
			}
			if in.Stream {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"dictation-ok"},"finish_reason":null}]}

data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: [DONE]

`)
				return
			}
			io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"dictation-ok"},"finish_reason":"stop"}]}`)
		default:
			t.Errorf("unexpected request to the chat target: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(upstream.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	apply := func(method, route string, body any) client.SettingsSnapshot {
		t.Helper()
		st, err := gw.Settings(ctx, "models")
		if err != nil {
			t.Fatal(err)
		}
		if err = gw.ApplySettings(ctx, method, route, body, st.ETag); err != nil {
			t.Fatalf("%s: %v", route, err)
		}
		st, err = gw.Settings(ctx, "models")
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	data := apply("POST", "providers", map[string]string{"name": "Local test", "protocol": "openai", "auth_type": "none", "api_base": upstream.URL + "/v1"})
	if len(data.Accounts) != 1 {
		t.Fatal("incorrect account count")
	}
	data = apply("POST", "providers/"+data.Accounts[0].ID+"/refresh", nil)
	if len(data.Models) != 1 || data.Models[0].Enabled {
		t.Fatal("unexpected catalog")
	}
	id := data.Models[0].ID
	data = apply("PATCH", "models/by-id/"+id, map[string]bool{"enabled": true})
	if data.Default != "" {
		t.Fatal("enabling selected an implicit default")
	}
	data = apply("PUT", "models/default-chain", client.DefaultChain{DefaultModel: id, FallbackChain: []string{}})
	if data.Default != id {
		t.Fatal("default was not applied")
	}
}

// Optionally drive the embedded Gateway of the packaged executable. Check
// the test PID before the ordinary desktop attach path can select it.
func startTestBundle(t *testing.T, exe, home string) {
	t.Helper()
	if !filepath.IsAbs(exe) || pid.ReadPidFileWithCheck(home) != nil {
		t.Fatal("a packaged test requires an absolute executable path and a private test home")
	}
	cmd := exec.CommandContext(t.Context(), exe)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		pid.RemovePidFileIfPID(home, cmd.Process.Pid)
	})
	probe := http.Client{Timeout: time.Second}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if data := pid.ReadPidFileWithCheck(home); data != nil && data.PID == cmd.Process.Pid {
			res, err := probe.Get("http://127.0.0.1:" + strconv.Itoa(data.Port) + "/ready")
			if err == nil {
				res.Body.Close()
				if res.StatusCode == http.StatusOK {
					return
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("packaged Gateway did not start")
}

// The integration test checks the issued credential through a second
// client. Keep this fixture out of the system keychain.
type testDeviceSecrets map[string][]byte

func (s testDeviceSecrets) Get(key string) ([]byte, error) {
	if token, ok := s[key]; ok {
		return token, nil
	}
	return nil, store.ErrSecretNotFound
}
func (s testDeviceSecrets) Set(key string, token []byte) error { s[key] = token; return nil }
func (s testDeviceSecrets) Delete(key string) error            { delete(s, key); return nil }

func checkPairedDictation(t *testing.T, gw *client.GatewayClient, recording []byte, transcript string) {
	t.Helper()
	ticket, err := gw.CreatePairingTicket(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	f := &harness{updates: make(chan func(), 256)}
	registry := store.NewRegistry(filepath.Join(t.TempDir(), "gateways.json"), testDeviceSecrets{})
	f.start(t, 375, 812, false, registry)
	f.pane.phone = true
	var starts atomic.Int32
	f.pane.record = sampleRecorder(recording, &starts)
	f.UsePointer(ui.PointerTouch, 1)
	f.SetInsets(44, 0, 330, 0)
	f.click(t, "配对设备")
	f.Type(gw.URL())
	f.click(t, "配对码")
	f.Type(ticket.Code)
	f.Key(0, ui.KeyEnter)
	f.wait(t, func() bool {
		return f.pane.snapshot.ChatConnected && !f.pane.snapshot.ChatLoading && !f.pane.connecting
	})
	token, err := registry.Token(f.pane.current.gateway)
	if err != nil {
		t.Fatal(err)
	}
	paired, err := client.New(gw.URL(), token)
	if err != nil {
		t.Fatal(err)
	}
	device, err := paired.Me(t.Context())
	if err != nil || device.ID == "" || device.ID == "local-pid" {
		t.Fatal("expected a paired device", err)
	}
	defer func() {
		if err := gw.RevokeDevice(t.Context(), device.ID); err != nil {
			t.Error(err)
		}
	}()
	st, err := paired.AudioStatus(t.Context())
	if err != nil || !st.Loaded || st.Provider != "local" {
		t.Fatalf("paired status %+v, error %v", st, err)
	}
	before := len(f.pane.snapshot.Messages)
	f.click(t, "消息")
	f.Type("手机")
	f.click(t, "录制语音")
	f.wait(t, func() bool { return f.HasText("转成文字") })
	f.click(t, "转成文字")
	f.wait(t, func() bool { return f.pane.recording == nil })
	got := f.pane.input.Draft().String()
	if got != "手机"+transcript || len(f.pane.snapshot.Messages) != before || starts.Load() != 1 {
		t.Fatalf("paired dictation %q", got)
	}
	f.snapshot(t, "live-mobile")
	t.Logf("paired mobile layout, shared %s session, draft %q", st.Device, got)
}
