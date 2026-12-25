package controlapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/credential"
	"github.com/sipeed/picoclaw/pkg/modelregistry"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type deletePreview struct {
	target, revision, actor string
	expires                 time.Time
}

func (s *server) mountRegistry(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/providers", s.accounts)
	mux.HandleFunc("GET /v1/providers/{pid}", s.accounts)
	mux.HandleFunc("POST /v1/providers", s.writeAccount)
	mux.HandleFunc("PATCH /v1/providers/{pid}", s.writeAccount)
	mux.HandleFunc("GET /v1/providers/{pid}/impact", s.impact)
	mux.HandleFunc("DELETE /v1/providers/{pid}", s.deleteRegistryResource)
	mux.HandleFunc("POST /v1/providers/{pid}/keys/{slot}/reveal", s.revealProviderKey)
	mux.HandleFunc("POST /v1/providers/{pid}/test", s.fetchAccount)
	mux.HandleFunc("POST /v1/providers/{pid}/refresh", s.fetchAccount)
	mux.HandleFunc("POST /v1/providers/{pid}/models", s.writeRegistryModel)
	mux.HandleFunc("GET /v1/models", s.listModels)
	mux.HandleFunc("GET /v1/models/eligible", s.listModels)
	mux.HandleFunc("PATCH /v1/models/params", s.globalParams)
	mux.HandleFunc("PATCH /v1/models/by-id/{mid}", s.writeRegistryModel)
	mux.HandleFunc("POST /v1/models/by-id/{mid}/discover", s.discoverModel)
	mux.HandleFunc("GET /v1/models/by-id/{mid}/impact", s.impact)
	mux.HandleFunc("DELETE /v1/models/by-id/{mid}", s.deleteRegistryResource)
	mux.HandleFunc("POST /v1/models/by-id/{mid}/test", s.testRegistryModel)
	mux.HandleFunc("POST /v1/models/by-id/{mid}/release", s.releaseBinding)
	mux.HandleFunc("GET /v1/model-protocols", func(w http.ResponseWriter, r *http.Request) {
		choices := []providers.ModelProviderOption{}
		for _, p := range providers.ModelProviderOptions() {
			if providers.IsHTTPAPIProtocol(p.ID) || p.ID == "elevenlabs" || p.ID == "antigravity" {
				p.CommonModels = nil
				choices = append(choices, p)
			}
		}
		respond(w, 200, map[string]any{"protocols": choices, "secure_storage": credential.CanEncrypt()})
	})
}

func (s *server) accounts(w http.ResponseWriter, r *http.Request) {
	c := s.readConfig(w)
	if c == nil {
		return
	}
	items := modelregistry.Accounts(c)
	if hasScope(principalFrom(r).Device, "admin") {
		w.Header().Set("Cache-Control", "no-store")
		for i := range items {
			if items[i].AuthType == "api_key" && (r.PathValue("pid") == "" || r.PathValue("pid") == items[i].ID) {
				items[i].KeyPreviews = c.RegistryKeyPreviews(items[i].ID)
			}
		}
	}
	if pid := r.PathValue("pid"); pid != "" {
		for _, p := range items {
			if p.ID == pid {
				respond(w, 200, p)
				return
			}
		}
		problem(w, 404, "provider_not_found")
		return
	}
	respond(w, 200, items)
}

// This response must never be part of a settings snapshot or a cache.
func (s *server) revealProviderKey(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	device := principalFrom(r).Device
	if device.ID == "" || device.ID == "anonymous" || !hasScope(device, "admin") {
		problem(w, 403, "forbidden")
		return
	}
	slot, err := strconv.Atoi(r.PathValue("slot"))
	if err != nil || slot < 0 {
		problem(w, 400, "invalid_key_slot")
		return
	}
	cfg := s.readConfig(w)
	if cfg == nil {
		return
	}
	if tag := r.Header.Get("If-Match"); tag == "" {
		problem(w, 428, "config_revision_required")
		return
	} else if tag != w.Header().Get("ETag") {
		problem(w, 412, "config_changed")
		return
	}
	p := cfg.ModelRegistry.Provider(r.PathValue("pid"))
	if p == nil || p.AuthType != "api_key" {
		problem(w, 404, "provider_not_found")
		return
	}
	key, err := cfg.RegistryKeyAt(p.ID, slot)
	if err != nil || key == "" {
		problem(w, 404, "key_unavailable")
		return
	}
	respond(w, 200, map[string]string{"key": key})
}

func normalizeAccountAPIBase(protocol, raw string) string {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(providers.DefaultAPIBaseForProtocol(protocol)), "/")
	}
	if protocol == "antigravity" && base == "" {
		base = "https://cloudcode-pa.googleapis.com"
	}
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" {
		return base
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	return strings.TrimRight(u.String(), "/")
}

