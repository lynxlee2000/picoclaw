package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestWebRegistryCrossWriter(t *testing.T) {
	resetGatewayTestState(t)
	path := filepath.Join(t.TempDir(), "config.json")
	h := NewHandler(path)
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	call := func(method, route, body, tag string, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/"+route, strings.NewReader(body))
		if tag != "" {
			r.Header.Set("If-Match", tag)
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s: %d expected %d %s", method, route, w.Code, code, w.Body.String())
		}
		return w
	}
	initial := call("GET", "providers", "", "", 200)
	if strings.TrimSpace(initial.Body.String()) != "[]" {
		t.Fatal("expected empty provider list")
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":[{"id":"Org/Model","context_length":65536,"capabilities":{"chat":true}}]}`))
	}))
	defer api.Close()
	account := `{"name":"Test","protocol":"openai","auth_type":"none","api_base":"` + api.URL + `/v1"}`
	call("POST", "providers", account, "", 428)
	res := call("POST", "providers", account, initial.Header().Get("ETag"), 200)
	pid := res.Header().Get("X-PicoClaw-Resource-ID")
	if pid == "" || !strings.Contains(res.Body.String(), "pending_start") {
		t.Fatal("offline write did not indicate pending activation")
	}
	tag := res.Header().Get("ETag")
	a := call("POST", "providers/"+pid+"/models", `{"upstream_id":"Org/Model"}`, tag, 200)
	id := a.Header().Get("X-PicoClaw-Resource-ID")
	if id == "" {
		t.Fatal("missing model ID")
	}
	call("POST", "providers/"+pid+"/models", `{"upstream_id":"Org/Model"}`, a.Header().Get("ETag"), 409)
	call("PATCH", "config", `{"gateway":{"log_level":"info"}}`, tag, 412)
	call("PATCH", "config", `{"gateway":{"log_level":"info"}}`, "", 428)
	latest := call("GET", "config", "", "", 200).Header().Get("ETag")
	native := controlapi.NewManagement(path, func() (string, string, bool) { return "", "", false })
	req := httptest.NewRequest("PATCH", "/v1/models/by-id/"+id, strings.NewReader(`{"enabled":true}`))
	req.Header.Set("If-Match", latest)
	rec := httptest.NewRecorder()
	native.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("native write %d %s", rec.Code, rec.Body)
	}
	call("DELETE", "providers/"+pid, "", latest, 412)
	fresh := call("GET", "models", "", "", 200)
	var items []protocol.ModelView
	if err := json.Unmarshal(fresh.Body.Bytes(), &items); err != nil || len(items) != 1 || !items[0].Enabled || items[0].ID != id {
		t.Fatal("cross-writer projection failed")
	}
	latest = fresh.Header().Get("ETag")
	call("POST", "models/default", `{"model_id":"`+id+`"}`, latest, 409)
	d := call("POST", "providers/"+pid+"/refresh", "{}", latest, 200)
	chosen := call("PUT", "models/default-chain", `{"default_model":"`+id+`","fallback_chain":[]}`, d.Header().Get("ETag"), 200)
	call("PATCH", "models/by-id/"+id, `{"enabled":false}`, chosen.Header().Get("ETag"), 409)
	call("POST", "models/default", `{"model_name":"Org/Model"}`, chosen.Header().Get("ETag"), 400)
	if body := call("GET", "models/eligible?purpose=vision", "", "", 200).Body.String(); strings.TrimSpace(body) != "[]" {
		t.Fatal("chat metadata granted image access")
	}
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte("model_list")) || !bytes.Contains(raw, []byte(id)) {
		t.Fatal("old schema written")
	}
	call("POST", "models/fetch", "{}", "", 404)
	call("DELETE", "models/0", "", "", 404)
	call("POST", "models/test-inline", "{}", "", 404)

	// Local management also retains the provider's model metadata.
	items = nil
	if err := json.Unmarshal(call("GET", "models", "", "", 200).Body.Bytes(), &items); err != nil || len(items) != 1 || items[0].Metadata.Limits.Context != 65536 {
		t.Fatal("offline metadata missing")
	}

}

