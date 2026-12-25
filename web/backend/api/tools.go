package api

import (
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	integrationtools "github.com/sipeed/picoclaw/pkg/tools/integration"
)

type toolSupportItem = config.ToolSupportItem

type toolSupportResponse struct {
	Tools []toolSupportItem `json:"tools"`
}

type (
	webSearchProviderOption = integrationtools.WebSearchProviderOption
	webSearchProviderConfig = config.WebSearchProviderSettings
	webSearchConfigResponse = integrationtools.WebSearchConfigResponse
	webSearchConfigRequest  = integrationtools.WebSearchConfigRequest
)

var webSearchProviderCatalog = integrationtools.WebSearchProviderCatalog

func (h *Handler) registerToolRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tools", h.handleListTools)
	mux.HandleFunc("PUT /api/tools/{name}/state", h.handleUpdateToolState)
	mux.HandleFunc("GET /api/tools/web-search-config", h.handleGetWebSearchConfig)
	mux.HandleFunc("PUT /api/tools/web-search-config", h.handleUpdateWebSearchConfig)
	mux.HandleFunc("GET /api/tools/web-search", h.handleGetWebSearchConfig)
	mux.HandleFunc("PUT /api/tools/web-search", h.handleUpdateWebSearchConfig)
}

func (h *Handler) handleListTools(w http.ResponseWriter, r *http.Request) {
	rec := h.serveManagementRecorded(r, "/v1/tools/catalog")
	copyResponseHeaders(w.Header(), rec.header)
	w.WriteHeader(rec.status)
	_, _ = w.Write(rec.body.Bytes())
}

func (h *Handler) ensureLocalToolsIfMatch(r *http.Request) {
	if r.Header.Get("If-Match") != "" || r.URL.Query().Get("expected_version") != "" || r.Header.Get("Authorization") != "" {
		return
	}
	probe, err := http.NewRequestWithContext(r.Context(), http.MethodGet, "http://localhost/v1/tools/catalog", http.NoBody)
	if err != nil {
		return
	}
	rec := h.serveManagementRecorded(probe, "/v1/tools/catalog")
	if tag := rec.header.Get("ETag"); tag != "" {
		r.Header.Set("If-Match", tag)
	}
}

func (h *Handler) handleUpdateToolState(w http.ResponseWriter, r *http.Request) {
	req := r.Clone(r.Context())
	h.ensureLocalToolsIfMatch(req)
	targetPath := "/v1/tools/" + url.PathEscape(r.PathValue("name")) + "/state"
	rec := h.serveManagementRecorded(req, targetPath)
	copyResponseHeaders(w.Header(), rec.header)
	if rec.status >= 300 {
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body.Bytes())
		return
	}
	payload := map[string]any{"status": "ok"}
	if rec.status == http.StatusAccepted {
		var env protocol.ConfigEnvelope
		if json.Unmarshal(rec.body.Bytes(), &env) == nil && env.Operation != nil {
			payload["operation"] = env.Operation
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(rec.status)
	_ = json.NewEncoder(w).Encode(payload)
}

func buildToolSupport(cfg *config.Config) []toolSupportItem {
	return config.BuildToolSupport(cfg)
}

func (h *Handler) handleGetWebSearchConfig(w http.ResponseWriter, r *http.Request) {
	rec := h.serveManagementRecorded(r, "/v1/tools/web-search")
	copyResponseHeaders(w.Header(), rec.header)
	w.WriteHeader(rec.status)
	_, _ = w.Write(rec.body.Bytes())
}

func (h *Handler) handleUpdateWebSearchConfig(w http.ResponseWriter, r *http.Request) {
	req := r.Clone(r.Context())
	h.ensureLocalToolsIfMatch(req)
	rec := h.serveManagementRecorded(req, "/v1/tools/web-search")
	copyResponseHeaders(w.Header(), rec.header)
	if rec.status >= 300 {
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body.Bytes())
		return
	}
	getReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, "http://localhost/v1/tools/web-search", http.NoBody)
	if err != nil {
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body.Bytes())
		return
	}
	if auth := r.Header.Get("Authorization"); auth != "" {
		getReq.Header.Set("Authorization", auth)
	}
	viewRec := h.serveManagementRecorded(getReq, "/v1/tools/web-search")
	if viewRec.status != http.StatusOK {
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body.Bytes())
		return
	}
	if rec.status == http.StatusAccepted {
		var view webSearchConfigResponse
		var env protocol.ConfigEnvelope
		if json.Unmarshal(viewRec.body.Bytes(), &view) == nil {
			_ = json.Unmarshal(rec.body.Bytes(), &env)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(struct {
				webSearchConfigResponse
				Operation *protocol.ApplyStatus `json:"operation,omitempty"`
			}{
				webSearchConfigResponse: view,
				Operation:               env.Operation,
			})
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(rec.status)
	_, _ = w.Write(viewRec.body.Bytes())
}

func buildWebSearchConfigResponse(cfg *config.Config) webSearchConfigResponse {
	return integrationtools.BuildWebSearchConfig(cfg)
}

func resolveCurrentWebSearchProvider(cfg *config.Config) string {
	return integrationtools.ResolveCurrentWebSearchProvider(cfg)
}
