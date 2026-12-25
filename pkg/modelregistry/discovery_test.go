package modelregistry

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type catalogTransport func(*http.Request) (*http.Response, error)

func (f catalogTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestModelsDevDiscovery(t *testing.T) {
	const data = `{"openai":{"models":{
 "A/B":{"id":"A/B","family":"example","limit":{"context":65536,"input":56000,"output":8192},
 "reasoning":true,"reasoning_options":[{"type":"effort","values":["none","medium","high"]}],
 "temperature":false,"tool_call":true,"structured_output":false,"cost":{"input":0,"output":2.5},
 "modalities":{"input":["text","image"],"output":["text"]}},
 "mismatch":{"id":"other","type":"chat"},
 "embedding":{"type":"embedding","modalities":{"input":["text","image"],"output":["text"]}},
 "same":{"id":"same","canonical_model_id":"openai/same","limit":{"context":64000}},
 "speech":{"type":"speech"},"asr":{"type":"transcription"},"image":{"type":"image"},
 "multi":{"modalities":{"input":["text","audio"],"output":["text","audio"]}}
 }},"google":{"models":{"only-there":{"type":"chat","canonical_model_id":"lab/only-there"},"same":{"canonical_model_id":"openai/same","limit":{"context":1000,"output":100}}, "A/B":{"modalities":{"input":["text"],"output":["text"]}}}}}`
	var requests atomic.Int32
	source := &ModelsDev{client: &http.Client{Transport: catalogTransport(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		if r.URL.String() != "https://models.dev/api.json" || r.Method != "GET" || len(r.Header) > 0 || r.Body != nil {
			t.Error("unexpected outbound data")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}}
	sources := Discovery{source}
	p := config.ProviderAccount{ID: "p", Protocol: "openai", APIBase: "https://private.invalid/v1"}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { sources.Discover(t.Context()) })
	}
	wg.Wait()
	catalogs, err := sources.Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	catalog := catalogs["models.dev"]
	meta := catalog["A/B"]
	if meta.Limits != (config.TokenLimits{Context: 65536, Input: 56000, Output: 8192}) ||
		meta.Reasoning == nil || !*meta.Reasoning || meta.Temperature == nil || *meta.Temperature ||
		meta.ToolCall == nil || !*meta.ToolCall || meta.StructuredOutput == nil || *meta.StructuredOutput ||
		meta.Attachment != nil || meta.Pricing == nil || meta.Pricing.Input == nil || *meta.Pricing.Input != 0 ||
		!slices.Equal(meta.ThinkingChoices(), []string{"off", "medium", "high"}) {
		t.Fatalf("lossy metadata: %+v", meta)
	}
	d := map[string]config.PurposeEvidence{}
	for id, metadata := range catalog {
		d[id] = metadata.Evidence()
	}
	if requests.Load() != 1 || !d["A/B"]["chat"] || !d["A/B"]["vision"] || d["embedding"]["chat"] || d["embedding"]["vision"] || d["mismatch"] != nil || !d["speech"]["tts"] || !d["asr"]["transcription"] || !d["image"]["image_generation"] || d["multi"]["tts"] || d["multi"]["transcription"] {
		t.Fatalf("bad catalog: %v", d)
	}
	c := registry(t)
	c.ModelRegistry.Providers[0] = p
	for _, key := range []string{"same", "openai/same"} {
		if catalog[key].Limits.Context != 64000 {
			t.Fatalf("wrong canonical record for %q", key)
		}
	}
	for _, key := range []string{"only-there", "lab/only-there"} {
		if !catalog[key].Evidence()["chat"] {
			t.Fatalf("missing cross-catalog match for %q", key)
		}
	}
	if _, ok := catalog["B"]; ok {
		t.Fatal("matched a noncanonical suffix")
	}
	id, err := catalogs.Add(c, "p", RegistryModelInput{UpstreamID: "A/B"})
	if err != nil {
		t.Fatal(err)
	}
	m := c.ModelRegistry.Model(id)
	if m.Enabled || !m.Evidence()["vision"] {
		t.Fatal(m)
	}
	if catalogs.Apply(&config.RegisteredModel{UpstreamID: "a/b"}) {
		t.Fatal("matched different case")
	}
	if err = catalogs.Merge(c, "p", []providers.UpstreamModelEntry{{ID: "A/B", Modalities: config.Modalities{Input: []string{"text"}}}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if m.Evidence()["vision"] || !m.Evidence()["chat"] {
		t.Fatal("provider denial lost")
	}
	for _, v := range Models(c, "p", "") {
		if v.ID == id && (v.CapabilitySources["chat"] != "models.dev" || v.CapabilitySources["vision"] != "upstream") {
			t.Fatal(v.CapabilitySources)
		}
	}
}

func TestDiscoveryOffline(t *testing.T) {
	var calls int
	source := &ModelsDev{client: &http.Client{Transport: catalogTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{"))}, nil
	})}}
	sources := Discovery{source}
	m := config.RegisteredModel{UpstreamID: "gpt-4o", Discovered: map[string]config.ModelMetadata{"models.dev": {Kind: "chat", Limits: config.TokenLimits{Context: 8192}}}}
	for range 2 {
		catalogs, err := sources.Discover(t.Context())
		if err == nil {
			t.Fatal("missing error")
		}
		catalogs.Apply(&m)
	}
	if calls != 1 || !m.Evidence()["chat"] || m.Metadata().Limits.Context != 8192 {
		t.Fatal("offline fallback or backoff failed")
	}
}

func TestEvidenceSourcesRespectPriority(t *testing.T) {
	m := config.RegisteredModel{
		Upstream: config.PurposeEvidence{"vision": false, "chat": true, "tts": false},
		Discovered: map[string]config.ModelMetadata{
			"a": {Modalities: config.Modalities{Capabilities: map[string]bool{"vision": true, "chat": false, "tts": true, "video": true}}},
			"b": {Modalities: config.Modalities{Capabilities: map[string]bool{"video": false}}},
		},
	}
	e, sources := m.EvidenceWithSources()
	if !e["chat"] || e["vision"] || e["tts"] || e["video"] ||
		sources["chat"] != "upstream" || sources["vision"] != "upstream" || sources["tts"] != "upstream" ||
		sources["video"] != "b" {
		t.Fatalf("inconsistent resolution: %v %v", e, sources)
	}
	if _, ok := e["transcription"]; ok {
		t.Error("unknown purpose was inferred")
	}
}

func TestMetadataSurvivesRefreshAndControlsParameters(t *testing.T) {
	c := registry(t)
	var item providers.UpstreamModelEntry
	if err := json.Unmarshal([]byte(`{"id":"a","context_length":12000,"top_provider":{"max_completion_tokens":2000},"capabilities":{"reasoning":true,"tool_call":false,"temperature":false}}`), &item); err != nil {
		t.Fatal(err)
	}
	catalogs := Catalogs{"example": {"a": {
		Limits:           config.TokenLimits{Context: 50000, Output: 8000, Input: 10000},
		Modalities:       config.Modalities{Input: []string{"text", "image", "pdf"}, Output: []string{"text"}},
		ReasoningOptions: []config.ReasoningOption{{Type: "effort", Values: []string{"medium", "high"}}},
	}}}
	if err := catalogs.Merge(c, "p", []providers.UpstreamModelEntry{item}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := Merge(c, "p", []providers.UpstreamModelEntry{{ID: "a"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	maxOut, window, temp := 9000, 100000, 0.5
	c.ModelRegistry.GlobalParams = config.ModelParams{MaxTokens: &maxOut, ContextWindow: &window, Temperature: &temp}
	b, err := json.Marshal(c.ModelRegistry)
	if err != nil {
		t.Fatal(err)
	}
	c.ModelRegistry = nil
	if err = json.Unmarshal(b, &c.ModelRegistry); err != nil {
		t.Fatal(err)
	}
	if err = c.BindRegistry(""); err != nil {
		t.Fatal(err)
	}
	mc, err := c.GetModelConfig("a")
	if err != nil || mc.ContextWindow != 12000 || mc.MaxTokens != 2000 || mc.Temperature != nil || mc.Metadata.Limits.Input != 10000 || !slices.Contains(mc.Metadata.Input, "pdf") {
		t.Fatalf("bad runtime projection: %v, %+v", err, mc)
	}
	v := Models(c, "p", "")[0]
	if *v.ParameterRules["max_tokens"].Maximum != 2000 || v.ParameterRules["context_window"].Source != "catalog" || !slices.Equal(v.ParameterRules["thinking_level"].Choices, []string{"medium", "high"}) || slices.Contains(v.Parameters, "temperature") || slices.Contains(v.Parameters, "tool_schema_transform") {
		t.Fatalf("bad rules: %+v", v.ParameterRules)
	}
	for field, value := range map[string]string{"thinking_level": `"low"`, "temperature": "0", "max_tokens": "2001", "context_window": "12001"} {
		if err = Update(c, "a", RegistryModelInput{Params: map[string]json.RawMessage{field: json.RawMessage(value)}}); err == nil {
			t.Fatalf("accepted %s", field)
		}
	}
	if c.ModelRegistry.Model("a").Params != (config.ModelParams{}) || *c.ModelRegistry.GlobalParams.MaxTokens != 9000 {
		t.Fatal("rewrote user settings")
	}
}

func TestModelOverridesLifecycle(t *testing.T) {
	c := registry(t)
	m := c.ModelRegistry.Model("a")
	m.Upstream = nil
	no, yes := false, true
	edit := config.ModelOverrides{Input: []string{"text", "image"}, Output: []string{"text"}, Reasoning: &yes, Efforts: []string{"low", "high"}, ToolCall: &no}
	set := func(o config.ModelOverrides) {
		t.Helper()
		if err := Update(c, "a", RegistryModelInput{Overrides: &o}); err != nil {
			t.Fatal(err)
		}
		if err := c.BindRegistry(""); err != nil {
			t.Fatal(err)
		}
	}
	set(edit)
	if !providers.Eligible(c, "a", "chat") || !providers.Eligible(c, "a", "vision") {
		t.Fatal("manual model unavailable")
	}
	catalog := Catalogs{"models.dev": {"a": {ToolCall: &yes, Modalities: config.Modalities{Input: []string{"text"}, Output: []string{"text"}}}}}
	catalog.Apply(m)
	raw, _ := json.Marshal(m)
	var saved config.RegisteredModel
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.Evidence()["vision"] || *saved.Metadata().ToolCall || !slices.Equal(saved.Metadata().ThinkingChoices(), []string{"low", "high"}) {
		t.Fatal("refresh lost edits")
	}
	set(config.ModelOverrides{})
	if m.Evidence()["vision"] || !*m.Metadata().ToolCall {
		t.Fatal("failed to reset")
	}
	set(edit)
	if !m.Evidence()["vision"] {
		t.Fatal("cannot override discovered model")
	}
	if Update(c, "a", RegistryModelInput{Overrides: &config.ModelOverrides{Input: []string{"bogus"}}}) == nil {
		t.Fatal("accepted unknown input")
	}
}

func TestModelsDevContextCanceledBeforeFetchAndStaleCacheFallback(t *testing.T) {
	var calls atomic.Int32
	var fail atomic.Bool
	source := &ModelsDev{client: &http.Client{Transport: catalogTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if fail.Load() {
			return nil, errors.New("network down")
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"openai":{"models":{"gpt-test":{"type":"chat","limit":{"context":16000}}}}}`)),
		}, nil
	})}}

	// Canceled context before first load must not trigger any outbound request.
	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := source.Catalog(canceledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Catalog(canceled) err = %v, want context.Canceled", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("canceled context triggered %d fetches, want 0", calls.Load())
	}

	// Prime the cache.
	cat, err := source.Catalog(t.Context())
	if err != nil || cat["gpt-test"].Limits.Context != 16000 {
		t.Fatalf("initial Catalog() = %v, err=%v", cat, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}

	// Expire cache and simulate refresh failure: should degrade to stale cache with backoff.
	fail.Store(true)
	source.mu.Lock()
	source.retryAt = time.Now().Add(-time.Second)
	source.mu.Unlock()

	stale, err := source.Catalog(t.Context())
	if err != nil {
		t.Fatalf("stale fallback returned error: %v", err)
	}
	if stale["gpt-test"].Limits.Context != 16000 {
		t.Fatalf("stale catalog missing cached model: %+v", stale)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}

	// Backoff window serves stale cache without hammering upstream.
	stale2, err := source.Catalog(t.Context())
	if err != nil || stale2["gpt-test"].Limits.Context != 16000 {
		t.Fatalf("backoff stale catalog = %v, err=%v", stale2, err)
	}
	if calls.Load() != 2 {
		t.Fatalf("backoff failed, calls = %d, want 2", calls.Load())
	}
}
