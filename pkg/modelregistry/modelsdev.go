package modelregistry

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/logger"
)

// ModelsDev downloads the public catalog without sending model IDs, API bases
// or credentials. All accounts share a bounded, immutable in-memory snapshot.
type ModelsDev struct {
	mu      sync.Mutex
	cache   Catalog
	retryAt time.Time
	lastErr error
	loading chan struct{}
	client  *http.Client
}

func (*ModelsDev) Name() string { return "models.dev" }

func (s *ModelsDev) Catalog(ctx context.Context) (Catalog, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s.mu.Lock()
		if time.Now().Before(s.retryAt) {
			models, err := s.cache, s.lastErr
			s.mu.Unlock()
			if models != nil {
				return models, nil
			}
			if err != nil {
				return nil, err
			}
			return models, nil
		}
		if ready := s.loading; ready != nil {
			s.mu.Unlock()
			select {
			case <-ready:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if err := ctx.Err(); err != nil {
			s.mu.Unlock()
			return nil, err
		}
		loading := make(chan struct{})
		s.loading = loading
		s.mu.Unlock()

		var snapshot Catalog
		var err error
		func() {
			defer func() {
				s.mu.Lock()
				if r := recover(); r != nil {
					err = errors.New("models.dev catalog fetch panicked")
					s.lastErr = err
					s.retryAt = time.Now().Add(time.Minute)
					if s.cache != nil {
						snapshot = s.cache
					}
				}
				if s.loading == loading {
					close(loading)
					s.loading = nil
				}
				s.mu.Unlock()
			}()
			// Detach from a single caller's cancellation so waiting callers share the bounded fetch.
			fetchCtx := context.WithoutCancel(ctx)
			snapshot, err = s.fetch(fetchCtx)
			s.mu.Lock()
			if err == nil {
				s.cache = snapshot
				s.retryAt = time.Now().Add(6 * time.Hour)
				s.lastErr = nil
			} else {
				s.retryAt = time.Now().Add(time.Minute)
				s.lastErr = err
				if s.cache != nil {
					snapshot = s.cache
				}
			}
			s.mu.Unlock()
		}()
		if err != nil {
			if snapshot != nil {
				logger.WarnF("models.dev catalog refresh failed; serving stale cache", map[string]any{"error": err.Error()})
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return snapshot, nil
			}
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return snapshot, nil
	}
}

func (s *ModelsDev) fetch(ctx context.Context) (Catalog, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://models.dev/api.json", nil)
	if err != nil {
		return nil, err
	}
	client := s.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("models.dev catalog unavailable")
	}
	const limit = 32 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errors.New("models.dev catalog too large")
	}
	var raw map[string]struct {
		Models map[string]modelsDevEntry `json:"models"`
	}
	if err = json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}

	// A model can occur in many catalogs. Prefer the canonical publisher's
	// record when the catalog identifies it. Otherwise prefer an exact ID,
	// then a more complete record. Sorted traversal makes ties reproducible.
	result := make(Catalog)
	ranks := make(map[string]int)
	for _, namespace := range slices.Sorted(maps.Keys(raw)) {
		models := raw[namespace].Models
		for _, id := range slices.Sorted(maps.Keys(models)) {
			entry := models[id]
			if id == "" || entry.ID != "" && entry.ID != id {
				continue
			}
			metadata := entry.metadata()
			if !metadata.HasData() {
				continue
			}
			canonical := entry.CanonicalID
			primary := canonical == namespace+"/"+id
			for _, key := range []string{id, canonical} {
				if key == "" {
					continue
				}
				rank := metadataRank(metadata, primary, key == id)
				if rank > ranks[key] {
					result[key] = metadata
					ranks[key] = rank
				}
			}
		}
	}
	return result, nil
}

func metadataRank(m config.ModelMetadata, primary, exact bool) int {
	// The top two bits represent identity, the remaining bits describe coverage.
	rank := 1
	if primary {
		rank += 32
	}
	if exact {
		rank += 16
	}
	for _, present := range []bool{m.Kind != "", len(m.Input) > 0, len(m.Output) > 0, m.Limits.Context > 0, m.Limits.Input > 0, m.Limits.Output > 0, m.Reasoning != nil, len(m.ReasoningOptions) > 0, m.ToolCall != nil, m.StructuredOutput != nil, m.Temperature != nil, m.Attachment != nil} {
		if present {
			rank++
		}
	}
	return rank
}

// Keep wire names and shapes private to this adapter.
type modelsDevEntry struct {
	ID, Name, Description, Family, Type, Status, Knowledge string
	CanonicalID                                            string `json:"canonical_model_id"`
	Released                                               string `json:"release_date"`
	Updated                                                string `json:"last_updated"`
	Modalities                                             struct{ Input, Output []string }
	Limit                                                  config.TokenLimits
	Reasoning, Attachment, Temperature                     *bool
	ReasoningOptions                                       []config.ReasoningOption `json:"reasoning_options"`
	ToolCall                                               *bool                    `json:"tool_call"`
	StructuredOutput                                       *bool                    `json:"structured_output"`
	OpenWeights                                            *bool                    `json:"open_weights"`
	Cost                                                   *config.TokenPricing
}

func (e modelsDevEntry) metadata() config.ModelMetadata {
	return config.ModelMetadata{
		Name: e.Name, Description: e.Description, Family: e.Family, Kind: e.Type, CanonicalID: e.CanonicalID, Status: e.Status,
		Knowledge: e.Knowledge, Released: e.Released, Updated: e.Updated,
		Modalities: config.Modalities{Input: e.Modalities.Input, Output: e.Modalities.Output},
		Limits:     e.Limit, Reasoning: e.Reasoning, ReasoningOptions: e.ReasoningOptions,
		ToolCall: e.ToolCall, StructuredOutput: e.StructuredOutput, Temperature: e.Temperature,
		Attachment: e.Attachment, OpenWeights: e.OpenWeights, Pricing: e.Cost,
	}
}
