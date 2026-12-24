package auth

import (
	"bytes"

	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sipeed/picoclaw/pkg/config"
)

func captureAuthStdout(t *testing.T, fn func()) string {
	t.Helper()

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stdout = w
	t.Cleanup(func() {
		os.Stdout = oldStdout
	})

	fn()

	require.NoError(t, w.Close())
	os.Stdout = oldStdout

	var buf bytes.Buffer
	_, err = io.Copy(&buf, r)
	require.NoError(t, err)
	require.NoError(t, r.Close())
	return buf.String()
}

func setAuthStatusTestHome(t *testing.T) string {
	t.Helper()

	tmpDir := t.TempDir()
	t.Setenv(config.EnvHome, filepath.Join(tmpDir, ".picoclaw"))
	return tmpDir
}

func TestNewStatusSubcommand(t *testing.T) {
	cmd := newStatusCommand()

	require.NotNil(t, cmd)

	assert.Equal(t, "Show current auth status", cmd.Short)

	assert.False(t, cmd.HasFlags())
}

func TestAuthStatusUsesOnlyRegisteredAccounts(t *testing.T) {
	dir := setAuthStatusTestHome(t)
	t.Setenv(config.EnvConfig, filepath.Join(dir, "config.json"))
	require.NoError(t, os.MkdirAll(config.GetHome(), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(config.GetHome(), "auth.json"), []byte(`{"credentials":{"openai":{"access_token":"legacy-value"}}}`), 0600))
	cfg := config.DefaultConfig()
	cfg.ModelRegistry.Providers = []config.ProviderAccount{
		{ID: "first-ID", Name: "First", Protocol: "openai", AuthType: "oauth", APIBase: "https://api.openai.com/v1"},
		{ID: "second-ID", Name: "Second", Protocol: "openai", AuthType: "oauth", APIBase: "https://api.openai.com/v1"},
	}
	require.NoError(t, config.SaveConfig(filepath.Join(dir, "config.json"), cfg))
	out := captureAuthStdout(t, func() { require.NoError(t, authStatusCmd()) })
	assert.Contains(t, out, "first-ID")
	assert.Contains(t, out, "second-ID")
	assert.Equal(t, 2, strings.Count(out, "not configured"))
	assert.NotContains(t, out, "legacy-value")
}
