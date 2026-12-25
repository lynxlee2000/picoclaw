package integrationtools

import (
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/sipeed/picoclaw/pkg/config"
)

// WebSearchProviderMeta describes a web-search provider entry exposed to
// control-plane and Web UI clients.
type WebSearchProviderMeta struct {
	ID           string
	Label        string
	RequiresAuth bool
}

// WebSearchProviderOption is one provider status row in WebSearchConfigResponse.
type WebSearchProviderOption struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	Configured   bool   `json:"configured"`
	Current      bool   `json:"current"`
	RequiresAuth bool   `json:"requires_auth"`
}

// WebSearchConfigResponse is the shared wire view of web-search settings.
type WebSearchConfigResponse struct {
	Provider         string                                      `json:"provider"`
	CurrentService   string                                      `json:"current_service"`
	MultiConcurrency int                                         `json:"multi_concurrency"`
	PreferNative     bool                                        `json:"prefer_native"`
	Proxy            string                                      `json:"proxy,omitempty"`
	Providers        []WebSearchProviderOption                   `json:"providers"`
	Settings         map[string]config.WebSearchProviderSettings `json:"settings"`
}

// WebSearchConfigRequest is the shared write payload for web-search settings.
type WebSearchConfigRequest struct {
	Provider         string                                      `json:"provider"`
	MultiConcurrency *int                                        `json:"multi_concurrency,omitempty"`
	PreferNative     bool                                        `json:"prefer_native"`
	Proxy            string                                      `json:"proxy"`
	Settings         map[string]config.WebSearchProviderSettings `json:"settings"`
}

// WebSearchValidationError identifies a client validation error by machine code.
type WebSearchValidationError struct {
	Code string
}

func (e *WebSearchValidationError) Error() string { return e.Code }

// WebSearchProviderCatalog is the single source of truth for selectable
// web-search providers and display metadata across Control API and Web UI.
var WebSearchProviderCatalog = []WebSearchProviderMeta{
	{ID: "auto", Label: "Auto"},
	{ID: "multi", Label: "Multi"},
	{ID: "sogou", Label: "Sogou"},
	{ID: "duckduckgo", Label: "DuckDuckGo"},
	{ID: "gemini", Label: "Gemini (Google Search)", RequiresAuth: true},
	{ID: "brave", Label: "Brave Search", RequiresAuth: true},
	{ID: "tavily", Label: "Tavily", RequiresAuth: true},
	{ID: "kagi", Label: "Kagi Search", RequiresAuth: true},
	{ID: "keenable", Label: "Keenable"},
	{ID: "perplexity", Label: "Perplexity", RequiresAuth: true},
	{ID: "searxng", Label: "SearXNG"},
	{ID: "glm_search", Label: "GLM Search", RequiresAuth: true},
	{ID: "baidu_search", Label: "Baidu Search", RequiresAuth: true},
}

// ResolveCurrentWebSearchProvider returns the active web-search provider name
// for cfg, or "" if web search is disabled or no provider is ready.
func ResolveCurrentWebSearchProvider(cfg *config.Config) string {
	if cfg == nil || !cfg.Tools.IsToolEnabled("web") {
		return ""
	}
	selected, err := ResolveWebSearchProviderName(WebSearchToolOptionsFromConfig(cfg), "")
	if err != nil {
		return ""
	}
	return selected
}

