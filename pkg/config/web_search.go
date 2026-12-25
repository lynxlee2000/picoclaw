package config

import (
	"strings"

	"github.com/sipeed/picoclaw/pkg/config/schema"
)

// WebSearchProviderSettings is the editable configuration of one web-search
// provider. Secret values are never populated on read; APIKeySet only reports
// whether a credential is stored.
type WebSearchProviderSettings = schema.WebSearchProviderSettings

// WebSearchProviderNames returns the selectable web-search provider IDs.
//
// The returned slice is shared and must be treated as read-only.
func WebSearchProviderNames() []string {
	return schema.WebSearchProviderNames()
}

// NormalizeWebSearchProviderName canonicalizes a provider name from the API.
// "auto" and "multi" are virtual providers and are accepted as-is.
func NormalizeWebSearchProviderName(provider string) (string, bool) {
	return schema.NormalizeWebSearchProviderName(provider)
}

// SearchProviderSettings returns the editable settings of a provider. The
// secure values are represented by APIKeySet only.
func (w *WebToolsConfig) SearchProviderSettings(name string) (WebSearchProviderSettings, bool) {
	switch name {
	case "sogou":
		return WebSearchProviderSettings{
			Enabled:    w.Sogou.Enabled,
			MaxResults: w.Sogou.MaxResults,
		}, true
	case "duckduckgo":
		return WebSearchProviderSettings{
			Enabled:    w.DuckDuckGo.Enabled,
			MaxResults: w.DuckDuckGo.MaxResults,
		}, true
	case "gemini":
		return WebSearchProviderSettings{
			Enabled:    w.Gemini.Enabled,
			MaxResults: w.Gemini.MaxResults,
			Model:      w.Gemini.Model,
			APIKeySet:  w.Gemini.APIKey.String() != "",
		}, true
	case "brave":
		return WebSearchProviderSettings{
			Enabled:    w.Brave.Enabled,
			MaxResults: w.Brave.MaxResults,
			APIKeySet:  len(w.Brave.APIKeys.Values()) > 0,
		}, true
	case "tavily":
		return WebSearchProviderSettings{
			Enabled:    w.Tavily.Enabled,
			MaxResults: w.Tavily.MaxResults,
			BaseURL:    w.Tavily.BaseURL,
			APIKeySet:  len(w.Tavily.APIKeys.Values()) > 0,
		}, true
	case "kagi":
		return WebSearchProviderSettings{
			Enabled:    w.Kagi.Enabled,
			MaxResults: w.Kagi.MaxResults,
			BaseURL:    w.Kagi.BaseURL,
			APIKeySet:  len(w.Kagi.APIKeys.Values()) > 0,
		}, true
	case "keenable":
		return WebSearchProviderSettings{
			Enabled:    w.Keenable.Enabled,
			MaxResults: w.Keenable.MaxResults,
			BaseURL:    w.Keenable.BaseURL,
			APIKeySet:  len(w.Keenable.APIKeys.Values()) > 0,
		}, true
	case "perplexity":
		return WebSearchProviderSettings{
			Enabled:    w.Perplexity.Enabled,
			MaxResults: w.Perplexity.MaxResults,
			APIKeySet:  len(w.Perplexity.APIKeys.Values()) > 0,
		}, true
	case "searxng":
		return WebSearchProviderSettings{
			Enabled:    w.SearXNG.Enabled,
			MaxResults: w.SearXNG.MaxResults,
			BaseURL:    w.SearXNG.BaseURL,
		}, true
	case "glm_search":
		return WebSearchProviderSettings{
			Enabled:    w.GLMSearch.Enabled,
			MaxResults: w.GLMSearch.MaxResults,
			BaseURL:    w.GLMSearch.BaseURL,
			APIKeySet:  w.GLMSearch.APIKey.String() != "",
		}, true
	case "baidu_search":
		return WebSearchProviderSettings{
			Enabled:    w.BaiduSearch.Enabled,
			MaxResults: w.BaiduSearch.MaxResults,
			BaseURL:    w.BaiduSearch.BaseURL,
			APIKeySet:  w.BaiduSearch.APIKey.String() != "",
		}, true
	default:
		return WebSearchProviderSettings{}, false
	}
}

