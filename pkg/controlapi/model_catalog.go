package controlapi

import (
	"context"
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

	"github.com/sipeed/picoclaw/pkg/fileutil"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type fetchedCatalog struct {
	ID        string                         `json:"id"`
	Provider  string                         `json:"provider"`
	APIBase   string                         `json:"api_base"`
	FetchedAt time.Time                      `json:"fetched_at"`
	Models    []providers.UpstreamModelEntry `json:"models"`
}

type catalogStore struct {
	mu   sync.Mutex
	path string
}

func (c *catalogStore) load() (map[string]fetchedCatalog, error) {
	items := make(map[string]fetchedCatalog)
	data, err := os.ReadFile(c.path)
	if errors.Is(err, os.ErrNotExist) {
		return items, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, err
	}
	if items == nil {
		items = make(map[string]fetchedCatalog)
	}
	return items, nil
}

func (c *catalogStore) save(catalog *fetchedCatalog, remove string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	items, err := c.load()
	if err != nil {
		return false, err
	}
	if catalog != nil {
		if len(items) >= 64 {
			var oldest fetchedCatalog
			for _, item := range items {
				if oldest.ID == "" || item.FetchedAt.Before(oldest.FetchedAt) {
					oldest = item
				}
			}
			if _, exists := items[catalog.ID]; !exists {
				delete(items, oldest.ID)
			}
		}
		items[catalog.ID] = *catalog
	} else {
		if _, exists := items[remove]; !exists {
			return false, nil
		}
		delete(items, remove)
	}
	data, err := json.Marshal(items)
	if err != nil {
		return false, err
	}
	return true, fileutil.WriteFileAtomic(c.path, data, 0o600)
}

func (s *server) mountModelCatalog(mux *http.ServeMux) {
	catalog := &catalogStore{path: filepath.Join(s.options.Home, "model_catalogs_v1.json")}
	mux.HandleFunc("GET /v1/models/catalog", func(w http.ResponseWriter, r *http.Request) {
		catalog.mu.Lock()
		items, err := catalog.load()
		catalog.mu.Unlock()
		if err != nil {
			s.problemDetail(w, http.StatusInternalServerError, "catalog_read_failed", err.Error())
			return
		}
		entries := make([]fetchedCatalog, 0, len(items))
		for _, item := range items {
			entries = append(entries, item)
		}
		slices.SortFunc(entries, func(a, b fetchedCatalog) int { return b.FetchedAt.Compare(a.FetchedAt) })
		respond(w, http.StatusOK, map[string]any{"entries": entries, "providers": providers.ModelProviderOptions()})
	})
	mux.HandleFunc("DELETE /v1/models/catalog/{id}", func(w http.ResponseWriter, r *http.Request) {
		ok, err := catalog.save(nil, r.PathValue("id"))
		if err != nil {
			s.problemDetail(w, http.StatusInternalServerError, "catalog_write_failed", err.Error())
			return
		}
		if !ok {
			problem(w, http.StatusNotFound, "catalog_not_found")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc(
		"POST /v1/models/fetch",
		func(w http.ResponseWriter, r *http.Request) { s.fetchModels(w, r, catalog) },
	)
}

func (s *server) fetchModels(w http.ResponseWriter, r *http.Request, catalog *catalogStore) {
	var input struct {
		Provider   string `json:"provider"`
		APIBase    string `json:"api_base"`
		APIKey     string `json:"api_key"`
		ModelIndex *int   `json:"model_index"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	provider := providers.NormalizeProvider(input.Provider)
	if !providers.IsModelProviderFetchable(provider) {
		s.problemDetail(
			w,
			http.StatusBadRequest,
			"provider_model_listing_unsupported",
			"This provider does not expose a supported model catalog.",
		)
		return
	}
	base, key := strings.TrimSpace(input.APIBase), strings.TrimSpace(input.APIKey)
	if base == "" {
		base = providers.DefaultAPIBaseForProtocol(provider)
	}
	u, err := modelBaseURL(base)
	if err != nil {
		s.problemDetail(w, http.StatusBadRequest, "invalid_api_base", err.Error())
		return
	}
	base = u.String()
	if key == "" && input.ModelIndex != nil {
		cfg := s.readConfig(w)
		if cfg == nil {
			return
		}
		index := *input.ModelIndex
		if index < 0 || index >= len(cfg.ModelList) {
			s.problemDetail(w, http.StatusNotFound, "model_not_found", "No saved model has that index.")
			return
		}
		model := cfg.ModelList[index]
		protocol := model.Provider
		if protocol == "" {
			protocol, _, _ = strings.Cut(model.Model, "/")
		}
		storedBase := model.APIBase
		if storedBase == "" {
			storedBase = providers.DefaultAPIBaseForProtocol(provider)
		}
		storedURL, parseErr := modelBaseURL(storedBase)
		if parseErr != nil || providers.NormalizeProvider(protocol) != provider || storedURL.String() != base {
			s.problemDetail(
				w,
				http.StatusBadRequest,
				"model_source_mismatch",
				"The saved model uses a different provider or base URL.",
			)
			return
		}
		key = model.APIKey()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	models, err := upstreamModels(ctx, provider, base, key)
	if err != nil {
		secrets := []string{key}
		for _, values := range u.Query() {
			for _, value := range values {
				secrets = append(secrets, value, url.QueryEscape(value))
			}
		}
		s.problemDetail(w, http.StatusBadGateway, "upstream_models_failed", err.Error(), secrets...)
		return
	}
	models = slices.DeleteFunc(
		models,
		func(m providers.UpstreamModelEntry) bool { return strings.TrimSpace(m.ID) == "" },
	)
	entry := fetchedCatalog{
		ID: tokenHash(provider + "\n" + base + "\n" + tokenHash(key))[:24], Provider: provider,
		APIBase: base, FetchedAt: time.Now().UTC(), Models: models,
	}
	if _, err := catalog.save(&entry, ""); err != nil {
		s.problemDetail(w, http.StatusInternalServerError, "catalog_write_failed", err.Error())
		return
	}
	respond(w, http.StatusOK, map[string]any{"models": models, "total": len(models), "catalog_id": entry.ID})
}

func modelBaseURL(base string) (*url.URL, error) {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" ||
		(u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("Provide an HTTP or HTTPS base URL without credentials or a fragment.")
	}
	if _, err := url.ParseQuery(u.RawQuery); err != nil {
		return nil, errors.New("The API base URL has an invalid query string.")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = strings.TrimRight(u.RawPath, "/")
	return u, nil
}

func modelCatalogRedirect(r *http.Request, via []*http.Request) error {
	if len(via) > 3 {
		return errors.New("too many upstream redirects")
	}
	previous := via[len(via)-1].URL
	if r.URL.User != nil || (r.URL.Scheme != "http" && r.URL.Scheme != "https") ||
		(previous.Scheme == "https" && r.URL.Scheme != "https") {
		return errors.New("unsafe upstream redirect")
	}
	if !strings.EqualFold(previous.Host, r.URL.Host) {
		r.Header.Del("Referer")
	}
	if previousRequest := via[len(via)-1]; previousRequest.Header.Get("Authorization") == "" ||
		!strings.EqualFold(previous.Host, r.URL.Host) {
		r.Header.Del("Authorization")
	}
	return nil
}

func upstreamModels(ctx context.Context, provider, base, key string) ([]providers.UpstreamModelEntry, error) {
	u, err := modelBaseURL(base)
	if err != nil {
		return nil, err
	}
	client := &http.Client{CheckRedirect: modelCatalogRedirect}
	if provider != "ollama" && provider != "nearai" {
		if provider == "opencode-go" && !strings.HasSuffix(u.Path, "/v1") {
			u = u.JoinPath("v1")
		}
		h := http.Header{}
		if key != "" {
			h.Set("Authorization", "Bearer "+key)
		}
		return providers.ListUpstreamModels(ctx, u.JoinPath("models").String(), client, h)
	}
	if provider == "ollama" {
		u.Path = strings.TrimSuffix(u.Path, "/v1")
		u.RawPath = strings.TrimSuffix(u.RawPath, "/v1")
		u = u.JoinPath("api", "tags")
	} else {
		u = u.JoinPath("model", "list")
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if key != "" && provider == "nearai" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := client.Do(r)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstream status %d", res.StatusCode)
	}
	var value struct {
		Models []struct {
			Name    string `json:"name"`
			Model   string `json:"model"`
			ModelID string `json:"modelId"`
			OwnedBy string `json:"ownedBy"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&value); err != nil {
		return nil, err
	}
	models := make([]providers.UpstreamModelEntry, 0, len(value.Models))
	for _, m := range value.Models {
		id := m.ModelID
		if id == "" {
			id = m.Name
		}
		if id == "" {
			id = m.Model
		}
		models = append(models, providers.UpstreamModelEntry{ID: id, OwnedBy: m.OwnedBy})
	}
	return models, nil
}
