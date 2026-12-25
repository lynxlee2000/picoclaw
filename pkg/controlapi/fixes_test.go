package controlapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sipeed/picoclaw/pkg/auth"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/gateway"
	"github.com/sipeed/picoclaw/pkg/mcp"
	"github.com/sipeed/picoclaw/pkg/skills"
)

func issueAdminDevice(t *testing.T, home string) (protocol.Device, string) {
	t.Helper()
	store, err := openDevices(filepath.Join(home, "control-tokens.json"))
	require.NoError(t, err)
	device, token, err := store.issue("Admin", "ios")
	require.NoError(t, err)
	return device, token
}

func TestManagementOfflineRoutesAndProxyHeaders(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig()
	require.NoError(t, config.SaveConfig(path, cfg))

	m := NewManagement(path, func() (string, string, bool) { return "", "", false })
	defer m.Close()

	// Offline operations/{id}, tools, tools/catalog, tools/{name}/state, tools/web-search
	req := httptest.NewRequest(http.MethodGet, "/v1/config/operations/missing", nil)
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)

	rec = httptest.NewRecorder()
	m.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/tools", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	rec = httptest.NewRecorder()
	m.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/tools/catalog", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	etag := rec.Header().Get("ETag")
	require.NotEmpty(t, etag)

	putState := httptest.NewRequest(http.MethodPut, "/v1/tools/cron/state", strings.NewReader(`{"enabled":false}`))
	putState.Header.Set("If-Match", etag)
	rec = httptest.NewRecorder()
	m.ServeHTTP(rec, putState)
	require.Equal(t, http.StatusOK, rec.Code)
	etag = rec.Header().Get("ETag")

	rec = httptest.NewRecorder()
	m.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/tools/web-search", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	putWS := httptest.NewRequest(http.MethodPut, "/v1/tools/web-search", strings.NewReader(`{"provider":"sogou","settings":{"sogou":{"enabled":true,"max_results":5}}}`))
	putWS.Header.Set("If-Match", etag)
	rec = httptest.NewRecorder()
	m.ServeHTTP(rec, putWS)
	require.Equal(t, http.StatusOK, rec.Code)

	// Online proxy forwards X-Forwarded-Proto: https and Referrer-Policy response header.
	var seenProto string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenProto = r.Header.Get("X-Forwarded-Proto")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer upstream.Close()

	online := NewManagement(path, func() (string, string, bool) { return upstream.URL, "pid-tok", true })
	defer online.Close()

	loginReq := httptest.NewRequest(http.MethodPost, "/v1/oauth/login", strings.NewReader(`{}`))
	loginReq.Header.Set("X-Forwarded-Proto", "https")
	rec = httptest.NewRecorder()
	online.ServeHTTP(rec, loginReq)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "https", seenProto)
	require.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
}

