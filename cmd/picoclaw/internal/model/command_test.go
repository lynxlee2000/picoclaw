package model

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sipeed/picoclaw/pkg/config"
)

var configPath = ""

func initTest(t *testing.T) {
	tmpDir := t.TempDir()
	configPath = filepath.Join(tmpDir, "config.json")
	t.Setenv("PICOCLAW_CONFIG", configPath)
	t.Setenv(config.EnvHome, tmpDir)
	t.Setenv("PICOCLAW_KEY_PASSPHRASE", "fixture")
	key := filepath.Join(tmpDir, "fixture.key")
	require.NoError(t, os.WriteFile(key, []byte("test-only material"), 0600))
	t.Setenv("PICOCLAW_SSH_KEY_PATH", key)
}

// captureStdout captures stdout during the execution of fn and returns the captured output
func captureStdout(fn func()) string {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	fn()

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	return buf.String()
}

func TestNewModelCommand(t *testing.T) {
	cmd := NewModelCommand()

	require.NotNil(t, cmd)

	assert.Equal(t, "model [model-id]", cmd.Use)
	assert.Equal(t, "Show or change the default model", cmd.Short)

	assert.Len(t, cmd.Aliases, 0)

	assert.False(t, cmd.HasFlags())

	assert.Nil(t, cmd.Run)
	assert.NotNil(t, cmd.RunE)

	assert.Nil(t, cmd.PersistentPreRunE)
	assert.Nil(t, cmd.PersistentPreRun)
	assert.Nil(t, cmd.PersistentPostRun)
}

func cliFixture(t *testing.T) *config.Config {
	initTest(t)
	c := config.DefaultConfig()
	c.ModelRegistry.Providers = []config.ProviderAccount{{ID: "provider", Name: "My account", Protocol: "ollama", AuthType: "none", APIBase: "http://127.0.0.1:11434/v1"}}
	for _, id := range []string{"old-model", "new-model", "disabled"} {
		c.ModelRegistry.Models = append(c.ModelRegistry.Models, config.RegisteredModel{ID: id, ProviderID: "provider", UpstreamID: "Org/" + id, Name: "Shared label", Enabled: id != "disabled", Upstream: config.PurposeEvidence{"chat": true}})
	}
	c.Agents.Defaults.ModelName = "old-model"
	require.NoError(t, config.SaveConfig(configPath, c))
	require.NoError(t, c.BindRegistry(configPath))
	return c
}

func TestShowAndListRegisteredModels(t *testing.T) {
	empty := captureStdout(func() { showCurrentModel(config.DefaultConfig()) })
	assert.Contains(t, empty, "No default model")
	assert.Contains(t, empty, "No models configured")
	cfg := cliFixture(t)
	text := captureStdout(func() { showCurrentModel(cfg) })
	assert.Contains(t, text, "Current default model: old-model")
	assert.Contains(t, text, "> - old-model (My account / Org/old-model, chat)")
	assert.Contains(t, text, "  - new-model (My account / Org/new-model, chat)")
	assert.Contains(t, text, "disabled")
}

func TestSetDefaultModelRejectedSelections(t *testing.T) {
	c := cliFixture(t)
	for _, id := range []string{"disabled", "local-model", "missing", "Shared label", "Org/new-model"} {
		assert.Error(t, setDefaultModel(configPath, c, id))
	}
	c.ModelRegistry.Providers[0].AuthType = "api_key"
	require.NoError(t, config.SaveConfig(configPath, c))
	assert.Error(t, setDefaultModel(configPath, c, "new-model"))
	invalid := filepath.Join(configPath, "file")
	assert.Error(t, setDefaultModel(invalid, c, "new-model"))
}

func TestFormatModelName(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{"empty string", "", "(none)"},
		{"simple model", "gpt-4", "gpt-4"},
		{"model with version", "claude-sonnet-4.6", "claude-sonnet-4.6"},
		{"model with spaces", "my model", "my model"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := formatModelName(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestModelCommandExecution(t *testing.T) {
	cliFixture(t)
	run := func(args ...string) error {
		cmd := NewModelCommand()
		cmd.SetArgs(args)
		return cmd.Execute()
	}
	text := captureStdout(func() { require.NoError(t, run()) })
	assert.Contains(t, text, "Current default model: old-model")
	require.NoError(t, run("new-model"))
	c, err := config.LoadConfig(configPath)
	require.NoError(t, err)
	assert.Equal(t, "new-model", c.Agents.Defaults.ModelName)
	assert.Error(t, run("disable", "new-model"))
	require.NoError(t, run("clear"))
	require.NoError(t, run("disable", "new-model"))
	require.NoError(t, run("enable", "disabled"))
	c, err = config.LoadConfig(configPath)
	require.NoError(t, err)
	assert.Empty(t, c.Agents.Defaults.ModelName)
	assert.True(t, c.ModelRegistry.Model("disabled").Enabled)
	assert.False(t, c.ModelRegistry.Model("new-model").Enabled)
	assert.Error(t, run("first", "second"))
}

func TestModelInfo(t *testing.T) {
	c := cliFixture(t)
	c.ModelRegistry.Models[0].Discovered = map[string]config.ModelMetadata{"example": {Limits: config.TokenLimits{Context: 64000, Output: 2048}}}
	require.NoError(t, config.SaveConfig(configPath, c))
	cmd := NewModelCommand()
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetArgs([]string{"info", "old-model"})
	require.NoError(t, cmd.Execute())
	assert.Contains(t, output.String(), `"context": 64000`)
	assert.Contains(t, output.String(), `"output": 2048`)
}
