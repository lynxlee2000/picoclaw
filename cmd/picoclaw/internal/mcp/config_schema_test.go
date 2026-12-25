package mcp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi"
)

// TestMCPConfigValidationAcceptsFullServerStruct verifies that fully populated
// stdio and HTTP MCPServerConfig entries pass controlapi validation and that
// invalid configurations are rejected.
func TestMCPConfigValidationAcceptsFullServerStruct(t *testing.T) {
	deferred := true
	cfg := &config.Config{}
	cfg.Tools.MCP.Enabled = true
	cfg.Tools.MCP.MaxInlineTextChars = 4096
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"stdio-full": {
			Enabled:            true,
			Deferred:           &deferred,
			Command:            "npx",
			Args:               []string{"-y", "@example/server"},
			Env:                map[string]string{"TOKEN": "value"},
			EnvFile:            "server.env",
			InheritEnv:         true,
			Type:               "stdio",
			Lazy:               true,
			IdleTimeoutSeconds: 60,
		},
		"http-full": {
			Enabled:            true,
			Deferred:           &deferred,
			Type:               "streamable-http",
			URL:                "https://example.org/mcp",
			Headers:            map[string]string{"X-Trace": "1"},
			Lazy:               true,
			IdleTimeoutSeconds: 60,
			OAuth: &config.MCPOAuthConfig{
				ClientID:     "client",
				Issuer:       "https://example.org",
				Scopes:       []string{"read"},
				CallbackPort: 8123,
			},
		},
	}

	if err := controlapi.ValidateMCPReauthorize(&config.Config{}, cfg); err != nil {
		t.Fatalf("fully populated MCPServerConfig must pass validation: %v", err)
	}
	if cfg.Tools.MCP.Servers["http-full"].Type != "http" {
		t.Fatalf("streamable-http type = %q, want http", cfg.Tools.MCP.Servers["http-full"].Type)
	}

	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	const badType = `{"tools":{"mcp":{"enabled":true,"servers":{"x":{"enabled":true,"command":"npx","type":"websocket"}}}}}`
	if err := os.WriteFile(path, []byte(badType), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateEditedConfig(); err == nil {
		t.Fatal("validation must reject invalid type value")
	}
}
