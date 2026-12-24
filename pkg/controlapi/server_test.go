package controlapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/pkg/agent"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels/pico"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/gateway"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/session"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

type testProvider struct{}

func (testProvider) Chat(
	context.Context,
	[]providers.Message,
	[]providers.ToolDefinition,
	string,
	map[string]any,
) (*providers.LLMResponse, error) {
	return &providers.LLMResponse{Content: "test response"}, nil
}

func (testProvider) GetDefaultModel() string { return "test-model" }

func TestPairingEventsConfigAndRevocation(t *testing.T) {
	homeDir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = filepath.Join(homeDir, "workspace")
	cfg.Agents.Defaults.ContextManager = "legacy"
	path := filepath.Join(homeDir, "config.json")
	if err := config.SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	msgBus := bus.NewMessageBus()
	al := agent.NewAgentLoop(cfg, msgBus, testProvider{})
	t.Cleanup(al.Close)
	cp, registerErr := Register(t.Context(), gateway.ControlPlaneOptions{
		Home:                   homeDir,
		ConfigPath:             path,
		PIDToken:               "local-test-token",
		Agent:                  al,
		BindHosts:              []string{"127.0.0.1"},
		StartedAt:              time.Now(),
		SuppressBootstrapToken: true,
		TriggerReload:          func() error { return nil },
	})
	if registerErr != nil {
		t.Fatal(registerErr)
	}
	t.Cleanup(cp.Close)
	settings := &config.PicoSettings{}
	settings.SetToken("legacy-test-token")
	chat, channelErr := pico.NewPicoChannel(&config.Channel{Enabled: true, Type: "pico"}, settings, msgBus)
	if channelErr != nil {
		t.Fatal(channelErr)
	}
	chat.SetPicoAccess(cp.PicoAccess)
	if err := chat.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = chat.Stop(context.Background()) })
	mux := http.NewServeMux()
	mux.Handle("/v1/", cp.Handler)
	mux.Handle("/pico/", chat)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	request := func(method, path, token string, input any, revision string, status int, result any) string {
		t.Helper()
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		r, err := http.NewRequest(method, srv.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if revision != "" {
			r.Header.Set("If-Match", revision)
		}
		res, err := srv.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != status {
			data, _ := io.ReadAll(res.Body)
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, res.StatusCode, status, data)
		}
		if result != nil {
			if err := json.NewDecoder(res.Body).Decode(result); err != nil {
				t.Fatal(err)
			}
		}
		return res.Header.Get("ETag")
	}
	request("GET", "/v1/info", "", nil, "", 401, nil)
	var ticket protocol.PairingTicket
	request("POST", "/v1/pairing/tickets", "local-test-token", nil, "", 201, &ticket)
	var phone protocol.PairingResult
	pair := protocol.PairingRequest{Code: ticket.Code, DeviceName: "Test phone", Platform: "ios"}
	request("POST", "/v1/pairing/exchange", "", pair, "", 201, &phone)
	request("POST", "/v1/pairing/exchange", "", pair, "", 401, nil)
	data, err := os.ReadFile(filepath.Join(homeDir, "control-tokens.json"))
	if err != nil || strings.Contains(string(data), phone.Token) ||
		!strings.Contains(string(data), tokenHash(phone.Token)) {
		t.Fatal("device credentials were not persisted as hashes")
	}
	ws := func(path string) *websocket.Conn {
		t.Helper()
		h := http.Header{"Authorization": {"Bearer " + phone.Token}}
		c, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+path, h)
		if res != nil {
			_ = res.Body.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetReadDeadline(time.Now().Add(4 * time.Second))
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	connection := ws("/v1/events")
	read := func(c *websocket.Conn) protocol.EventFrame {
		t.Helper()
		var frame protocol.EventFrame
		if err := c.ReadJSON(&frame); err != nil {
			t.Fatal(err)
		}
		return frame
	}
	if got := read(connection); got.Type != "hello" {
		t.Fatalf("expected hello, got %+v", got)
	}
	publish := func() { al.RuntimeEventBus().PublishNonBlocking(events.Event{Kind: "control.test"}) }
	publish()
	var first protocol.EventFrame
	for first.Event == nil || first.Event.Kind != "control.test" {
		first = read(connection)
	}
	publish()
	second := read(connection)
	if second.Seq != first.Seq+1 {
		t.Fatalf("sequence gap: %d then %d", first.Seq, second.Seq)
	}
	reconnected := ws("/v1/events?last_seq=" + strconv.FormatUint(first.Seq, 10))
	if read(reconnected).Type != "hello" || read(reconnected).Seq != second.Seq {
		t.Fatal("event replay differs from live sequence")
	}
	resync := ws("/v1/events?epoch=old-runtime")
	if read(resync).Type != "hello" || read(resync).Type != "resync_required" {
		t.Fatal("changed runtime must resync")
	}
	picoConn := ws("/pico/ws?session_id=test")
	var hello protocol.StreamFrame
	if err := picoConn.WriteJSON(protocol.MustStreamFrame(protocol.FrameClientHello, "", "", protocol.ClientHelloPayload{ProtocolVersion: protocol.StreamProtocolVersion})); err != nil || picoConn.ReadJSON(&hello) != nil || hello.Type != protocol.FrameServerHello {
		t.Fatal("handshake failed", err)
	}
	if err := picoConn.WriteJSON(protocol.StreamFrame{Type: "ping", ID: "check"}); err != nil {
		t.Fatal(err)
	}
	var pong protocol.StreamFrame
	if err := picoConn.ReadJSON(&pong); err != nil || pong.Type != "pong" {
		t.Fatalf("Pico rejected the device: %+v, %v", pong, err)
	}
	message, err := protocol.NewRunInput(
		"test",
		"retry-run",
		protocol.UserInput{Content: "one message", ClientMessageID: "retry-id"},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, duplicate := range []bool{false, true} {
		if err := picoConn.WriteJSON(message); err != nil {
			t.Fatal(err)
		}
		var ack protocol.StreamFrame
		if err := picoConn.ReadJSON(&ack); err != nil {
			t.Fatal(err)
		}
		if receipt, err := protocol.DecodePayload[protocol.InputAckPayload](ack); err != nil || ack.Type != protocol.FrameInputAck || receipt.Deduplicated != duplicate {
			t.Fatalf("unexpected receipt: %+v, %v", ack, err)
		}
	}
	select {
	case inbound := <-msgBus.InboundChan():
		if inbound.Content != "one message" {
			t.Fatalf("unexpected inbound: %+v", inbound)
		}
	case <-time.After(time.Second):
		t.Fatal("Pico did not publish the message")
	}
	select {
	case inbound := <-msgBus.InboundChan():
		t.Fatalf("duplicate input reached the agent: %+v", inbound)
	default:
	}

	revision := request("GET", "/v1/config", phone.Token, nil, "", 200, nil)
	patch := map[string]any{"gateway": map[string]any{"log_level": "info"}}
	if next := request("PATCH", "/v1/config", phone.Token, patch, revision, 200, nil); next == revision {
		t.Fatal("ETag did not change")
	}
	request("PATCH", "/v1/config", phone.Token, patch, revision, 412, nil)
	request("GET", "/v1/workspace/files/content?path=../config.json", phone.Token, nil, "", 403, nil)
	request("DELETE", "/v1/auth/devices/"+phone.DeviceID, "local-test-token", nil, "", 204, nil)
	request("GET", "/v1/info", phone.Token, nil, "", 401, nil)
	for _, socket := range []*websocket.Conn{connection, reconnected, resync, picoConn} {
		for {
			if _, _, err := socket.ReadMessage(); err != nil {
				if strings.Contains(err.Error(), "timeout") {
					t.Fatalf("revocation did not close socket: %v", err)
				}
				break
			}
		}
	}
}

func TestPairingOneWinnerAndRateLimit(t *testing.T) {
	var pairing pairingManager
	now := time.Now()
	code, _ := pairing.create(now)
	var issued int
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			_, _ = pairing.exchange("127.0.0.1", code, now, func() error { issued++; return nil })
		})
	}
	wg.Wait()
	if issued != 1 {
		t.Fatalf("issued %d tokens for one code", issued)
	}
	expired, _ := pairing.create(now)
	if code, _ := pairing.exchange(
		"127.0.0.1",
		expired,
		now.Add(5*time.Minute),
		func() error { t.Fatal("expired pairing code was accepted"); return nil },
	); code != http.StatusUnauthorized {
		t.Fatal(code)
	}
	for range 9 {
		_, _ = pairing.exchange("127.0.0.1", "wrong", now.Add(5*time.Minute), nil)
	}
	if code, _ := pairing.exchange("127.0.0.1", "wrong", now.Add(5*time.Minute), nil); code != 429 {
		t.Fatalf("status=%d, want 429", code)
	}
}

