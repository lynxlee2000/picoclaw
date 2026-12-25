// PicoClaw - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 PicoClaw contributors

package config

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestLoadConfig_V2DirectLoad verifies that V2 configs load directly without
// running any migration.
func TestLoadConfig_V2DirectLoad(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	v2Config := `{
		"version": 2,
		"model_list": [
			{
				"model_name": "gpt-4",
				"model": "openai/gpt-4",
				"enabled": true
			},
			{
				"model_name": "claude",
				"model": "anthropic/claude"
			}
		],
		"gateway": {"host": "127.0.0.1", "port": 18790}
	}`

	if err := os.WriteFile(configPath, []byte(v2Config), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	if cfg.Version != 3 {
		t.Errorf("Version = %d, want 3", cfg.Version)
	}

	if len(cfg.ModelList) != 0 || len(cfg.ModelRegistry.Models) != 0 || cfg.Agents.Defaults.ModelName != "" {
		t.Fatal("old model data must not be imported")
	}
	// V2→V3 migration creates a backup
	entries, _ := os.ReadDir(tmpDir)
	foundBackup := false
	for _, e := range entries {
		if matched, _ := filepath.Match("config.json.*.bak", e.Name()); matched {
			foundBackup = true
		}
	}
	if !foundBackup {
		t.Error("V2→V3 migration should create backup")
	}

	githubRegistry, ok := cfg.Tools.Skills.Registries.Get("github")
	if !ok {
		t.Fatal("expected default github skills registry to survive V0 migration")
	}
	if !githubRegistry.Enabled {
		t.Error("github skills registry should remain enabled after V0 migration")
	}
	if githubRegistry.BaseURL != "https://github.com" {
		t.Errorf("github registry base_url = %q, want %q", githubRegistry.BaseURL, "https://github.com")
	}
}

func TestLoadConfig_V2MigrationDoesNotPersistEnvOverrides(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")
	v2Config := `{
		"version": 2,
		"gateway": {"host": "127.0.0.1", "port": 18790},
		"channels": {
			"telegram": {
				"enabled": true,
				"token": "v2-file-token"
			}
		}
	}`
	if err := os.WriteFile(configPath, []byte(v2Config), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	t.Setenv(EnvGatewayHost, "::1")
	t.Setenv("PICOCLAW_CHANNELS_TELEGRAM_TOKEN", "env-override-token")

	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Gateway.Host != "::1" {
		t.Fatalf("in-memory Gateway.Host = %q, want %q", cfg.Gateway.Host, "::1")
	}
	var tg *TelegramSettings
	if ch := cfg.Channels.Get("telegram"); ch != nil {
		if decoded, err := ch.GetDecoded(); err == nil && decoded != nil {
			tg = decoded.(*TelegramSettings)
		}
	}
	if tg == nil || tg.Token.String() != "env-override-token" {
		t.Fatalf("in-memory telegram token = %v, want env-override-token", tg)
	}

	rawJSON, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile(config.json): %v", err)
	}
	rawSec, err := os.ReadFile(securityPath(configPath))
	if err != nil {
		t.Fatalf("ReadFile(.security.yml): %v", err)
	}
	if strings.Contains(string(rawJSON), "::1") || strings.Contains(string(rawJSON), "env-override-token") || strings.Contains(string(rawJSON), "v2-file-token") {
		t.Fatalf("persisted config.json leaked env override or secret: %s", string(rawJSON))
	}
	if !strings.Contains(string(rawJSON), "127.0.0.1") {
		t.Fatalf("persisted config.json lost original gateway.host: %s", string(rawJSON))
	}
	if strings.Contains(string(rawSec), "env-override-token") || !strings.Contains(string(rawSec), "v2-file-token") {
		t.Fatalf("persisted .security.yml has wrong token: %s", string(rawSec))
	}
}

func TestParseControlConfigResolvesRelativeFileReferencesConcurrently(t *testing.T) {
	makeDir := func(secret string) (string, []byte, []byte) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "brave.key"), []byte(secret+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfgPath := filepath.Join(dir, "config.json")
		data := []byte(`{"version":3,"gateway":{"host":"127.0.0.1","port":18790},"tools":{"web":{"brave":{"enabled":true}}}}`)
		sec := []byte("web:\n  brave:\n    api_keys:\n      - file://brave.key\n")
		if err := os.WriteFile(cfgPath, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(securityPath(cfgPath), sec, 0o600); err != nil {
			t.Fatal(err)
		}
		return cfgPath, data, sec
	}

	pathA, dataA, _ := makeDir("secret-from-dir-A")
	pathB, dataB, secB := makeDir("secret-from-dir-B")

	// Point global resolver somewhere unrelated to ensure ParseControlConfig* resolves relative to path.
	updateResolver(t.TempDir())

	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := range 16 {
		wg.Go(func() {
			if i%2 == 0 {
				cfg, err := ParseControlConfig(dataA, pathA)
				if err != nil {
					errs <- err
					return
				}
				if got := cfg.Tools.Web.Brave.APIKey(); got != "secret-from-dir-A" {
					t.Errorf("ParseControlConfig(A) key = %q, want secret-from-dir-A", got)
				}
			} else {
				cfg, err := ParseControlConfigSnapshot(pathB, dataB, secB)
				if err != nil {
					errs <- err
					return
				}
				if got := cfg.Tools.Web.Brave.APIKey(); got != "secret-from-dir-B" {
					t.Errorf("ParseControlConfigSnapshot(B) key = %q, want secret-from-dir-B", got)
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}
