package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
)

func registryForRouting(t *testing.T) *config.Config {
	t.Helper()
	c := config.DefaultConfig()
	c.Agents.Defaults.Workspace = t.TempDir()
	c.Agents.Defaults.ModelName = "a"
	c.ModelRegistry.Providers = []config.ProviderAccount{
		{ID: "p", Name: "Local", Protocol: "ollama", APIBase: "http://127.0.0.1:11434/v1", AuthType: "none"},
	}
	for _, id := range []string{"a", "b", "c", "d"} {
		c.ModelRegistry.Models = append(c.ModelRegistry.Models, config.RegisteredModel{
			ID: id, ProviderID: "p", UpstreamID: "vendor/" + id, Enabled: true,
			Upstream: config.PurposeEvidence{config.PurposeChat: true, config.PurposeVision: id == "b" || id == "d"},
		})
	}
	c.ModelRegistry.Models[0].Fallbacks = []string{"c"}
	c.ModelRegistry.Models[2].Fallbacks = []string{"d"}
	if err := c.BindRegistry(""); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRegisteredCandidateOrdering(t *testing.T) {
	cfg := registryForRouting(t)
	tests := []struct {
		purpose, id         string
		fallbacks, expected []string
	}{
		{"chat", "a", []string{"b", "c"}, []string{"a", "b", "c", "d"}},
		{"chat", "a", nil, []string{"a", "c", "d"}},
		{"chat", "vendor/a", []string{"b"}, nil},
		{"vision", "b", []string{"a", "c", "d"}, []string{"b", "d"}},
		{"vision", "a", []string{"d"}, nil},
	}
	for _, tc := range tests {
		var ids []string
		for _, candidate := range resolveCandidatesForPurpose(cfg, "", tc.id, tc.fallbacks, tc.purpose) {
			ids = append(ids, candidate.DisplayName)
		}
		if !slices.Equal(ids, tc.expected) {
			t.Errorf("%s %s: got %v, want %v", tc.purpose, tc.id, ids, tc.expected)
		}
	}
}

func TestP1TextOnlyVisionAgent(t *testing.T) {
	cfg := registryForRouting(t)
	cfg.Agents.Defaults.Auxiliary.Vision = "a"
	cfg.Agents.Defaults.ImageModelFallbacks = []string{"b"}
	cfg.ModelRegistry.Models[0].Discovered = map[string]config.ModelMetadata{"models.dev": {Modalities: config.Modalities{Input: []string{"image"}}}}
	if err := cfg.BindRegistry(""); err != nil {
		t.Fatal(err)
	}
	base := &failingVisionProvider{}
	active := NewAgentInstance(nil, &cfg.Agents.Defaults, cfg, base)
	defer active.Close()
	if len(active.ImageCandidates) != 0 {
		t.Fatal("invalid primary selected a vision fallback")
	}
	exec := &turnExecution{
		activeCandidates: active.Candidates, activeProvider: base,
		callMessages: []providers.Message{{Role: "user", Media: []string{"data:image/png;base64,AA=="}}},
	}
	p := &Pipeline{Cfg: cfg}
	state := &turnState{agent: active}
	err := p.routeMediaTurn(state, exec)
	if err == nil || !strings.Contains(err.Error(), "auxiliary.vision") || base.calls != 0 {
		t.Fatalf("expected a repairable error before dispatch, err=%v calls=%d", err, base.calls)
	}
}

func TestRegisteredFailoverUsesWinningAccountAndParameters(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	var mu sync.Mutex
	type sent struct {
		slot  string
		temp  float64
		limit int
	}
	var requests []sent
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string   `json:"model"`
			Temp  *float64 `json:"temperature"`
			Limit int      `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Temp == nil || body.Model != "Vendor/Case" {
			t.Error("missing sampling or lost exact upstream path")
			w.WriteHeader(400)
			return
		}
		slot := map[string]string{"Bearer test-first": "A1", "Bearer test-second": "A2", "Bearer test-backup": "B"}[r.Header.Get("Authorization")]
		mu.Lock()
		requests = append(requests, sent{slot, *body.Temp, body.Limit})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if slot != "B" {
			w.WriteHeader(401)
			io.WriteString(w, `{"error":{"message":"invalid api key"}}`)
			return
		}
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"backup-ok"},"finish_reason":"stop"}]}`)
	}))
	defer endpoint.Close()
	c := config.DefaultConfig()
	c.Agents.Defaults.ModelName = "a"
	c.Agents.Defaults.ContextManager = "legacy"
	c.Agents.Defaults.Workspace = filepath.Join(home, "workspace")
	c.Agents.Defaults.ModelFallbacks = []string{"b"}
	for _, id := range []string{"a", "b"} {
		c.ModelRegistry.Providers = append(c.ModelRegistry.Providers, config.ProviderAccount{ID: "p_" + id, Name: "same", Protocol: "openai", APIBase: endpoint.URL, AuthType: "api_key"})
		c.ModelRegistry.Models = append(c.ModelRegistry.Models, config.RegisteredModel{ID: id, ProviderID: "p_" + id, Enabled: true, UpstreamID: "Vendor/Case", Upstream: config.PurposeEvidence{"chat": true}})
	}
	for _, name := range []string{"first", "second", "backup"} {
		if err := os.WriteFile(filepath.Join(home, name), []byte("test-"+name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	c.ProviderSecrets = map[string]config.ProviderSecret{
		"p_a": {Keys: []string{"file://first", "file://second"}},
		"p_b": {Keys: []string{"file://backup"}},
	}
	global, zero := .65, 0.0
	normal, override := 256, 128
	c.ModelRegistry.GlobalParams = config.ModelParams{Temperature: &global, MaxTokens: &normal}
	c.ModelRegistry.Models[0].Params = config.ModelParams{Temperature: &zero, MaxTokens: &override}
	path := filepath.Join(home, "config.json")
	if err := config.SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	c, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := providers.CreateProvider(c)
	if err != nil {
		t.Fatal(err)
	}
	al := NewAgentLoop(c, bus.NewMessageBus(), p)
	defer al.Close()
	got, err := al.ProcessDirect(t.Context(), "hello", "account-test")
	if err != nil || got != "backup-ok" {
		t.Fatalf("fallback reply %q, error %v", got, err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []sent{{"A1", 0, override}, {"A2", 0, override}, {"B", global, normal}}
	if !slices.Equal(requests, want) {
		t.Fatalf("observed %+v, want %+v", requests, want)
	}
}
