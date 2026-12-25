package agent

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
)

func TestParseThinkingLevel(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  ThinkingLevel
	}{
		{"off", "off", ThinkingOff},
		{"empty", "", ThinkingOff},
		{"low", "low", ThinkingLow},
		{"medium", "medium", ThinkingMedium},
		{"high", "high", ThinkingHigh},
		{"xhigh", "xhigh", ThinkingXHigh},
		{"adaptive", "adaptive", ThinkingAdaptive},
		{"unknown", "unknown", ThinkingOff},
		// Case-insensitive and whitespace-tolerant
		{"upper_Medium", "Medium", ThinkingMedium},
		{"upper_HIGH", "HIGH", ThinkingHigh},
		{"mixed_Adaptive", "Adaptive", ThinkingAdaptive},
		{"leading_space", " high", ThinkingHigh},
		{"trailing_space", "low ", ThinkingLow},
		{"both_spaces", " medium ", ThinkingMedium},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseThinkingLevel(tt.input); got != tt.want {
				t.Errorf("parseThinkingLevel(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

type candidateThinkingRecorder struct {
	mu       sync.Mutex
	model    string
	fail     error
	response *providers.LLMResponse
	seenOpts []map[string]any
}

func (p *candidateThinkingRecorder) Chat(
	_ context.Context,
	_ []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	opts map[string]any,
) (*providers.LLMResponse, error) {
	p.mu.Lock()
	copied := make(map[string]any, len(opts))
	for k, v := range opts {
		copied[k] = v
	}
	p.seenOpts = append(p.seenOpts, copied)
	fail := p.fail
	resp := p.response
	p.mu.Unlock()
	if fail != nil {
		return nil, fail
	}
	if resp != nil {
		clone := *resp
		return &clone, nil
	}
	return &providers.LLMResponse{Content: "ok"}, nil
}

func (p *candidateThinkingRecorder) GetDefaultModel() string { return p.model }
func (p *candidateThinkingRecorder) SupportsThinking() bool  { return true }

func TestPipelineLLM_FallbackPreservesSessionThinkingOverride(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = t.TempDir()
	cfg.Agents.Defaults.ModelName = "primary"
	cfg.Agents.Defaults.ModelFallbacks = []string{"backup"}
	cfg.Agents.Defaults.MaxLLMRetries = 0
	primaryCfg := &config.ModelConfig{ModelName: "primary", Model: "openai/p1", ThinkingLevel: "low"}
	primaryCfg.SetAPIKey("k1")
	backupCfg := &config.ModelConfig{ModelName: "backup", Model: "openai/b1", ThinkingLevel: "low"}
	backupCfg.SetAPIKey("k2")
	cfg.ModelList = []*config.ModelConfig{primaryCfg, backupCfg}

	primaryProv := &candidateThinkingRecorder{model: "p1", fail: errors.New("HTTP 503 service unavailable")}
	backupProv := &candidateThinkingRecorder{
		model:    "b1",
		response: &providers.LLMResponse{Content: "from backup", ReasoningContent: "deep thought"},
	}

	mb := bus.NewMessageBus()
	defer mb.Close()
	al := NewAgentLoop(cfg, mb, primaryProv)
	defer al.Close()
	ag := al.GetRegistry().GetDefaultAgent()
	if len(ag.Candidates) < 2 {
		t.Fatalf("expected >= 2 candidates, got %d", len(ag.Candidates))
	}
	if ag.CandidateProviders == nil {
		ag.CandidateProviders = make(map[string]providers.LLMProvider)
	}
	ag.CandidateProviders[candidateProviderKey(ag.Candidates[0])] = primaryProv
	ag.CandidateProviders[candidateProviderKey(ag.Candidates[1])] = backupProv

	// Session override "high" must survive across primary AND fallback candidate.
	high := "high"
	if err := al.SetSessionSettings("sess-fb-high", nil, &high); err != nil {
		t.Fatalf("SetSessionSettings(high): %v", err)
	}
	ts := newTurnState(ag, makeTestProcessOpts("sess-fb-high"), turnEventScope{
		turnID:  "turn-fb-high",
		context: newTurnContext(nil, nil, nil),
	})
	ts.al = al
	pipeline := NewPipeline(al)
	exec, err := pipeline.SetupTurn(context.Background(), ts)
	if err != nil {
		t.Fatalf("SetupTurn: %v", err)
	}
	if _, err := pipeline.CallLLM(context.Background(), context.Background(), ts, exec, 1); err != nil {
		t.Fatalf("CallLLM: %v", err)
	}
	if len(primaryProv.seenOpts) == 0 || primaryProv.seenOpts[0]["thinking_level"] != "high" {
		t.Fatalf("primary candidate opts = %+v, want thinking_level=high", primaryProv.seenOpts)
	}
	if len(backupProv.seenOpts) == 0 || backupProv.seenOpts[0]["thinking_level"] != "high" {
		t.Fatalf("fallback candidate opts = %+v, want thinking_level=high", backupProv.seenOpts)
	}
	if exec.suppressReasoning || exec.response.ReasoningContent != "deep thought" {
		t.Fatalf("reasoning was unexpectedly suppressed: suppress=%v reasoning=%q", exec.suppressReasoning, exec.response.ReasoningContent)
	}

	// Session override "off" must also propagate through fallback and suppress reasoning.
	off := "off"
	if err := al.SetSessionSettings("sess-fb-off", nil, &off); err != nil {
		t.Fatalf("SetSessionSettings(off): %v", err)
	}
	backupProv.seenOpts = nil
	tsOff := newTurnState(ag, makeTestProcessOpts("sess-fb-off"), turnEventScope{
		turnID:  "turn-fb-off",
		context: newTurnContext(nil, nil, nil),
	})
	tsOff.al = al
	execOff, err := pipeline.SetupTurn(context.Background(), tsOff)
	if err != nil {
		t.Fatalf("SetupTurn(off): %v", err)
	}
	if _, err := pipeline.CallLLM(context.Background(), context.Background(), tsOff, execOff, 1); err != nil {
		t.Fatalf("CallLLM(off): %v", err)
	}
	if len(backupProv.seenOpts) == 0 || backupProv.seenOpts[0]["thinking_level"] != "off" {
		t.Fatalf("fallback candidate opts = %+v, want thinking_level=off", backupProv.seenOpts)
	}
	if !execOff.suppressReasoning || execOff.response.ReasoningContent != "" {
		t.Fatalf("expected reasoning suppression for session thinking=off: suppress=%v reasoning=%q", execOff.suppressReasoning, execOff.response.ReasoningContent)
	}
}

func TestPipelineLLM_SingleCandidateHonorsSessionThinkingOffAndHigh(t *testing.T) {
	runCase := func(t *testing.T, modelDefault, sessionOverride string, wantLevel string, wantSuppress bool) {
		t.Helper()
		cfg := config.DefaultConfig()
		cfg.Agents.Defaults.Workspace = t.TempDir()
		cfg.Agents.Defaults.ModelName = "single"
		singleCfg := &config.ModelConfig{ModelName: "single", Model: "openai/s1", ThinkingLevel: modelDefault}
		singleCfg.SetAPIKey("k1")
		cfg.ModelList = []*config.ModelConfig{singleCfg}

		prov := &candidateThinkingRecorder{
			model:    "s1",
			response: &providers.LLMResponse{Content: "answer", ReasoningContent: "chain-of-thought"},
		}
		mb := bus.NewMessageBus()
		defer mb.Close()
		al := NewAgentLoop(cfg, mb, prov)
		defer al.Close()

		if err := al.SetSessionSettings("sess-single", nil, &sessionOverride); err != nil {
			t.Fatalf("SetSessionSettings(%q): %v", sessionOverride, err)
		}
		ag := al.GetRegistry().GetDefaultAgent()
		if len(ag.Candidates) != 1 {
			t.Fatalf("expected 1 candidate, got %d", len(ag.Candidates))
		}
		ts := newTurnState(ag, makeTestProcessOpts("sess-single"), turnEventScope{
			turnID:  "turn-single",
			context: newTurnContext(nil, nil, nil),
		})
		ts.al = al
		pipeline := NewPipeline(al)
		exec, err := pipeline.SetupTurn(context.Background(), ts)
		if err != nil {
			t.Fatalf("SetupTurn: %v", err)
		}
		if _, err := pipeline.CallLLM(context.Background(), context.Background(), ts, exec, 1); err != nil {
			t.Fatalf("CallLLM: %v", err)
		}
		if len(prov.seenOpts) != 1 || prov.seenOpts[0]["thinking_level"] != wantLevel {
			t.Fatalf("seenOpts = %+v, want thinking_level=%q", prov.seenOpts, wantLevel)
		}
		if exec.suppressReasoning != wantSuppress {
			t.Fatalf("suppressReasoning = %v, want %v", exec.suppressReasoning, wantSuppress)
		}
		if wantSuppress && exec.response.ReasoningContent != "" {
			t.Fatalf("expected reasoning stripped when suppressed, got %q", exec.response.ReasoningContent)
		}
		if !wantSuppress && exec.response.ReasoningContent != "chain-of-thought" {
			t.Fatalf("expected reasoning preserved, got %q", exec.response.ReasoningContent)
		}
	}

	t.Run("model default high overridden by session off", func(t *testing.T) {
		runCase(t, "high", "off", "off", true)
	})
	t.Run("model default off overridden by session high", func(t *testing.T) {
		runCase(t, "off", "high", "high", false)
	})
}