func TestWebRegistryCannotEscalateDevice(t *testing.T) {
	observed := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observed = r.Header.Get("Authorization")
		http.Error(w, "forbidden", 401)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "config.json")
	for _, online := range []bool{false, true} {
		h := NewHandler(path)
		h.management = controlapi.NewManagement(path, func() (string, string, bool) { return server.URL, "local-owner", online })
		mux := http.NewServeMux()
		h.RegisterRoutes(mux)
		r := httptest.NewRequest("POST", "/api/providers", strings.NewReader("{}"))
		r.Header.Set("Authorization", "Bearer reader")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if online && (w.Code != 401 || observed != "Bearer reader") || !online && w.Code != 403 {
			t.Fatalf("authority changed: %t, %d", online, w.Code)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("unauthorized write")
	}
}

func TestWebAccountOAuthIsolation(t *testing.T) {
	resetGatewayTestState(t)
	home := t.TempDir()
	path := filepath.Join(home, "config.json")
	t.Setenv(config.EnvHome, home)
	t.Setenv("PICOCLAW_KEY_PASSPHRASE", "test-passphrase")
	key := filepath.Join(home, "key")
	if err := os.WriteFile(key, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PICOCLAW_SSH_KEY_PATH", key)
	mux := http.NewServeMux()
	NewHandler(path).RegisterRoutes(mux)
	call := func(route, body string, expected int) string {
		t.Helper()
		get := httptest.NewRecorder()
		mux.ServeHTTP(get, httptest.NewRequest("GET", "/api/providers", nil))
		r := httptest.NewRequest("POST", "/api/"+route, strings.NewReader(body))
		r.Header.Set("If-Match", get.Header().Get("ETag"))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != expected || strings.Contains(w.Body.String(), "fixture-token") {
			t.Fatalf("oauth result %d on %s", w.Code, route)
		}
		return w.Header().Get("X-PicoClaw-Resource-ID")
	}
	makeAccount := func() string {
		return call("providers", `{"name":"OAuth","protocol":"openai","auth_type":"oauth"}`, 200)
	}
	a, b := makeAccount(), makeAccount()
	for _, id := range []string{a, b} {
		call("oauth/login", `{"provider_id":"`+id+`","method":"token","token":"fixture-token-`+id+`"}`, 200)
	}
	call("oauth/logout", `{"provider_id":"`+a+`"}`, 200)
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProviderSecrets[a].OAuth != "" || !strings.HasPrefix(cfg.ProviderSecrets[b].OAuth, "enc://") {
		t.Fatal("logout crossed account boundary")
	}
	if _, err = os.Stat(filepath.Join(home, "auth.json")); !os.IsNotExist(err) {
		t.Fatal("canonical provider store was used")
	}
}

func TestOfflineSettingsEnforceVoiceBoundsBeforeMerge(t *testing.T) {
	resetGatewayTestState(t)
	path := filepath.Join(t.TempDir(), "config.json")
	h := NewHandler(path)
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	for _, v := range []string{"0", "null", "-1", "1.5", "86401", "1", "86400"} {
		get := httptest.NewRecorder()
		mux.ServeHTTP(get, httptest.NewRequest("GET", "/api/config", nil))
		r := httptest.NewRequest("PATCH", "/api/config", strings.NewReader(`{"voice":{"local":{"idle_timeout_seconds":`+v+`}}}`))
		r.Header.Set("If-Match", get.Header().Get("ETag"))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		want := 400
		if v == "1" || v == "86400" {
			want = 200
		}
		if w.Code != want {
			t.Errorf("timeout %s: status %d want %d", v, w.Code, want)
		}
	}
	cfg, err := config.LoadConfig(path)
	if err != nil || cfg.Voice.Local.IdleTimeoutSeconds != 86400 {
		t.Fatal("failed to persist upper bound")
	}
}