const localControlToken = "stage1-local-token"

func controlOptions(
	t *testing.T,
	provider providers.LLMProvider,
	configure func(*config.Config),
) gateway.ControlPlaneOptions {
	t.Helper()
	homeDir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = filepath.Join(homeDir, "workspace")
	cfg.Agents.Defaults.ContextManager = "legacy"
	if configure != nil {
		configure(cfg)
	}
	path := filepath.Join(homeDir, "config.json")
	if err := config.SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	al := agent.NewAgentLoop(cfg, bus.NewMessageBus(), provider)
	t.Cleanup(al.Close)
	return gateway.ControlPlaneOptions{
		Home: homeDir, ConfigPath: path, PIDToken: localControlToken, Agent: al, StartedAt: time.Now(),
		SuppressBootstrapToken: true, TriggerReload: func() error { return nil },
	}
}

func registerControlTest(t *testing.T, options gateway.ControlPlaneOptions) *gateway.ControlPlane {
	t.Helper()
	cp, err := Register(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cp.Close)
	return cp
}

func controlRequest(
	t *testing.T,
	cp *gateway.ControlPlane,
	method, path, body string,
	headers http.Header,
	status int,
) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "http://gateway.test"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header = headers.Clone()
	if r.Header == nil {
		r.Header = make(http.Header)
	}
	w := httptest.NewRecorder()
	cp.Handler.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s = %d, want %d: %s", method, path, w.Code, status, w.Body)
	}
	return w
}

func localControlHeaders() http.Header {
	return http.Header{"Authorization": {"Bearer " + localControlToken}}
}

func issueReadOnlyDevice(t *testing.T, home string) (protocol.Device, string) {
	t.Helper()
	store, err := openDevices(filepath.Join(home, "control-tokens.json"))
	if err != nil {
		t.Fatal(err)
	}
	device, token, err := store.issue("Reader", "cli")
	if err != nil {
		t.Fatal(err)
	}
	device.Scopes = []string{"read"}
	store.devices[len(store.devices)-1].Scopes = device.Scopes
	if err := store.save(store.devices); err != nil {
		t.Fatal(err)
	}
	return device, token
}

func TestControlAuthenticationOriginsAndScopes(t *testing.T) {
	const allowed = "https://desktop.example"
	const unrelated = "https://unrelated.example"
	allowOrigin := func(cfg *config.Config) {
		cfg.Channels[config.ChannelPico] = &config.Channel{
			Type: config.ChannelPico, Settings: []byte(`{"allow_origins":["https://desktop.example"]}`),
		}
	}
	t.Run("anonymous", func(t *testing.T) {
		options := controlOptions(t, testProvider{}, func(cfg *config.Config) {
			cfg.Gateway.ControlPlane.AuthRequired = false
			allowOrigin(cfg)
		})
		cp := registerControlTest(t, options)
		controlRequest(t, cp, "GET", "/v1/auth/me", "", nil, 200)
		controlRequest(t, cp, "GET", "/v1/info", "", http.Header{"Origin": {unrelated}}, 403)
		controlRequest(t, cp, "GET", "/v1/info", "", http.Header{"Origin": {"http://gateway.test"}}, 200)
		res := controlRequest(t, cp, "GET", "/v1/info", "", http.Header{"Origin": {allowed}}, 200)
		if res.Header().Get("Access-Control-Allow-Origin") != allowed {
			t.Fatal("allowed browser origin did not receive a CORS header")
		}
	})
	t.Run("authenticated", func(t *testing.T) {
		options := controlOptions(t, testProvider{}, allowOrigin)
		readDevice, readToken := issueReadOnlyDevice(t, options.Home)
		cp := registerControlTest(t, options)
		h := http.Header{"Authorization": {"Bearer " + readToken}, "Origin": {unrelated}}
		res := controlRequest(t, cp, "GET", "/v1/auth/me", "", h, 200)
		var device protocol.Device
		if err := json.Unmarshal(
			res.Body.Bytes(),
			&device,
		); err != nil || device.ID != readDevice.ID ||
			res.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("unexpected cross-origin principal: %+v, %v", device, err)
		}
		controlRequest(t, cp, "PATCH", "/v1/config", "{}", h, 401)
		controlRequest(t, cp, "POST", "/v1/approvals/token/resolve", `{"approve":true}`, h, 401)
		controlRequest(t, cp, "POST", "/v1/sessions/key/stop", "", h, 401)
		controlRequest(t, cp, "POST", "/v1/pairing/exchange", "{}", h, 403)
		h = http.Header{
			"Origin":                         {allowed},
			"Access-Control-Request-Method":  {"PATCH"},
			"Access-Control-Request-Headers": {"authorization, if-match"},
		}
		res = controlRequest(t, cp, "OPTIONS", "/v1/config", "", h, 204)
		if res.Header().Get("Access-Control-Allow-Origin") != allowed ||
			!strings.Contains(res.Header().Get("Access-Control-Allow-Headers"), "If-Match") {
			t.Fatal("preflight omitted CORS headers")
		}
		h.Set("Origin", unrelated)
		controlRequest(t, cp, "OPTIONS", "/v1/config", "", h, 403)
	})
}

