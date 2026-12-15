package controlapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/evolution"
	"github.com/sipeed/picoclaw/pkg/skills"
	"github.com/sipeed/picoclaw/pkg/tools"
)

func (s *server) mountCapabilities(mux *http.ServeMux) {
	s.mountSkillWrites(mux)
	mux.HandleFunc("GET /v1/channels/catalog", func(w http.ResponseWriter, r *http.Request) {
		respond(w, http.StatusOK, config.DefaultConfig().Channels)
	})
	mux.HandleFunc("GET /v1/channels/status", func(w http.ResponseWriter, r *http.Request) {
		if s.options.Channels != nil {
			if manager := s.options.Channels(); manager != nil {
				respond(w, http.StatusOK, manager.RuntimeStatuses())
				return
			}
		}
		problem(w, http.StatusServiceUnavailable, "channels_unavailable")
	})
	mux.HandleFunc("GET /v1/channels/{name}", func(w http.ResponseWriter, r *http.Request) {
		cfg := s.readConfig(w)
		if cfg == nil {
			return
		}
		channel := cfg.Channels.Get(r.PathValue("name"))
		if channel == nil {
			problem(w, http.StatusNotFound, "channel_not_found")
			return
		}
		respond(w, http.StatusOK, channel)
	})
	mux.HandleFunc("PUT /v1/channels/{name}", s.configureChannel)
	mux.HandleFunc("GET /v1/tools", func(w http.ResponseWriter, r *http.Request) {
		if cfg := s.readConfig(w); cfg != nil {
			respond(w, http.StatusOK, cfg.Tools)
		}
	})
	mux.HandleFunc("PUT /v1/tools/{name}/state", s.toggleTool)
	mux.HandleFunc("GET /v1/tools/web-search", func(w http.ResponseWriter, r *http.Request) {
		if cfg := s.readConfig(w); cfg != nil {
			respond(w, http.StatusOK, cfg.Tools.Web)
		}
	})
	mux.HandleFunc("PUT /v1/tools/web-search", func(w http.ResponseWriter, r *http.Request) {
		var input map[string]any
		if !readJSON(w, r, &input) {
			return
		}
		s.patchConfig(w, r, map[string]any{"tools": map[string]any{"web": input}})
	})
	mux.HandleFunc("POST /v1/config/test-command-patterns", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Command string `json:"command"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		if strings.TrimSpace(input.Command) == "" {
			problem(w, http.StatusBadRequest, "command_required")
			return
		}
		result, active := tools.AssessExecCommand(input.Command, s.options.Agent.GetConfig())
		respond(w, http.StatusOK, map[string]any{"active": active, "assessment": result})
	})
	s.mountModelCatalog(mux)
	mux.HandleFunc(
		"GET /v1/skills",
		func(w http.ResponseWriter, r *http.Request) { respond(w, http.StatusOK, s.skillsLoader().ListSkills()) },
	)
	mux.HandleFunc("GET /v1/skills/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		content, ok := s.skillsLoader().LoadSkill(name)
		if !ok {
			problem(w, http.StatusNotFound, "skill_not_found")
			return
		}
		respond(w, http.StatusOK, map[string]string{"name": name, "content": content})
	})
	mux.HandleFunc("GET /v1/skills/search", func(w http.ResponseWriter, r *http.Request) {
		cfg := s.options.Agent.GetConfig()
		if !cfg.Tools.FindSkills.Enabled {
			problem(w, http.StatusConflict, "skill_search_disabled")
			return
		}
		registry := skills.NewRegistryManagerFromToolsConfig(cfg.Tools.Skills)
		results, err := registry.SearchAll(r.Context(), r.URL.Query().Get("q"), pageSize(r, 20, 100))
		if err != nil {
			s.problemDetail(w, http.StatusBadGateway, "skill_search_failed", err.Error())
			return
		}
		respond(w, http.StatusOK, results)
	})
	mux.HandleFunc("GET /v1/evolution/drafts", s.reviewDraft)
	mux.HandleFunc("POST /v1/evolution/drafts/{id}/apply", s.reviewDraft)
	mux.HandleFunc("POST /v1/evolution/drafts/{id}/dismiss", s.reviewDraft)
}

func (s *server) patchConfig(w http.ResponseWriter, r *http.Request, patch map[string]any) {
	s.mutateConfig(w, r, func(current, security []byte) (*config.Config, error) {
		var base map[string]any
		if err := json.Unmarshal(current, &base); err != nil {
			return nil, err
		}
		if base == nil {
			return nil, errors.New("invalid config object")
		}
		mergeConfig(base, patch)
		data, err := json.Marshal(base)
		if err != nil {
			return nil, err
		}
		return config.ParseControlConfigSnapshot(data, security)
	})
}

func (s *server) configureChannel(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var input map[string]any
	if !readJSON(w, r, &input) {
		return
	}
	if input == nil || name == "" || strings.ContainsAny(name, "/\\ ") {
		problem(w, http.StatusBadRequest, "invalid_channel")
		return
	}
	s.patchConfig(w, r, map[string]any{"channel_list": map[string]any{name: input}})
}

func (s *server) toggleTool(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if input.Enabled == nil {
		problem(w, http.StatusBadRequest, "enabled_required")
		return
	}
	name := r.PathValue("name")
	if name == "web_search" {
		name = "web"
	}
	// Inspect the tool config shape so the route only edits fields understood by config.
	data, _ := json.Marshal(config.DefaultConfig().Tools)
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(data, &raw)
	var tool struct {
		Enabled *bool `json:"enabled"`
	}
	if json.Unmarshal(raw[name], &tool) != nil || tool.Enabled == nil {
		problem(w, http.StatusNotFound, "tool_not_found")
		return
	}
	s.patchConfig(w, r, map[string]any{"tools": map[string]any{name: map[string]bool{"enabled": *input.Enabled}}})
}

func (s *server) skillsLoader() *skills.SkillsLoader {
	return skills.NewSkillsLoader(
		s.options.Agent.GetConfig().WorkspacePath(),
		filepath.Join(s.options.Home, "skills"),
		os.Getenv(config.EnvBuiltinSkills),
	)
}

func (s *server) reviewDraft(w http.ResponseWriter, r *http.Request) {
	runtime := s.options.Agent.EvolutionRuntime()
	if runtime == nil {
		problem(w, http.StatusConflict, "evolution_disabled")
		return
	}
	workspace := s.options.Agent.GetConfig().WorkspacePath()
	if r.Method == http.MethodGet {
		drafts, err := runtime.ListDrafts(workspace)
		if err != nil {
			problem(w, http.StatusInternalServerError, "draft_read_failed")
			return
		}
		slices.Reverse(drafts)
		respond(w, http.StatusOK, drafts)
		return
	}
	var draft evolution.SkillDraft
	var err error
	if strings.HasSuffix(r.URL.Path, "/apply") {
		draft, err = runtime.ApplyDraftByID(r.Context(), workspace, r.PathValue("id"))
	} else {
		draft, err = runtime.DismissDraftByID(r.Context(), workspace, r.PathValue("id"))
	}
	switch {
	case err == nil:
		s.publish(events.KindControlEvolutionDraftUpdated, map[string]any{"id": draft.ID, "status": draft.Status})
		respond(w, http.StatusOK, draft)
	case errors.Is(err, evolution.ErrDraftNotFound):
		problem(w, http.StatusNotFound, "draft_not_found")
	case errors.Is(err, evolution.ErrDraftBusy), errors.Is(err, evolution.ErrDraftClosed):
		problem(w, http.StatusConflict, "draft_unavailable")
	default:
		problem(w, http.StatusInternalServerError, "draft_update_failed")
	}
}