func TestConfigPutRoundTripAndLocalVsRemoteMCPCredentials(t *testing.T) {
	const secretHeader = "Bearer super-secret"
	const secretEnv = "env-secret-value"
	opts := controlOptions(t, testProvider{}, func(c *config.Config) {
		c.Tools.MCP.Enabled = true
		c.Tools.MCP.Servers = map[string]config.MCPServerConfig{
			"demo": {
				Enabled: true,
				Type:    "http",
				URL:     "https://mcp.example/v1",
				Headers: map[string]string{"Authorization": secretHeader},
			},
			"localcmd": {
				Enabled: true,
				Type:    "stdio",
				Command: "npx",
				Env:     map[string]string{"TOKEN": secretEnv},
				EnvFile: ".env.mcp",
			},
		}
	})
	_, adminToken := issueAdminDevice(t, opts.Home)
	adminHeaders := func(cp *gateway.ControlPlane) http.Header {
		h := http.Header{"Authorization": {"Bearer " + adminToken}}
		get := controlRequest(t, cp, "GET", "/v1/config", "", h, 200)
		h.Set("If-Match", get.Header().Get("ETag"))
		return h
	}
	cp := registerControlTest(t, opts)

	// 1. GET /v1/config -> PUT /v1/config must preserve omitted MCP headers/env/env_file
	//    for BOTH remote admin devices and local operators!
	getRes := controlRequest(t, cp, "GET", "/v1/config", "", http.Header{"Authorization": {"Bearer " + adminToken}}, 200)
	var env protocol.ConfigEnvelope
	require.NoError(t, json.Unmarshal(getRes.Body.Bytes(), &env))
	var putMap map[string]any
	require.NoError(t, json.Unmarshal(env.Config, &putMap))
	for _, k := range []string{"model_registry", "config_revision", "disabled_skills", "model_list", "providers", "provider_secrets"} {
		delete(putMap, k)
	}
	if agents, ok := putMap["agents"].(map[string]any); ok {
		if defs, ok := agents["defaults"].(map[string]any); ok {
			for _, k := range []string{"provider", "model", "max_tokens", "context_window", "temperature", "image_model"} {
				delete(defs, k)
			}
		}
	}
	putPayload, err := json.Marshal(putMap)
	require.NoError(t, err)
	putHeaders := http.Header{
		"Authorization": {"Bearer " + adminToken},
		"If-Match":      {getRes.Header().Get("ETag")},
	}
	controlRequest(t, cp, "PUT", "/v1/config", string(putPayload), putHeaders, 200)

	stored, err := config.LoadConfig(opts.ConfigPath)
	require.NoError(t, err)
	require.Equal(t, secretHeader, stored.Tools.MCP.Servers["demo"].Headers["Authorization"])
	require.Equal(t, secretEnv, stored.Tools.MCP.Servers["localcmd"].Env["TOKEN"])
	require.Equal(t, ".env.mcp", stored.Tools.MCP.Servers["localcmd"].EnvFile)

	// 2. Remote admin device cannot modify MCP credentials directly via PATCH.
	controlRequest(
		t,
		cp,
		"PATCH",
		"/v1/config",
		`{"tools":{"mcp":{"servers":{"remote-new":{"enabled":true,"type":"http","url":"https://other.example/mcp","headers":{"X-Key":"val"}}}}}}`,
		adminHeaders(cp),
		400,
	)

	// 3. Local operator (PIDToken) CAN create & edit MCP servers with headers/env/env_file/inherit_env.
	controlRequest(
		t,
		cp,
		"PATCH",
		"/v1/config",
		`{"tools":{"mcp":{"servers":{"added":{"enabled":true,"type":"stdio","command":"npx","env":{"K":"V"},"env_file":".env","inherit_env":true}}}}}`,
		editHeaders(t, cp),
		200,
	)
	stored, err = config.LoadConfig(opts.ConfigPath)
	require.NoError(t, err)
	require.Equal(t, "V", stored.Tools.MCP.Servers["added"].Env["K"])
	require.Equal(t, ".env", stored.Tools.MCP.Servers["added"].EnvFile)
	require.True(t, stored.Tools.MCP.Servers["added"].InheritEnv)

	// 4. Local operator changing URL while keeping existing headers unchanged still hits 409 mcp_reauthorize.
	controlRequest(
		t,
		cp,
		"PATCH",
		"/v1/config",
		`{"tools":{"mcp":{"servers":{"demo":{"url":"https://moved.example/v2"}}}}}`,
		editHeaders(t, cp),
		409,
	)
	// Replacing headers alongside URL change succeeds for local operator.
	controlRequest(
		t,
		cp,
		"PATCH",
		"/v1/config",
		`{"tools":{"mcp":{"servers":{"demo":{"url":"https://moved.example/v2","headers":{"Authorization":"Bearer rotated"}}}}}}`,
		editHeaders(t, cp),
		200,
	)
	stored, err = config.LoadConfig(opts.ConfigPath)
	require.NoError(t, err)
	require.Equal(t, "https://moved.example/v2", stored.Tools.MCP.Servers["demo"].URL)
	require.Equal(t, "Bearer rotated", stored.Tools.MCP.Servers["demo"].Headers["Authorization"])
}