func (s *server) writeAccount(w http.ResponseWriter, r *http.Request) {
	var input protocol.AccountInput
	if !readRegistryJSON(w, r, &input) {
		return
	}
	s.applyConfig(w, r, func(c *config.Config) error {
		pid := r.PathValue("pid")
		if p := c.ModelRegistry.Provider(pid); p != nil {
			nextProtocol := p.Protocol
			if input.Protocol != nil {
				nextProtocol = providers.NormalizeProvider(*input.Protocol)
			}
			prevBase := normalizeAccountAPIBase(p.Protocol, p.APIBase)
			nextBase := prevBase
			if input.APIBase != nil {
				nextBase = normalizeAccountAPIBase(nextProtocol, *input.APIBase)
			} else if nextProtocol != p.Protocol && strings.TrimSpace(p.APIBase) == "" {
				nextBase = normalizeAccountAPIBase(nextProtocol, "")
			}
			if config.ProtocolFamily(nextProtocol) != config.ProtocolFamily(p.Protocol) ||
				nextBase != prevBase ||
				input.AuthType != nil && strings.TrimSpace(*input.AuthType) != p.AuthType {
				if refs := s.usage(c, modelregistry.IDs(c.ModelRegistry, pid)); len(refs) > 0 {
					return modelregistry.Conflict("model_in_use", refs)
				}
			}
		}
		id, err := modelregistry.Account(c, pid, input)
		if err == nil {
			w.Header().Set("X-PicoClaw-Resource-ID", id)
		}
		return err
	})
}

func (s *server) listModels(w http.ResponseWriter, r *http.Request) {
	c := s.readConfig(w)
	if c == nil {
		return
	}
	purpose := r.URL.Query().Get("purpose")
	if strings.HasSuffix(r.URL.Path, "/eligible") && !slices.Contains(config.ModelPurposes(), purpose) {
		problem(w, 400, "invalid_purpose")
		return
	}
	respond(w, 200, modelregistry.Models(c, r.URL.Query().Get("provider_id"), purpose))
}

// Reconstruct the catalog from durable, per-account metadata. It is never
// necessary to consult (or update) the legacy address-indexed cache.
func (s *server) catalog(w http.ResponseWriter, r *http.Request) {
	pid := r.URL.Query().Get("provider_id")
	if pid == "" {
		problem(w, 400, "provider_id_required")
		return
	}
	c := s.readConfig(w)
	if c == nil {
		return
	}
	if c.ModelRegistry.Provider(pid) == nil {
		problem(w, 404, "provider_not_found")
		return
	}
	respond(w, 200, modelregistry.Models(c, pid, ""))
}

