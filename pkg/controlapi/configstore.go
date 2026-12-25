package controlapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sipeed/picoclaw/pkg/mcp"
	"github.com/sipeed/picoclaw/pkg/modelregistry"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"github.com/sipeed/picoclaw/pkg/commands"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type configStore struct {
	mu        sync.Mutex
	path      string
	etag      string
	version   uint64
	applied   uint64
	pending   *configApplication
	results   []protocol.ApplyStatus
	previews  map[string]deletePreview
	refreshes map[string]string
	offline   bool
	missing   bool
}

func (s *configStore) snapshot() (data, security []byte, err error) {
	pair, err := config.ReadConfigSnapshot(s.path)
	if err != nil {
		return nil, nil, err
	}
	data, sec := pair.Data, pair.Security
	s.missing = pair.Data == nil
	if data == nil {
		data, err = json.Marshal(config.DefaultConfig())
		if err != nil {
			return nil, nil, err
		}
	}
	s.etag = SnapshotTag(config.ConfigSnapshot{Data: data, Security: sec})
	s.version = config.SnapshotVersion(data)
	if !json.Valid(data) {
		return nil, nil, errors.New("invalid config JSON")
	}
	return data, sec, nil
}

func (s *server) mountConfig(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/pico/info", func(w http.ResponseWriter, r *http.Request) {
		cfg := s.readConfig(w)
		if cfg == nil {
			return
		}
		ch := cfg.Channels.GetByType(config.ChannelPico)
		respond(
			w,
			http.StatusOK,
			map[string]any{
				"ws_path":    "/pico/ws",
				"enabled":    ch != nil && ch.Enabled,
				"configured": s.legacyToken() != "",
			},
		)
	})
	mux.HandleFunc("POST /v1/pico/token", func(w http.ResponseWriter, r *http.Request) {
		s.applyConfig(w, r, func(cfg *config.Config) error {
			ch := cfg.Channels.GetByType(config.ChannelPico)
			if ch == nil {
				return &configError{http.StatusNotFound, "pico_not_configured"}
			}
			decoded, err := ch.GetDecoded()
			if err != nil {
				return err
			}
			settings, ok := decoded.(*config.PicoSettings)
			if !ok {
				return &configError{http.StatusConflict, "invalid_pico_configuration"}
			}
			settings.SetToken(rand.Text() + rand.Text())
			return nil
		})
	})
	mux.HandleFunc("GET /v1/config", s.getConfig)
	mux.HandleFunc("GET /v1/config/operations/{id}", s.operationStatus)
	mux.HandleFunc("PUT /v1/config", s.writeConfig)
	mux.HandleFunc("PATCH /v1/config", s.writeConfig)
	mux.HandleFunc("POST /v1/config/reset", s.writeConfig)
	mux.HandleFunc("POST /v1/config/reload", func(w http.ResponseWriter, r *http.Request) {
		if err := s.options.TriggerReload(); err != nil {
			s.reloadError(w, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	s.mountModels(mux)
	mux.HandleFunc("GET /v1/commands", func(w http.ResponseWriter, r *http.Request) {
		cfg := s.options.Agent.GetConfig()
		defs := commands.MergeCustomCommandDefinitions(
			commands.BuiltinDefinitions(),
			commands.LoadCustomCommands(cfg.WorkspacePath()),
		)
		items := make([]protocol.SlashCommand, 0, len(defs))
		if pico := cfg.Channels.GetByType(config.ChannelPico); pico != nil && !pico.CommandsAreEnabled() {
			defs = nil
		}
		for _, def := range defs {
			items = append(
				items,
				protocol.SlashCommand{
					Command:     "/" + def.Name,
					Description: def.Description,
					ArgHint:     strings.TrimSpace(strings.TrimPrefix(def.EffectiveUsage(), "/"+def.Name)),
				},
			)
		}
		respond(w, http.StatusOK, items)
	})
}

func (s *server) getConfig(w http.ResponseWriter, r *http.Request) {
	c := &s.config
	c.mu.Lock()
	defer c.mu.Unlock()
	data, security, err := c.snapshot()
	if err != nil {
		s.problemDetail(w, http.StatusInternalServerError, "config_read_failed", err.Error())
		return
	}
	cfg, err := config.ParseControlConfigSnapshot(s.config.path, data, security)
	if err != nil {
		s.problemDetail(
			w,
			http.StatusInternalServerError,
			"config_read_failed",
			"The saved configuration could not be parsed.",
		)
		return
	}
	s.configResponse(w, cfg, false)
}

func (s *server) writeConfig(w http.ResponseWriter, r *http.Request) {
	var input map[string]any
	if r.Method != http.MethodPost {
		if !readJSON(w, r, &input) {
			return
		}
		if input == nil {
			problem(w, http.StatusBadRequest, "config_object_required")
			return
		}
	}
	if code := ValidateSettingsPatch(input); code != "" {
		problem(w, 400, code)
		return
	}
	s.mutateConfig(w, r, func(current, security []byte) (*config.Config, error) {
		var managed struct {
			Registry       *config.ModelRegistry `json:"model_registry"`
			DisabledSkills []string              `json:"disabled_skills"`
		}
		if err := json.Unmarshal(current, &managed); err != nil {
			return nil, err
		}
		if r.Method == http.MethodPut {
			if managed.Registry != nil {
				input["model_registry"] = managed.Registry
			}
			input["disabled_skills"] = managed.DisabledSkills
		}
		if r.Method == http.MethodPost {
			reset := config.DefaultConfig()
			if managed.Registry != nil {
				reset.ModelRegistry = managed.Registry
			}
			reset.DisabledSkills = managed.DisabledSkills
			data, err := json.Marshal(reset)
			if err != nil {
				return nil, err
			}
			return config.ParseControlConfigSnapshot(s.config.path, data, security)
		}
		if r.Method == http.MethodPatch {
			var base map[string]any
			if err := json.Unmarshal(current, &base); err != nil {
				return nil, err
			}
			if base == nil {
				return nil, errors.New("invalid config object")
			}
			mergeConfig(base, input)
			ClearStaleSessionDimensions(base, input)
			input = base
		} else if r.Method == http.MethodPut {
			ClearStaleSessionDimensions(input, nil)
		}
		if err := NormalizeChannelArrayFields(input); err != nil {
			return nil, err
		}
		data, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		cfg, err := config.ParseControlConfigSnapshot(s.config.path, data, security)
		if err != nil {
			return nil, err
		}
		cfg.Session.ApplyDmScope()
		cfg.Session.DeriveDmScope()
		// A mirror is trusted by the Gateway operator. A remote config
		// update may round-trip it, but cannot introduce a download host.
		var saved struct {
			Voice config.VoiceConfig `json:"voice"`
		}
		if err := json.Unmarshal(current, &saved); err != nil {
			return nil, err
		}
		cfg.ApplySecretsFromMap(input)
		if err := cfg.ValidateTokenBudgets(); err != nil {
			return nil, err
		}
		if cfg.Voice.Local.DownloadMirror != saved.Voice.Local.DownloadMirror {
			return nil, &configError{http.StatusBadRequest, "server_managed_speech_mirror"}
		}
		return cfg, nil
	})
}

func (s *server) applyConfig(w http.ResponseWriter, r *http.Request, update func(*config.Config) error) {
	s.mutateConfig(w, r, func(current, security []byte) (*config.Config, error) {
		cfg, err := config.ParseControlConfigSnapshot(s.config.path, current, security)
		if err != nil {
			return nil, err
		}
		return cfg, update(cfg)
	})
}

func (s *server) mutateConfig(
	w http.ResponseWriter,
	r *http.Request,
	update func([]byte, []byte) (*config.Config, error),
) {
	c := &s.config
	c.mu.Lock()
	defer c.mu.Unlock()
	current, security, err := c.snapshot()
	if err != nil {
		problem(w, http.StatusInternalServerError, "config_read_failed")
		return
	}
	match, expected := r.Header.Get("If-Match"), r.URL.Query().Get("expected_version")
	if match == "" && expected == "" {
		problem(w, http.StatusPreconditionRequired, "config_revision_required")
		return
	}
	if (match != "" && match != c.etag) || (expected != "" && expected != strconv.FormatUint(c.version, 10)) {
		w.Header().Set("ETag", c.etag)
		respond(
			w,
			http.StatusPreconditionFailed,
			map[string]any{"error": "config_changed", "etag": c.etag, "version": c.version},
		)
		return
	}
	if c.pending != nil {
		problem(w, 409, "reload_in_progress")
		return
	}
	before, err := config.ParseControlConfigSnapshot(s.config.path, current, security)
	if err != nil {
		problem(w, 500, "config_read_failed")
		return
	}
	cfg, err := update(current, security)
	if err == nil {
		actor := principalFrom(r).Device.ID
		policy := mcpChangePolicy{
			allowCredentialEdits: actor == "local-pid" || actor == "local-operator",
			preserveOmitted:      r.Method == http.MethodPut,
		}
		err = validateMCPChangeWithPolicy(before, cfg, policy)
		if err == nil {
			err = modelregistry.ValidateChange(before, cfg, c.path)
		}
	}
	if err != nil {
		var apiErr *configError
		var issue *modelregistry.Problem
		switch {
		case errors.As(err, &apiErr):
			problem(w, apiErr.status, apiErr.code)
		case errors.As(err, &issue):
			respond(w, issue.Status, issue)
		default:
			problem(w, 400, "invalid_config")
		}
		return
	}
	previous := config.ConfigSnapshot{Data: current, Security: security}
	home := s.options.Home
	onApplied := func() { CleanupOrphanedMCPOAuth(home, before, cfg) }

	if err = s.commitCandidateWithHook(cfg, previous, onApplied); err != nil {
		if errors.Is(err, config.ErrConfigChanged) {
			_, _, _ = c.snapshot()
			w.Header().Set("ETag", c.etag)
			respond(w, 412, map[string]any{"error": "config_changed", "etag": c.etag, "version": c.version})
			return
		}
		if errors.Is(err, errApply) {
			w.Header().Set("ETag", c.etag)
			s.reloadError(w, err)
			return
		}
		problem(w, 500, "config_write_failed")
		return
	}
	s.configResponse(w, cfg, true)
}

// CleanupOrphanedMCPOAuth removes stored MCP OAuth sessions for servers that
// were removed or whose OAuth target/configuration changed.
func CleanupOrphanedMCPOAuth(home string, before, after *config.Config) {
	if before == nil || after == nil {
		return
	}
	for name, prev := range before.Tools.MCP.Servers {
		if prev.OAuth == nil {
			continue
		}
		next, ok := after.Tools.MCP.Servers[name]
		if !ok || next.OAuth == nil || next.URL != prev.URL || !reflect.DeepEqual(next.OAuth, prev.OAuth) {
			_ = mcp.LogoutOAuthInHome(home, name, prev)
		}
	}
}

func (s *server) configResponse(w http.ResponseWriter, cfg *config.Config, write bool) {
	public := *cfg
	public.Tools.MCP.Servers = make(map[string]config.MCPServerConfig, len(cfg.Tools.MCP.Servers))
	for name, server := range cfg.Tools.MCP.Servers {
		redacted := mcp.RedactServerConfig(server)
		redacted.Headers = nil
		redacted.Env = nil
		redacted.EnvFile = ""
		public.Tools.MCP.Servers[name] = redacted
	}
	public.Voice.ElevenLabsAPIKey = ""
	data, err := json.Marshal(&public)
	if err != nil {
		s.problemDetail(w, http.StatusInternalServerError, "config_read_failed", err.Error())
		return
	}
	w.Header().Set("ETag", s.config.etag)
	code := http.StatusOK
	status := protocol.ApplyStatus{Status: "applied", Persisted: s.config.version, Applied: s.config.applied, Target: s.config.version}
	if s.config.offline {
		status.Status = "pending_start"
	}
	if s.config.pending != nil {
		status = s.config.pending.status
		if write {
			code = http.StatusAccepted
		}
	}
	respond(w, code, protocol.ConfigEnvelope{Config: data, ETag: s.config.etag, Version: s.config.version, Operation: &status})
}

func (s *server) queueReload() error {
	if s.options.QueueReload != nil {
		return s.options.QueueReload()
	}
	return s.options.TriggerReload()
}

func (s *server) reloadError(w http.ResponseWriter, err error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		s.problemDetail(w, http.StatusServiceUnavailable, "runtime_shutting_down", err.Error())
		return
	}
	s.problemDetail(w, http.StatusConflict, "reload_in_progress", err.Error())
}

type configError struct {
	status int
	code   string
}

func (e *configError) Error() string { return fmt.Sprintf("config HTTP %d: %s", e.status, e.code) }

func mergeConfig(base, patch map[string]any) {
	for key, value := range patch {
		switch typed := value.(type) {
		case nil:
			delete(base, key)
		case map[string]any:
			child, ok := base[key].(map[string]any)
			if !ok || child == nil {
				child = make(map[string]any)
			}
			mergeConfig(child, typed)
			base[key] = child
		default:
			base[key] = value
		}
	}
}

// ValidateSettingsPatch checks managed fields and input-only constraints before JSON merge.
func ValidateSettingsPatch(input map[string]any) string {
	for name := range input {
		switch strings.ToLower(name) {
		case "model_list", "model_registry", "providers", "provider_secrets", "config_revision", "disabled_skills":
			return "managed_config_field"
		}
	}
	voice, _ := input["voice"].(map[string]any)
	if _, has := voice["elevenlabs_api_key"]; has {
		return "managed_credential"
	}
	local, _ := voice["local"].(map[string]any)
	if v, ok := local["idle_timeout_seconds"]; ok {
		n, ok := v.(float64)
		if !ok || n < 1 || n > 86400 || float64(int(n)) != n {
			return "invalid_idle_timeout_seconds"
		}
	}
	agents, _ := input["agents"].(map[string]any)
	d, _ := agents["defaults"].(map[string]any)
	for key := range d {
		switch strings.ToLower(key) {
		case "image_model":
			return "use_auxiliary_vision"
		case "provider", "model", "max_tokens", "context_window", "temperature":
			return "managed_config_field"
		}
	}
	return ""
}

type mcpChangePolicy struct {
	allowCredentialEdits bool
	preserveOmitted      bool
}

// ValidateMCPChange keeps protected fields out of display snapshots and never
// forwards an old authorization to a different command, server, or transport.
func ValidateMCPChange(before, after *config.Config) error {
	return validateMCPChangeWithPolicy(before, after, mcpChangePolicy{})
}

// ValidateMCPReauthorize enforces the mcp_reauthorize invariant and OAuth/URL/command
// checks for local operator edits where credentials may also be edited directly.
func ValidateMCPReauthorize(before, after *config.Config) error {
	return validateMCPChangeWithPolicy(before, after, mcpChangePolicy{allowCredentialEdits: true})
}

func validateMCPChangeWithPolicy(before, after *config.Config, policy mcpChangePolicy) error {
	for name, target := range after.Tools.MCP.Servers {
		existing, found := before.Tools.MCP.Servers[name]
		if found && reflect.DeepEqual(existing, target) {
			continue
		}
		if name == "" || strings.TrimSpace(name) != name || strings.ContainsAny(name, "/\\\r\n") {
			return modelregistry.Invalid("tools.mcp.servers")
		}
		if target.Type != "" {
			target.Type = config.NormalizeMCPTransportType(target.Type)
		}
		if found {
			target = mcp.RestoreServerConfigRedactions(target, existing)
			changed := existing.URL != target.URL || existing.Command != target.Command || config.EffectiveMCPTransportType(existing) != config.EffectiveMCPTransportType(target)
			if policy.preserveOmitted && !changed {
				// GET /v1/config clears headers/env/env_file from responses; preserve them on PUT
				// when the server target did not change and the client omitted them.
				if target.Headers == nil && len(existing.Headers) > 0 {
					target.Headers = maps.Clone(existing.Headers)
				}
				if target.Env == nil && len(existing.Env) > 0 {
					target.Env = maps.Clone(existing.Env)
				}
				if target.EnvFile == "" && existing.EnvFile != "" {
					target.EnvFile = existing.EnvFile
				}
			}
			if changed && (len(existing.Headers) > 0 || len(existing.Env) > 0 || existing.OAuth != nil || existing.EnvFile != "") {
				if !policy.allowCredentialEdits {
					return modelregistry.Conflict("mcp_reauthorize", nil)
				}
				// Reject changing the target while retaining previously stored credentials unchanged.
				sameCreds := (maps.Equal(target.Headers, existing.Headers) && len(existing.Headers) > 0) ||
					(maps.Equal(target.Env, existing.Env) && len(existing.Env) > 0) ||
					(target.EnvFile == existing.EnvFile && existing.EnvFile != "") ||
					(existing.OAuth != nil && target.OAuth != nil && reflect.DeepEqual(existing.OAuth, target.OAuth))
				if sameCreds {
					return modelregistry.Conflict("mcp_reauthorize", nil)
				}
			}
		}
		if !policy.allowCredentialEdits {
			if !maps.Equal(target.Headers, existing.Headers) || !maps.Equal(target.Env, existing.Env) || target.EnvFile != existing.EnvFile || target.InheritEnv != existing.InheritEnv {
				return modelregistry.Invalid("tools.mcp.servers.credentials")
			}
		}
		if target.OAuth != nil && mcp.ValidateOAuthConfig(target) != nil {
			return modelregistry.Invalid("tools.mcp.servers.oauth")
		}
		switch config.EffectiveMCPTransportType(target) {
		case "stdio":
			if strings.TrimSpace(target.Command) == "" || target.URL != "" {
				return modelregistry.Invalid("tools.mcp.servers.command")
			}
		case "sse", "http":
			u, err := url.Parse(target.URL)
			if err != nil || u.Hostname() == "" || u.User != nil || u.Scheme != "http" && u.Scheme != "https" || target.Command != "" || u.Fragment != "" {
				return modelregistry.Invalid("tools.mcp.servers.url")
			}
		default:
			return modelregistry.Invalid("tools.mcp.servers.type")
		}
		after.Tools.MCP.Servers[name] = target
	}
	return nil
}

// SnapshotTag is shared by the launcher and the running control plane.
func SnapshotTag(pair config.ConfigSnapshot) string {
	return `"cfg-` + tokenHash(tokenHash(string(pair.Data)) + tokenHash(string(pair.Security)))[:16] + `"`
}
