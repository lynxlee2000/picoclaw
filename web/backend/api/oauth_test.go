package api

import (
	"github.com/sipeed/picoclaw/pkg/config"
	"os"
	"path/filepath"
	"testing"
)

func setupOAuthTestEnv(t *testing.T) (string, func()) {
	t.Helper()

	tmp := t.TempDir()
	oldHome := os.Getenv("HOME")
	oldPicoHome := os.Getenv("PICOCLAW_HOME")

	if err := os.Setenv("HOME", tmp); err != nil {
		t.Fatalf("set HOME: %v", err)
	}
	if err := os.Setenv("PICOCLAW_HOME", filepath.Join(tmp, ".picoclaw")); err != nil {
		t.Fatalf("set PICOCLAW_HOME: %v", err)
	}

	cfg := config.DefaultConfig()
	cfg.ModelRegistry.Providers = []config.ProviderAccount{{ID: "test-account", Name: "test", Protocol: "ollama", APIBase: "http://127.0.0.1:11434/v1", AuthType: "none"}}
	cfg.ModelRegistry.Models = []config.RegisteredModel{{ID: "custom-default", ProviderID: "test-account", UpstreamID: "test-chat", Enabled: true, Gateway: config.PurposeEvidence{"chat": true}}}
	cfg.Agents.Defaults.ModelName = "custom-default"

	configPath := filepath.Join(tmp, "config.json")
	if err := config.SaveConfig(configPath, cfg); err != nil {
		t.Fatalf("SaveConfig error: %v", err)
	}

	cleanup := func() {
		_ = os.Setenv("HOME", oldHome)
		if oldPicoHome == "" {
			_ = os.Unsetenv("PICOCLAW_HOME")
		} else {
			_ = os.Setenv("PICOCLAW_HOME", oldPicoHome)
		}
	}
	return configPath, cleanup
}
