package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/agent"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	gw "github.com/sipeed/picoclaw/pkg/gateway"
	"github.com/sipeed/picoclaw/pkg/logger"
	ppid "github.com/sipeed/picoclaw/pkg/pid"
)

func startOnlineGatewayControlPlane(t *testing.T, configPath string, trackReload bool) (*httptest.Server, *gw.ControlPlane) {
	t.Helper()
	resetGatewayTestState(t)

	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	home := filepath.Dir(configPath)
	al := agent.NewAgentLoop(cfg, bus.NewMessageBus(), nil)
	t.Cleanup(al.Close)

	const pidToken = "test-online-pid-token"
	cp, err := controlapi.Register(t.Context(), gw.ControlPlaneOptions{
		Home:                   home,
		ConfigPath:             configPath,
		PIDToken:               pidToken,
		BindHosts:              []string{"127.0.0.1"},
		StartedAt:              time.Now(),
		Agent:                  al,
		SuppressBootstrapToken: true,
		TrackReload:            trackReload,
		TriggerReload:          func() error { return nil },
		QueueReload:            func() error { return nil },
	})
	if err != nil {
		t.Fatalf("controlapi.Register: %v", err)
	}
	t.Cleanup(cp.Close)

	srv := httptest.NewServer(cp.Handler)
	t.Cleanup(srv.Close)

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	process, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	gateway.mu.Lock()
	gateway.cmd = &exec.Cmd{Process: process}
	gateway.pidData = &ppid.PidFileData{PID: os.Getpid(), Host: "127.0.0.1", Port: port, Token: pidToken}
	gateway.bootDefaultModel = cfg.Agents.Defaults.GetModelName()
	gateway.bootConfigSignature = computeConfigSignature(cfg)
	setGatewayRuntimeStatusLocked("running")
	gateway.mu.Unlock()

	return srv, cp
}

func TestChannelConfigReturnsETagAndToolsEnforcesExplicitIfMatch(t *testing.T) {
	resetGatewayTestState(t)
	configPath, cleanup := setupOAuthTestEnv(t)
	defer cleanup()

	h := NewHandler(configPath)
	defer h.Shutdown()
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/channels/feishu/config", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET channel config status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("ETag") == "" {
		t.Fatal("GET /api/channels/feishu/config must return ETag header")
	}

	// Explicit stale If-Match on tools state must return 412 via controlapi.
	stale := httptest.NewRequest(http.MethodPut, "/api/tools/cron/state", strings.NewReader(`{"enabled":false}`))
	stale.Header.Set("Content-Type", "application/json")
	stale.Header.Set("If-Match", `"stale-etag"`)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, stale)
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("PUT /api/tools/cron/state with stale If-Match status = %d, want 412, body=%s", rec.Code, rec.Body.String())
	}
}

