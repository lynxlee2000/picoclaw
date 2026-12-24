package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSanitizedSnapshotNilConfig(t *testing.T) {
	var cfg *Config
	snapshot := cfg.SanitizedSnapshot()
	if len(snapshot) != 0 {
		t.Fatalf("SanitizedSnapshot() = %v, want empty map", snapshot)
	}
}

func TestSanitizedSnapshotRedactsSecrets(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Agents.Defaults.ModelName = "test-model"
	cfg.ModelRegistry.Providers = []ProviderAccount{{ID: "p", Name: "test", Protocol: "openai", AuthType: "api_key", APIBase: "https://example.org"}}
	cfg.ModelRegistry.Models = []RegisteredModel{{ID: "test-model", ProviderID: "p", UpstreamID: "openai/gpt-4o-mini", Enabled: true}}
	cfg.ProviderSecrets = map[string]ProviderSecret{"p": {Keys: []string{"file://hidden-key-file"}}}
	cfg.ModelList = SecureModelList{
		{
			ModelName: "test-model",
			Provider:  "openai",
			Model:     "openai/gpt-4o-mini",
			APIKeys:   SimpleSecureStrings("sk-super-secret"),
		},
	}
	cfg.Voice.ElevenLabsAPIKey = "voice-secret"
	cfg.Tools.MCP.Servers = map[string]MCPServerConfig{
		"search": {
			Enabled: true,
			Command: "npx",
			Env: map[string]string{
				"GITHUB_TOKEN": "ghp-secret",
				"MODE":         "fast",
			},
			Headers: map[string]string{
				"Authorization": "Bearer header-secret",
				"X-Trace":       "visible",
			},
		},
		"database": {
			Enabled: true,
			Type:    "http",
			URL:     "postgresql://user:db-password@localhost/db",
		},
	}
	cfg.Tools.Exec.EnvSet = map[string]string{
		"AWS_SECRET_ACCESS_KEY": "exec-secret",
		"PATH":                  "/usr/bin",
	}
	cfg.Plugins.Entries = map[string]PluginEntryConfig{
		"demo": {
			Enabled: true,
			Config: map[string]string{
				"endpoint": "https://example.test/hook?token=plugin-secret",
				"mode":     "fast",
				"api_key":  "plugin-key",
			},
		},
	}

	snapshot := cfg.SanitizedSnapshot()
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatalf("Marshal(snapshot) error: %v", err)
	}
	text := string(encoded)

	for _, secret := range []string{
		"sk-super-secret", "hidden-key-file",
		"voice-secret",
		"ghp-secret",
		"header-secret",
		"exec-secret",
		"plugin-secret",
		"plugin-key",
		"db-password",
	} {
		if strings.Contains(text, secret) {
			t.Fatalf("snapshot leaked %q: %s", secret, text)
		}
	}

	for _, expected := range []string{
		`"model_name":"test-model"`,
		`"upstream_id":"openai/gpt-4o-mini"`,
		`"GITHUB_TOKEN":"[REDACTED]"`,
		`"MODE":"[REDACTED]"`,
		`"X-Trace":"[REDACTED]"`,
		`"mode":"fast"`,
		`"self":{"enabled":false,"write":false}`,
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("snapshot missing %q: %s", expected, text)
		}
	}

	if strings.Contains(text, `"api_keys"`) {
		t.Fatalf("snapshot includes api_keys: %s", text)
	}
}

func TestSanitizedSnapshotPreservesSafeTokenLikeFields(t *testing.T) {
	cfg := DefaultConfig()
	m, w := 2048, 64000
	cfg.ModelRegistry.GlobalParams = ModelParams{MaxTokens: &m, ContextWindow: &w}
	cfg.Agents.Defaults.SummarizeTokenPercent = 75
	field := "max_completion_tokens"
	cfg.ModelRegistry.Providers = []ProviderAccount{{ID: "p", Name: "safe", Protocol: "openai", AuthType: "oauth", APIBase: "https://example.org"}}
	cfg.ModelRegistry.Models = []RegisteredModel{{ID: "m", ProviderID: "p", UpstreamID: "model", Params: ModelParams{MaxTokensField: &field}}}
	snapshot := cfg.SanitizedSnapshot()
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatalf("Marshal(snapshot) error: %v", err)
	}
	text := string(encoded)

	for _, expected := range []string{
		`"max_tokens":2048`,
		`"context_window":64000`,
		`"summarize_token_percent":75`,
		`"auth_type":"oauth"`,
		`"max_tokens_field":"max_completion_tokens"`,
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("snapshot missing safe field %q: %s", expected, text)
		}
	}
}

func TestSanitizedSnapshotDoesNotMutateConfig(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Voice.ElevenLabsAPIKey = "keep-me"
	cfg.ModelList = SecureModelList{
		{
			ModelName: "test-model",
			Provider:  "openai",
			Model:     "openai/gpt-4o-mini",
			APIKeys:   SimpleSecureStrings("sk-keep-me"),
		},
	}

	_ = cfg.SanitizedSnapshot()

	if cfg.Voice.ElevenLabsAPIKey != "keep-me" {
		t.Fatalf("Voice.ElevenLabsAPIKey = %q, want unchanged", cfg.Voice.ElevenLabsAPIKey)
	}
	if got := cfg.ModelList[0].APIKey(); got != "sk-keep-me" {
		t.Fatalf("APIKey() = %q, want unchanged", got)
	}
}
