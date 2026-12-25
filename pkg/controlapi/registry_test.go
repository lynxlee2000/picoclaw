package controlapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/gateway"
	"github.com/sipeed/picoclaw/pkg/modelregistry"
	"github.com/sipeed/picoclaw/pkg/providers"
)

func editHeaders(t *testing.T, cp *gateway.ControlPlane) http.Header {
	t.Helper()
	h := localControlHeaders()
	h.Set("If-Match", controlRequest(t, cp, "GET", "/v1/config", "", h, 200).Header().Get("ETag"))
	return h
}
func registryRequest(t *testing.T, cp *gateway.ControlPlane, method, path string, input any, status int) *httptest.ResponseRecorder {
	t.Helper()
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return controlRequest(t, cp, method, "/v1/"+path, string(data), editHeaders(t, cp), status)
}

func TestRegistryLifecycle(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"data":[{"id":"Vision/Alpha","capabilities":{"chat":true}}]}`)
	}))
	defer api.Close()
	opts := controlOptions(t, testProvider{}, nil)
	cp := registerControlTest(t, opts)
	req := func(method, path string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		return registryRequest(t, cp, method, path, body, status)
	}
	id := func(w *httptest.ResponseRecorder) string {
		v := w.Header().Get("X-PicoClaw-Resource-ID")
		if v == "" {
			t.Fatal("missing resource id")
		}
		return v
	}
	input := map[string]any{"name": "Local", "protocol": "openai", "api_base": api.URL + "/v1", "auth_type": "none"}
	stale := editHeaders(t, cp)
	pid := id(req("POST", "providers", input, 200))
	controlRequest(t, cp, "POST", "/v1/providers", `{"name":"x"}`, stale, 412)
	other := id(req("POST", "providers", input, 200))
	model := map[string]any{"upstream_id": " Vision/Alpha "}
	a := id(req("POST", "providers/"+pid+"/models", model, 200))
	b := id(req("POST", "providers/"+other+"/models", model, 200))
	if a == b {
		t.Fatal("merged equal names across accounts")
	}
	req("POST", "providers/"+pid+"/models", model, 409)
	req("POST", "providers/"+pid+"/models", map[string]any{"upstream_id": "vision/alpha"}, 200)
	uri := "models/by-id/" + a
	req("PUT", "models/default-chain", map[string]any{"default_model": a, "fallback_chain": []string{}}, 409)
	req("PATCH", uri, map[string]any{"enabled": true}, 200)
	req("POST", "models/default", map[string]string{"model_id": a}, 409)
	req("POST", "providers/"+pid+"/refresh", nil, 200)
	req("PATCH", "models/params", map[string]any{"temperature": 0.7, "max_tokens": 512, "context_window": 1024}, 200)
	req("PATCH", uri, map[string]any{"params": map[string]any{"temperature": 0}}, 200)
	cfg, err := config.LoadConfig(opts.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.ModelList) != 1 || cfg.ModelList[0].Model != "Vision/Alpha" || *cfg.ModelList[0].Temperature != 0 || cfg.Agents.Defaults.ModelName != "" {
		t.Fatalf("incorrect projection: %+v", cfg.ModelList)
	}
	req("PATCH", uri, map[string]any{"params": map[string]any{"temperature": nil}}, 200)
	req("PATCH", "models/params", map[string]int{"max_tokens": 2048}, 400)
	req("POST", "models/default", map[string]string{"model_id": a}, 200)
	req("PATCH", "providers/"+pid, map[string]string{"protocol": "openai-responses"}, 200)
	cfg, err = config.LoadConfig(opts.ConfigPath)
	if err != nil || len(cfg.ModelList) != 1 || cfg.ModelList[0].Provider != "openai-responses" || cfg.Agents.Defaults.ModelName != a {
		t.Fatalf("format switch did not persist the default model: %v", err)
	}
	req("PATCH", uri, map[string]any{"enabled": false}, 409)
	refs := req("GET", "providers/"+pid+"/impact", nil, 200)
	if !strings.Contains(refs.Body.String(), "agents.defaults.model_name") {
		t.Fatal(refs.Body.String())
	}
	req("DELETE", "providers/"+pid, nil, 409)
	req("PUT", "models/default-chain", map[string]any{"default_model": "", "fallback_chain": []string{}}, 200)
	req("DELETE", "providers/"+pid, nil, 409)
	var impact protocol.ModelImpact
	if err = json.Unmarshal(req("GET", "providers/"+pid+"/impact", nil, 200).Body.Bytes(), &impact); err != nil || impact.Count != 2 || impact.PreviewID == "" {
		t.Fatalf("impact %+v %v", impact, err)
	}
	req("DELETE", "providers/"+other+"?preview_id="+impact.PreviewID, nil, 409)
	req("DELETE", "providers/"+pid+"?preview_id="+impact.PreviewID, nil, 200)
	cfg, err = config.LoadConfig(opts.ConfigPath)
	if err != nil || len(cfg.ModelRegistry.Providers) != 1 || cfg.ModelRegistry.Model(b) == nil || len(cfg.ModelList) > 0 {
		t.Fatalf("unexpected delete: %v", err)
	}
	req("PATCH", "config", map[string]any{"model_registry": map[string]any{}}, 400)
	req("PATCH", "config", map[string]any{"model_list": []any{}}, 400)
}

func TestP1TextOnlyVisionRegistry(t *testing.T) {
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			calls.Add(1)
			http.Error(w, "unexpected model call", 400)
			return
		}
		io.WriteString(w, `{"data":[{"id":"X","input_modalities":["text"],"output_modalities":["text","image"]},{"id":"X"},{"id":"Vision","input_modalities":["text","image"]}]}`)
	}))
	defer api.Close()
	opts := controlOptions(t, testProvider{}, nil)
	cp := registerControlTest(t, opts)
	request := func(method, path string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		return registryRequest(t, cp, method, path, body, status)
	}
	pid := request("POST", "providers", map[string]string{"name": "Test", "protocol": "openai", "api_base": api.URL + "/v1", "auth_type": "none"}, 200).Header().Get("X-PicoClaw-Resource-ID")
	request("POST", "providers/"+pid+"/refresh", nil, 200)
	var models []protocol.ModelView
	if err := json.Unmarshal(request("GET", "models", nil, 200).Body.Bytes(), &models); err != nil || len(models) != 2 || models[0].Enabled {
		t.Fatal("bad catalog")
	}
	set := func(id string) map[string]any {
		return map[string]any{"agents": map[string]any{"defaults": map[string]any{"auxiliary": map[string]string{"vision": id}}}}
	}
	for i, m := range models {
		path := "models/by-id/" + m.ID
		status := 409
		if i == 1 {
			status = 200
		}
		request("PATCH", "config", set(m.ID), 409)
		request("PATCH", path, map[string]bool{"enabled": true}, 200)
		request("PATCH", "config", set(m.ID), status)
	}
	request("POST", "providers/"+pid+"/refresh", nil, 200)
	usable := request("GET", "models/eligible?purpose=vision", nil, 200).Body.String()
	if strings.Contains(usable, models[0].ID) || !strings.Contains(usable, models[1].ID) {
		t.Fatalf("invalid candidate list %s", usable)
	}
	cfg, err := config.LoadConfig(opts.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if providers.Eligible(cfg, models[0].ID, "vision") || calls.Load() != 0 {
		t.Fatal("denied model sent upstream")
	}
}

func TestRegistryCredentialsAndRollback(t *testing.T) {
	t.Setenv("PICOCLAW_KEY_PASSPHRASE", "")
	keyPath := filepath.Join(t.TempDir(), "test-key")
	if err := os.WriteFile(keyPath, []byte("test-only-material"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PICOCLAW_SSH_KEY_PATH", keyPath)
	opts := controlOptions(t, testProvider{}, nil)
	var fail bool
	opts.TriggerReload = func() error {
		if fail {
			return errors.New("failed")
		}
		return nil
	}
	cp := registerControlTest(t, opts)
	in := map[string]any{"name": "Private", "protocol": "openai", "api_keys": []string{"private-test-key"}}
	plain := registryRequest(t, cp, "POST", "providers", in, 200)
	snapshot, err := config.ReadConfigSnapshot(opts.ConfigPath)
	if err != nil || strings.Contains(plain.Body.String()+string(snapshot.Data), "private-test-key") || !strings.Contains(string(snapshot.Security), "private-test-key") {
		t.Fatal("literal credential must be confined to the security file")
	}
	id := plain.Header().Get("X-PicoClaw-Resource-ID")
	t.Setenv("PICOCLAW_KEY_PASSPHRASE", "local-test-passphrase")
	res := registryRequest(t, cp, "PATCH", "providers/"+id, map[string]any{
		"key_action": "replace", "api_keys": in["api_keys"],
	}, 200)
	view := registryRequest(t, cp, "GET", "providers/"+id, nil, 200)
	if strings.Contains(view.Body.String(), "private-test-key") || !strings.Contains(view.Body.String(), "••••••••-key") {
		t.Fatal("expected only a masked key preview")
	}
	route := "/v1/providers/" + id + "/keys/0/reveal"
	controlRequest(t, cp, "POST", route, "", nil, 401)
	controlRequest(t, cp, "POST", route, "", localControlHeaders(), 428)
	stale := localControlHeaders()
	stale.Set("If-Match", "stale")
	controlRequest(t, cp, "POST", route, "", stale, 412)
	revealed := controlRequest(t, cp, "POST", route, "", editHeaders(t, cp), 200)
	if revealed.Header().Get("Cache-Control") != "no-store" || !strings.Contains(revealed.Body.String(), "private-test-key") {
		t.Fatal("single-key reveal failed")
	}
	controlRequest(t, cp, "POST", "/v1/providers/"+id+"/keys/1/reveal", "", editHeaders(t, cp), 404)
	before, err := config.ReadConfigSnapshot(opts.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Body.String()+string(before.Data)+string(before.Security), "private-test-key") || !strings.Contains(string(before.Security), id) || !strings.Contains(string(before.Security), "enc://") {
		t.Fatal("secret not protected by account")
	}
	info, err := os.Stat(filepath.Join(opts.Home, config.SecurityConfigFile))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe security file")
	}
	fail = true
	registryRequest(t, cp, "PATCH", "providers/"+id, map[string]any{"key_action": "replace", "api_keys": []string{"rotated-key"}}, 409)
	after, err := config.ReadConfigSnapshot(opts.ConfigPath)
	if err != nil || string(before.Security) != string(after.Security) || config.SnapshotVersion(after.Data) <= config.SnapshotVersion(before.Data) {
		t.Fatal("rollback did not restore protected binding at a new revision")
	}
}

func TestRegistryAsyncApplyAndRestore(t *testing.T) {
	opts := controlOptions(t, testProvider{}, nil)
	opts.TrackReload = true
	cp := registerControlTest(t, opts)
	result := registryRequest(t, cp, "POST", "providers", map[string]string{"name": "Account", "protocol": "openai"}, 202)
	var envelope protocol.ConfigEnvelope
	if err := json.Unmarshal(result.Body.Bytes(), &envelope); err != nil || envelope.Operation == nil {
		t.Fatal("missing operation")
	}
	check := func(state string) {
		t.Helper()
		res := controlRequest(t, cp, "GET", "/v1/config/operations/"+envelope.Operation.ID, "", localControlHeaders(), 200)
		if !strings.Contains(res.Body.String(), fmt.Sprintf(`"status":"%s"`, state)) {
			t.Fatal(res.Body.String())
		}
	}
	check("applying")
	cp.ReloadFinished(envelope.Version, errors.New("runtime apply failed"))
	check("restoring")
	cp.ReloadFinished(envelope.Version+1, nil)
	check("rolled_back")
	got, err := config.LoadConfig(opts.ConfigPath)
	if err != nil || len(got.ModelRegistry.Providers) != 0 {
		t.Fatalf("account was not rolled back %v", err)
	}
}

func TestRegistryForbidsRetiredFieldsWithoutWriting(t *testing.T) {
	opts := controlOptions(t, testProvider{}, nil)
	cp := registerControlTest(t, opts)
	pid := registryRequest(t, cp, "POST", "providers", map[string]string{"protocol": "ollama", "name": "local", "auth_type": "none"}, 200).Header().Get("X-PicoClaw-Resource-ID")
	before := editHeaders(t, cp).Get("If-Match")
	for _, test := range []struct{ method, path, body string }{
		{"POST", "/v1/providers", `{"name":"test","protocol":"openai","provider_id":"choose-my-own"}`},
		{"POST", "/v1/providers/" + pid + "/models", `{"upstream_id":"x","model_index":1}`},
		{"POST", "/v1/providers/" + pid + "/models", `{"upstream_id":"x","discovered_evidence":{"fake":{"vision":true}}}`},
		{"PATCH", "/v1/providers/" + pid, `{"api_key":"obsolete"}`},
		{"POST", "/v1/models/default", `{"model_id":"x","fallback_chain":[]}`},
		{"PATCH", "/v1/config", `{"agents":{"defaults":{"provider":"openai"}}}`},
		{"PATCH", "/v1/config", `{"agents":{"defaults":{"max_tokens":42}}}`},
		{"PATCH", "/v1/config", `{"provider_secrets":{}}`},
	} {
		controlRequest(t, cp, test.method, test.path, test.body, editHeaders(t, cp), 400)
	}
	if got := editHeaders(t, cp).Get("If-Match"); got != before {
		t.Fatal("invalid write advanced revision")
	}
}

func TestLateCatalogRefreshCannotUndoNewerResult(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			io.WriteString(w, `{"data":[{"id":"old","capabilities":{"vision":true}}]}`)
		} else {
			io.WriteString(w, `{"data":[{"id":"new","input_modalities":["text"]}]}`)
		}
	}))
	defer upstream.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	opts := controlOptions(t, testProvider{}, nil)
	cp := registerControlTest(t, opts)
	pid := registryRequest(t, cp, "POST", "providers", map[string]string{"protocol": "openai", "name": "local", "api_base": upstream.URL, "auth_type": "none"}, 200).Header().Get("X-PicoClaw-Resource-ID")
	path := "/v1/providers/" + pid + "/refresh"
	req := httptest.NewRequestWithContext(t.Context(), "POST", "http://gateway.test"+path, nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header = editHeaders(t, cp)
	done := make(chan int, 1)
	go func() {
		rec := httptest.NewRecorder()
		cp.Handler.ServeHTTP(rec, req)
		done <- rec.Code
	}()
	select {
	case <-started:
	case status := <-done:
		t.Fatalf("first refresh returned %d before fetching", status)
	case <-time.After(3 * time.Second):
		t.Fatal("refresh never started")
	}
	controlRequest(t, cp, "POST", path, "", req.Header, 200)
	close(release)
	select {
	case status := <-done:
		if status != 412 {
			t.Fatalf("late refresh status %d, want 412", status)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("late refresh did not finish")
	}
	c, err := config.LoadConfig(opts.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, m := range c.ModelRegistry.Models {
		if m.ProviderID == pid {
			ids = append(ids, m.UpstreamID)
		}
	}
	if len(ids) != 1 || ids[0] != "new" {
		t.Fatal("stale catalog was saved")
	}
}

func TestRegistryTokenWithoutEncryption(t *testing.T) {
	t.Setenv("PICOCLAW_KEY_PASSPHRASE", "")
	opts := controlOptions(t, testProvider{}, nil)
	cp := registerControlTest(t, opts)
	account := registryRequest(t, cp, "POST", "providers", map[string]string{
		"name": "Local", "protocol": "anthropic", "auth_type": "oauth",
	}, 200)
	id := account.Header().Get("X-PicoClaw-Resource-ID")
	res := registryRequest(t, cp, "POST", "oauth/login", map[string]string{
		"provider_id": id, "method": "token", "token": "test-only-token",
	}, 200)
	cfg, err := config.LoadConfig(opts.ConfigPath)
	if err != nil || !strings.Contains(cfg.ProviderSecrets[id].OAuth, "test-only-token") || strings.Contains(res.Body.String(), "test-only-token") {
		t.Fatal("token should persist privately without encryption")
	}
}

type testCapabilitySource struct{ offline bool }

func (*testCapabilitySource) Name() string { return "test-source" }
func (s *testCapabilitySource) Catalog(context.Context) (modelregistry.Catalog, error) {
	if s.offline {
		return nil, errors.New("offline")
	}
	return modelregistry.Catalog{"vendor/model": {Kind: "chat", Modalities: config.Modalities{Input: []string{"text", "image"}}}}, nil
}
func TestCapabilityDiscoveryLifecycle(t *testing.T) {
	opts := controlOptions(t, testProvider{}, nil)
	source := new(testCapabilitySource)
	cp, err := registerWithDiscovery(t.Context(), opts, modelregistry.Discovery{source})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cp.Close)
	request := func(method, path string, body any, status int) string {
		t.Helper()
		return registryRequest(t, cp, method, path, body, status).Header().Get("X-PicoClaw-Resource-ID")
	}
	pid := request("POST", "providers", map[string]string{"name": "local", "protocol": "ollama", "auth_type": "none"}, 200)
	mid := request("POST", "providers/"+pid+"/models", map[string]string{"upstream_id": "vendor/model"}, 200)
	path := "models/by-id/" + mid
	request("PATCH", path, map[string]bool{"enabled": true}, 200)
	request("POST", "models/default", map[string]string{"model_id": mid}, 200)
	request("POST", path+"/discover", nil, 200)
	source.offline = true
	request("POST", path+"/discover", nil, 502)
	cfg, err := config.LoadConfig(opts.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	m := cfg.ModelRegistry.Model(mid)
	if m == nil || !m.Enabled || !m.Discovered["test-source"].Evidence()["vision"] || cfg.Agents.Defaults.ModelName != mid {
		t.Fatal("lost discovery or selection")
	}
}

func TestDeepSeekChatFormatRoundTrip(t *testing.T) {
	opts := controlOptions(t, testProvider{}, nil)
	cp := registerControlTest(t, opts)
	result := registryRequest(t, cp, "POST", "providers", map[string]any{"name": "custom", "protocol": "deepseek", "api_keys": []string{"test-key"}}, 200)
	id := result.Header().Get("X-PicoClaw-Resource-ID")
	for _, format := range []string{"anthropic-messages", "openai-responses", "gemini", "openai"} {
		registryRequest(t, cp, "PATCH", "providers/"+id, map[string]string{"chat_format": format}, 200)
		var view protocol.AccountView
		if err := json.Unmarshal(registryRequest(t, cp, "GET", "providers/"+id, nil, 200).Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		if view.Protocol != "deepseek" || view.ChatFormat != format || view.APIBase != "https://api.deepseek.com/v1" || !view.Configured || !view.CanFetch {
			t.Fatalf("failed to preserve account for %s", format)
		}
	}
	registryRequest(t, cp, "PATCH", "providers/"+id, map[string]string{"chat_format": "codex-cli"}, 400)
}
