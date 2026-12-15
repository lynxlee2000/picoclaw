package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/netbind"
	ppid "github.com/sipeed/picoclaw/pkg/pid"
)

// registerPicoRoutes binds Pico Channel management endpoints to the ServeMux.
func (h *Handler) registerPicoRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/pico/info", h.handleGetPicoInfo)
	mux.HandleFunc("POST /api/pico/token", h.handleRegenPicoToken)
	mux.HandleFunc("POST /api/pico/setup", h.handlePicoSetup)

	// WebSocket proxy: forward /pico/ws to gateway
	// This allows the frontend to connect via the same port as the web UI,
	// avoiding the need to expose extra ports for WebSocket communication.
	mux.HandleFunc("GET /pico/ws", h.handleWebSocketProxy())
	mux.HandleFunc("GET /pico/media/{id}", h.handlePicoMediaProxy())
	mux.HandleFunc("HEAD /pico/media/{id}", h.handlePicoMediaProxy())
	mux.HandleFunc("GET "+protocol.PicoUploadsRoute+"{id}/{name}", h.handlePicoMediaProxy())
}

func createWsProxy(target *url.URL, origProtocol, upstreamProtocol string) *httputil.ReverseProxy {
	wsProxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Header.Del(protocolKey)
			if upstreamProtocol != "" {
				r.Out.Header.Set(protocolKey, upstreamProtocol)
			}
		},
		ModifyResponse: func(r *http.Response) error {
			if prot := r.Header.Values(protocolKey); len(prot) > 0 {
				r.Header.Del(protocolKey)
				if origProtocol != "" {
					r.Header.Set(protocolKey, origProtocol)
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			logger.Errorf("Failed to proxy WebSocket: %v", err)
			http.Error(w, "Gateway unavailable: "+err.Error(), http.StatusBadGateway)
		},
	}
	return wsProxy
}

func createPicoHTTPProxy(target *url.URL, token string) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Header.Set("Authorization", "Bearer "+token)
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			logger.Errorf("Failed to proxy Pico HTTP request: %v", err)
			http.Error(w, "Gateway unavailable: "+err.Error(), http.StatusBadGateway)
		},
	}
}

// Resolve the endpoint and its credentials together. A restart must not pair
// one instance's credentials with a different instance's address.
type gatewayProxy struct {
	target           *url.URL
	token, picoToken string
	embedded         bool
}

func (h *Handler) gatewayForProxy() *gatewayProxy {
	record := ppid.ReadPidFileWithCheck(globalConfigDir())
	data := h.sanitizeGatewayPidData(record, nil)
	gateway.mu.Lock()
	if data != nil {
		gateway.pidData = data
		setGatewayRuntimeStatusLocked("running")
	} else if cached := gateway.pidData; cached != nil {
		// Only a tracked standalone process may bridge a transient PID file gap.
		if cached.Embedded || record != nil && record.Embedded || !isCmdProcessAliveLocked(gateway.cmd) {
			gateway.pidData = nil
			setGatewayRuntimeStatusLocked("stopped")
		} else {
			data = cached
		}
	}
	if data == nil {
		gateway.mu.Unlock()
		return nil
	}
	if !data.Embedded {
		ensurePicoTokenCachedLocked(h.configPath)
	}
	picoToken := gateway.picoToken
	gateway.mu.Unlock()

	if data.Embedded {
		// The desktop app can enable Pico in memory before the launcher has
		// configured a channel token. Its local credential stays on loopback.
		if !netbind.IsLoopbackHost(data.Host) || data.Port <= 0 || data.Token == "" {
			return nil
		}
		target := &url.URL{Scheme: "http", Host: net.JoinHostPort(data.Host, strconv.Itoa(data.Port))}
		return &gatewayProxy{target: target, token: data.Token, picoToken: data.Token, embedded: true}
	}
	return &gatewayProxy{target: h.gatewayProxyURL(), token: data.Token, picoToken: picoToken}
}

func decodePicoSettings(cfg *config.Config) (config.PicoSettings, bool) {
	if cfg == nil {
		return config.PicoSettings{}, false
	}

	bc := cfg.Channels.GetByType(config.ChannelPico)
	if bc == nil {
		return config.PicoSettings{}, false
	}

	var picoCfg config.PicoSettings
	if err := bc.Decode(&picoCfg); err != nil {
		return config.PicoSettings{}, false
	}

	return picoCfg, bc.Enabled
}

func (h *Handler) writePicoInfoResponse(
	w http.ResponseWriter,
	r *http.Request,
	cfg *config.Config,
	changed *bool,
) {
	picoCfg, enabled := decodePicoSettings(cfg)

	resp := map[string]any{
		"ws_url":  h.buildWsURL(r),
		"enabled": enabled,
	}
	if changed != nil {
		resp["changed"] = *changed
	}
	if picoCfg.Token.String() != "" {
		resp["configured"] = true
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// handleWebSocketProxy wraps a reverse proxy to handle WebSocket connections.
// It relies on launcher dashboard auth, then injects the raw pico token only
// on the upstream gateway request.
func (h *Handler) handleWebSocketProxy() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		upstream := h.gatewayForProxy()
		if upstream == nil {
			logger.Warnf("Gateway not available for WebSocket proxy")
			http.Error(w, "Gateway not available", http.StatusServiceUnavailable)
			return
		}

		upstreamProtocol := picoGatewayProtocol(upstream.picoToken)
		if upstreamProtocol == "" {
			logger.Warn("Pico token unavailable for WebSocket proxy")
			http.Error(w, "Pico channel not configured", http.StatusServiceUnavailable)
			return
		}

		var origProtocol string
		if prot := r.Header.Values(protocolKey); len(prot) > 0 {
			origProtocol = prot[0]
		}

		createWsProxy(upstream.target, origProtocol, upstreamProtocol).ServeHTTP(w, r)
	}
}

