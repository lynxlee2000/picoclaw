package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
)

func TestRegisteredRequestsRotatePerAccount(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var request struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		calls = append(calls, r.Header.Get("Authorization")+"/"+request.Model)
		w.Header().Set("Content-Type", "application/json")
		if len(calls) == 5 {
			w.WriteHeader(429)
			fmt.Fprint(w, `{"error":{"message":"rate limit"}}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()
	account := &config.RuntimeAccount{ID: "a"}
	first := &config.ModelConfig{Provider: "openai", ModelName: "m1", Model: "Org/Case", Enabled: true, Uses: config.PurposeEvidence{"chat": true, "vision": false}, APIBase: server.URL, APIKeys: config.SimpleSecureStrings("a1", "a2"), Account: account}
	other := *first
	other.ModelName = "m2"
	other.Account = &config.RuntimeAccount{ID: "b"}
	other.APIKeys = config.SimpleSecureStrings("b1")
	a, _, err := CreateProviderFromConfig(first)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := CreateProviderFromConfig(&other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Chat(t.Context(), []Message{{Role: "user", Media: []string{"data:image/png;base64,AA=="}}}, nil, first.Model, nil); err == nil {
		t.Fatal("text-only model accepted image")
	}
	for _, p := range []LLMProvider{a, b, a, a, a} {
		if !Authenticated(first) || UseProblem(first, "chat") != "" {
			t.Fatal("unexpected eligibility")
		}
		if _, err = p.Chat(t.Context(), []Message{{Role: "user", Content: "hi"}}, nil, first.Model, nil); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	expected := []string{"Bearer a1/Org/Case", "Bearer b1/Org/Case", "Bearer a2/Org/Case", "Bearer a1/Org/Case", "Bearer a2/Org/Case", "Bearer a1/Org/Case"}
	if !slices.Equal(calls, expected) {
		t.Errorf("request order: %v", calls)
	}
}

func TestP1TextOnlyVisionRuntime(t *testing.T) {
	var upstream UpstreamModelEntry
	if err := json.Unmarshal([]byte(`{"id":"only-text","architecture":{"input_modalities":["text"],"output_modalities":["text","image"]},"capabilities":{"vision":true}}`), &upstream); err != nil {
		t.Fatal(err)
	}
	m := config.RegisteredModel{ID: "m", ProviderID: "p", UpstreamID: upstream.ID, Enabled: true, Upstream: upstream.Evidence(), Discovered: map[string]config.ModelMetadata{"models.dev": {Modalities: config.Modalities{Input: []string{"image"}}}}}
	cfg := config.DefaultConfig()
	cfg.ModelRegistry.Providers = []config.ProviderAccount{{ID: "p", Name: "P", Protocol: "ollama", AuthType: "none", APIBase: "http://localhost:11434/v1"}}
	cfg.ModelRegistry.Models = []config.RegisteredModel{m}
	if err := cfg.BindRegistry(""); err != nil {
		t.Fatal(err)
	}
	if Eligible(cfg, "m", "vision") || UseProblem(cfg.ModelList[0], "vision") != "capability_denied" {
		t.Fatalf("denial overridden: %+v", m.Upstream)
	}
	if _, err := ResolveModelConfig(cfg, "ollama/only-text"); err == nil {
		t.Error("raw names must not borrow another account")
	}
}

func TestAccountRequestsDoNotLeakErrorsOrFollowRedirects(t *testing.T) {
	var forwarded atomic.Int32
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { forwarded.Add(1) }))
	defer foreign.Close()
	for _, status := range []int{http.StatusUnauthorized, http.StatusTemporaryRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if status == http.StatusTemporaryRedirect {
					w.Header().Set("Location", foreign.URL)
				}
				w.WriteHeader(status)
				fmt.Fprintf(w, "reflected-private-body %s", r.Header.Get("Authorization"))
			}))
			defer server.Close()
			m := &config.ModelConfig{Account: &config.RuntimeAccount{ID: "p"}, Enabled: true, Provider: "openai", APIBase: server.URL, ModelName: "m", Model: "upstream", APIKeys: config.SimpleSecureStrings("private-key"), Uses: config.PurposeEvidence{"chat": true}}
			p, _, err := CreateProviderFromConfig(m)
			if err != nil {
				t.Fatal(err)
			}
			_, err = p.Chat(t.Context(), []Message{{Role: "user", Content: "test"}}, nil, m.Model, nil)
			if err == nil || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), server.URL) || forwarded.Load() != 0 {
				t.Fatal("upstream error or request escaped its account")
			}
			if status == http.StatusUnauthorized {
				f := ClassifyError(err, "", "")
				if f == nil || f.Reason != FailoverAuth {
					t.Fatal("lost auth classification")
				}
			}
		})
	}
}

func TestRegisteredMetadataConstrainsRequests(t *testing.T) {
	no := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["temperature"] != nil || body["tools"] != nil || body["reasoning_effort"] != nil || body["max_tokens"] != float64(256) {
			t.Errorf("unexpected options: %+v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()
	mc := &config.ModelConfig{Provider: "openai", ModelName: "m", Model: "model", Enabled: true, Uses: config.PurposeEvidence{"chat": true}, APIBase: server.URL, APIKeys: config.SimpleSecureStrings("key"), Account: &config.RuntimeAccount{ID: "p"}, Metadata: config.ModelMetadata{ToolCall: &no, Reasoning: &no, Temperature: &no, Limits: config.TokenLimits{Output: 256}}}
	p, _, err := CreateProviderFromConfig(mc)
	if err != nil {
		t.Fatal(err)
	}
	opts := map[string]any{"max_tokens": 1000, "thinking_level": "high", "temperature": 0.7}
	if _, err = p.Chat(t.Context(), []Message{{Role: "user", Content: "hi"}}, []ToolDefinition{{}}, mc.Model, opts); err != nil {
		t.Fatal(err)
	}
	if len(opts) != 3 || opts["max_tokens"] != 1000 {
		t.Fatal("mutated fallback options")
	}
}

func TestDeepSeekChatFormatRoutes(t *testing.T) {
	for format, path := range map[string]string{
		"":                   "/v1/chat/completions",
		"openai":             "/v1/chat/completions",
		"openai-responses":   "/v1/responses",
		"anthropic-messages": "/v1/messages",
		"gemini":             "/v1/models/deepseek-chat:generateContent",
	} {
		t.Run(format, func(t *testing.T) {
			var called atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called.Store(true)
				if r.URL.Path != path {
					t.Errorf("path = %s, want %s", r.URL.Path, path)
				}
				http.Error(w, "mock", 400)
			}))
			defer srv.Close()
			m := &config.ModelConfig{Provider: "deepseek", Model: "deepseek-chat", Enabled: true, Uses: config.PurposeEvidence{"chat": true}, APIBase: srv.URL + "/v1", APIKeys: config.SimpleSecureStrings("key"), Account: &config.RuntimeAccount{ID: "p", ChatFormat: format}}
			p, id, err := CreateProviderFromConfig(m)
			if err != nil {
				t.Fatal(err)
			}
			_, err = p.Chat(t.Context(), []Message{{Role: "user", Content: "hi"}}, nil, id, map[string]any{"max_tokens": 128})
			if !called.Load() || m.Provider != "deepseek" {
				t.Fatalf("unexpected route: %v", err)
			}
		})
	}
}

type stubStreamAndChatProvider struct {
	chatFn   func(context.Context) (*LLMResponse, error)
	streamFn func(context.Context, func(StreamChunk)) (*LLMResponse, error)
}

func (s *stubStreamAndChatProvider) Chat(ctx context.Context, _ []Message, _ []ToolDefinition, _ string, _ map[string]any) (*LLMResponse, error) {
	return s.chatFn(ctx)
}
func (s *stubStreamAndChatProvider) GetDefaultModel() string { return "m" }
func (s *stubStreamAndChatProvider) ChatStreamEvents(ctx context.Context, _ []Message, _ []ToolDefinition, _ string, _ map[string]any, onChunk func(StreamChunk)) (*LLMResponse, error) {
	return s.streamFn(ctx, onChunk)
}

func TestRegisteredPublicErrorPreservesActionableReasonsWithoutLeakingBody(t *testing.T) {
	cases := []struct {
		name         string
		status       int
		body         string
		wantSubstr   string
		wantReason   FailoverReason
		wantImgDim   bool
		wantImgSize  bool
	}{
		{
			name:       "context overflow on 400",
			status:     400,
			body:       `{"error":{"code":"context_length_exceeded","message":"maximum context length exceeded secret-endpoint-123"}}`,
			wantSubstr: "context_length_exceeded",
			wantReason: FailoverContextOverflow,
		},
		{
			name:       "prompt too long",
			status:     400,
			body:       `{"error":{"message":"prompt is too long: 999999 tokens private-user-text"}}`,
			wantSubstr: "context_length_exceeded",
			wantReason: FailoverContextOverflow,
		},
		{
			name:       "vision unsupported",
			status:     400,
			body:       `{"error":{"message":"No endpoints found that support image input secret-host"}}`,
			wantSubstr: "does not support image input",
			wantReason: FailoverFormat,
		},
		{
			name:       "image dimensions exceed max",
			status:     400,
			body:       `{"error":{"message":"image dimensions exceed max 8000px private-token"}}`,
			wantSubstr: "image dimensions exceed max",
			wantReason: FailoverFormat,
			wantImgDim: true,
		},
		{
			name:        "image size exceeds mb",
			status:      400,
			body:        `{"error":{"message":"image exceeds 20 mb limit private-token"}}`,
			wantSubstr:  "image exceeds",
			wantReason:  FailoverFormat,
			wantImgSize: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()
			mc := &config.ModelConfig{
				Account:   &config.RuntimeAccount{ID: "p"},
				Enabled:   true,
				Provider:  "openai",
				APIBase:   srv.URL,
				ModelName: "m",
				Model:     "upstream",
				APIKeys:   config.SimpleSecureStrings("key-1"),
				Uses:      config.PurposeEvidence{config.PurposeChat: true},
			}
			p, id, err := CreateProviderFromConfig(mc)
			if err != nil {
				t.Fatal(err)
			}
			_, err = p.Chat(t.Context(), []Message{{Role: "user", Content: "hi"}}, nil, id, nil)
			if err == nil {
				t.Fatal("expected error")
			}
			lower := strings.ToLower(err.Error())
			if strings.Contains(lower, "secret") || strings.Contains(lower, "private") || strings.Contains(lower, srv.URL) {
				t.Fatalf("leaked private details: %v", err)
			}
			if !strings.Contains(lower, tc.wantSubstr) {
				t.Fatalf("error %q missing expected sentinel %q", err.Error(), tc.wantSubstr)
			}
			if f := ClassifyError(err, "", ""); f == nil || f.Reason != tc.wantReason {
				t.Fatalf("ClassifyError = %+v, want reason %s", f, tc.wantReason)
			}
			if tc.wantImgDim && !IsImageDimensionError(lower) {
				t.Fatalf("IsImageDimensionError(%q) = false", lower)
			}
			if tc.wantImgSize && !IsImageSizeError(lower) {
				t.Fatalf("IsImageSizeError(%q) = false", lower)
			}
		})
	}
}

func TestRegisteredPreservesContextErrorsAfterEmitAndMultiModalPurposes(t *testing.T) {
	// 1. Cancellation after emitting partial stream output must still return context.Canceled.
	mc := &config.ModelConfig{
		Account:   &config.RuntimeAccount{ID: "p"},
		Enabled:   true,
		Provider:  "openai",
		ModelName: "m",
		Model:     "upstream",
		APIKeys:   config.SimpleSecureStrings("k1", "k2"),
		Uses:      config.PurposeEvidence{config.PurposeChat: true, config.PurposeVision: true, config.PurposeASR: true},
	}
	rp := &registeredProvider{
		model: mc,
		clients: []LLMProvider{
			&stubStreamAndChatProvider{
				streamFn: func(ctx context.Context, onChunk func(StreamChunk)) (*LLMResponse, error) {
					onChunk(StreamChunk{Content: "partial"})
					return nil, fmt.Errorf("stream failed: %w", context.Canceled)
				},
			},
		},
	}
	if _, err := rp.ChatStreamEvents(t.Context(), []Message{{Role: "user", Content: "hi"}}, nil, "upstream", nil, func(StreamChunk) {}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled after emit, got %v", err)
	}

	// 2. Multimodal request containing BOTH audio and image must check every purpose AND skip multi-key retry because hasAudio is true.
	var calls atomic.Int32
	rpAudio := &registeredProvider{
		model: mc,
		clients: []LLMProvider{
			&stubStreamAndChatProvider{chatFn: func(context.Context) (*LLMResponse, error) { calls.Add(1); return nil, errors.New("429 rate limit") }},
			&stubStreamAndChatProvider{chatFn: func(context.Context) (*LLMResponse, error) { calls.Add(1); return &LLMResponse{Content: "ok"}, nil }},
		},
	}
	mixed := []Message{{
		Role:  "user",
		Media: []string{"data:audio/wav;base64,AA==", "data:image/png;base64,AA=="},
	}}
	if _, err := rpAudio.Chat(t.Context(), mixed, nil, "upstream", nil); err == nil {
		t.Fatal("expected error for interrupted audio+image call")
	}
	if calls.Load() != 1 {
		t.Fatalf("audio+image request retried %d keys, want 1", calls.Load())
	}

	// Video attachment on a model without video support must be rejected even when paired with an image.
	videoMixed := []Message{{
		Role: "user",
		Attachments: []Attachment{
			{Type: "video", ContentType: "video/mp4"},
			{Type: "image", ContentType: "image/png"},
		},
	}}
	if _, err := rpAudio.Chat(t.Context(), videoMixed, nil, "upstream", nil); err == nil || !strings.Contains(err.Error(), config.PurposeVideo) {
		t.Fatalf("expected video purpose rejection, got %v", err)
	}
}

func TestRegisteredStreamingNoRequestTimeoutAndPerKeyTimeout(t *testing.T) {
	// Streaming call must not get a RequestTimeout deadline attached to its context.
	mc := &config.ModelConfig{
		Account:        &config.RuntimeAccount{ID: "p"},
		Enabled:        true,
		Provider:       "openai",
		ModelName:      "m",
		Model:          "upstream",
		RequestTimeout: 1,
		APIKeys:        config.SimpleSecureStrings("k1", "k2"),
		Uses:           config.PurposeEvidence{config.PurposeChat: true},
	}
	var streamHadDeadline bool
	rpStream := &registeredProvider{
		model: mc,
		clients: []LLMProvider{
			&stubStreamAndChatProvider{
				streamFn: func(ctx context.Context, onChunk func(StreamChunk)) (*LLMResponse, error) {
					_, streamHadDeadline = ctx.Deadline()
					return &LLMResponse{Content: "streamed"}, nil
				},
			},
		},
	}
	if _, err := rpStream.ChatStreamEvents(t.Context(), []Message{{Role: "user", Content: "hi"}}, nil, "upstream", nil, func(StreamChunk) {}); err != nil {
		t.Fatalf("ChatStreamEvents error = %v", err)
	}
	if streamHadDeadline {
		t.Fatal("streaming call unexpectedly inherited RequestTimeout deadline")
	}

	// Non-streaming multi-key calls must get an independent per-key timeout.
	var deadlines []time.Time
	rpMulti := &registeredProvider{
		model: mc,
		clients: []LLMProvider{
			&stubStreamAndChatProvider{chatFn: func(ctx context.Context) (*LLMResponse, error) {
				dl, ok := ctx.Deadline()
				if !ok {
					t.Error("expected deadline on key 1")
				}
				deadlines = append(deadlines, dl)
				time.Sleep(50 * time.Millisecond)
				return nil, errors.New("429 rate limit")
			}},
			&stubStreamAndChatProvider{chatFn: func(ctx context.Context) (*LLMResponse, error) {
				dl, ok := ctx.Deadline()
				if !ok {
					t.Error("expected deadline on key 2")
				}
				deadlines = append(deadlines, dl)
				return &LLMResponse{Content: "ok"}, nil
			}},
		},
	}
	if _, err := rpMulti.Chat(t.Context(), []Message{{Role: "user", Content: "hi"}}, nil, "upstream", nil); err != nil {
		t.Fatalf("multi-key Chat error = %v", err)
	}
	if len(deadlines) != 2 || !deadlines[1].After(deadlines[0]) {
		t.Fatalf("expected second key attempt to derive a fresh timeout, deadlines = %v", deadlines)
	}
}

func TestRegisteredOAuthAppliesFinalizeOptions(t *testing.T) {
	acct := &config.RuntimeAccount{
		ID:    "p_anth",
		OAuth: config.NewSecureString(`{"access_token":"tok-123","provider":"anthropic","auth_method":"oauth"}`),
	}
	mc := &config.ModelConfig{
		Account:       acct,
		Enabled:       true,
		Provider:      "anthropic",
		AuthMethod:    "oauth",
		ModelName:     "m_anth",
		Model:         "claude-sonnet-4-6",
		SessionHeader: "X-Custom-Session",
		Uses:          config.PurposeEvidence{config.PurposeChat: true},
	}
	p, _, err := CreateProviderFromConfig(mc)
	if err != nil {
		t.Fatalf("CreateProviderFromConfig(anthropic oauth) error = %v", err)
	}
	if p == nil {
		t.Fatal("expected provider")
	}
	// Invalid tool_schema_transform must be rejected by finalizeProviderFromConfig on the OAuth branch too.
	mcBad := *mc
	mcBad.ToolSchemaTransform = "invalid-transform"
	if _, _, err := CreateProviderFromConfig(&mcBad); err == nil {
		t.Fatal("OAuth branch bypassed finalizeProviderFromConfig")
	}
}
