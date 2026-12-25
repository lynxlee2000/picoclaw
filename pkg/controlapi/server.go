package controlapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sipeed/picoclaw/pkg/audio/asr/local"
	"github.com/sipeed/picoclaw/pkg/audio/wav"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/fileutil"
	"github.com/sipeed/picoclaw/pkg/gateway"
	"github.com/sipeed/picoclaw/pkg/landiscovery"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/modelregistry"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type server struct {
	discovery   modelregistry.Discovery
	skillMu     sync.Mutex
	options     gateway.ControlPlaneOptions
	devices     *deviceStore
	pairing     pairingManager
	flows       externalFlows
	mcpFlows    sync.Map
	events      *eventBroker
	mdns        *landiscovery.Responder
	speech      *local.Manager
	config      configStore
	requireAuth bool
	limits      config.ControlPlaneConfig
	id          string
	boundPort   int
}

// Register assembles the optional control plane without making the kernel depend on it.
func Register(ctx context.Context, options gateway.ControlPlaneOptions) (*gateway.ControlPlane, error) {
	return registerWithDiscovery(ctx, options, defaultDiscovery())
}

// The public index contains no account data and is shared by local management and Gateway instances.
var publicModels = &modelregistry.ModelsDev{}

func defaultDiscovery() modelregistry.Discovery {
	return modelregistry.Discovery{publicModels}
}

