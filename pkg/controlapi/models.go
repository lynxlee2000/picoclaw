package controlapi

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type modelInput struct {
	config.ModelConfig
	APIKey string `json:"api_key"`
}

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
		cfg, err = config.ParseControlConfigSnapshot(data, security)
		if err == nil {
			w.Header().Set("ETag", s.config.etag)
			return cfg
		}
	}
	problem(w, http.StatusInternalServerError, "config_read_failed")
	return nil
}

func (s *server) mountModels(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		if cfg := s.readConfig(w); cfg != nil {
			respond(w, http.StatusOK, cfg.ModelList)
		}
	})
	mux.HandleFunc("POST /v1/models", s.changeModel)
	mux.HandleFunc("PUT /v1/models/{index}", s.changeModel)
	mux.HandleFunc("DELETE /v1/models/{index}", s.changeModel)
	mux.HandleFunc("GET /v1/models/default-chain", func(w http.ResponseWriter, r *http.Request) {
		if cfg := s.readConfig(w); cfg != nil {
			respond(
				w,
				http.StatusOK,
				defaultChain{cfg.Agents.Defaults.GetModelName(), cfg.Agents.Defaults.ModelFallbacks},
			)
		}
	})
	mux.HandleFunc("PUT /v1/models/default-chain", s.setDefaultChain)
	mux.HandleFunc("POST /v1/models/default", s.setDefaultChain)
	mux.HandleFunc("POST /v1/models/{index}/test", func(w http.ResponseWriter, r *http.Request) {
		cfg := s.readConfig(w)
		if cfg == nil {
			return
		}
		index := parseModelIndex(r)
		if index < 0 || index >= len(cfg.ModelList) {
			problem(w, http.StatusNotFound, "model_not_found")
			return
		}
		s.probeModel(w, r, cfg.ModelList[index])
	})
	mux.HandleFunc("POST /v1/models/test-inline", func(w http.ResponseWriter, r *http.Request) {
		var input modelInput
		if !readJSON(w, r, &input) {
			return
		}
		if input.APIKey != "" {
			input.SetAPIKey(input.APIKey)
		}
		s.probeModel(w, r, &input.ModelConfig)
	})
}

func parseModelIndex(r *http.Request) int {
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		return -1
	}
	return index
}

func (s *server) changeModel(w http.ResponseWriter, r *http.Request) {
	var input modelInput
	if r.Method != http.MethodDelete {
		if !readJSON(w, r, &input) {
			return
		}
		input.ModelName, input.Model = strings.TrimSpace(input.ModelName), strings.TrimSpace(input.Model)
		if input.ModelName == "" || input.Model == "" {
			problem(w, http.StatusBadRequest, "model_name_and_model_required")
			return
		}
		if input.APIKey != "" {
			input.SetAPIKey(input.APIKey)
		}
	}
	s.applyConfig(w, r, func(cfg *config.Config) error {
		if r.Method == http.MethodPost {
			cfg.ModelList = append(cfg.ModelList, &input.ModelConfig)
			return nil
		}
		index := parseModelIndex(r)
		if index < 0 || index >= len(cfg.ModelList) {
			return &configError{http.StatusNotFound, "model_not_found"}
		}
		old := cfg.ModelList[index]
		if r.Method == http.MethodDelete {
			if cfg.Agents.Defaults.GetModelName() == old.ModelName {
				return &configError{http.StatusConflict, "model_is_default"}
			}
			cfg.ModelList = slices.Delete(cfg.ModelList, index, index+1)
			cfg.Agents.Defaults.ModelFallbacks = slices.DeleteFunc(
				cfg.Agents.Defaults.ModelFallbacks,
				func(name string) bool { return name == old.ModelName },
			)
			return nil
		}
		if len(input.APIKeys.Values()) == 0 {
			input.APIKeys = old.APIKeys
		}
		if cfg.Agents.Defaults.GetModelName() == old.ModelName {
			cfg.Agents.Defaults.ModelName = input.ModelName
		}
		for i, model := range cfg.Agents.Defaults.ModelFallbacks {
			if model == old.ModelName {
				cfg.Agents.Defaults.ModelFallbacks[i] = input.ModelName
			}
		}
		cfg.ModelList[index] = &input.ModelConfig
		return nil
	})
}

func (s *server) setDefaultChain(w http.ResponseWriter, r *http.Request) {
	var input struct {
		defaultChain
		ModelName string `json:"model_name"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	primary := strings.TrimSpace(input.DefaultModel)
	if r.Method == http.MethodPost {
		primary = strings.TrimSpace(input.ModelName)
	}
	if primary == "" {
		problem(w, http.StatusBadRequest, "default_model_required")
		return
	}
	s.applyConfig(w, r, func(cfg *config.Config) error {
		if _, err := cfg.GetModelConfig(primary); err != nil {
			return &configError{http.StatusBadRequest, "unknown_default_model"}
		}
		fallbacks := input.FallbackChain
		if r.Method == http.MethodPost {
			fallbacks = cfg.Agents.Defaults.ModelFallbacks
		}
		chain := make([]string, 0, len(fallbacks))
		for _, model := range fallbacks {
			model = strings.TrimSpace(model)
			if model == "" || model == primary || slices.Contains(chain, model) {
				continue
			}
			if _, err := cfg.GetModelConfig(model); err != nil {
				return &configError{http.StatusBadRequest, "unknown_fallback_model"}
			}
			chain = append(chain, model)
		}
		cfg.Agents.Defaults.ModelName, cfg.Agents.Defaults.ModelFallbacks = primary, chain
		return nil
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
		result.Error = s.sanitizeDetail(err.Error(), model.APIKeys.Values()...)
	}
	respond(w, http.StatusOK, result)
}