func TestControlConfigRevisionsAndReload(t *testing.T) {
	options := controlOptions(t, testProvider{}, nil)
	var reloadErr error
	options.TriggerReload = func() error { return reloadErr }
	cp := registerControlTest(t, options)
	h := localControlHeaders()
	revision := controlRequest(t, cp, "GET", "/v1/config", "", h, 200).Header().Get("ETag")
	controlRequest(t, cp, "PUT", "/v1/config", "{}", h, 428)
	controlRequest(t, cp, "PATCH", "/v1/config", "{}", h, 428)
	h.Set("If-Match", revision)
	next := controlRequest(
		t,
		cp,
		"PATCH",
		"/v1/config",
		`{"gateway":{"log_level":"debug"}}`,
		h,
		200,
	).Header().
		Get("ETag")
	if next == revision {
		t.Fatal("PATCH did not advance the config revision")
	}
	stale := h.Clone()
	stale.Set("If-Match", revision)
	for _, req := range [][2]string{{"PATCH", "/v1/config"}, {"PUT", "/v1/subagents"}, {"POST", "/v1/config/reset"}} {
		res := controlRequest(t, cp, req[0], req[1], "{}", stale, 412)
		var conflict protocol.ConfigEnvelope
		if err := json.Unmarshal(
			res.Body.Bytes(),
			&conflict,
		); err != nil || conflict.ETag != next || conflict.Version == 0 ||
			res.Header().Get("ETag") != next {
			t.Fatalf("conflict omitted the current revision: %+v, %v", conflict, err)
		}
	}
	controlRequest(t, cp, "PUT", "/v1/subagents", `{"new_client_field":true}`, editHeaders(t, cp), 200)
	controlRequest(t, cp, "PUT", "/v1/subagents?expected_version=0", "{}", h, 412)
	controlRequest(t, cp, "PUT", "/v1/subagents", "{} {}", h, 400)
	controlRequest(t, cp, "POST", "/v1/config/reload", "", h, 202)
	reloadErr = gateway.ErrReloadBusy
	controlRequest(t, cp, "POST", "/v1/config/reload", "", h, 409)
	reloadErr = context.Canceled
	controlRequest(t, cp, "POST", "/v1/config/reload", "", h, 503)
}

func TestControlWorkspaceDownloadUpload(t *testing.T) {
	options := controlOptions(t, testProvider{}, nil)
	cp := registerControlTest(t, options)
	root := options.Agent.GetConfig().WorkspacePath()
	const id = "74743deb-1eb0-49c6-9daf-376bc2e599c3"
	const name = "周报 #1.txt"
	relative, ok := protocol.PicoUploadPath(id, name)
	if !ok {
		t.Fatal("invalid upload fixture")
	}
	file := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	content := strings.Repeat("这是完整的长文本。\n", 25000)
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	route := protocol.PicoUploadURL(file)
	controlRequest(t, cp, http.MethodGet, route, "", nil, http.StatusUnauthorized)
	res := controlRequest(t, cp, http.MethodGet, route, "", localControlHeaders(), http.StatusOK)
	if res.Body.String() != content || res.Header().Get("Content-Disposition") != "attachment" ||
		res.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("upload response was truncated or lacked its download headers")
	}
	link := filepath.Join(filepath.Dir(file), "linked.txt")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	controlRequest(t, cp, http.MethodGet, protocol.PicoUploadURL(link), "", localControlHeaders(), http.StatusNotFound)
	const linkedID = "2feb6095-2d79-47e3-aa29-469a781247da"
	alias := filepath.Join(root, filepath.FromSlash(protocol.PicoUploadsDirectory), linkedID)
	if err := os.Symlink(filepath.Dir(file), alias); err != nil {
		t.Fatal(err)
	}
	controlRequest(
		t,
		cp,
		http.MethodGet,
		protocol.PicoUploadURL(filepath.Join(alias, name)),
		"",
		localControlHeaders(),
		http.StatusNotFound,
	)
}