func TestPatchConfigNormalizesDmScopeAndChannelArrays(t *testing.T) {
	opts := controlOptions(t, testProvider{}, func(c *config.Config) {
		c.Session.DmScope = "per-channel-peer"
		c.Session.Dimensions = []string{"chat", "sender"}
	})
	cp := registerControlTest(t, opts)

	controlRequest(
		t,
		cp,
		"PATCH",
		"/v1/config",
		`{"session":{"dm_scope":"per-peer"},"channel_list":{"telegram":{"allow_from":"123, 456\n123"}}}`,
		editHeaders(t, cp),
		200,
	)

	stored, err := config.LoadConfig(opts.ConfigPath)
	require.NoError(t, err)
	require.Equal(t, "per-peer", stored.Session.DmScope)
	require.Equal(t, []string{"sender"}, stored.Session.Dimensions)
	require.Equal(t, config.FlexibleStringSlice{"123", "456"}, stored.Channels[config.ChannelTelegram].AllowFrom)
}

func TestAuthorizePrefersPIDTokenAndDeviceWhenAuthNotRequired(t *testing.T) {
	opts := controlOptions(t, testProvider{}, func(c *config.Config) {
		c.Gateway.ControlPlane.AuthRequired = false
	})
	dev, devToken := issueAdminDevice(t, opts.Home)
	cp := registerControlTest(t, opts)

	checkMe := func(h http.Header, wantID string) {
		t.Helper()
		res := controlRequest(t, cp, "GET", "/v1/auth/me", "", h, 200)
		var d protocol.Device
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &d))
		require.Equal(t, wantID, d.ID)
	}
	checkMe(nil, "anonymous")
	checkMe(localControlHeaders(), "local-pid")
	checkMe(http.Header{"Authorization": {"Bearer " + devToken}}, dev.ID)
}

func TestOAuthAntigravityProjectIDAndRevokeClearsFlows(t *testing.T) {
	t.Setenv("PICOCLAW_KEY_PASSPHRASE", "test-passphrase")
	keyFile := filepath.Join(t.TempDir(), "key")
	require.NoError(t, os.WriteFile(keyFile, []byte("test-key"), 0o600))
	t.Setenv("PICOCLAW_SSH_KEY_PATH", keyFile)

	opts := controlOptions(t, testProvider{}, func(c *config.Config) {
		c.ModelRegistry.Providers = []config.ProviderAccount{
			{ID: "ag1", Name: "Antigravity", Protocol: "antigravity", AuthType: "oauth", APIBase: "https://cloudcode-pa.googleapis.com", Generation: 1},
		}
	})
	dev, devToken := issueAdminDevice(t, opts.Home)
	cp := registerControlTest(t, opts)

	origExchange := exchangeCodeForTokens
	origProject := fetchAntigravityProjectID
	t.Cleanup(func() {
		exchangeCodeForTokens = origExchange
		fetchAntigravityProjectID = origProject
	})
	exchangeCodeForTokens = func(_ auth.OAuthProviderConfig, _, _, _ string) (*auth.AuthCredential, error) {
		return &auth.AuthCredential{AccessToken: "ag-access", RefreshToken: "ag-refresh", Provider: "google-antigravity"}, nil
	}
	var fetchedToken string
	fetchAntigravityProjectID = func(tok string) (string, error) {
		fetchedToken = tok
		return "proj-12345", nil
	}

	// Start browser login as local-pid and complete via /oauth/callback.
	loginRes := controlRequest(t, cp, "POST", "/v1/oauth/login", `{"provider_id":"ag1","method":"browser"}`, editHeaders(t, cp), 201)
	var flow externalFlowView
	require.NoError(t, json.Unmarshal(loginRes.Body.Bytes(), &flow))
	authURL, err := url.Parse(flow.AuthURL)
	require.NoError(t, err)
	state := authURL.Query().Get("state")
	require.NotEmpty(t, state)

	controlRequest(t, cp, "GET", "/oauth/callback?code=abc&state="+url.QueryEscape(state), "", nil, 200)
	require.Equal(t, "ag-access", fetchedToken)

	stored, err := config.LoadConfig(opts.ConfigPath)
	require.NoError(t, err)
	require.NotEmpty(t, stored.ProviderSecrets["ag1"].OAuth)

	// Start a second flow as paired device, then revoke that device and verify flow is cleaned up.
	devHeaders := http.Header{"Authorization": {"Bearer " + devToken}}
	etag := controlRequest(t, cp, "GET", "/v1/config", "", devHeaders, 200).Header().Get("ETag")
	devHeaders.Set("If-Match", etag)
	loginRes2 := controlRequest(t, cp, "POST", "/v1/oauth/login", `{"provider_id":"ag1","method":"browser"}`, devHeaders, 201)
	var flow2 externalFlowView
	require.NoError(t, json.Unmarshal(loginRes2.Body.Bytes(), &flow2))
	authURL2, err := url.Parse(flow2.AuthURL)
	require.NoError(t, err)
	state2 := authURL2.Query().Get("state")

	controlRequest(t, cp, "DELETE", "/v1/auth/devices/"+dev.ID, "", localControlHeaders(), 204)
	controlRequest(t, cp, "GET", "/oauth/callback?code=xyz&state="+url.QueryEscape(state2), "", nil, 400)
}

