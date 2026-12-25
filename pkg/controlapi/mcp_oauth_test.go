package controlapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/mcp"
	"github.com/stretchr/testify/require"
)

func TestMCPOAuthControl(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	srv := sdk.NewServer(&sdk.Implementation{Name: "example", Version: "1"}, nil)
	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv }, nil)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/mcp":
			if r.Header.Get("Authorization") != "Bearer private-access" {
				w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource/mcp"`, base))
				w.WriteHeader(401)
				return
			}
			handler.ServeHTTP(w, r)
		case "/.well-known/oauth-protected-resource/mcp":
			json.NewEncoder(w).Encode(map[string]any{"resource": base + "/mcp", "authorization_servers": []string{base}})
		case "/.well-known/oauth-authorization-server":
			json.NewEncoder(w).Encode(map[string]any{"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token", "code_challenge_methods_supported": []string{"S256"}})
		case "/token":
			fmt.Fprint(w, `{"access_token":"private-access","refresh_token":"private-refresh","token_type":"Bearer","expires_in":3600}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	opts := controlOptions(t, testProvider{}, func(c *config.Config) {
		c.Tools.MCP.Servers = map[string]config.MCPServerConfig{"example": {Type: "http", URL: upstream.URL + "/mcp"}}
	})
	_, token := issueReadOnlyDevice(t, opts.Home)
	cp := registerControlTest(t, opts)
	path := "/v1/oauth/mcp/"
	controlRequest(t, cp, "POST", path+"login", "{}", http.Header{"Authorization": {"Bearer " + token}}, 401)
	patch := func(value string) {
		controlRequest(t, cp, "PATCH", "/v1/config", `{"tools":{"mcp":{"servers":{"example":{"oauth":`+value+`}}}}}`, editHeaders(t, cp), 200)
	}
	controlRequest(t, cp, "PATCH", "/v1/config", `{"tools":{"mcp":{"servers":{"example":{"type":"http","headers":{},"oauth":{"client_id":null,"issuer":null,"scopes":null,"callback_port":null},"env":null,"args":null,"command":null}}}}}`, editHeaders(t, cp), 200)
	initial, err := config.LoadConfig(opts.ConfigPath)
	require.NoError(t, err)
	require.NotNil(t, initial.Tools.MCP.Servers["example"].OAuth)
	patch(`{"client_id":"demo","issuer":"` + upstream.URL + `"}`)
	cfg, err := config.LoadConfig(opts.ConfigPath)
	require.NoError(t, err)
	server := cfg.Tools.MCP.Servers["example"]
	require.NotNil(t, server.OAuth)
	call := func(action, id, callback string, status int) map[string]string {
		data, _ := json.Marshal(map[string]string{"server": "example", "client": "picobot", "flow_id": id, "callback": callback})
		r := controlRequest(t, cp, "POST", path+action, string(data), localControlHeaders(), status)
		require.NotContains(t, r.Body.String(), "private-")
		var result map[string]string
		if status == 200 {
			require.NoError(t, json.Unmarshal(r.Body.Bytes(), &result))
		}
		return result
	}
	start := func() string { return call("login", "", "", 200)["flow_id"] }
	id := start()
	call("poll", "wrong", "", 404)
	call("cancel", id, "", 200)
	call("poll", id, "", 404)
	id = start()
	wait := func(key, want string) string {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			result := call("poll", id, "", 200)
			if result[key] != "" && (want == "" || result[key] == want) {
				return result[key]
			}
			if result["status"] == "error" {
				t.Fatal("unexpected authorization failure")
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("authorization timed out")
		return ""
	}
	redirect := func() string {
		u, err := url.Parse(wait("auth_url", ""))
		require.NoError(t, err)
		q := u.Query()
		require.NotEmpty(t, q.Get("state"))
		return q.Get("redirect_uri") + "?code=demo&state=" + url.QueryEscape(q.Get("state"))
	}
	// Invalid manual callback (wrong state) must be ignored without killing the active flow.
	call("poll", id, redirect()+"wrong", 200)
	time.Sleep(50 * time.Millisecond)
	require.False(t, mcp.HasOAuthSessionInHome(opts.Home, "example", server))
	require.Equal(t, "pending", call("poll", id, "", 200)["status"])
	// Same flow still accepts the valid callback (including localhost equivalent).
	localhostRedirect := strings.Replace(redirect(), "http://127.0.0.1:", "http://localhost:", 1)
	call("poll", id, localhostRedirect, 200)
	wait("status", "success")
	require.True(t, mcp.HasOAuthSessionInHome(opts.Home, "example", server))
	require.False(t, mcp.HasOAuthSession("example", server), "token must be isolated to opts.Home")
	call("logout", "", "", 200)
	require.False(t, mcp.HasOAuthSessionInHome(opts.Home, "example", server))
	id = start()
	req, err := http.NewRequest("GET", redirect(), nil)
	require.NoError(t, err)
	req.Header.Set("Accept-Language", "zh-CN")
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	page, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	require.Contains(t, string(page), "授权成功")
	require.Contains(t, string(page), "picobot://oauth/complete")
	require.NotContains(t, string(page), "code=demo")
	require.NotContains(t, string(page), "private-access")
	require.Equal(t, "no-store", res.Header.Get("Cache-Control"))
	wait("status", "success")
	call("logout", "", "", 200)
	patch("null")
	cfg, err = config.LoadConfig(opts.ConfigPath)
	require.NoError(t, err)
	require.Nil(t, cfg.Tools.MCP.Servers["example"].OAuth)
}
