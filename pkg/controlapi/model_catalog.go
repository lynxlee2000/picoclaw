package controlapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/sipeed/picoclaw/pkg/providers"
)

func (s *server) mountModelCatalog(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/models/catalog", s.catalog)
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
	const maxBody = 4 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		return nil, errors.New("incomplete model catalog")
	}
	var value struct {
		Models   []json.RawMessage `json:"models"`
		HasMore  bool              `json:"has_more"`
		NextPage string            `json:"next_page_token"`
	}
	if json.Unmarshal(body, &value) != nil || value.Models == nil || value.HasMore || value.NextPage != "" {
		return nil, errors.New("invalid or incomplete model catalog")
	}
	models := make([]providers.UpstreamModelEntry, 0, len(value.Models))
	for _, raw := range value.Models {
		var item providers.UpstreamModelEntry
		var ids struct {
			Model   string `json:"model"`
			ModelID string `json:"modelId"`
			OwnedBy string `json:"ownedBy"`
		}
		if json.Unmarshal(raw, &item) != nil || json.Unmarshal(raw, &ids) != nil {
			return nil, errors.New("invalid model entry")
		}
		if ids.ModelID != "" {
			item.ID = ids.ModelID
		}
		if item.ID == "" {
			item.ID = item.Name
		}
		if item.ID == "" {
			item.ID = ids.Model
		}
		if item.OwnedBy == "" {
			item.OwnedBy = ids.OwnedBy
		}
		models = append(models, item)
	}
	return models, nil
}
