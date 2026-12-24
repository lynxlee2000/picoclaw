package api

import (
	"github.com/sipeed/picoclaw/pkg/config"
	"testing"
)

func resetModelProbeHooks(t *testing.T) {
	t.Helper()

	origTCPProbe := probeTCPServiceFunc
	origOllamaProbe := probeOllamaModelFunc
	origOpenAIProbe := probeOpenAICompatibleModelFunc
	origCommandProbe := probeCommandAvailableFunc
	origNow := modelProbeNowFunc
	resetModelProbeCache()
	t.Cleanup(func() {
		probeTCPServiceFunc = origTCPProbe
		probeOllamaModelFunc = origOllamaProbe
		probeOpenAICompatibleModelFunc = origOpenAIProbe
		probeCommandAvailableFunc = origCommandProbe
		modelProbeNowFunc = origNow
		resetModelProbeCache()
	})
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