func TestReloadRevZeroGuardDeferredOAuthCleanupAndRollbackETag(t *testing.T) {
	t.Run("rev zero does not rollback pending and OAuth cleanup waits for applied", func(t *testing.T) {
		opts := controlOptions(t, testProvider{}, func(c *config.Config) {
			c.Tools.MCP.Servers = map[string]config.MCPServerConfig{
				"demo": {Type: "http", URL: "https://example.com/mcp", OAuth: &config.MCPOAuthConfig{ClientID: "c1"}},
			}
		})
		opts.TrackReload = true
		opts.QueueReload = func() error { return nil }
		cp := registerControlTest(t, opts)

		// Seed a stored OAuth token in opts.Home.
		cfg, err := config.LoadConfig(opts.ConfigPath)
		require.NoError(t, err)
		serverCfg := cfg.Tools.MCP.Servers["demo"]
		seedMCPOAuthToken(t, opts.Home, "demo", serverCfg)
		require.True(t, mcp.HasOAuthSessionInHome(opts.Home, "demo", serverCfg))

		// Remove the OAuth server -> returns 202 applying.
		res := controlRequest(t, cp, "PATCH", "/v1/config", `{"tools":{"mcp":{"servers":{"demo":null}}}}`, editHeaders(t, cp), 202)
		var env protocol.ConfigEnvelope
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &env))
		require.NotNil(t, env.Operation)
		require.Equal(t, "applying", env.Operation.Status)

		// Unrelated rev == 0 failure must NOT roll back c.pending!
		cp.ReloadFinished(0, errors.New("unrelated reload failed"))
		opRes := controlRequest(t, cp, "GET", "/v1/config/operations/"+env.Operation.ID, "", localControlHeaders(), 200)
		var op protocol.ApplyStatus
		require.NoError(t, json.Unmarshal(opRes.Body.Bytes(), &op))
		require.Equal(t, "applying", op.Status)
		// Token must still exist while applying!
		require.True(t, mcp.HasOAuthSessionInHome(opts.Home, "demo", serverCfg))

		// Now simulate reload failure + rollback -> token must NOT be deleted!
		cp.ReloadFinished(env.Version, errors.New("apply failed"))
		cp.ReloadFinished(env.Version+1, nil)
		require.True(t, mcp.HasOAuthSessionInHome(opts.Home, "demo", serverCfg), "rollback must preserve valid OAuth token")

		// Now retry removal and confirm applied -> token IS cleaned up!
		res2 := controlRequest(t, cp, "PATCH", "/v1/config", `{"tools":{"mcp":{"servers":{"demo":null}}}}`, editHeaders(t, cp), 202)
		var env2 protocol.ConfigEnvelope
		require.NoError(t, json.Unmarshal(res2.Body.Bytes(), &env2))
		cp.ReloadFinished(env2.Version, nil)
		require.False(t, mcp.HasOAuthSessionInHome(opts.Home, "demo", serverCfg), "applied removal must clean up orphaned OAuth token")
	})

	t.Run("queueReload failure returns rolled-back ETag header", func(t *testing.T) {
		opts := controlOptions(t, testProvider{}, nil)
		opts.TrackReload = true
		opts.QueueReload = func() error { return context.Canceled }
		cp := registerControlTest(t, opts)

		res := controlRequest(t, cp, "PATCH", "/v1/config", `{"gateway":{"log_level":"debug"}}`, editHeaders(t, cp), 503)
		rolledBackETag := res.Header().Get("ETag")
		require.NotEmpty(t, rolledBackETag)

		currentETag := controlRequest(t, cp, "GET", "/v1/config", "", localControlHeaders(), 200).Header().Get("ETag")
		require.Equal(t, currentETag, rolledBackETag)
	})
}