func registerWithDiscovery(ctx context.Context, options gateway.ControlPlaneOptions, discovery modelregistry.Discovery) (*gateway.ControlPlane, error) {
	devices, err := openDevices(filepath.Join(options.Home, "control-tokens.json"))
	if err != nil {
		return nil, fmt.Errorf("load device credentials: %w", err)
	}
	idPath := filepath.Join(options.Home, "gateway-id")
	id, err := os.ReadFile(idPath)
	if errors.Is(err, os.ErrNotExist) {
		id = []byte(rand.Text())
		err = fileutil.WriteFileAtomic(idPath, id, 0o600)
	}
	if err != nil {
		return nil, fmt.Errorf("load gateway ID: %w", err)
	}
	cfg := options.Agent.GetConfig()
	s := &server{
		discovery:   discovery,
		devices:     devices,
		options:     options,
		id:          strings.TrimSpace(string(id)),
		requireAuth: cfg.Gateway.ControlPlane.AuthRequired,
		limits:      cfg.Gateway.ControlPlane.Limits(),
		boundPort:   cfg.Gateway.Port,
	}
	s.pairing.limit = s.limits.PairingRateLimitPerMin
	s.config.path = options.ConfigPath
	s.config.applied = cfg.Revision
	if !s.requireAuth {
		logger.Warn("Control plane authentication is disabled")
	} else if !options.SuppressBootstrapToken && s.legacyToken() == "" {
		hasActive := false
		for _, d := range s.devices.list() {
			hasActive = hasActive || d.RevokedAt == nil
		}
		if !hasActive {
			_, token, issueErr := devices.issue("Gateway bootstrap", "cli")
			if issueErr != nil {
				return nil, issueErr
			}
			fmt.Fprintln(os.Stderr, "PicoBot one-time bootstrap token (revoke after pairing):", token)
		}
	}
	s.events, err = newEventBroker(ctx, s.id, options.Home, options.Agent.RuntimeEventBus(), s.limits)
	if err != nil {
		return nil, err
	}
	if s.shouldAdvertiseMDNS() {
		resp, mdnsErr := landiscovery.StartResponder(ctx, landiscovery.Announcement{
			GatewayID: s.id,
			HostName:  hostDisplayName(),
			Platform:  hostPlatform(),
			Port:      s.listenPort(),
			Addrs:     s.mdnsAdvertisedAddrs,
		})
		if mdnsErr != nil {
			logger.Warnf("LAN mDNS advertisement unavailable: %v", mdnsErr)
		} else {
			s.mdns = resp
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/info", func(w http.ResponseWriter, r *http.Request) {
		info := s.info()
		device := principalFrom(r).Device
		info.CanReadSettings = hasScope(device, "read", "admin")
		info.CanManageSettings = hasScope(device, "admin")
		w.Header().Set("Cache-Control", "no-store")
		respond(w, http.StatusOK, info)
	})
	mux.HandleFunc("GET /v1/auth/me", func(w http.ResponseWriter, r *http.Request) {
		respond(w, http.StatusOK, principalFrom(r).Device)
	})
	mux.HandleFunc(
		"GET /v1/auth/devices",
		func(w http.ResponseWriter, r *http.Request) { respond(w, http.StatusOK, s.devices.list()) },
	)
	mux.HandleFunc("DELETE /v1/auth/devices/{id}", s.revokeDevice)
	mux.HandleFunc("POST /v1/auth/devices/{id}/push-token", s.registerPushToken)
	mux.HandleFunc("POST /v1/pairing/tickets", s.createTicket)
	mux.HandleFunc("POST /v1/pairing/exchange", s.exchangeTicket)
	mux.HandleFunc("GET /v1/events", s.serveEvents)
	mux.HandleFunc("GET /v1/feed", s.events.serveFeed)
	s.mountAudio(ctx, mux)
	s.mountSessions(mux)
	s.mountApprovals(mux)
	s.mountConfig(mux)
	s.mountSecurityPolicy(mux)
	s.mountWorkspace(mux)
	s.mountOperations(mux)
	s.mountCapabilities(mux)
	s.mountOAuth(mux)
	s.mountChannelQR(mux)
	return &gateway.ControlPlane{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			pairing := r.URL.Path == "/v1/pairing/exchange"
			origin := r.Header.Get("Origin")
			allowed := s.originAllowed(r, !pairing && s.requireAuth)
			w.Header().Add("Vary", "Origin")
			if origin != "" && allowed {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Expose-Headers", "ETag")
			}
			if r.Method == http.MethodOptions && origin != "" && r.Header.Get("Access-Control-Request-Method") != "" {
				if !allowed {
					problem(w, http.StatusForbidden, "origin_forbidden")
					return
				}
				w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS")
				w.Header().
					Set("Access-Control-Allow-Headers", "Authorization, Content-Type, If-Match, "+protocol.AudioProviderHeader+", "+protocol.AudioSelectionHeader)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if (!s.requireAuth || pairing) && !allowed {
				problem(w, http.StatusForbidden, "origin_forbidden")
				return
			}
			public := (pairing && r.Method == http.MethodPost) ||
				(r.URL.Path == "/oauth/callback" && r.Method == http.MethodGet)
			if !public {
				device, subprotocol, ok := s.authorize(r, s.legacyToken(), false, requestScopes(r)...)
				if !ok {
					problem(w, http.StatusUnauthorized, "unauthorized")
					return
				}
				principal := authPrincipal{Device: device, Subprotocol: subprotocol}
				r = r.WithContext(context.WithValue(r.Context(), authPrincipalKey{}, principal))
			}
			limit := s.limits.MaxRequestBodyBytes
			if r.Method == http.MethodPost && r.URL.Path == protocol.TranscriptionRoute {
				limit = wav.MaxBytes
			} else if r.Method == http.MethodPost && r.URL.Path == "/v1/skills/import" {
				limit = 16 << 20
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			mux.ServeHTTP(w, r)
		}),
		PicoAccess: func(r *http.Request, legacy string, allowQuery bool) (string, func(func()) (func(), bool), bool) {
			if !s.requireAuth && !s.originAllowed(r, false) {
				return "", nil, false
			}
			d, proto, ok := s.authorize(r, legacy, allowQuery, "chat")
			ip := remoteIP(r)
			return proto, func(closeConnection func()) (func(), bool) { return s.devices.attach(d.ID, ip, closeConnection) }, ok
		},
		ReloadFinished: s.reloadFinished,
		ConfigChanged:  func(cfg *config.Config) { s.speech.Reconfigure(speechOptions(cfg)) },
		Close: func() {
			s.closeMCPFlows(2 * time.Second)
			s.mdns.Close()
			s.speech.Close()
			s.events.close()
		},
	}, nil
}

