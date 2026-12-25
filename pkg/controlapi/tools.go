package controlapi

import (
	"errors"
	"net/http"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/tools"
	integrationtools "github.com/sipeed/picoclaw/pkg/tools/integration"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
)

type toolCatalogItem struct {
	config.ToolSupportItem
	Parameters []toolshared.ParameterSummary `json:"parameters,omitempty"`
}

type toolCatalogResponse struct {
	Tools []toolCatalogItem `json:"tools"`
}

type (
	webSearchProviderOption = integrationtools.WebSearchProviderOption
	webSearchConfigResponse = integrationtools.WebSearchConfigResponse
	webSearchConfigRequest  = integrationtools.WebSearchConfigRequest
)

func (s *server) mountTools(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/tools", func(w http.ResponseWriter, r *http.Request) {
		if cfg := s.readConfig(w); cfg != nil {
			respond(w, http.StatusOK, cfg.Tools)
		}
	})
	mux.HandleFunc("GET /v1/tools/catalog", s.handleToolsCatalog)
	mux.HandleFunc("PUT /v1/tools/{name}/state", s.toggleTool)
	mux.HandleFunc("GET /v1/tools/web-search", s.handleGetWebSearchConfig)
	mux.HandleFunc("PUT /v1/tools/web-search", s.handleUpdateWebSearchConfig)
}

func (s *server) handleToolsCatalog(w http.ResponseWriter, r *http.Request) {
	cfg := s.readConfig(w)
	if cfg == nil {
		return
	}
	var registry *tools.ToolRegistry
	if s.options.Agent != nil && s.options.Agent.GetRegistry() != nil {
		if agent := s.options.Agent.GetRegistry().GetDefaultAgent(); agent != nil {
			registry = agent.Tools
		}
	}
	support := config.BuildToolSupport(cfg)
	items := make([]toolCatalogItem, 0, len(support))
	for _, entry := range support {
		item := toolCatalogItem{ToolSupportItem: entry}
		if registry != nil {
			if registered, ok := registry.Get(entry.Name); ok && registered != nil {
				if params := toolshared.SummarizeParameters(registered.Parameters(), nil); len(params) > 0 {
					item.Parameters = params
				}
			}
		}
		items = append(items, item)
	}
	respond(w, http.StatusOK, toolCatalogResponse{Tools: items})
}

func (s *server) toggleTool(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Enabled *bool `json:"enabled"`
		Write   *bool `json:"write,omitempty"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if input.Enabled == nil {
		problem(w, http.StatusBadRequest, "enabled_required")
		return
	}
	name := r.PathValue("name")
	if status, code := integrationtools.ValidateToolToggle(name, input.Write); code != "" {
		problem(w, status, code)
		return
	}
	s.applyConfig(w, r, func(cfg *config.Config) error {
		if err := cfg.SetToolEnabled(name, *input.Enabled); err != nil {
			return &configError{http.StatusBadRequest, "invalid_tool_state"}
		}
		if name == "self" && input.Write != nil {
			cfg.Tools.Self.Write = *input.Write
		}
		return nil
	})
}

func (s *server) handleGetWebSearchConfig(w http.ResponseWriter, r *http.Request) {
	cfg := s.readConfig(w)
	if cfg == nil {
		return
	}
	respond(w, http.StatusOK, integrationtools.BuildWebSearchConfig(cfg))
}

func (s *server) handleUpdateWebSearchConfig(w http.ResponseWriter, r *http.Request) {
	var req webSearchConfigRequest
	if !readJSON(w, r, &req) {
		return
	}
	s.applyConfig(w, r, func(cfg *config.Config) error {
		if err := integrationtools.ValidateAndApplyWebSearchConfig(cfg, req); err != nil {
			var validationErr *integrationtools.WebSearchValidationError
			if errors.As(err, &validationErr) {
				return &configError{http.StatusBadRequest, validationErr.Code}
			}
			return &configError{http.StatusBadRequest, "invalid_web_search_config"}
		}
		return nil
	})
}
