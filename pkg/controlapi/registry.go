package controlapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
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
	mux.HandleFunc("POST /v1/providers/{pid}/test", s.fetchAccount)
	mux.HandleFunc("POST /v1/providers/{pid}/refresh", s.fetchAccount)
	mux.HandleFunc("POST /v1/providers/{pid}/models", s.writeRegistryModel)
	mux.HandleFunc("GET /v1/models", s.listModels)
	mux.HandleFunc("GET /v1/models/eligible", s.listModels)
	mux.HandleFunc("PATCH /v1/models/params", s.globalParams)
	mux.HandleFunc("PATCH /v1/models/by-id/{mid}", s.writeRegistryModel)
	mux.HandleFunc("PUT /v1/models/by-id/{mid}/declarations", s.declarations)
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

func (s *server) writeAccount(w http.ResponseWriter, r *http.Request) {
	var input protocol.AccountInput
	if !readRegistryJSON(w, r, &input) {
		return
	}
	s.applyConfig(w, r, func(c *config.Config) error {
		pid := r.PathValue("pid")
		if p := c.ModelRegistry.Provider(pid); p != nil {
			if input.Protocol != nil && *input.Protocol != p.Protocol || input.APIBase != nil && strings.TrimRight(*input.APIBase, "/") != p.APIBase || input.AuthType != nil && *input.AuthType != p.AuthType {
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
	s.applyConfig(w, r, func(current *config.Config) error {
		active := current.ModelRegistry.Provider(pid)
		if active == nil || active.Generation != p.Generation || s.config.refreshes[pid] != nonce {
			return modelregistry.Conflict("stale_refresh", nil)
		}
		delete(s.config.refreshes, pid)
		return modelregistry.Merge(current, pid, entries, time.Now().UTC())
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
	s.applyConfig(w, r, func(c *config.Config) error {
		if mid := r.PathValue("mid"); mid != "" {
			if input.Enabled != nil && !*input.Enabled {
				if refs := s.usage(c, []string{mid}); len(refs) > 0 {
					return modelregistry.Conflict("model_in_use", refs)
				}
			}
			return modelregistry.Update(c, mid, input)
		}
		id, err := modelregistry.Add(c, r.PathValue("pid"), input)
		if err == nil {
			w.Header().Set("X-PicoClaw-Resource-ID", id)
		}
		return err
	})
}

func (s *server) declarations(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Declarations map[string]string `json:"declarations"`
	}
	if !readRegistryJSON(w, r, &in) {
		return
	}
	if in.Declarations == nil {
		problem(w, 400, "declarations_required")
		return
	}
	s.applyConfig(w, r, func(c *config.Config) error {
		return modelregistry.Declare(c, r.PathValue("mid"), in.Declarations, principalFrom(r).Device.ID)
	})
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
		defer s.config.mu.Unlock()
		if s.config.previews == nil {
			s.config.previews = map[string]deletePreview{}
		}
		for k, v := range s.config.previews {
			if time.Now().After(v.expires) || len(s.config.previews) >= 256 {
				delete(s.config.previews, k)
			}
		}
		result.PreviewID = rand.Text()
		s.config.previews[result.PreviewID] = deletePreview{registryTarget(r), w.Header().Get("ETag"), principalFrom(r).Device.ID, time.Now().Add(5 * time.Minute)}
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
		return modelregistry.Delete(c, pid, mid)
	})
}
