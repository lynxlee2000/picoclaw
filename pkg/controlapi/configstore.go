package controlapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/sipeed/picoclaw/pkg/commands"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/events"
)

type configStore struct {
	mu      sync.Mutex
	path    string
	etag    string
	version uint64
}

func (s *configStore) snapshot() (data, security []byte, err error) {
	data, err = os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		data, err = json.Marshal(config.DefaultConfig())
	}
	if err != nil {
		return nil, nil, err
	}
	sec, err := os.ReadFile(filepath.Join(filepath.Dir(s.path), config.SecurityConfigFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	etag := `"cfg-` + tokenHash(tokenHash(string(data)) + tokenHash(string(sec)))[:16] + `"`
	if etag != s.etag {
		s.etag, s.version = etag, s.version+1
	}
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
	cfg, err := config.ParseControlConfigSnapshot(data, security)
	if err != nil {
		s.problemDetail(
			w,
			http.StatusInternalServerError,
			"config_read_failed",
			"The saved configuration could not be parsed.",
		)
		return
	}
	s.configResponse(w, cfg)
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
	s.mutateConfig(w, r, func(current, security []byte) (*config.Config, error) {
		if r.Method == http.MethodPost {
			data, err := json.Marshal(config.DefaultConfig())
			if err != nil {
				return nil, err
			}
			return config.ParseControlConfigSnapshot(data, security)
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
			input = base
		}
		data, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		cfg, err := config.ParseControlConfigSnapshot(data, security)
		if err != nil {
			return nil, err
		}
		// A mirror is trusted by the Gateway operator. A remote config
		// update may round-trip it, but cannot introduce a download host.
		var saved struct {
			Voice config.VoiceConfig `json:"voice"`
		}
		if err := json.Unmarshal(current, &saved); err != nil {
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
		cfg, err := config.ParseControlConfigSnapshot(current, security)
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
	if r.Method == http.MethodPut && r.URL.Path == "/v1/config" && match == "" && expected == "" {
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
	cfg, err := update(current, security)
	if err != nil {
		var apiErr *configError
		if errors.As(err, &apiErr) {
			problem(w, apiErr.status, apiErr.code)
			return
		}
		s.problemDetail(
			w,
			http.StatusBadRequest,
			"invalid_config",
			"The configuration could not be parsed or validated.",
		)
		return
	}
	if validationErr := cfg.ValidateModelList(); validationErr != nil {
		s.problemDetail(w, http.StatusBadRequest, "invalid_model_list", validationErr.Error())
		return
	}
	if err = config.SaveConfig(c.path, cfg); err != nil {
		s.problemDetail(w, http.StatusInternalServerError, "config_write_failed", err.Error())
		return
	}
	if _, _, err := c.snapshot(); err != nil {
		s.problemDetail(w, http.StatusInternalServerError, "config_read_failed", err.Error())
		return
	}
	s.publish(events.KindControlConfigUpdated, map[string]any{"etag": c.etag, "version": c.version})
	w.Header().Set("ETag", c.etag)
	if err := s.queueReload(); err != nil {
		s.reloadError(w, err)
		return
	}
	s.configResponse(w, cfg)
}

func (s *server) configResponse(w http.ResponseWriter, cfg *config.Config) {
	data, err := json.Marshal(cfg)
	if err != nil {
		s.problemDetail(w, http.StatusInternalServerError, "config_read_failed", err.Error())
		return
	}
	w.Header().Set("ETag", s.config.etag)
	respond(w, http.StatusOK, protocol.ConfigEnvelope{Config: data, ETag: s.config.etag, Version: s.config.version})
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