func seedMCPOAuthToken(t *testing.T, home, name string, serverCfg config.MCPServerConfig) {
	t.Helper()
	// Write a valid session file using the same store path format via LoginOAuth or direct file.
	// Use mcp.LogoutOAuthInHome check via creating a session through a tiny loopback OAuth or matching file.
	// We know the file location matches sha256(json({name, url, oauth})).
	dir := filepath.Join(home, "auth", "mcp")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	identity, err := json.Marshal(struct {
		Name  string                 `json:"name"`
		URL   string                 `json:"url"`
		OAuth *config.MCPOAuthConfig `json:"oauth"`
	}{name, serverCfg.URL, serverCfg.OAuth})
	require.NoError(t, err)
	file := filepath.Join(dir, tokenHash(string(identity))+".json")
	payload := fmt.Sprintf(`{"config":{"Endpoint":{"TokenURL":"https://auth.example/token"}},"token":{"access_token":"tok","expiry":%q},"resource":%q}`,
		time.Now().Add(time.Hour).Format(time.RFC3339), serverCfg.URL)
	require.NoError(t, os.WriteFile(file, []byte(payload), 0o600))
}

func TestSessionOverrideLimitAndReleaseRuntimeBinding(t *testing.T) {
	opts := controlOptions(t, testProvider{}, func(c *config.Config) {
		c.ModelRegistry.Providers = []config.ProviderAccount{
			{ID: "p1", Name: "Test", Protocol: "openai", APIBase: "https://api.example.com/V1/MyOrg", AuthType: "api_key", Generation: 1},
		}
		c.ProviderSecrets = map[string]config.ProviderSecret{"p1": {Keys: []string{"sk-test"}}}
		c.ModelRegistry.Models = []config.RegisteredModel{
			{ID: "m1", ProviderID: "p1", UpstreamID: "gpt-4o", Enabled: true, Upstream: config.PurposeEvidence{"chat": true}},
			{ID: "m2", ProviderID: "p1", UpstreamID: "gpt-4o-mini", Enabled: true, Upstream: config.PurposeEvidence{"chat": true}},
		}
		c.Agents.Defaults.ModelName = "m1"
		require.NoError(t, c.BindRegistry(""))
	})
	cp := registerControlTest(t, opts)

	// 1. Set runtime session model override on a chat session, verify impact reports it,
	//    then release it via POST /v1/models/by-id/m2/release so m2 can be deleted!
	controlRequest(t, cp, "PATCH", protocol.ChatSettingsRoute+"?"+protocol.ChatIDQuery+"=ghost-chat", `{"model_id":"m2"}`, localControlHeaders(), 200)
	impactRes := controlRequest(t, cp, "GET", "/v1/models/by-id/m2/impact", "", localControlHeaders(), 200)
	var impact protocol.ModelImpact
	require.NoError(t, json.Unmarshal(impactRes.Body.Bytes(), &impact))
	require.Len(t, impact.References, 1)
	require.True(t, strings.HasPrefix(impact.References[0].Path, "sessions["))

	refBody, err := json.Marshal(impact.References[0])
	require.NoError(t, err)
	controlRequest(t, cp, "POST", "/v1/models/by-id/m2/release", string(refBody), editHeaders(t, cp), 200)

	impactRes2 := controlRequest(t, cp, "GET", "/v1/models/by-id/m2/impact", "", localControlHeaders(), 200)
	var impact2 protocol.ModelImpact
	require.NoError(t, json.Unmarshal(impactRes2.Body.Bytes(), &impact2))
	require.Empty(t, impact2.References)
	require.NotEmpty(t, impact2.PreviewID)

	// 2. writeAccount APIBase comparison preserves case-sensitive path and normalizes host/slash.
	//    Changing only host case + trailing slash succeeds while m1 is in use:
	controlRequest(t, cp, "PATCH", "/v1/providers/p1", `{"api_base":"https://API.Example.com/V1/MyOrg/"}`, editHeaders(t, cp), 200)
	//    Changing path case is detected as a target change and returns 409 model_in_use:
	controlRequest(t, cp, "PATCH", "/v1/providers/p1", `{"api_base":"https://api.example.com/V1/myorg"}`, editHeaders(t, cp), 409)

	// 3. Thinking-only pre-creation overrides count toward the 64 cap.
	for i := range 64 {
		controlRequest(
			t,
			cp,
			"PATCH",
			protocol.ChatSettingsRoute+"?"+protocol.ChatIDQuery+"=think-"+strconv.Itoa(i),
			`{"thinking_level":"low"}`,
			localControlHeaders(),
			200,
		)
	}
	controlRequest(
		t,
		cp,
		"PATCH",
		protocol.ChatSettingsRoute+"?"+protocol.ChatIDQuery+"=think-overflow",
		`{"thinking_level":"low"}`,
		localControlHeaders(),
		429,
	)
}