func (s *server) fetchAccount(w http.ResponseWriter, r *http.Request) {
	pid := r.PathValue("pid")
	c := s.readConfig(w)
	if c == nil {
		return
	}
	p := c.ModelRegistry.Provider(pid)
	if p == nil {
		problem(w, 404, "provider_not_found")
		return
	}
	refresh := strings.HasSuffix(r.URL.Path, "/refresh")
	if !providers.IsModelProviderFetchable(p.Protocol) || p.AuthType == "oauth" {
		problem(w, 400, "account_probe_unsupported")
		return
	}
	key := ""
	if p.AuthType == "api_key" {
		keys := c.RegistryKeys(pid)
		if len(keys) == 0 {
			problem(w, 409, "authentication_unavailable")
			return
		}
		key = keys[0].String()
	}
	nonce := rand.Text()
	if refresh {
		match, want := r.Header.Get("If-Match"), r.URL.Query().Get("expected_version")
		if match == "" && want == "" {
			problem(w, 428, "config_revision_required")
			return
		}
		if match != "" && match != w.Header().Get("ETag") || want != "" && want != strconv.FormatUint(c.Revision, 10) {
			respond(w, 412, map[string]any{"error": "config_changed", "etag": w.Header().Get("ETag"), "version": c.Revision})
			return
		}
		s.config.mu.Lock()
		if s.config.refreshes == nil {
			s.config.refreshes = map[string]string{}
		}
		s.config.refreshes[pid] = nonce
		s.config.mu.Unlock()
		defer func() {
			s.config.mu.Lock()
			if s.config.refreshes[pid] == nonce {
				delete(s.config.refreshes, pid)
			}
			s.config.mu.Unlock()
		}()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	started := time.Now()
	entries, err := upstreamModels(ctx, p.Protocol, p.APIBase, key)
	if err != nil {
		problem(w, 502, "catalog_request_failed")
		return
	}
	if !refresh {
		respond(w, 200, protocol.ModelTestResult{Success: true, LatencyMS: time.Since(started).Milliseconds()})
		return
	}
	catalogs, _ := s.discovery.Discover(ctx)
	s.applyConfig(w, r, func(current *config.Config) error {
		active := current.ModelRegistry.Provider(pid)
		if active == nil || active.Generation != p.Generation || s.config.refreshes[pid] != nonce {
			return modelregistry.Conflict("stale_refresh", nil)
		}
		delete(s.config.refreshes, pid)
		return catalogs.Merge(current, pid, entries, time.Now().UTC())
	})
}

func (s *server) globalParams(w http.ResponseWriter, r *http.Request) {
	var input map[string]json.RawMessage
	if !readRegistryJSON(w, r, &input) {
		return
	}
	s.applyConfig(w, r, func(c *config.Config) error {
		return modelregistry.PatchParams(&c.ModelRegistry.GlobalParams, input, []string{"temperature", "max_tokens", "context_window"})
	})
}

func (s *server) writeRegistryModel(w http.ResponseWriter, r *http.Request) {
	var input protocol.RegistryModelInput
	if !readRegistryJSON(w, r, &input) {
		return
	}
	var catalogs modelregistry.Catalogs
	if r.PathValue("mid") == "" {
		cfg := s.readConfig(w)
		if cfg == nil {
			return
		}
		if !checkRequestVersion(w, r, cfg.Revision) {
			return
		}
		catalogs, _ = s.discovery.Discover(r.Context())
	}
	s.applyConfig(w, r, func(c *config.Config) error {
		if mid := r.PathValue("mid"); mid != "" {
			if input.Enabled != nil && !*input.Enabled {
				if refs := s.usage(c, []string{mid}); len(refs) > 0 {
					return modelregistry.Conflict("model_in_use", refs)
				}
			}
			return modelregistry.Update(c, mid, input)
		}
		id, err := catalogs.Add(c, r.PathValue("pid"), input)
		if err == nil {
			w.Header().Set("X-PicoClaw-Resource-ID", id)
		}
		return err
	})
}

func checkRequestVersion(w http.ResponseWriter, r *http.Request, revision uint64) bool {
	match, want := r.Header.Get("If-Match"), r.URL.Query().Get("expected_version")
	if match == "" && want == "" {
		problem(w, 428, "config_revision_required")
		return false
	}
	if (match != "" && match != w.Header().Get("ETag")) || (want != "" && want != strconv.FormatUint(revision, 10)) {
		respond(w, 412, map[string]any{"error": "config_changed", "etag": w.Header().Get("ETag"), "version": revision})
		return false
	}
	return true
}

func (s *server) discoverModel(w http.ResponseWriter, r *http.Request) {
	cfg := s.readConfig(w)
	if cfg == nil {
		return
	}
	if !checkRequestVersion(w, r, cfg.Revision) {
		return
	}
	mid := r.PathValue("mid")
	m := cfg.ModelRegistry.Model(mid)
	if m == nil {
		problem(w, 404, "model_not_found")
		return
	}
	catalogs, discoveryErr := s.discovery.Discover(r.Context())
	s.applyConfig(w, r, func(c *config.Config) error {
		current := c.ModelRegistry.Model(mid)
		if current == nil {
			return modelregistry.Missing("model")
		}
		if !catalogs.Apply(current) {
			if discoveryErr != nil {
				return &modelregistry.Problem{Status: http.StatusBadGateway, Code: "capability_source_unavailable"}
			}
			return modelregistry.Conflict("capabilities_unknown", nil)
		}
		return nil
	})
}

func parseSessionModelReferencePath(path string) (string, bool) {
	const (
		prefix = "sessions["
		suffix = "].model"
	)
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
		return "", false
	}
	key := path[len(prefix) : len(path)-len(suffix)]
	return key, key != ""
}