func TestControlWorkspaceSkillsAndLogs(t *testing.T) {
	options := controlOptions(t, testProvider{}, nil)
	cp := registerControlTest(t, options)
	h := localControlHeaders()
	content := "/v1/workspace/files/content?path="
	file := content + "memory/MEMORY.md"
	res := controlRequest(t, cp, "PUT", file, `{"content":"remember this"}`, h, 204)
	etag := res.Header().Get("ETag")
	if etag == "" {
		t.Fatal("workspace write returned no ETag")
	}
	res = controlRequest(t, cp, "GET", file, "", h, 200)
	if res.Header().Get("ETag") != etag || !strings.Contains(res.Body.String(), "remember this") {
		t.Fatalf("workspace read does not match the write: %s", res.Body)
	}
	stale := h.Clone()
	stale.Set("If-Match", `"stale"`)
	res = controlRequest(t, cp, "PUT", file, `{"content":"stale"}`, stale, 412)
	if res.Header().Get("ETag") != etag {
		t.Fatal("workspace conflict omitted the current ETag")
	}
	workspace := options.Agent.GetConfig().WorkspacePath()
	for _, name := range []string{".git/config", "sessions/private.txt", "logs/notes.txt", ".env", "key.pem"} {
		target := filepath.Join(workspace, name)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("sample text"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(workspace, ".git"), filepath.Join(workspace, "alias")); err != nil {
		t.Fatal(err)
	}
	res = controlRequest(t, cp, "GET", content+"logs/notes.txt", "", h, 200)
	var preview protocol.WorkspaceFileContent
	if err := json.Unmarshal(
		res.Body.Bytes(),
		&preview,
	); err != nil || preview.Content != "sample text" ||
		preview.Truncated {
		t.Fatalf("unexpected workspace preview: %+v, %v", preview, err)
	}
	for _, name := range []string{".git/config", "sessions/private.txt", "alias/config", "../config.json", ".env", "key.pem"} {
		controlRequest(t, cp, "GET", content+url.QueryEscape(name), "", h, 403)
	}
	controlRequest(t, cp, "PUT", content+"logs/notes.txt", `{"content":"read only"}`, h, 403)
	large := strings.Repeat("a", workspacePreviewBytes-1) + "世界"
	if err := os.WriteFile(filepath.Join(workspace, "large.txt"), []byte(large), 0o600); err != nil {
		t.Fatal(err)
	}
	res = controlRequest(t, cp, "GET", content+"large.txt", "", h, 200)
	if err := json.Unmarshal(
		res.Body.Bytes(),
		&preview,
	); err != nil || !preview.Truncated ||
		len(preview.Content) != workspacePreviewBytes-1 {
		t.Fatalf("bad preview length %d, truncated %v, error %v", len(preview.Content), preview.Truncated, err)
	}

	var archive bytes.Buffer
	zipWriter := zip.NewWriter(&archive)
	for _, f := range []struct{ name, body string }{
		{"SKILL.md", "---\nname: sample\ndescription: Test import.\n---\nSample skill.\n"},
		{"examples/example.txt", strings.Repeat("x", (1<<20)+32)},
	} {
		entry, err := zipWriter.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, f.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	var multipartBody bytes.Buffer
	writer := multipart.NewWriter(&multipartBody)
	part, err := writer.CreateFormFile("file", "sample.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := archive.WriteTo(part); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	h.Set("Content-Type", writer.FormDataContentType())
	h.Set("If-Match", editHeaders(t, cp).Get("If-Match"))
	controlRequest(t, cp, "POST", "/v1/skills/import", multipartBody.String(), h, 201)
	if _, err := os.Stat(filepath.Join(workspace, "skills", "sample", "SKILL.md")); err != nil {
		t.Fatal(err)
	}

	logger.EnableMemoryBuffer(1024)
	logger.Info("control-log-in-memory")
	res = controlRequest(t, cp, "GET", "/v1/logs?limit=1", "", h, 200)
	if !strings.Contains(res.Body.String(), "control-log-in-memory") {
		t.Fatalf("memory log missing: %s", res.Body)
	}
}

func TestPicoSessionLookupUsesRoutedHistory(t *testing.T) {
	options := controlOptions(t, testProvider{}, nil)
	cp := registerControlTest(t, options)
	list := func(query string) []protocol.SessionSummary {
		t.Helper()
		res := controlRequest(t, cp, "GET", "/v1/sessions"+query, "", localControlHeaders(), 200)
		var items []protocol.SessionSummary
		if err := json.Unmarshal(res.Body.Bytes(), &items); err != nil {
			t.Fatal(err)
		}
		return items
	}
	const lookup = "?pico_chat_id=main&limit=1"
	controlRequest(t, cp, "GET", "/v1/sessions?pico_chat_id=*", "", localControlHeaders(), 400)
	if len(list(lookup)) != 0 || len(list("")) != 0 {
		t.Fatal("opening an unused chat created a session")
	}
	for _, chat := range []string{"main", "separate"} {
		if _, err := options.Agent.ProcessDirectWithChannel(
			t.Context(),
			"message in "+chat,
			"",
			"pico",
			"pico:"+chat,
		); err != nil {
			t.Fatal(err)
		}
	}
	if page := list(
		"?limit=1",
	); len(page) != 1 || page[0].ChatID != "separate" ||
		page[0].Title != "message in separate" {
		t.Fatalf("expected a newer separate conversation on the first page: %+v", page)
	}
	found := list(lookup)
	if len(found) != 1 || found[0].ChatID != "main" || found[0].Channel != "pico" || found[0].Key == "" ||
		found[0].Key == session.BuildMainSessionKey("main") {
		t.Fatalf("did not resolve the routed Pico chat: %+v", found)
	}
	history := controlRequest(t, cp, "GET", "/v1/sessions/"+found[0].Key, "", localControlHeaders(), 200)
	if !strings.Contains(history.Body.String(), "message in main") ||
		strings.Contains(history.Body.String(), "message in separate") {
		t.Fatalf("wrong main history: %s", history.Body)
	}
	if len(list("?pico_chat_id=unknown")) != 0 || len(list("")) != 2 {
		t.Fatal("lookup of an unknown chat should not create or return another conversation")
	}
}

func TestLegacyPicoTitleUsesFirstVisibleMessageAcrossPages(t *testing.T) {
	options := controlOptions(t, testProvider{}, nil)
	cp := registerControlTest(t, options)
	store := options.Agent.GetRegistry().GetDefaultAgent().Sessions.(*session.JSONLBackend).JSONLStore()
	key, scope, err := options.Agent.SessionFor(pico.SessionMessage("legacy", ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSessionMeta(t.Context(), key, scope, nil); err != nil {
		t.Fatal(err)
	}
	action := providers.Message{Role: "user", Content: "internal action"}
	if err := store.AddModelMessage(t.Context(), key, action); err != nil {
		t.Fatal(err)
	}
	if err := store.AddMessage(t.Context(), key, "user", "  第一条\n消息  "); err != nil {
		t.Fatal(err)
	}
	if err := store.AddMessage(t.Context(), key, "assistant", "reply"); err != nil {
		t.Fatal(err)
	}
	res := controlRequest(t, cp, "GET", "/v1/sessions/"+key+"?limit=1", "", localControlHeaders(), 200)
	var detail protocol.SessionDetail
	if err := json.Unmarshal(res.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Title != "第一条 消息" || len(detail.Messages) != 1 || detail.Messages[0].Content != "reply" {
		t.Fatalf("legacy title or page = %+v", detail)
	}
}

func TestSessionDetailThoughtsAreOptInAndPicoOnly(t *testing.T) {
	options := controlOptions(t, testProvider{}, nil)
	_, readToken := issueReadOnlyDevice(t, options.Home)
	cp := registerControlTest(t, options)
	store := options.Agent.GetRegistry().GetDefaultAgent().Sessions.(*session.JSONLBackend).JSONLStore()
	for _, channel := range []string{"pico", "other"} {
		key := "thoughts-" + channel
		history := []providers.Message{
			{Role: "user", Content: "question", ReasoningContent: "not an assistant"},
			{Role: "assistant", Content: "answer", ReasoningContent: "  first step  "},
			{Role: "assistant", Content: "same", ReasoningContent: " same "},
			{Role: "assistant", ToolCalls: []providers.ToolCall{{ID: "tool"}}, ReasoningContent: "next step"},
		}
		if err := store.SetHistory(t.Context(), key, history); err != nil {
			t.Fatal(err)
		}
		scope, err := json.Marshal(session.SessionScope{Channel: channel})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.UpsertSessionMeta(t.Context(), key, scope, nil); err != nil {
			t.Fatal(err)
		}
		path := "/v1/sessions/" + key
		reader := http.Header{"Authorization": {"Bearer " + readToken}}
		res := controlRequest(t, cp, "GET", path+"?include_thoughts=1", "", reader, 200)
		if strings.Contains(res.Body.String(), "first step") || strings.Contains(res.Body.String(), "next step") {
			t.Fatal("read-only device received chat-only content")
		}
		for _, query := range []string{"", "?include_thoughts=1"} {
			resp := controlRequest(t, cp, "GET", path+query, "", localControlHeaders(), 200)
			var detail struct {
				Messages []map[string]any `json:"messages"`
			}
			if err := json.Unmarshal(resp.Body.Bytes(), &detail); err != nil {
				t.Fatal(err)
			}
			var thoughts, bodies []string
			for _, msg := range detail.Messages {
				if msg["role"] == "reasoning" {
					thoughts = append(thoughts, msg["content"].(string))
				} else {
					bodies = append(bodies, msg["content"].(string))
				}
			}
			want := ""
			if channel == "pico" && query != "" {
				want = "first step|next step"
			}
			if strings.Join(thoughts, "|") != want || strings.Join(bodies, "|") != "question|answer|same" {
				t.Fatalf("unexpected message projection: %s", resp.Body)
			}
		}
	}
}

func TestPicoHistoryUsesStructuredAttachmentsAndConservativeLegacyFallback(t *testing.T) {
	options := controlOptions(t, testProvider{}, nil)
	cp := registerControlTest(t, options)
	store := options.Agent.GetRegistry().GetDefaultAgent().Sessions.(*session.JSONLBackend).JSONLStore()
	key, scope, err := options.Agent.SessionFor(pico.SessionMessage("uploads", ""))
	if err != nil {
		t.Fatal(err)
	}
	const path = "/workspace/.artifacts/uploads/74743deb-1eb0-49c6-9daf-376bc2e599c3/report.txt"
	literal := "Example\n\n<uploaded_files>\n[{\"filename\":\"report.txt\",\"path\":\"" + path + "\",\"type\":\"file\"}]\n</uploaded_files>"
	ambiguous := "Example\n\n<uploaded_files>\n[{\"filename\":\"report.txt\",\"content\":\"sample\"}]\n</uploaded_files>"
	history := []providers.Message{
		{Role: "user", Content: literal, Attachments: []providers.Attachment{}},
		{
			Role:        "user",
			Content:     "read this",
			Attachments: []providers.Attachment{{Filename: "report.txt", Ref: path, Type: "file"}},
		},
		{Role: "user", Content: literal},
		{Role: "user", Content: ambiguous},
	}
	if err := store.SetHistory(t.Context(), key, history); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSessionMeta(t.Context(), key, scope, nil); err != nil {
		t.Fatal(err)
	}
	res := controlRequest(t, cp, "GET", "/v1/sessions/"+key, "", localControlHeaders(), 200)
	var detail protocol.SessionDetail
	if err := json.Unmarshal(res.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	rows := detail.Messages
	if len(rows) != 4 || rows[0].Content != literal || rows[0].Attachments == nil || len(rows[0].Attachments) != 0 ||
		rows[1].Content != "read this" || rows[2].Content != "Example" || rows[3].Content != ambiguous || len(rows[3].Attachments) != 0 {
		t.Fatalf("incorrect display body: %s", res.Body)
	}
	for _, m := range rows[1:3] {
		if len(m.Attachments) != 1 || m.Attachments[0].URL != protocol.PicoUploadURL(path) ||
			m.Attachments[0].Filename != "report.txt" {
			t.Fatalf("invalid upload projection: %+v", m)
		}
	}
}

func TestPicoHistoryProjectsAssistantMediaAttachments(t *testing.T) {
	options := controlOptions(t, testProvider{}, nil)
	cp := registerControlTest(t, options)
	store := options.Agent.GetRegistry().GetDefaultAgent().Sessions.(*session.JSONLBackend).JSONLStore()
	key, scope, err := options.Agent.SessionFor(pico.SessionMessage("media-history", ""))
	if err != nil {
		t.Fatal(err)
	}
	history := []providers.Message{
		{Role: "user", Content: "draw a cat"},
		{
			Role: "assistant",
			Attachments: []providers.Attachment{
				{Ref: "media://img-123", Filename: "generated-image.png", Type: "image", ContentType: "image/png"},
				{Ref: "media://../bad", Filename: "escape.png", Type: "image"},
			},
		},
	}
	if err := store.SetHistory(t.Context(), key, history); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSessionMeta(t.Context(), key, scope, nil); err != nil {
		t.Fatal(err)
	}
	res := controlRequest(t, cp, "GET", "/v1/sessions/"+key, "", localControlHeaders(), 200)
	var detail protocol.SessionDetail
	if err := json.Unmarshal(res.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Messages) != 2 || len(detail.Messages[1].Attachments) != 1 {
		t.Fatalf("unexpected assistant attachments: %s", res.Body)
	}
	att := detail.Messages[1].Attachments[0]
	if att.URL != "/pico/media/img-123" || att.Filename != "generated-image.png" || att.Type != "image" ||
		att.ContentType != "image/png" {
		t.Fatalf("unexpected attachment projection: %+v", att)
	}
}

func TestControlSessionAliasStopAndForceDelete(t *testing.T) {
	for _, operation := range []string{"stop", "stop by chat", "delete"} {
		t.Run(operation, func(t *testing.T) {
			started := make(chan struct{})
			provider := blockingControlProvider{started: started}
			options := controlOptions(t, provider, nil)
			cp := registerControlTest(t, options)
			al := options.Agent
			key, scope, err := al.SessionFor(pico.SessionMessage("active", ""))
			if err != nil {
				t.Fatal(err)
			}
			backend, ok := al.GetRegistry().GetDefaultAgent().Sessions.(*session.JSONLBackend)
			if !ok {
				t.Fatal("expected a JSONL session backend")
			}
			store := backend.JSONLStore()
			const alias = "existing-session-alias"
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = al.ProcessDirectWithChannel(ctx, "hold the provider", key, "pico", "pico:active")
			}()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("turn did not reach the provider")
			}
			if err := store.UpsertSessionMeta(t.Context(), key, scope, []string{alias}); err != nil {
				t.Fatal(err)
			}
			h := localControlHeaders()
			sessionPath := "/v1/sessions/" + alias
			stale := controlRequest(t, cp, "POST", sessionPath+"/stop?turn_id=previous-turn", "", h, 409)
			if !strings.Contains(stale.Body.String(), protocol.ErrTurnChanged) {
				t.Fatalf("wrong stale stop response: %s", stale.Body)
			}
			select {
			case <-done:
				t.Fatal("a late stop cancelled a different execution")
			default:
			}
			switch operation {
			case "stop":
				controlRequest(t, cp, "POST", sessionPath+"/stop", "", h, 204)
			case "stop by chat":
				controlRequest(t, cp, "POST", protocol.StopChatRoute, "", h, 400)
				controlRequest(t, cp, "POST", protocol.StopChatRoute+"?pico_chat_id=*", "", h, 400)
				controlRequest(t, cp, "POST", protocol.StopChatRoute+"?pico_chat_id=active", "", h, 204)
			default:
				controlRequest(t, cp, "DELETE", sessionPath, "", h, 409)
				controlRequest(t, cp, "DELETE", sessionPath+"?force=true", "", h, 204)
				controlRequest(t, cp, "GET", sessionPath, "", h, 404)
			}
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal("session control did not stop the active turn")
			}
		})
	}
}

type blockingControlProvider struct {
	started chan struct{}
}

func (p blockingControlProvider) GetDefaultModel() string { return "test-model" }

func (p blockingControlProvider) Chat(
	ctx context.Context,
	_ []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
) (*providers.LLMResponse, error) {
	close(p.started)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestControlEventSubscriptionOverflowAndFeedPersistence(t *testing.T) {
	options := controlOptions(t, testProvider{}, func(cfg *config.Config) {
		cfg.Gateway.ControlPlane.EventRingBufferSize = 3
	})
	feed := filepath.Join(options.Home, "state", "feed-events.jsonl")
	if err := os.MkdirAll(filepath.Dir(feed), 0o700); err != nil {
		t.Fatal(err)
	}
	stale := feed + "." + time.Now().UTC().AddDate(0, 0, -7).Format(time.DateOnly)
	if err := os.WriteFile(stale, []byte("expired"), 0o600); err != nil {
		t.Fatal(err)
	}
	cp := registerControlTest(t, options)
	srv := httptest.NewServer(cp.Handler)
	t.Cleanup(srv.Close)
	dial := func(suffix string) *websocket.Conn {
		t.Helper()
		h := localControlHeaders()
		h.Set("Origin", "https://native.example")
		raw, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/events"+suffix, h)
		if res != nil {
			_ = res.Body.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = raw.Close() })
		_ = raw.SetReadDeadline(time.Now().Add(3 * time.Second))
		return raw
	}
	read := func(raw *websocket.Conn) protocol.EventFrame {
		t.Helper()
		var f protocol.EventFrame
		if err := raw.ReadJSON(&f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	raw := dial("?include_deltas=1")
	if frame := read(raw); frame.Type != "hello" {
		t.Fatalf("expected hello, got %+v", frame)
	}
	subscribe := func(kinds ...string) {
		t.Helper()
		if err := raw.WriteJSON(protocol.EventFrame{Type: "subscribe", Kinds: kinds}); err != nil {
			t.Fatal(err)
		}
		if err := raw.WriteJSON(protocol.EventFrame{Type: "ping"}); err != nil {
			t.Fatal(err)
		}
		if got := read(raw); got.Type != "pong" {
			t.Fatalf("expected pong after subscribe, got %+v", got)
		}
	}
	publish := func(id string, kind events.Kind) {
		options.Agent.RuntimeEventBus().Publish(t.Context(), events.Event{ID: id, Kind: kind})
	}
	subscribe(events.KindControlDevicePaired.String(), "agent.approval.")
	publish("first", events.KindControlDevicePaired)
	first := read(raw)
	publish("filtered", events.KindControlSessionDeleted)
	publish("prefix", events.KindAgentApprovalResolved)
	if got := read(raw); got.Event == nil || got.Event.ID != "prefix" {
		t.Fatalf("exact/prefix subscription delivered %+v", got)
	}
	subscribe()
	publish("delta", events.KindAgentLLMDelta)
	publish("session-1", events.KindControlSessionUpdated)
	publish("session-2", events.KindControlSessionUpdated)
	for _, id := range []string{"session-1", "session-2"} {
		if got := read(raw); got.Event == nil || got.Event.ID != id {
			t.Fatalf("empty subscription delivered %+v, want %s", got, id)
		}
	}
	reconnect := dial("?last_seq=" + strconv.FormatUint(first.Seq, 10))
	if read(reconnect).Type != "hello" || read(reconnect).Type != "resync_required" {
		t.Fatal("overwritten sequence did not require resync")
	}
	cp.Close()
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("expired feed was retained: %v", err)
	}
	cp = registerControlTest(t, options)
	res := controlRequest(t, cp, "GET", "/v1/feed", "", localControlHeaders(), 200)
	if !strings.Contains(res.Body.String(), "session-2") {
		t.Fatalf("feed did not survive a broker restart: %s", res.Body)
	}
}

func TestControlChannelBindUsesCurrentConfig(t *testing.T) {
	options := controlOptions(t, testProvider{}, nil)
	cp := registerControlTest(t, options)
	controlRequest(t, cp, "GET", "/v1/config", "", localControlHeaders(), 200)
	controlRequest(t, cp, "PATCH", "/v1/config", `{"gateway":{"log_level":"debug"}}`, editHeaders(t, cp), 200)
	s := &server{options: options, config: configStore{path: options.ConfigPath}}
	if err := s.bindChannel(config.ChannelWeCom, "account", "channel-token"); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(options.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	ch := cfg.Channels.Get(config.ChannelWeCom)
	if ch == nil || !ch.Enabled || cfg.Gateway.LogLevel != "debug" {
		t.Fatalf("binding clobbered the unrelated edit or omitted the channel: %+v", ch)
	}
	decoded, err := ch.GetDecoded()
	if err != nil {
		t.Fatal(err)
	}
	got := decoded.(*config.WeComSettings)
	if got.BotID != "account" || got.Secret.String() != "channel-token" {
		t.Fatal("bound credentials do not match the QR flow")
	}
}

func TestSuppressBootstrapToken(t *testing.T) {
	for _, suppress := range []bool{false, true} {
		t.Run(strconv.FormatBool(suppress), func(t *testing.T) {
			options := controlOptions(t, testProvider{}, nil)
			options.SuppressBootstrapToken = suppress
			registerControlTest(t, options)
			store, err := openDevices(filepath.Join(options.Home, "control-tokens.json"))
			if err != nil {
				t.Fatal(err)
			}
			devices := store.list()
			if suppress && len(devices) != 0 ||
				!suppress && (len(devices) != 1 || devices[0].Name != "Gateway bootstrap") {
				t.Fatalf("unexpected bootstrap devices: %+v", devices)
			}
		})
	}
}

func TestControlCatalogQueryRedirectAndDiagnostics(t *testing.T) {
	final := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("cross-host redirect retained the API key")
		}
		if r.URL.Path != "/models" {
			http.Redirect(w, r, "/models", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"upstream-model"}]}`)
	}))
	defer final.Close()
	const apiKey = "test-model-credential"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("api-version") != "2025-01-01" || r.Header.Get("Authorization") != "Bearer "+apiKey {
			t.Error("upstream request lost its query or authorization")
		}
		switch r.URL.Path {
		case "/v1/models":
			http.Redirect(w, r, final.URL+"/continue", http.StatusFound)
		case "/failure/models":
			http.Error(w, "upstream rejected "+apiKey, http.StatusUnauthorized)
		default:
			t.Errorf("unexpected upstream path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	cp := registerControlTest(t, controlOptions(t, testProvider{}, nil))
	controlRequest(t, cp, "POST", "/v1/models/fetch", "{}", localControlHeaders(), 404)
	ctx := t.Context()
	entries, err := upstreamModels(ctx, "openai", upstream.URL+"/v1?api-version=2025-01-01", apiKey)
	if err != nil || len(entries) != 1 || entries[0].ID != "upstream-model" {
		t.Fatalf("redirected model was missing: %v %v", entries, err)
	}
	_, err = upstreamModels(ctx, "openai", upstream.URL+"/failure?api-version=2025-01-01", apiKey)
	if err == nil || strings.Contains(err.Error(), apiKey) || strings.Contains(err.Error(), "upstream rejected") {
		t.Fatalf("unexpected diagnostic: %v", err)
	}
}

func TestOAuthCallbackUsesForwardedHTTPS(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "test-material")
	if err := os.WriteFile(keyPath, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PICOCLAW_KEY_PASSPHRASE", "only-for-test")
	t.Setenv("PICOCLAW_SSH_KEY_PATH", keyPath)
	cp := registerControlTest(t, controlOptions(t, testProvider{}, nil))
	pid := registryRequest(t, cp, "POST", "providers", map[string]string{"name": "OAuth", "protocol": "openai", "auth_type": "oauth"}, 200).Header().Get("X-PicoClaw-Resource-ID")
	h := editHeaders(t, cp)
	h.Set("X-Forwarded-Proto", "https")
	res := controlRequest(t, cp, "POST", "/v1/oauth/login", `{"provider_id":"`+pid+`","method":"browser"}`, h, 201)
	var flow struct {
		AuthURL string `json:"auth_url"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &flow); err != nil {
		t.Fatal(err)
	}
	authURL, err := url.Parse(flow.AuthURL)
	if err != nil {
		t.Fatal(err)
	}
	if got := authURL.Query().Get("redirect_uri"); got != "https://gateway.test/oauth/callback" {
		t.Fatalf("redirect_uri = %q", got)
	}
}

func TestSessionDetailPicoToolProjection(t *testing.T) {
	options := controlOptions(t, testProvider{}, nil)
	_, readToken := issueReadOnlyDevice(t, options.Home)
	cp := registerControlTest(t, options)
	store := options.Agent.GetRegistry().GetDefaultAgent().Sessions.(*session.JSONLBackend).JSONLStore()
	for _, channel := range []string{"pico", "other"} {
		key := "tool-history-" + channel
		history := []providers.Message{
			{Role: "assistant", Content: "Checking", ModelName: "chat-model", Usage: &providers.UsageInfo{
				ElapsedMS: 12345, PromptTokens: 4321, CompletionTokens: 123, CacheReadTokens: 500,
				ByModel: []providers.ModelUsage{{Model: "private routing"}},
			}, ToolCalls: []providers.ToolCall{
				{
					ID:           "call",
					Function:     &providers.FunctionCall{Name: "read_file", Arguments: `{"path":"docs.md"}`},
					ExtraContent: &providers.ExtraContent{ToolFeedbackExplanation: "private metadata"},
				},
				{ID: "ui", Function: &providers.FunctionCall{Name: "render_a2ui", Arguments: "private UI"}},
			}},
		}
		if err := store.SetHistory(t.Context(), key, history); err != nil {
			t.Fatal(err)
		}
		if err := store.AppendEntry(
			t.Context(),
			key,
			transcript.Entry{
				Message:   providers.Message{Role: "tool", ToolCallID: "call", Content: "hello"},
				ToolState: "failed", TurnID: "turn-input",
			},
		); err != nil {
			t.Fatal(err)
		}
		scope, _ := json.Marshal(session.SessionScope{Channel: channel})
		if err := store.UpsertSessionMeta(t.Context(), key, scope, nil); err != nil {
			t.Fatal(err)
		}
		reader := http.Header{"Authorization": {"Bearer " + readToken}}
		picoChat := channel == "pico"
		for _, tc := range []struct {
			query   string
			headers http.Header
			tools   bool
			usage   bool
		}{
			{"", localControlHeaders(), false, false},
			{"?include_thoughts=1", localControlHeaders(), false, false},
			{"?include_tools=1", reader, false, false},
			{"?include_tools=1", localControlHeaders(), picoChat, false},
			{"?include_usage=1", reader, false, false},
			{"?include_usage=1", localControlHeaders(), false, picoChat},
			{"?include_tools=1&include_usage=1", localControlHeaders(), picoChat, picoChat},
		} {
			res := controlRequest(t, cp, "GET", "/v1/sessions/"+key+tc.query, "", tc.headers, 200)
			var page protocol.SessionDetail
			if err := json.Unmarshal(res.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			if len(page.Messages) < 1 || len(page.Messages) > 2 || strings.Contains(res.Body.String(), "private") {
				t.Fatalf("unexpected history: %s", res.Body)
			}
			a := page.Messages[0]
			var b protocol.Message
			if len(page.Messages) > 1 {
				b = page.Messages[1]
			}
			wantElapsed, wantID := int64(0), ""
			if tc.tools || tc.usage || picoChat && tc.query == "?include_thoughts=1" {
				wantElapsed, wantID = 12345, "turn-input"
			}
			if tc.usage {
				u := a.Usage
				if u == nil || u.Model != "chat-model" || u.InputTokens != 4321 || u.OutputTokens != 123 || u.TotalTokens != 4444 ||
					u.CacheReadTokens != 500 || u.ElapsedMS != 12345 {
					t.Fatalf("missing public usage: %s", res.Body)
				}
			} else if a.Usage != nil || strings.Contains(res.Body.String(), "chat-model") {
				t.Fatalf("unexpected usage: %s", res.Body)
			}
			if tc.tools && b.TurnID != wantID || a.ElapsedMS != wantElapsed || b.ElapsedMS != 0 ||
				strings.Contains(res.Body.String(), "prompt_tokens") {
				t.Fatalf("unexpected activity timing: %s", res.Body)
			}
			if tc.tools {
				if len(a.ToolCalls) != 2 ||
					a.ToolCalls[1].Name != "render_a2ui" || a.ToolCalls[1].Arguments != "{}" ||
					a.ToolCalls[0].ID != protocol.ToolCallID(a.ID, "call", 0) ||
					a.ToolCalls[0].Name != "read_file" ||
					a.ToolCalls[0].Arguments != `{"path":"docs.md"}` ||
					b.ToolCallID != a.ToolCalls[0].ID ||
					b.Content != "hello" ||
					b.State != "failed" {
					t.Fatalf("tool call missing: %s", res.Body)
				}
			} else if len(a.ToolCalls) > 0 || b.ToolCallID != "" || b.State != "" {
				t.Fatalf("unexpected tool metadata: %s", res.Body)
			}
		}
	}
}

func TestNamedPicoInstanceUsesOneSession(t *testing.T) {
	options := controlOptions(t, testProvider{}, func(cfg *config.Config) {
		cfg.Channels["pico"] = &config.Channel{Type: "pico", Enabled: false}
		cfg.Channels["work"] = &config.Channel{Type: "pico", Enabled: true}
	})
	cp := registerControlTest(t, options)
	ctx := t.Context()
	if _, err := options.Agent.ProcessDirectWithChannel(ctx, "plain", "", "work", "pico:main"); err != nil {
		t.Fatal(err)
	}
	msg := pico.ConfiguredSessionMessage(options.Agent.GetConfig(), "main")
	if _, err := options.Agent.PresentSession(ctx, msg, &transcript.Output{Text: "fallback"}); err != nil {
		t.Fatal(err)
	}
	res := controlRequest(t, cp, "GET", "/v1/sessions?pico_chat_id=main", "", localControlHeaders(), 200)
	var list []protocol.SessionSummary
	if err := json.Unmarshal(
		res.Body.Bytes(),
		&list,
	); err != nil || len(list) != 1 || list[0].Channel != "work" ||
		!list[0].IsPico() {
		t.Fatalf("named session lookup: %s", res.Body)
	}
	detail := controlRequest(t, cp, "GET", "/v1/sessions/"+list[0].Key, "", localControlHeaders(), 200)
	if !strings.Contains(detail.Body.String(), "plain") || !strings.Contains(detail.Body.String(), "fallback") {
		t.Fatalf("split conversation: %s", detail.Body)
	}
}

func TestLegacyPicoTokenCannotPerformAdminActions(t *testing.T) {
	options := controlOptions(t, testProvider{}, func(cfg *config.Config) {
		cfg.Channels[config.ChannelPico] = &config.Channel{
			Type: config.ChannelPico, Enabled: true,
			Settings: []byte(`{"token":"legacy-pico-secret"}`),
		}
	})
	cp := registerControlTest(t, options)
	legacyHeaders := http.Header{"Authorization": {"Bearer legacy-pico-secret"}}

	// Legacy token still supports read/chat endpoints.
	controlRequest(t, cp, "GET", "/v1/info", "", legacyHeaders, 200)
	// Legacy token must be denied admin endpoints and session deletion.
	controlRequest(t, cp, "PATCH", "/v1/config", `{}`, legacyHeaders, 401)
	controlRequest(t, cp, "GET", "/v1/auth/devices", "", legacyHeaders, 401)
	controlRequest(t, cp, "DELETE", "/v1/sessions/any-key", "", legacyHeaders, 401)
}
