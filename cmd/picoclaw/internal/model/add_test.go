package model

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sipeed/picoclaw/pkg/config"
)

func TestPickModel_ByIndex(t *testing.T) {
	entries := []modelEntry{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	out := &bytes.Buffer{}
	got, err := pickModel(strings.NewReader("2\n"), out, entries)
	require.NoError(t, err)
	assert.Equal(t, "b", got)
	assert.Contains(t, out.String(), "3 model(s) available")
}

func TestPickModel_ByID(t *testing.T) {
	entries := []modelEntry{{ID: "alpha"}, {ID: "beta"}}
	out := &bytes.Buffer{}
	got, err := pickModel(strings.NewReader("beta\n"), out, entries)
	require.NoError(t, err)
	assert.Equal(t, "beta", got)
}

func TestPickModel_RetriesOnInvalid(t *testing.T) {
	entries := []modelEntry{{ID: "x"}}
	out := &bytes.Buffer{}
	got, err := pickModel(strings.NewReader("\n9\nnot-a-model\nx\n"), out, entries)
	require.NoError(t, err)
	assert.Equal(t, "x", got)
	rendered := out.String()
	assert.Contains(t, rendered, "Out of range")
	assert.Contains(t, rendered, "Not a valid number")
}

func TestRunAdd_WithExplicitModel_NoNetwork(t *testing.T) {
	initTest(t)

	out := &bytes.Buffer{}
	err := runAdd(addOptions{
		apiBase: "https://invalid.invalid/v1",
		apiKey:  "k",
		modelID: "explicit-model",
		alias:   "myalias",
		stdout:  out,
	})
	require.NoError(t, err)
	assert.Contains(t, out.String(), "Added disabled model")
	cfg, err := config.LoadConfig(configPath)
	require.NoError(t, err)
	assert.Empty(t, cfg.Agents.Defaults.GetModelName())
	assert.Empty(t, cfg.ModelList)
	require.Len(t, cfg.ModelRegistry.Models, 1)
	added := cfg.ModelRegistry.Models[0]
	assert.Equal(t, "explicit-model", added.UpstreamID)
	assert.Equal(t, "myalias", added.Name)
	assert.False(t, added.Enabled)
	assert.Equal(t, "https://invalid.invalid/v1", cfg.ModelRegistry.Provider(added.ProviderID).APIBase)
	require.Len(t, cfg.RegistryKeys(added.ProviderID), 1)
	assert.Equal(t, "k", cfg.RegistryKeys(added.ProviderID)[0].String())
}

func TestRunAdd_FetchAndPick(t *testing.T) {
	initTest(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer my-key", r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"},{"id":"m2","input_modalities":["text"]}]}`))
	}))
	defer srv.Close()

	out := &bytes.Buffer{}
	err := runAdd(addOptions{
		apiBase: srv.URL,
		apiKey:  "my-key",
		alias:   defaultAliasName,
		stdin:   strings.NewReader("2\n"),
		stdout:  out,
	})
	require.NoError(t, err)

	cfg, err := config.LoadConfig(configPath)
	require.NoError(t, err)
	assert.Empty(t, cfg.Agents.Defaults.GetModelName())
	require.Len(t, cfg.ModelRegistry.Models, 2)
	selected := cfg.ModelRegistry.Models[1]
	assert.Equal(t, "m2", selected.UpstreamID)
	assert.Contains(t, out.String(), "Selected model ID "+selected.ID)
	vision, known := selected.Evidence()[config.PurposeVision]
	assert.True(t, known)
	assert.False(t, vision)
	assert.False(t, selected.Enabled)
	assert.False(t, cfg.ModelRegistry.Models[0].Enabled)
}

func TestRunAdd_NeverUpsertsByDisplayName(t *testing.T) {
	initTest(t)

	first := &bytes.Buffer{}
	require.NoError(t, runAdd(addOptions{
		apiBase: "https://a.example/v1",
		apiKey:  "k1",
		modelID: "m1",
		alias:   "shared",
		stdout:  first,
	}))

	second := &bytes.Buffer{}
	require.NoError(t, runAdd(addOptions{
		apiBase: "https://b.example/v1",
		apiKey:  "k2",
		modelID: "m2",
		alias:   "shared",
		stdout:  second,
	}))

	cfg, err := config.LoadConfig(configPath)
	require.NoError(t, err)
	require.Len(t, cfg.ModelRegistry.Models, 2)
	a, b := cfg.ModelRegistry.Models[0], cfg.ModelRegistry.Models[1]
	assert.NotEqual(t, a.ID, b.ID)
	assert.NotEqual(t, a.ProviderID, b.ProviderID)
	assert.Equal(t, "m1", a.UpstreamID)
	assert.Equal(t, "m2", b.UpstreamID)
	assert.Equal(t, "k1", cfg.RegistryKeys(a.ProviderID)[0].String())
	assert.Equal(t, "k2", cfg.RegistryKeys(b.ProviderID)[0].String())
}

func TestCLIKeylessRefreshAndAccountKeyEdit(t *testing.T) {
	initTest(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/models", r.URL.Path)
		assert.Empty(t, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`[{"id":"Vendor/Same","capabilities":{"chat":true}}]`))
	}))
	defer srv.Close()
	out := new(bytes.Buffer)
	err := runAdd(addOptions{apiBase: srv.URL + "/v1/", noAuth: true, stdin: strings.NewReader("1\n"), stdout: out})
	require.NoError(t, err)
	cfg, err := config.LoadConfig(configPath)
	require.NoError(t, err)
	require.Len(t, cfg.ModelRegistry.Models, 1)
	selected := cfg.ModelRegistry.Models[0]
	assert.False(t, selected.Enabled)
	command := func(args ...string) error {
		cmd := NewModelCommand()
		cmd.SetArgs(args)
		cmd.SetOut(out)
		return cmd.Execute()
	}
	require.NoError(t, command("refresh", selected.ProviderID))
	require.NoError(t, command("provider", "Other", "openai"))
	cfg, err = config.LoadConfig(configPath)
	require.NoError(t, err)
	require.Len(t, cfg.ModelRegistry.Models, 1)
	assert.Equal(t, selected.ID, cfg.ModelRegistry.Models[0].ID)
	id := cfg.ModelRegistry.Providers[1].ID
	t.Setenv("PICOCLAW_MODEL_API_KEY", "private-test-value")
	require.NoError(t, command("keys", id))
	cfg, err = config.LoadConfig(configPath)
	require.NoError(t, err)
	assert.Empty(t, cfg.RegistryKeys(selected.ProviderID))
	assert.Len(t, cfg.RegistryKeys(id), 1)
	assert.NotContains(t, out.String(), "private-test-value")
	require.NoError(t, command("keys", id, "--clear"))
	cfg, err = config.LoadConfig(configPath)
	require.NoError(t, err)
	assert.Empty(t, cfg.RegistryKeys(id))
}