func TestOnlinePatchConfigDmScopeChannelsMCPCredsAndLogLevel(t *testing.T) {
	configPath, cleanup := setupOAuthTestEnv(t)
	defer cleanup()

	initialLevel := logger.GetLevel()
	logger.SetLevel(logger.INFO)
	t.Cleanup(func() { logger.SetLevel(initialLevel) })

	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Session.DmScope = "per-channel-peer"
	cfg.Session.Dimensions = []string{"chat", "sender"}
	if err := config.SaveConfig(configPath, cfg); err != nil {
		t.Fatal(err)
	}

	startOnlineGatewayControlPlane(t, configPath, false)

	h := NewHandler(configPath)
	defer h.Shutdown()
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	patch := `{
		"gateway": {"log_level": "debug"},
		"session": {"dm_scope": "per-peer"},
		"channel_list": {
			"telegram": {"allow_from": "111, 222\n111"}
		},
		"tools": {
			"mcp": {
				"enabled": true,
				"servers": {
					"cred-srv": {
						"enabled": true,
						"type": "stdio",
						"command": "npx",
						"env": {"API_KEY": "secret-val"},
						"env_file": ".env.local",
						"inherit_env": true
					}
				}
			}
		}
	}`
	req := httptest.NewRequest(http.MethodPatch, "/api/config", strings.NewReader(patch))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	versionedWebRequest(t, mux, rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("online PATCH /api/config status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}

	if got := logger.GetLevel(); got != logger.DEBUG {
		t.Fatalf("online PATCH did not apply runtime log level: got %v, want DEBUG", got)
	}
	updated, err := config.LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Session.DmScope != "per-peer" || len(updated.Session.Dimensions) != 1 || updated.Session.Dimensions[0] != "sender" {
		t.Fatalf("online dm_scope not applied: %+v", updated.Session)
	}
	if got := updated.Channels[config.ChannelTelegram].AllowFrom; len(got) != 2 || got[0] != "111" || got[1] != "222" {
		t.Fatalf("online channel allow_from not normalized: %#v", got)
	}
	srvCfg := updated.Tools.MCP.Servers["cred-srv"]
	if srvCfg.Env["API_KEY"] != "secret-val" || srvCfg.EnvFile != ".env.local" || !srvCfg.InheritEnv {
		t.Fatalf("online MCP credentials not saved: %#v", srvCfg)
	}
}

func TestOnlineSubagentsContractAndGatewayRestartSignatureSync(t *testing.T) {
	t.Run("sync 200 returns subagentDashboardResponse and refreshes bootConfigSignature", func(t *testing.T) {
		configPath, cleanup := setupOAuthTestEnv(t)
		defer cleanup()

		startOnlineGatewayControlPlane(t, configPath, false)

		h := NewHandler(configPath)
		defer h.Shutdown()
		mux := http.NewServeMux()
		h.RegisterRoutes(mux)

		read := httptest.NewRecorder()
		mux.ServeHTTP(read, httptest.NewRequest(http.MethodGet, "/api/agents/subagents", nil))
		etag := read.Header().Get("ETag")

		req := httptest.NewRequest(http.MethodPut, "/api/agents/subagents", bytes.NewBufferString(`{
			"tools": {"subagent": true, "spawn": true, "spawn_status": true},
			"limits": {"max_depth": 3, "max_concurrent": 4},
			"agents": []
		}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("If-Match", etag)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("online PUT /api/agents/subagents status = %d, body=%s", rec.Code, rec.Body.String())
		}

		// Must be subagentDashboardResponse, NOT ConfigEnvelope.
		var dash subagentDashboardResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &dash); err != nil {
			t.Fatalf("unmarshal subagentDashboardResponse: %v", err)
		}
		if dash.Limits.MaxDepth != 3 || !dash.Tools.Spawn {
			t.Fatalf("unexpected subagent dashboard response: %+v (raw=%s)", dash, rec.Body.String())
		}

		// bootConfigSignature must be refreshed so gateway_restart_required is false!
		updatedCfg, err := config.LoadConfig(configPath)
		if err != nil {
			t.Fatal(err)
		}
		gateway.mu.Lock()
		bootSig := gateway.bootConfigSignature
		gateway.mu.Unlock()
		if want := computeConfigSignature(updatedCfg); bootSig != want {
			t.Fatalf("bootConfigSignature not refreshed after sync controlapi apply: got %q, want %q", bootSig, want)
		}
	})

	t.Run("async 202 reload updates bootConfigSignature once operation is applied", func(t *testing.T) {
		configPath, cleanup := setupOAuthTestEnv(t)
		defer cleanup()

		_, cp := startOnlineGatewayControlPlane(t, configPath, true)

		h := NewHandler(configPath)
		defer h.Shutdown()
		mux := http.NewServeMux()
		h.RegisterRoutes(mux)

		// Toggle a tool via controlapi (returns 202 applying).
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/tools/cron/state", strings.NewReader(`{"enabled":false}`))
		req.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("online async PUT /api/tools/cron/state status = %d, want 202, body=%s", rec.Code, rec.Body.String())
		}
		var payload struct {
			Status    string                `json:"status"`
			Operation *protocol.ApplyStatus `json:"operation"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || payload.Operation == nil {
			t.Fatalf("expected operation in 202 payload: %s (%v)", rec.Body.String(), err)
		}

		// Complete reload on control plane.
		cp.ReloadFinished(payload.Operation.Persisted, nil)

		// Poll operation via launcher -> must refresh bootConfigSignature!
		opRec := httptest.NewRecorder()
		mux.ServeHTTP(opRec, httptest.NewRequest(http.MethodGet, "/api/config/operations/"+payload.Operation.ID, nil))
		if opRec.Code != http.StatusOK {
			t.Fatalf("GET /api/config/operations status = %d, body=%s", opRec.Code, opRec.Body.String())
		}

		updatedCfg, err := config.LoadConfig(configPath)
		if err != nil {
			t.Fatal(err)
		}
		gateway.mu.Lock()
		bootSig := gateway.bootConfigSignature
		gateway.mu.Unlock()
		if want := computeConfigSignature(updatedCfg); bootSig != want {
			t.Fatalf("bootConfigSignature not refreshed after async apply: got %q, want %q", bootSig, want)
		}
	})
}