// BuildWebSearchConfig constructs the redacted view of cfg.Tools.Web.
func BuildWebSearchConfig(cfg *config.Config) WebSearchConfigResponse {
	opts := WebSearchToolOptionsFromConfig(cfg)
	current := ResolveCurrentWebSearchProvider(cfg)

	names := config.WebSearchProviderNames()
	settings := make(map[string]config.WebSearchProviderSettings, len(names))
	for _, name := range names {
		if providerSettings, ok := cfg.Tools.Web.SearchProviderSettings(name); ok {
			settings[name] = providerSettings
		}
	}

	providers := make([]WebSearchProviderOption, 0, len(WebSearchProviderCatalog))
	for _, meta := range WebSearchProviderCatalog {
		option := WebSearchProviderOption{
			ID:           meta.ID,
			Label:        meta.Label,
			RequiresAuth: meta.RequiresAuth,
		}
		switch meta.ID {
		case "auto":
			option.Configured = current != ""
			option.Current = cfg.Tools.Web.Provider == "" || cfg.Tools.Web.Provider == "auto"
		case "multi":
			option.Configured = WebSearchProviderReady(opts, meta.ID)
			option.Current = cfg.Tools.Web.Provider == "multi"
		default:
			option.Configured = WebSearchProviderReady(opts, meta.ID)
			option.Current = current == meta.ID
		}
		providers = append(providers, option)
	}

	provider := cfg.Tools.Web.Provider
	if provider == "" {
		provider = "auto"
	}
	return WebSearchConfigResponse{
		Provider:         provider,
		CurrentService:   current,
		MultiConcurrency: cfg.Tools.Web.MultiConcurrency,
		PreferNative:     cfg.Tools.Web.PreferNative,
		Proxy:            cfg.Tools.Web.Proxy,
		Providers:        providers,
		Settings:         settings,
	}
}

// ValidateAndApplyWebSearchConfig validates req and mutates cfg.Tools.Web.
// Validation errors are returned as *WebSearchValidationError.
func ValidateAndApplyWebSearchConfig(cfg *config.Config, req WebSearchConfigRequest) error {
	if cfg == nil {
		return errors.New("config is required")
	}
	provider, ok := config.NormalizeWebSearchProviderName(req.Provider)
	if !ok {
		return &WebSearchValidationError{Code: "invalid_web_search_provider"}
	}
	proxy := strings.TrimSpace(req.Proxy)
	if proxy != "" {
		u, err := url.Parse(proxy)
		if err != nil || u.Host == "" || !slices.Contains([]string{"http", "https", "socks5", "socks5h"}, strings.ToLower(u.Scheme)) {
			return &WebSearchValidationError{Code: "invalid_web_search_proxy"}
		}
	}
	if req.MultiConcurrency != nil && (*req.MultiConcurrency < 0 || *req.MultiConcurrency > 16) {
		return &WebSearchValidationError{Code: "invalid_multi_concurrency"}
	}
	knownProviders := config.WebSearchProviderNames()
	for name, settings := range req.Settings {
		if !slices.Contains(knownProviders, name) {
			return &WebSearchValidationError{Code: "invalid_web_search_provider"}
		}
		if settings.MaxResults < 0 || settings.MaxResults > 100 {
			return &WebSearchValidationError{Code: "invalid_max_results"}
		}
		if baseURL := strings.TrimSpace(settings.BaseURL); baseURL != "" {
			u, err := url.Parse(baseURL)
			if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" ||
				(strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") {
				return &WebSearchValidationError{Code: "invalid_base_url"}
			}
		}
	}

	cfg.Tools.Web.Provider = provider
	if req.MultiConcurrency != nil {
		cfg.Tools.Web.MultiConcurrency = *req.MultiConcurrency
	}
	cfg.Tools.Web.PreferNative = req.PreferNative
	cfg.Tools.Web.Proxy = proxy
	for name, settings := range req.Settings {
		cfg.Tools.Web.SetSearchProviderSettings(name, settings)
	}
	return nil
}

// ValidateToolToggle validates a tool state toggle target against the catalog.
// It returns a machine error code and HTTP status when invalid.
func ValidateToolToggle(name string, write *bool) (status int, code string) {
	if write != nil && name != "self" {
		return 400, "write_only_supported_for_self"
	}
	var known, readOnly bool
	for _, spec := range config.ToolCatalog() {
		if spec.Name == name || spec.Key() == name {
			known = true
			readOnly = spec.ReadOnly
			break
		}
	}
	if !known {
		if name != "skills" && name != "mcp" && name != "media_cleanup" && name != "web" {
			return 404, "tool_not_found"
		}
	}
	if readOnly {
		return 400, "tool_read_only"
	}
	return 0, ""
}
