package controlapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/modelregistry"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type defaultChain struct {
	DefaultModel  string   `json:"default_model"`
	FallbackChain []string `json:"fallback_chain"`
}

func (s *server) readConfig(w http.ResponseWriter) *config.Config {
	s.config.mu.Lock()
	defer s.config.mu.Unlock()
	data, security, err := s.config.snapshot()
	if err == nil {
		var cfg *config.Config
		cfg, err = config.ParseControlConfigSnapshot(s.config.path, data, security)
		if err == nil {
			w.Header().Set("ETag", s.config.etag)
			return cfg
		}
	}
	problem(w, http.StatusInternalServerError, "config_read_failed")
	return nil
}

func (s *server) mountModels(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/models/default-chain", func(w http.ResponseWriter, r *http.Request) {
		if cfg := s.readConfig(w); cfg != nil {
			chain := cfg.Agents.Defaults.ModelFallbacks
			if chain == nil {
				chain = []string{}
			}
			respond(w, 200, defaultChain{cfg.Agents.Defaults.GetModelName(), chain})
		}
	})
	mux.HandleFunc("PUT /v1/models/default-chain", s.setDefaultChain)
	mux.HandleFunc("POST /v1/models/default", s.setDefaultChain)
	s.mountRegistry(mux)
}

func (s *server) setDefaultChain(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Default *string   `json:"default_model"`
		Chain   *[]string `json:"fallback_chain"`
		ID      string    `json:"model_id"`
	}
	if !readRegistryJSON(w, r, &input) {
		return
	}
	s.applyConfig(w, r, func(c *config.Config) error {
		if r.Method == "POST" {
			if strings.TrimSpace(input.ID) == "" || input.Default != nil || input.Chain != nil {
				return modelregistry.Invalid("model_id")
			}
			return modelregistry.SetDefault(c, strings.TrimSpace(input.ID), c.Agents.Defaults.ModelFallbacks)
		}
		if input.Default == nil || input.Chain == nil || input.ID != "" {
			return modelregistry.Invalid("default_chain")
		}
		return modelregistry.SetDefault(c, *input.Default, *input.Chain)
	})
}

func (s *server) probeModel(w http.ResponseWriter, r *http.Request, model *config.ModelConfig) {
	started := time.Now()
	provider, id, err := providers.CreateProviderFromConfig(model)
	if err == nil {
		if stateful, ok := provider.(providers.StatefulProvider); ok {
			defer stateful.Close()
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		_, err = provider.Chat(
			ctx,
			[]providers.Message{{Role: "user", Content: "Reply OK."}},
			nil,
			id,
			map[string]any{"max_tokens": 16},
		)
	}
	result := protocol.ModelTestResult{Success: err == nil, LatencyMS: time.Since(started).Milliseconds()}
	if err != nil {
		result.Error = "model_probe_failed"
	}
	respond(w, http.StatusOK, result)
}
