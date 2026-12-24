package providers

import (
	"testing"

	"github.com/sipeed/picoclaw/pkg/auth"
	"github.com/sipeed/picoclaw/pkg/config"
	anthropicmessages "github.com/sipeed/picoclaw/pkg/providers/anthropic_messages"
	cliprovider "github.com/sipeed/picoclaw/pkg/providers/cli"
	"github.com/sipeed/picoclaw/pkg/providers/openai_compat"
)

func TestCreateProviderReturnsHTTPProviderForOpenRouter(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.ModelName = "test-openrouter"
	modelCfg := &config.ModelConfig{
		ModelName: "test-openrouter",
		Model:     "openrouter/auto",
		APIBase:   "https://openrouter.ai/api/v1",
	}
	modelCfg.SetAPIKey("sk-or-test")
	cfg.ModelList = []*config.ModelConfig{modelCfg}

	provider, _, err := CreateProvider(cfg)
	if err != nil {
		t.Fatalf("CreateProvider() error = %v", err)
	}

	if _, ok := provider.(*openai_compat.Provider); !ok {
		t.Fatalf("provider type = %T, want *openai_compat.Provider", provider)
	}
}

func TestResolveModelConfigRequiresStableID(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Provider = "openrouter"
	cfg.ModelList = []*config.ModelConfig{
		{ModelName: "m_A", Provider: "openrouter", Model: "vendor/target", APIBase: "https://a.example/v1"},
		{ModelName: "m_B", Provider: "openrouter", Model: "vendor/target", APIBase: "https://b.example/v1"},
	}
	cfg.ModelList[0].SetAPIKey("a")
	cfg.ModelList[1].SetAPIKey("b")
	for _, id := range []string{"", "m_a", "target", "vendor/target", "openrouter/vendor/target", "openrouter/new"} {
		cfg.Agents.Defaults.ModelName = id
		if m, err := ResolveModelConfig(cfg, id); m != nil || err == nil {
			t.Errorf("resolved unregistered ID %q", id)
		}
		if p, _, err := CreateProvider(cfg); p != nil || err == nil {
			t.Errorf("created a provider for unregistered ID %q", id)
		}
	}
	for _, m := range cfg.ModelList {
		got, err := ResolveModelConfig(cfg, m.ModelName)
		if err != nil || got == m || got.APIKey() != m.APIKey() || got.APIBase != m.APIBase || got.Model != m.Model {
			t.Fatalf("wrong account for %q", m.ModelName)
		}
	}
}

func TestResolveModelConfigSetsDefaultProviderOnBareEntry(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Provider = "openrouter"
	cfg.ModelList = []*config.ModelConfig{{
		ModelName: "bare",
		Model:     "gpt-4o",
		APIKeys:   config.SimpleSecureStrings("sk-or-test"),
	}}

	resolved, err := ResolveModelConfig(cfg, "bare")
	if err != nil {
		t.Fatalf("ResolveModelConfig() error = %v", err)
	}
	if resolved.Provider != "openrouter" || resolved.Model != "gpt-4o" {
		t.Fatalf("resolved provider/model = %q/%q, want openrouter/gpt-4o", resolved.Provider, resolved.Model)
	}
}

func TestCreateProviderReturnsCodexCliProviderForCodexCode(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.ModelName = "test-codex"
	cfg.ModelList = []*config.ModelConfig{
		{
			ModelName: "test-codex",
			Model:     "codex-cli/codex-model",
			Workspace: "/tmp/workspace",
		},
	}

	provider, _, err := CreateProvider(cfg)
	if err != nil {
		t.Fatalf("CreateProvider() error = %v", err)
	}

	if _, ok := provider.(*cliprovider.CodexCliProvider); !ok {
		t.Fatalf("provider type = %T, want *cliprovider.CodexCliProvider", provider)
	}
}

func TestCreateProviderReturnsClaudeCliProviderForClaudeCli(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.ModelName = "test-claude-cli"
	cfg.ModelList = []*config.ModelConfig{
		{
			ModelName: "test-claude-cli",
			Model:     "claude-cli/claude-sonnet",
			Workspace: "/tmp/workspace",
		},
	}

	provider, _, err := CreateProvider(cfg)
	if err != nil {
		t.Fatalf("CreateProvider() error = %v", err)
	}

	if _, ok := provider.(*cliprovider.ClaudeCliProvider); !ok {
		t.Fatalf("provider type = %T, want *cliprovider.ClaudeCliProvider", provider)
	}
}

func TestCreateProviderReturnsClaudeProviderForAnthropicOAuth(t *testing.T) {
	originalGetCredential := getCredential
	t.Cleanup(func() { getCredential = originalGetCredential })

	getCredential = func(provider string) (*auth.AuthCredential, error) {
		if provider != "anthropic" {
			t.Fatalf("provider = %q, want anthropic", provider)
		}
		return &auth.AuthCredential{
			AccessToken: "anthropic-token",
		}, nil
	}

	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.ModelName = "test-claude-oauth"
	cfg.ModelList = []*config.ModelConfig{
		{
			ModelName:  "test-claude-oauth",
			Model:      "anthropic/claude-sonnet-4.6",
			AuthMethod: "oauth",
		},
	}

	provider, _, err := CreateProvider(cfg)
	if err != nil {
		t.Fatalf("CreateProvider() error = %v", err)
	}

	if _, ok := provider.(*anthropicmessages.Provider); !ok {
		t.Fatalf("provider type = %T, want *anthropicmessages.Provider", provider)
	}
	// TODO: Test custom APIBase when createClaudeAuthProvider supports it
}

func TestCreateProviderReturnsCodexProviderForOpenAIOAuth(t *testing.T) {
	// TODO: This test requires openai protocol to support auth_method: "oauth"
	// which is not yet implemented in the new factory_provider.go
	t.Skip("OpenAI OAuth via model_list not yet implemented")
}