func (s *server) registerPushToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	device := principalFrom(r).Device
	if device.ID != id || !strings.HasPrefix(id, "dev_") {
		problem(w, http.StatusForbidden, "device_credential_required")
		return
	}
	var input struct {
		Provider string `json:"provider"`
		Token    string `json:"token"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if (input.Provider != "apns" && input.Provider != "fcm") || len(input.Token) > 4096 ||
		strings.TrimSpace(input.Token) == "" {
		problem(w, http.StatusBadRequest, "invalid_push_token")
		return
	}
	updated, err := s.devices.updatePush(id, input.Provider, input.Token)
	if err != nil {
		problem(w, http.StatusInternalServerError, "credential_write_failed")
		return
	}
	if !updated {
		problem(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) originAllowed(r *http.Request, allowWildcard bool) bool {
	if sameOrigin(r) {
		return true
	}
	if pico := s.options.Agent.GetConfig().Channels.GetByType(config.ChannelPico); pico != nil {
		settingsCopy := *pico
		if decoded, err := settingsCopy.GetDecoded(); err == nil {
			if settings, ok := decoded.(*config.PicoSettings); ok {
				if allowWildcard && slices.Contains(settings.AllowOrigins, "*") {
					return true
				}
				return slices.Contains(settings.AllowOrigins, r.Header.Get("Origin"))
			}
		}
	}
	return false
}

func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && strings.EqualFold(u.Host, r.Host)
}

func (s *server) needsModel() bool {
	if s.options.Agent == nil {
		return false
	}
	cfg := s.options.Agent.GetConfig()
	return cfg.HasRegistry() && !providers.Eligible(cfg, cfg.Agents.Defaults.ModelName, config.PurposeChat)
}

func (s *server) info() protocol.GatewayInfo {
	cfg := s.options.Agent.GetConfig()
	agentCaps := protocol.DefaultAgentCapabilities(config.GetVersion(), false)
	agentCaps.Transport.WebSocket = false
	caps := []string{protocol.RegistryCapability, protocol.PinnedSpeechCapability, "skill_enablement.v1", "config_operations.v1", "events", "feed", "pairing", "approvals", "sessions", "config", "workspace", "audio"}
	if pico := cfg.Channels.GetByType(config.ChannelPico); pico != nil && pico.Enabled {
		caps = append(caps, "chat")
		agentCaps.Transport.WebSocket = true
		settingsCopy := *pico
		if decoded, err := settingsCopy.GetDecoded(); err == nil {
			if settings, ok := decoded.(*config.PicoSettings); ok {
				agentCaps.Reasoning.Streaming = settings.Streaming.Enabled
				agentCaps.Transport.Streaming = settings.Streaming.Enabled
			}
		}
	}
	return protocol.GatewayInfo{
		NeedsModel: s.needsModel(),
		GatewayID:  s.id, Version: config.GetVersion(), OwnerName: "Owner",
		HostName: hostDisplayName(), Platform: hostPlatform(), Routes: s.advertisedRoutes(),
		ChatChannel:   cfg.Channels.InstanceName(config.ChannelPico),
		UptimeSeconds: int64(time.Since(s.options.StartedAt).Seconds()), Capabilities: caps, AgentCapabilities: &agentCaps,
	}
}

func (s *server) legacyToken() string {
	if pico := s.options.Agent.GetConfig().Channels.GetByType(config.ChannelPico); pico != nil {
		settingsCopy := *pico
		if decoded, err := settingsCopy.GetDecoded(); err == nil {
			if settings, ok := decoded.(*config.PicoSettings); ok {
				return settings.Token.String()
			}
		}
	}
	return ""
}

func respond(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}

func problem(w http.ResponseWriter, status int, code string) {
	respond(w, status, protocol.APIErrorBody{Error: code})
}

func (s *server) problemDetail(w http.ResponseWriter, status int, code, detail string, secrets ...string) {
	respond(w, status, protocol.APIErrorBody{Error: code, Message: s.sanitizeDetail(detail, secrets...)})
}

func (s *server) sanitizeDetail(detail string, secrets ...string) string {
	if s.options.Agent == nil {
		return "The local settings operation failed."
	}
	if cfg := s.options.Agent.GetConfig(); cfg != nil {
		detail = cfg.FilterSensitiveData(detail)
		// HTTP diagnostics redact configured secrets even when LLM filtering is off.
		detail = cfg.SensitiveDataReplacer().Replace(detail)
	}
	for _, secret := range secrets {
		if secret != "" {
			detail = strings.ReplaceAll(detail, secret, "[FILTERED]")
		}
	}
	detail = strings.TrimSpace(strings.ToValidUTF8(detail, "�"))
	if len(detail) > 512 {
		end := 512
		for !utf8.RuneStart(detail[end]) {
			end--
		}
		detail = detail[:end]
	}
	return detail
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	return decodeRequest(w, r, dst, false)
}

// Registry writes have a closed schema. An unknown field must not result in
// a version bump or the appearance that a retired operation succeeded.
func readRegistryJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	return decodeRequest(w, r, dst, true)
}

func decodeRequest(w http.ResponseWriter, r *http.Request, dst any, strict bool) bool {
	d := json.NewDecoder(r.Body)
	if strict {
		d.DisallowUnknownFields()
	}
	err := d.Decode(dst)
	if err == nil {
		if err = d.Decode(new(any)); err == io.EOF {
			return true
		}
	}
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		respond(
			w,
			http.StatusRequestEntityTooLarge,
			protocol.APIErrorBody{Error: "body_too_large", Message: "The request body exceeds the allowed size."},
		)
	} else {
		respond(
			w,
			http.StatusBadRequest,
			protocol.APIErrorBody{Error: "invalid_json", Message: "Provide a single valid JSON value."},
		)
	}
	return false
}