func (s *server) releaseBinding(w http.ResponseWriter, r *http.Request) {
	var ref config.ModelReference
	if !readRegistryJSON(w, r, &ref) {
		return
	}
	if ref.ModelID != r.PathValue("mid") || ref.Path == "" || ref.Purpose == "" {
		problem(w, 400, "invalid_reference")
		return
	}
	if sessionKey, ok := parseSessionModelReferencePath(ref.Path); ok {
		s.config.mu.Lock()
		defer s.config.mu.Unlock()
		current, security, err := s.config.snapshot()
		if err != nil {
			problem(w, http.StatusInternalServerError, "config_read_failed")
			return
		}
		match, expected := r.Header.Get("If-Match"), r.URL.Query().Get("expected_version")
		if match == "" && expected == "" {
			problem(w, http.StatusPreconditionRequired, "config_revision_required")
			return
		}
		if (match != "" && match != s.config.etag) || (expected != "" && expected != strconv.FormatUint(s.config.version, 10)) {
			w.Header().Set("ETag", s.config.etag)
			respond(w, http.StatusPreconditionFailed, map[string]any{"error": "config_changed", "etag": s.config.etag, "version": s.config.version})
			return
		}
		if s.options.Agent == nil || !slices.Contains(s.options.Agent.SessionModelReferences(), ref) {
			respond(w, http.StatusConflict, modelregistry.Conflict("reference_changed", nil))
			return
		}
		empty := ""
		if err := s.options.Agent.SetSessionSettings(sessionKey, &empty, nil); err != nil {
			respond(w, http.StatusConflict, modelregistry.Conflict("reference_changed", nil))
			return
		}
		cfg, err := config.ParseControlConfigSnapshot(s.config.path, current, security)
		if err != nil {
			problem(w, http.StatusInternalServerError, "config_read_failed")
			return
		}
		s.configResponse(w, cfg, false)
		return
	}
	s.applyConfig(w, r, func(c *config.Config) error {
		if !c.ReleaseModelReference(ref) {
			return modelregistry.Conflict("reference_changed", nil)
		}
		return nil
	})
}

func (s *server) testRegistryModel(w http.ResponseWriter, r *http.Request) {
	cfg := s.readConfig(w)
	if cfg == nil {
		return
	}
	id := r.PathValue("mid")
	if cfg.ModelRegistry.Model(id) == nil {
		problem(w, 404, "model_not_found")
		return
	}
	mc, err := cfg.GetModelConfig(id)
	if err != nil || providers.UseProblem(mc, config.PurposeChat) != "" {
		problem(w, 409, "model_probe_unavailable")
		return
	}
	s.probeModel(w, r, mc)
}

func (s *server) usage(c *config.Config, ids []string) []config.ModelReference {
	refs := c.ReferencesTo(ids...)
	if s.options.Agent != nil {
		for _, ref := range s.options.Agent.SessionModelReferences() {
			if slices.Contains(ids, ref.ModelID) {
				refs = append(refs, ref)
			}
		}
	}
	return refs
}

func registryTarget(r *http.Request) string { return r.PathValue("pid") + "/" + r.PathValue("mid") }

func (s *server) impact(w http.ResponseWriter, r *http.Request) {
	cfg := s.readConfig(w)
	if cfg == nil {
		return
	}
	pid, mid := r.PathValue("pid"), r.PathValue("mid")
	ids := []string{mid}
	if pid != "" {
		if cfg.ModelRegistry.Provider(pid) == nil {
			problem(w, 404, "provider_not_found")
			return
		}
		ids = modelregistry.IDs(cfg.ModelRegistry, pid)
	} else if cfg.ModelRegistry.Model(mid) == nil {
		problem(w, 404, "model_not_found")
		return
	}
	result := protocol.ModelImpact{ProviderID: pid, ModelID: mid, Count: len(ids), References: s.usage(cfg, ids)}
	if len(result.References) == 0 {
		s.config.mu.Lock()
		if s.config.previews == nil {
			s.config.previews = map[string]deletePreview{}
		}
		now := time.Now()
		for k, v := range s.config.previews {
			if now.After(v.expires) {
				delete(s.config.previews, k)
			}
		}
		if len(s.config.previews) >= 256 {
			s.config.mu.Unlock()
			problem(w, http.StatusTooManyRequests, "too_many_delete_previews")
			return
		}
		result.PreviewID = rand.Text()
		s.config.previews[result.PreviewID] = deletePreview{registryTarget(r), w.Header().Get("ETag"), principalFrom(r).Device.ID, now.Add(5 * time.Minute)}
		s.config.mu.Unlock()
	}
	respond(w, 200, result)
}

func (s *server) deleteRegistryResource(w http.ResponseWriter, r *http.Request) {
	s.applyConfig(w, r, func(c *config.Config) error {
		pid, mid := r.PathValue("pid"), r.PathValue("mid")
		ids := []string{mid}
		if pid != "" {
			ids = modelregistry.IDs(c.ModelRegistry, pid)
		}
		if refs := s.usage(c, ids); len(refs) > 0 {
			return modelregistry.Conflict("model_in_use", refs)
		}
		token := r.URL.Query().Get("preview_id")
		preview, ok := s.config.previews[token]
		if !ok || preview.actor != principalFrom(r).Device.ID || preview.revision != s.config.etag || preview.target != registryTarget(r) || time.Now().After(preview.expires) {
			return modelregistry.Conflict("delete_preview_required", nil)
		}
		delete(s.config.previews, token)
		if err := modelregistry.Delete(c, pid, mid); err != nil {
			return err
		}
		if pid != "" {
			delete(s.config.refreshes, pid)
		}
		return nil
	})
}