func TestPreviewsCapReturns429InsteadOfEvictingValidPreview(t *testing.T) {
	opts := controlOptions(t, testProvider{}, func(c *config.Config) {
		c.ModelRegistry.Providers = []config.ProviderAccount{
			{ID: "p1", Name: "Test", Protocol: "ollama", APIBase: "http://127.0.0.1:11434/v1", AuthType: "none", Generation: 1},
		}
		c.ModelRegistry.Models = []config.RegisteredModel{
			{ID: "m1", ProviderID: "p1", UpstreamID: "llama3", Enabled: true, Upstream: config.PurposeEvidence{"chat": true}},
		}
	})
	cp := registerControlTest(t, opts)

	var firstPreview string
	for i := range 256 {
		res := controlRequest(t, cp, "GET", "/v1/models/by-id/m1/impact", "", localControlHeaders(), 200)
		var imp protocol.ModelImpact
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &imp))
		require.NotEmpty(t, imp.PreviewID)
		if i == 0 {
			firstPreview = imp.PreviewID
		}
	}
	// 257th preview must fail with 429 rather than evicting firstPreview!
	controlRequest(t, cp, "GET", "/v1/models/by-id/m1/impact", "", localControlHeaders(), 429)
	// firstPreview is still valid and deletes m1 cleanly!
	controlRequest(t, cp, "DELETE", "/v1/models/by-id/m1?preview_id="+url.QueryEscape(firstPreview), "", editHeaders(t, cp), 200)
}