// SetSearchProviderSettings applies editable provider settings. An omitted
// APIKey/APIKeys keeps the stored credential; an explicit empty APIKeys slice
// clears the list.
func (w *WebToolsConfig) SetSearchProviderSettings(name string, s WebSearchProviderSettings) bool {
	switch name {
	case "sogou":
		w.Sogou.Enabled = s.Enabled
		w.Sogou.MaxResults = s.MaxResults
	case "duckduckgo":
		w.DuckDuckGo.Enabled = s.Enabled
		w.DuckDuckGo.MaxResults = s.MaxResults
	case "gemini":
		w.Gemini.Enabled = s.Enabled
		w.Gemini.MaxResults = s.MaxResults
		w.Gemini.Model = strings.TrimSpace(s.Model)
		if key := strings.TrimSpace(s.APIKey); key != "" {
			w.Gemini.APIKey = *NewSecureString(key)
		} else if s.APIKeys != nil && len(s.APIKeys) == 0 {
			w.Gemini.APIKey = SecureString{}
		}
	case "brave":
		w.Brave.Enabled = s.Enabled
		w.Brave.MaxResults = s.MaxResults
		if keys, ok := normalizeWebSearchAPIKeys(s.APIKeys, s.APIKey); ok {
			w.Brave.SetAPIKeys(keys)
		}
	case "tavily":
		w.Tavily.Enabled = s.Enabled
		w.Tavily.MaxResults = s.MaxResults
		nextBase := strings.TrimSpace(s.BaseURL)
		baseChanged := nextBase != strings.TrimSpace(w.Tavily.BaseURL)
		w.Tavily.BaseURL = nextBase
		if keys, ok := normalizeWebSearchAPIKeys(s.APIKeys, s.APIKey); ok {
			w.Tavily.SetAPIKeys(keys)
		} else if baseChanged {
			w.Tavily.SetAPIKeys(nil)
		}
	case "kagi":
		w.Kagi.Enabled = s.Enabled
		w.Kagi.MaxResults = s.MaxResults
		nextBase := strings.TrimSpace(s.BaseURL)
		baseChanged := nextBase != strings.TrimSpace(w.Kagi.BaseURL)
		w.Kagi.BaseURL = nextBase
		if keys, ok := normalizeWebSearchAPIKeys(s.APIKeys, s.APIKey); ok {
			w.Kagi.SetAPIKeys(keys)
		} else if baseChanged {
			w.Kagi.SetAPIKeys(nil)
		}
	case "keenable":
		w.Keenable.Enabled = s.Enabled
		w.Keenable.MaxResults = s.MaxResults
		nextBase := strings.TrimSpace(s.BaseURL)
		baseChanged := nextBase != strings.TrimSpace(w.Keenable.BaseURL)
		w.Keenable.BaseURL = nextBase
		if keys, ok := normalizeWebSearchAPIKeys(s.APIKeys, s.APIKey); ok {
			w.Keenable.SetAPIKeys(keys)
		} else if baseChanged {
			w.Keenable.SetAPIKeys(nil)
		}
	case "perplexity":
		w.Perplexity.Enabled = s.Enabled
		w.Perplexity.MaxResults = s.MaxResults
		if keys, ok := normalizeWebSearchAPIKeys(s.APIKeys, s.APIKey); ok {
			w.Perplexity.APIKeys = SimpleSecureStrings(keys...)
		}
	case "searxng":
		w.SearXNG.Enabled = s.Enabled
		w.SearXNG.MaxResults = s.MaxResults
		w.SearXNG.BaseURL = strings.TrimSpace(s.BaseURL)
	case "glm_search":
		w.GLMSearch.Enabled = s.Enabled
		w.GLMSearch.MaxResults = s.MaxResults
		nextBase := strings.TrimSpace(s.BaseURL)
		baseChanged := nextBase != strings.TrimSpace(w.GLMSearch.BaseURL)
		w.GLMSearch.BaseURL = nextBase
		if key := strings.TrimSpace(s.APIKey); key != "" {
			w.GLMSearch.APIKey = *NewSecureString(key)
		} else if baseChanged || (s.APIKeys != nil && len(s.APIKeys) == 0) {
			w.GLMSearch.APIKey = SecureString{}
		}
	case "baidu_search":
		w.BaiduSearch.Enabled = s.Enabled
		w.BaiduSearch.MaxResults = s.MaxResults
		nextBase := strings.TrimSpace(s.BaseURL)
		baseChanged := nextBase != strings.TrimSpace(w.BaiduSearch.BaseURL)
		w.BaiduSearch.BaseURL = nextBase
		if key := strings.TrimSpace(s.APIKey); key != "" {
			w.BaiduSearch.APIKey = *NewSecureString(key)
		} else if baseChanged || (s.APIKeys != nil && len(s.APIKeys) == 0) {
			w.BaiduSearch.APIKey = SecureString{}
		}
	default:
		return false
	}
	return true
}

func normalizeWebSearchAPIKeys(apiKeys []string, apiKey string) ([]string, bool) {
	if apiKeys != nil {
		keys := make([]string, 0, len(apiKeys))
		seen := make(map[string]struct{}, len(apiKeys))
		for _, key := range apiKeys {
			trimmed := strings.TrimSpace(key)
			if trimmed == "" {
				continue
			}
			if _, ok := seen[trimmed]; ok {
				continue
			}
			seen[trimmed] = struct{}{}
			keys = append(keys, trimmed)
		}
		return keys, true
	}
	if trimmed := strings.TrimSpace(apiKey); trimmed != "" {
		return []string{trimmed}, true
	}
	return nil, false
}
