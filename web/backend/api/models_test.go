package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sipeed/picoclaw/pkg/config"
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
	cfg.ModelRegistry.Models = []config.RegisteredModel{{ID: "custom-default", ProviderID: "test-account", UpstreamID: "test-chat", Enabled: true, Upstream: config.PurposeEvidence{"chat": true}}}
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

func openAIModelConfig(alias string) *config.ModelConfig {
	return &config.ModelConfig{ModelName: alias, Provider: "openai", Model: "gpt-4o", APIKeys: config.SimpleSecureStrings("fixture"), Enabled: true}
}

func launcherModelFixture(t *testing.T, ids ...string) *config.Config {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.ModelRegistry.Providers = []config.ProviderAccount{{ID: "test-provider", Name: "test", Protocol: "ollama", AuthType: "none", APIBase: "http://127.0.0.1:11434/v1"}}
	for _, id := range ids {
		cfg.ModelRegistry.Models = append(cfg.ModelRegistry.Models, config.RegisteredModel{
			ID: id, Name: id, UpstreamID: "org/" + id, ProviderID: "test-provider", Enabled: true, Upstream: config.PurposeEvidence{"chat": true},
		})
	}
	if err := cfg.BindRegistry(""); err != nil {
		t.Fatal(err)
	}
	return cfg
}