func TestDuplicateSkillNamesDisabledCleanupAndImportValidation(t *testing.T) {
	opts := controlOptions(t, testProvider{}, nil)
	workspace := opts.Agent.GetConfig().WorkspacePath()
	wsDir := filepath.Join(workspace, "skills", "dup")
	require.NoError(t, os.MkdirAll(wsDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(wsDir, "SKILL.md"), []byte("---\nname: dup\ndescription: Workspace skill\n---\nWorkspace body.\n"), 0o600))

	// Register a plugin skill with the same display name "dup".
	pluginDir := filepath.Join(t.TempDir(), "dup")
	require.NoError(t, os.MkdirAll(pluginDir, 0o700))
	pluginSkillPath := filepath.Join(pluginDir, "SKILL.md")
	pluginSkillRaw := []byte("---\nname: dup\ndescription: Plugin skill\n---\nPlugin body.\n")
	require.NoError(t, os.WriteFile(pluginSkillPath, pluginSkillRaw, 0o600))
	pluginSkill, err := skills.ParsePluginSkill("demo.plugin", pluginSkillPath, pluginSkillRaw)
	require.NoError(t, err)
	pluginSkill.Info.Name = "dup"
	opts.Agent.GetRegistry().GetDefaultAgent().ContextBuilder.SkillsLoader().SetPluginSkills("demo.plugin", []skills.PluginSkill{pluginSkill})

	cp := registerControlTest(t, opts)

	var items []managedSkill
	res := controlRequest(t, cp, "GET", "/v1/skills", "", localControlHeaders(), 200)
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &items))
	var wsSkill, plugSkill managedSkill
	for _, item := range items {
		if item.Name == "dup" && item.Source == "workspace" {
			wsSkill = item
		}
		if item.Name == "dup" && item.Source != "workspace" {
			plugSkill = item
		}
	}
	require.NotEmpty(t, wsSkill.ID)
	require.NotEmpty(t, plugSkill.ID)

	// Requesting the plugin duplicate-named skill by (id, source, revision) must succeed (not 409!).
	qPlug := "?" + url.Values{"id": {plugSkill.ID}, "source": {plugSkill.Source}, "revision": {plugSkill.Revision}}.Encode()
	controlRequest(t, cp, "GET", "/v1/skills/dup"+qPlug, "", localControlHeaders(), 200)

	// Disable workspace skill, then DELETE it -> DisabledSkills must be cleaned up!
	qWS := "?" + url.Values{"id": {wsSkill.ID}, "source": {wsSkill.Source}, "revision": {wsSkill.Revision}}.Encode()
	controlRequest(t, cp, "PATCH", "/v1/skills/dup/enabled"+qWS, `{"enabled":false}`, editHeaders(t, cp), 200)
	cfg, err := config.LoadConfig(opts.ConfigPath)
	require.NoError(t, err)
	require.Contains(t, cfg.DisabledSkills, wsSkill.ID)

	controlRequest(t, cp, "DELETE", "/v1/skills/dup"+qWS, "", editHeaders(t, cp), 204)
	cfg, err = config.LoadConfig(opts.ConfigPath)
	require.NoError(t, err)
	require.NotContains(t, cfg.DisabledSkills, wsSkill.ID)

	// POST /v1/skills/import without If-Match must fail early with 428 before parsing multipart.
	controlRequest(t, cp, "POST", "/v1/skills/import", "not-even-multipart", localControlHeaders(), 428)

	// POST /v1/skills/import with >1 MiB .md must fail with 400 invalid_skill_markdown.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "huge.md")
	require.NoError(t, err)
	_, err = part.Write(bytes.Repeat([]byte("a"), (1<<20)+10))
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	h := editHeaders(t, cp)
	h.Set("Content-Type", mw.FormDataContentType())
	controlRequest(t, cp, "POST", "/v1/skills/import", body.String(), h, 400)
}

func TestAdvertisedRoutesGuardsZeroPort(t *testing.T) {
	s := &server{
		boundPort: 0,
		options:   gateway.ControlPlaneOptions{BindHosts: []string{"192.168.1.25"}},
	}
	require.Empty(t, s.advertisedRoutes())
}