func (h *Handler) handlePicoMediaProxy() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		upstream := h.gatewayForProxy()
		if upstream == nil {
			logger.Warnf("Gateway not available for Pico media proxy")
			http.Error(w, "Gateway not available", http.StatusServiceUnavailable)
			return
		}

		if upstream.picoToken == "" {
			logger.Warnf("Missing Pico token for media proxy")
			http.Error(w, "Invalid Pico token", http.StatusForbidden)
			return
		}

		createPicoHTTPProxy(upstream.target, upstream.picoToken).ServeHTTP(w, r)
	}
}

// handleGetPicoInfo returns non-secret Pico connection info for the launcher UI.
//
//	GET /api/pico/info
func (h *Handler) handleGetPicoInfo(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.LoadConfig(h.configPath)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to load config: %v", err), http.StatusInternalServerError)
		return
	}

	h.writePicoInfoResponse(w, r, cfg, nil)
}

// handleRegenPicoToken rotates the raw Pico WebSocket token and returns
// non-secret connection info for the launcher UI.
//
//	POST /api/pico/token
func (h *Handler) handleRegenPicoToken(w http.ResponseWriter, r *http.Request) {
	h.configMu.Lock()
	cfg, err := config.LoadConfig(h.configPath)
	if err != nil {
		h.configMu.Unlock()
		http.Error(w, "Failed to load config", http.StatusInternalServerError)
		return
	}

	bc := cfg.Channels.GetByType(config.ChannelPico)
	if bc == nil {
		h.configMu.Unlock()
		http.Error(w, "Pico channel is not configured", http.StatusNotFound)
		return
	}
	decoded, err := bc.GetDecoded()
	if err != nil || decoded == nil {
		h.configMu.Unlock()
		http.Error(w, "Failed to decode pico channel settings", http.StatusInternalServerError)
		return
	}
	settings, ok := decoded.(*config.PicoSettings)
	if !ok {
		h.configMu.Unlock()
		http.Error(w, "Invalid pico channel settings", http.StatusInternalServerError)
		return
	}

	token := generateSecureToken()
	settings.Token = *config.NewSecureString(token)

	if err := config.SaveConfig(h.configPath, cfg); err != nil {
		h.configMu.Unlock()
		http.Error(w, "Failed to save config", http.StatusInternalServerError)
		return
	}
	h.configMu.Unlock()

	// Synchronize the running Gateway before switching the proxy token so
	// /pico/ws and /pico/media/* do not diverge from the Gateway's active secret.
	if reloadErr := h.reloadGatewayAfterConfigSave(cfg); reloadErr != nil {
		logger.Warnf("gateway reload after pico token rotation failed: %v", reloadErr)
	}

	gateway.mu.Lock()
	gateway.picoToken = token
	gateway.mu.Unlock()

	h.writePicoInfoResponse(w, r, cfg, nil)
}

// EnsurePicoChannel enables the Pico channel with sane defaults if it isn't
// already configured. Returns true when the config was modified.
func (h *Handler) EnsurePicoChannel() (bool, error) {
	cfg, err := config.LoadConfig(h.configPath)
	if err != nil {
		return false, fmt.Errorf("failed to load config: %w", err)
	}

	changed := false

	bc := cfg.Channels.GetByType(config.ChannelPico)
	if bc == nil {
		bc = &config.Channel{Type: config.ChannelPico}
		cfg.Channels["pico"] = bc
	}

	if !bc.Enabled {
		bc.Enabled = true
		changed = true
	}

	if decoded, err := bc.GetDecoded(); err == nil && decoded != nil {
		if picoCfg, ok := decoded.(*config.PicoSettings); ok {
			if picoCfg.Token.String() == "" {
				picoCfg.Token = *config.NewSecureString(generateSecureToken())
				changed = true
			}
		}
	}

	if changed {
		if err := config.SaveConfig(h.configPath, cfg); err != nil {
			return false, fmt.Errorf("failed to save config: %w", err)
		}
	}

	return changed, nil
}

// handlePicoSetup automatically configures everything needed for the Pico Channel to work.
//
//	POST /api/pico/setup
func (h *Handler) handlePicoSetup(w http.ResponseWriter, r *http.Request) {
	changed, err := h.EnsurePicoChannel()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Reload config (EnsurePicoChannel may have modified it).
	cfg, err := config.LoadConfig(h.configPath)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to load config: %v", err), http.StatusInternalServerError)
		return
	}

	h.writePicoInfoResponse(w, r, cfg, &changed)
}

// generateSecureToken creates a random 32-character hex string.
func generateSecureToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// Fallback to something pseudo-random if crypto/rand fails
		return fmt.Sprintf("%032x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}
