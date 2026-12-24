package api

import (
	"net/http"
	"strings"

	"github.com/sipeed/picoclaw/pkg/config"
)

// Expose only the registry routes. There is no in-process fallback to the
// retired index API and no proxy to unrestricted Gateway paths.
func (h *Handler) registerModelRoutes(mux *http.ServeMux) {
	for _, route := range []string{
		"GET /models", "GET /models/eligible", "GET /models/catalog", "GET /models/default-chain",
		"PUT /models/default-chain", "POST /models/default", "PATCH /models/params",
		"PATCH /models/by-id/{mid}", "DELETE /models/by-id/{mid}", "POST /models/by-id/{mid}/test", "POST /models/by-id/{mid}/release",
		"GET /models/by-id/{mid}/impact", "PUT /models/by-id/{mid}/declarations",
		"GET /providers", "POST /providers", "GET /providers/{pid}", "PATCH /providers/{pid}", "DELETE /providers/{pid}",
		"POST /providers/{pid}/test", "POST /providers/{pid}/refresh", "GET /providers/{pid}/impact", "POST /providers/{pid}/models",
		"GET /model-protocols", "GET /config/operations/{id}", "GET /oauth/providers", "POST /oauth/login",
		"GET /oauth/flows/{id}", "POST /oauth/flows/{id}/poll", "POST /oauth/logout",
	} {
		method, path, _ := strings.Cut(route, " ")
		mux.HandleFunc(method+" /api"+path, h.serveManagement)
	}
	mux.HandleFunc("GET /oauth/callback", h.serveManagement)
	mux.HandleFunc("GET /api/settings/config", h.serveManagement)
	mux.HandleFunc("PATCH /api/settings/config", h.serveManagement)
}
func (h *Handler) serveManagement(w http.ResponseWriter, r *http.Request) {
	req := r.Clone(r.Context())
	if strings.HasPrefix(req.URL.Path, "/api/") {
		req.URL.Path = "/v1/" + strings.TrimPrefix(strings.TrimPrefix(req.URL.Path, "/api/"), "settings/")
		req.URL.RawPath = ""
	}
	h.management.ServeHTTP(w, req)
}

func probeModelConnectivity(m *config.ModelConfig) bool {
	apiBase := modelProbeAPIBase(m)
	protocol, modelID := splitModel(m)

	switch protocol {
	case "ollama":
		return probeOllamaModel(apiBase, modelID)
	case "vllm", "lmstudio", "gpt4free":
		return probeOpenAICompatibleModel(apiBase, modelID, m.APIKey())
	case "github-copilot":
		return probeTCPService(apiBase)
	case "anthropic", "anthropic-messages", "alibaba-coding-anthropic":
		if hasLocalAPIBase(apiBase) {
			// Local Anthropic-compatible endpoint (for example a proxy): the
			// model listing contract may not be implemented, so only check TCP.
			return probeTCPService(apiBase)
		}
		return probeAnthropicModel(apiBase, modelID, m.APIKey())
	case "claude-cli":
		return probeCommandAvailable("claude")
	case "codex-cli":
		return probeCommandAvailable("codex")
	case "gemini":
		return probeGeminiModel(apiBase, modelID, m.APIKey())
	default:
		// For remote providers (OpenAI, Anthropic, DeepSeek, etc.),
		// make a real GET /models request to verify connectivity and credentials.
		if apiBase != "" {
			return probeOpenAICompatibleModel(apiBase, modelID, m.APIKey())
		}
		return false
	}
}
