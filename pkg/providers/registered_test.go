package providers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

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
	m := config.RegisteredModel{ID: "m", ProviderID: "p", UpstreamID: upstream.ID, Enabled: true, Upstream: upstream.Evidence(), Declarations: map[string]config.CapabilityDeclaration{"vision": {Document: "manual"}}}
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
