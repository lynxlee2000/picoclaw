package controlapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/config"
)

func TestToolsCatalogToggleAndWebSearchAPI(t *testing.T) {
	const braveSecret = "brave-super-secret-key"
	opts := controlOptions(t, testProvider{}, func(c *config.Config) {
		c.Tools.Spawn.Enabled = false
		c.Tools.Subagent.Enabled = false
		c.Tools.Self.Enabled = true
		c.Tools.Self.Write = false
		c.Tools.Web.Provider = "brave"
		c.Tools.Web.Brave.Enabled = true
		c.Tools.Web.Brave.SetAPIKey(braveSecret)
	})
	_, readToken := issueReadOnlyDevice(t, opts.Home)
	cp := registerControlTest(t, opts)
	readHeaders := http.Header{"Authorization": {"Bearer " + readToken}}

	// Read-only device can inspect catalog and web search config without leaking secrets.
	catRes := controlRequest(t, cp, "GET", "/v1/tools/catalog", "", readHeaders, 200)
	if catRes.Header().Get("ETag") == "" {
		t.Fatal("missing ETag on /v1/tools/catalog")
	}
	if strings.Contains(catRes.Body.String(), braveSecret) {
		t.Fatal("catalog leaked web search secret")
	}
	var catalog toolCatalogResponse
	if err := json.Unmarshal(catRes.Body.Bytes(), &catalog); err != nil {
		t.Fatal(err)
	}
	byName := make(map[string]toolCatalogItem, len(catalog.Tools))
	for _, item := range catalog.Tools {
		byName[item.Name] = item
	}
	if len(byName) < 25 || byName["read_file"].Category != "filesystem" || byName["spawn"].Status != "disabled" {
		t.Fatalf("unexpected catalog projection: count=%d spawn=%+v", len(byName), byName["spawn"])
	}
	if len(byName["read_file"].Parameters) == 0 {
		t.Fatal("expected registered read_file tool parameters in catalog")
	}
	if !byName["short_grep"].ReadOnly {
		t.Fatal("short_grep should be read-only")
	}

	// Enabling spawn must automatically enable its subagent dependency.
	controlRequest(t, cp, "PUT", "/v1/tools/spawn/state", `{"enabled":true}`, editHeaders(t, cp), 200)
	// Toggling memory updates agents.defaults.memory.enabled.
	controlRequest(t, cp, "PUT", "/v1/tools/memory/state", `{"enabled":false}`, editHeaders(t, cp), 200)
	// Updating self write permission works and rejects non-self write.
	controlRequest(t, cp, "PUT", "/v1/tools/self/state", `{"enabled":true,"write":true}`, editHeaders(t, cp), 200)
	controlRequest(t, cp, "PUT", "/v1/tools/exec/state", `{"enabled":true,"write":true}`, editHeaders(t, cp), 400)
	controlRequest(t, cp, "PUT", "/v1/tools/short_grep/state", `{"enabled":true}`, editHeaders(t, cp), 400)

	cfg, err := config.LoadConfig(opts.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Tools.Spawn.Enabled || !cfg.Tools.Subagent.Enabled {
		t.Fatalf("spawn/subagent should both be enabled: spawn=%v subagent=%v", cfg.Tools.Spawn.Enabled, cfg.Tools.Subagent.Enabled)
	}
	if cfg.Agents.Defaults.Memory.Enabled {
		t.Fatal("memory should be disabled")
	}
	if !cfg.Tools.Self.Enabled || !cfg.Tools.Self.Write {
		t.Fatalf("self write should be enabled: %+v", cfg.Tools.Self)
	}

	// Web search GET redacts keys and reports APIKeySet.
	wsRes := controlRequest(t, cp, "GET", "/v1/tools/web-search", "", readHeaders, 200)
	if strings.Contains(wsRes.Body.String(), braveSecret) {
		t.Fatal("web-search GET leaked secret")
	}
	var ws webSearchConfigResponse
	if err := json.Unmarshal(wsRes.Body.Bytes(), &ws); err != nil {
		t.Fatal(err)
	}
	if ws.Provider != "brave" || !ws.Settings["brave"].APIKeySet {
		t.Fatalf("unexpected web search view: %+v", ws)
	}

	// PUT without api_key preserves existing brave key; PUT with new api_key updates it.
	controlRequest(t, cp, "PUT", "/v1/tools/web-search", `{"provider":"multi","multi_concurrency":3,"prefer_native":true,"proxy":"http://127.0.0.1:7890","settings":{"brave":{"enabled":true,"max_results":8}}}`, editHeaders(t, cp), 200)
	cfg, err = config.LoadConfig(opts.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Tools.Web.Provider != "multi" || cfg.Tools.Web.MultiConcurrency != 3 || !cfg.Tools.Web.PreferNative || cfg.Tools.Web.Proxy != "http://127.0.0.1:7890" {
		t.Fatalf("web search general fields not saved: %+v", cfg.Tools.Web)
	}
	if cfg.Tools.Web.Brave.APIKey() != braveSecret || cfg.Tools.Web.Brave.MaxResults != 8 {
		t.Fatalf("omitted brave key should be preserved, got max=%d keySet=%v", cfg.Tools.Web.Brave.MaxResults, cfg.Tools.Web.Brave.APIKey() != "")
	}

	controlRequest(t, cp, "PUT", "/v1/tools/web-search", `{"provider":"brave","multi_concurrency":2,"prefer_native":false,"proxy":"","settings":{"brave":{"enabled":true,"max_results":6,"api_key":"brave-rotated-key"}}}`, editHeaders(t, cp), 200)
	cfg, err = config.LoadConfig(opts.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Tools.Web.Brave.APIKey() != "brave-rotated-key" {
		t.Fatal("brave api key was not updated")
	}

	// Command pattern tester must block catastrophic commands like rm -rf /
	// and allow benign commands like ls -la.
	var blockedResp struct {
		Active     bool `json:"active"`
		Assessment struct {
			Reject bool   `json:"Reject"`
			Denied bool   `json:"Denied"`
			Reason string `json:"Reason"`
		} `json:"assessment"`
	}
	resBlocked := controlRequest(t, cp, "POST", "/v1/config/test-command-patterns", `{"command":"rm -rf /"}`, localControlHeaders(), 200)
	if err := json.Unmarshal(resBlocked.Body.Bytes(), &blockedResp); err != nil {
		t.Fatal(err)
	}
	if !blockedResp.Active || (!blockedResp.Assessment.Reject && !blockedResp.Assessment.Denied) || blockedResp.Assessment.Reason == "" {
		t.Fatalf("expected rm -rf / to be blocked with a reason, got %+v", blockedResp)
	}

	var allowedResp struct {
		Active     bool `json:"active"`
		Assessment struct {
			Unknown bool `json:"Unknown"`
			Reject  bool `json:"Reject"`
			Denied  bool `json:"Denied"`
		} `json:"assessment"`
	}
	resAllowed := controlRequest(t, cp, "POST", "/v1/config/test-command-patterns", `{"command":"ls -la"}`, localControlHeaders(), 200)
	if err := json.Unmarshal(resAllowed.Body.Bytes(), &allowedResp); err != nil {
		t.Fatal(err)
	}
	if allowedResp.Assessment.Reject || allowedResp.Assessment.Denied {
		t.Fatalf("expected ls -la not to be blocked, got %+v", allowedResp)
	}
}
