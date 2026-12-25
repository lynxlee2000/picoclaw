package modelregistry

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
)

func registry(t *testing.T) *config.Config {
	t.Helper()
	c := config.DefaultConfig()
	c.ModelRegistry.Providers = []config.ProviderAccount{{ID: "p", Name: "local", Protocol: "ollama", APIBase: "http://127.0.0.1:11434/v1", AuthType: "none"}}
	for _, id := range []string{"a", "b", "c"} {
		c.ModelRegistry.Models = append(c.ModelRegistry.Models, config.RegisteredModel{ID: id, ProviderID: "p", UpstreamID: id, Enabled: true, Upstream: config.PurposeEvidence{"chat": true}})
	}
	if err := c.BindRegistry(""); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestMergeDenialsAndRepair(t *testing.T) {
	c := registry(t)
	c.ModelRegistry.Models[0].Discovered = map[string]config.ModelMetadata{"models.dev": {Modalities: config.Modalities{Input: []string{"image"}}}}
	c.Agents.Defaults.Auxiliary.Vision = "a"
	if err := ValidateChange(registry(t), c, ""); err != nil {
		t.Fatal(err)
	}
	if m := Models(c, "p", "vision"); len(m) != 1 || m[0].ID != "a" {
		t.Fatal("discovered vision should be eligible")
	}
	now := time.Now().UTC()
	entries := []providers.UpstreamModelEntry{
		{ID: " a ", Modalities: config.Modalities{Input: []string{"text"}}},
		{ID: "a", Modalities: config.Modalities{Capabilities: map[string]bool{"vision": true}}},
		{ID: "A"}, {ID: "A"}, {ID: "  "},
	}
	if err := Merge(c, "p", entries, now); err != nil {
		t.Fatal(err)
	}
	if len(c.ModelRegistry.Models) != 4 || c.ModelRegistry.Models[3].Enabled || !c.ModelRegistry.Models[1].Missing || !c.ModelRegistry.Models[1].Enabled {
		t.Fatal("refresh lost prior state, conflated case or enabled a new model")
	}
	// Losing metadata is not a retraction. A new denial survives restart
	// and unrelated writes until the user can fix the affected reference.
	if err := Merge(c, "p", []providers.UpstreamModelEntry{{ID: "a"}}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := c.BindRegistry(""); err != nil {
		t.Fatal(err)
	}
	if m := Models(c, "p", "vision"); len(m) != 0 {
		t.Fatal("denied model available")
	}
	d, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	next, err := config.ParseControlConfigSnapshot("", d, nil)
	if err != nil {
		t.Fatal(err)
	}
	next.Gateway.Port++
	if err = ValidateChange(c, next, ""); err != nil {
		t.Fatalf("blocked unrelated repair: %v", err)
	}
	next.Agents.Defaults.Auxiliary.Vision = ""
	if err = ValidateChange(c, next, ""); err != nil {
		t.Fatal(err)
	}
	if err = ValidateChange(next, c, ""); err == nil {
		t.Fatal("saved an ineligible vision selection")
	}
}

func TestGenericReferenceValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*config.Config)
	}{
		{"missing primary", func(c *config.Config) { c.Agents.Defaults.ModelFallbacks = []string{"a"} }},
		{"duplicate", func(c *config.Config) {
			c.Agents.Defaults.ModelName = "a"
			c.Agents.Defaults.ModelFallbacks = []string{"b", "b"}
		}},
		{"cycle", func(c *config.Config) {
			c.Agents.Defaults.ModelName = "a"
			c.Agents.Defaults.ModelFallbacks = []string{"b"}
			c.ModelRegistry.Models[1].Fallbacks = []string{"a"}
		}},
		{"self", func(c *config.Config) {
			c.Agents.List = []config.AgentConfig{{Model: &config.AgentModelConfig{Primary: "b", Fallbacks: []string{"b"}}}}
		}},
		{"wrong purpose", func(c *config.Config) { c.Voice.ModelName = "a" }},
		{"empty ID", func(c *config.Config) {
			c.Agents.Defaults.ModelName = "a"
			c.Agents.Defaults.ModelFallbacks = []string{""}
		}},
		{"stale agent", func(c *config.Config) {
			c.Agents.List = []config.AgentConfig{{Subagents: &config.SubagentsConfig{Model: &config.AgentModelConfig{Primary: "gone"}}}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := registry(t)
			tc.edit(c)
			var issue *Problem
			if err := ValidateChange(registry(t), c, ""); !errors.As(err, &issue) || issue.Field == "" && len(issue.References) == 0 {
				t.Fatalf("missing reference diagnostic: %v", err)
			}
		})
	}
}

func TestRebindClearsEvidenceAndCredentialsOnlyForEditedAccount(t *testing.T) {
	c := registry(t)
	c.ProviderSecrets = map[string]config.ProviderSecret{"p": {Keys: []string{"file://key"}}}
	c.ModelRegistry.Models[0].Discovered = map[string]config.ModelMetadata{"models.dev": {Modalities: config.Modalities{Input: []string{"image"}}}}
	base := "http://127.0.0.1:3344/v1/"
	if _, err := Account(c, "p", AccountInput{APIBase: &base}); err != nil {
		t.Fatal(err)
	}
	p := c.ModelRegistry.Provider("p")
	if p.Generation == 0 || p.APIBase != "http://127.0.0.1:3344/v1" || len(c.ProviderSecrets) != 0 {
		t.Fatal("retained old credentials")
	}
	if slices.ContainsFunc(c.ModelRegistry.Models, func(m config.RegisteredModel) bool { return m.Enabled || !m.Missing || len(m.Evidence()) != 0 }) {
		t.Fatal("retained obsolete evidence")
	}
}

func TestParameterRulesMatchActualModelAndInheritance(t *testing.T) {
	c := registry(t)
	zero := 0.0
	off := false
	c.ModelRegistry.GlobalParams.Temperature = &zero
	c.ModelRegistry.Models[0].Params.Streaming = &off
	c.ModelRegistry.Models[1].UpstreamID = "claude-sonnet-4-5"
	c.ModelRegistry.Models[2].Upstream = config.PurposeEvidence{"chat": false, "transcription": true}
	if err := c.BindRegistry(""); err != nil {
		t.Fatal(err)
	}
	models := Models(c, "p", "")
	temp := models[0].ParameterRules["temperature"]
	if temp.Source != "global" || temp.Minimum == nil || *temp.Minimum != 0 || temp.Maximum == nil || *temp.Maximum != 2 || models[0].ParameterRules["streaming"].Source != "model" || !slices.Contains(models[0].ParameterRules["streaming"].Choices, "false") {
		t.Fatal("incorrect rules for explicit zero or false")
	}
	for _, i := range []int{1, 2} {
		if slices.Contains(models[i].Parameters, "temperature") || models[i].EffectiveParams.Temperature != nil {
			t.Fatal("advertised an ignored parameter")
		}
		err := Update(c, models[i].ID, RegistryModelInput{Params: map[string]json.RawMessage{"temperature": json.RawMessage("0")}})
		if err == nil {
			t.Fatal("saved ignored temperature")
		}
	}
	if err := Update(c, "a", RegistryModelInput{Params: map[string]json.RawMessage{"streaming": json.RawMessage("null")}}); err != nil {
		t.Fatal(err)
	}
	if got := Models(c, "p", "")[0].ParameterRules["streaming"].Source; got != "default" {
		t.Fatal("clearing override did not restore default")
	}
}

func TestKeySlotUpdates(t *testing.T) {
	t.Setenv("PICOCLAW_KEY_PASSPHRASE", "")
	c := registry(t)
	p := c.ModelRegistry.Provider("p")
	p.AuthType = "api_key"
	c.ProviderSecrets = map[string]config.ProviderSecret{"p": {Keys: []string{"fixture-private-A123", "short"}}}
	if !slices.Equal(c.RegistryKeyPreviews("p"), []string{"••••••••A123", "••••••••"}) {
		t.Fatal("unsafe or missing previews")
	}
	if _, err := Account(c, "p", AccountInput{KeyAction: "update", APIKeys: []string{"", "fixture-private-B234", "fixture-private-C345"}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.RegistryKeyPreviews("p"), []string{"••••••••A123", "••••••••B234", "••••••••C345"}) {
		t.Fatal("wrong key replaced")
	}
	if _, err := Account(c, "p", AccountInput{KeyAction: "update", APIKeys: []string{"", "", ""}, RemoveSlots: []int{1}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.RegistryKeyPreviews("p"), []string{"••••••••A123", "••••••••C345"}) {
		t.Fatal("deleting one slot changed other keys")
	}
	if _, err := Account(c, "p", AccountInput{KeyAction: "update", APIKeys: []string{"", ""}, RemoveSlots: []int{2}}); err == nil {
		t.Fatal("accepted stale slot")
	}
}

func TestSwitchOpenAIFormatKeepsAccount(t *testing.T) {
	c := registry(t)
	p := c.ModelRegistry.Provider("p")
	p.Protocol, p.AuthType = "openai", "api_key"
	c.ProviderSecrets = map[string]config.ProviderSecret{"p": {Keys: []string{"file://key"}}}
	c.Agents.Defaults.ModelName = "a"
	for _, id := range []string{"openai-responses", "openai"} {
		generation := p.Generation
		if _, err := Account(c, "p", AccountInput{Protocol: &id}); err != nil {
			t.Fatal(err)
		}
		if p.Protocol != id || p.Generation <= generation || !slices.Equal(c.ProviderSecrets["p"].Keys, []string{"file://key"}) || !c.ModelRegistry.Models[0].Enabled {
			t.Fatal("format switch lost account state or failed to invalidate provider")
		}
	}
}

func TestDeepSeekFormatProjection(t *testing.T) {
	c := registry(t)
	p := c.ModelRegistry.Provider("p")
	p.Protocol, p.AuthType = "deepseek", "api_key"
	c.ProviderSecrets = map[string]config.ProviderSecret{"p": {Keys: []string{"test-key"}}}
	c.Agents.Defaults.ModelName = "a"
	for _, format := range []string{"anthropic-messages", "openai"} {
		if _, err := Account(c, "p", AccountInput{ChatFormat: &format}); err != nil {
			t.Fatal(err)
		}
		if err := c.BindRegistry(""); err != nil {
			t.Fatal(err)
		}
		m, err := c.GetModelConfig("a")
		if err != nil || m.Provider != "deepseek" || m.Account.ChatFormat != format || m.APIKey() != "test-key" {
			t.Fatalf("lost account or format %q: %v", format, err)
		}
	}
}

func TestAccountUpdateSlotSwapNoOpAndAtomicValidation(t *testing.T) {
	t.Setenv("PICOCLAW_KEY_PASSPHRASE", "")
	c := registry(t)
	p := c.ModelRegistry.Provider("p")
	p.AuthType = "api_key"
	p.Generation = 5
	c.ProviderSecrets = map[string]config.ProviderSecret{
		"p": {Keys: []string{"fixture-private-A111", "fixture-private-B222"}},
	}

	// Empty no-op update must not bump Generation.
	if _, err := Account(c, "p", AccountInput{KeyAction: "update", APIKeys: []string{"", ""}}); err != nil {
		t.Fatalf("no-op update failed: %v", err)
	}
	if p.Generation != 5 {
		t.Fatalf("no-op update bumped Generation to %d, want 5", p.Generation)
	}

	// Swapping slot 0 and slot 1 must preserve both keys without silently dropping one.
	if _, err := Account(c, "p", AccountInput{
		KeyAction: "update",
		APIKeys:   []string{"fixture-private-B222", "fixture-private-A111"},
	}); err != nil {
		t.Fatalf("slot swap failed: %v", err)
	}
	swapped := c.RegistryKeys("p")
	if got := swapped.Values(); !slices.Equal(got, []string{"fixture-private-B222", "fixture-private-A111"}) {
		t.Fatalf("after swap keys = %v, want [B222 A111]", got)
	}

	// Overwriting slot 0 with a new key while moving slot 0's previous key into slot 1.
	if _, err := Account(c, "p", AccountInput{
		KeyAction: "update",
		APIKeys:   []string{"fixture-private-C333", "fixture-private-B222"},
	}); err != nil {
		t.Fatalf("replace-and-move failed: %v", err)
	}
	moved := c.RegistryKeys("p")
	if got := moved.Values(); !slices.Equal(got, []string{"fixture-private-C333", "fixture-private-B222"}) {
		t.Fatalf("after replace-and-move keys = %v, want [C333 B222]", got)
	}

	// Failed key validation during a rebind must NOT mutate provider, secrets, or models.
	origProvider := *p
	origSecrets := slices.Clone(c.ProviderSecrets["p"].Keys)
	origEnabled := c.ModelRegistry.Models[0].Enabled
	newBase := "http://127.0.0.1:4455/v1"
	if _, err := Account(c, "p", AccountInput{
		APIBase:   &newBase,
		KeyAction: "replace",
		APIKeys:   []string{"file://forbidden"},
	}); err == nil {
		t.Fatal("expected error for invalid key during rebind")
	}
	if *p != origProvider || !slices.Equal(c.ProviderSecrets["p"].Keys, origSecrets) || c.ModelRegistry.Models[0].Enabled != origEnabled {
		t.Fatalf("failed Account() call mutated state: provider=%+v secrets=%v enabled=%v", *p, c.ProviderSecrets["p"].Keys, c.ModelRegistry.Models[0].Enabled)
	}
}

func TestUpdateModelNameValidationAndPaddedNullParam(t *testing.T) {
	c := registry(t)
	longName := strings.Repeat("x", 121)
	if err := Update(c, "a", RegistryModelInput{Name: &longName}); err == nil {
		t.Fatal("expected error for model name > 120 runes")
	}
	newlineName := "bad\nname"
	if err := Update(c, "a", RegistryModelInput{Name: &newlineName}); err == nil {
		t.Fatal("expected error for model name containing newline")
	}
	if c.ModelRegistry.Model("a").Name == longName || c.ModelRegistry.Model("a").Name == newlineName {
		t.Fatal("invalid name mutated model")
	}

	off := false
	c.ModelRegistry.Models[0].Params.Streaming = &off
	if err := Update(c, "a", RegistryModelInput{Params: map[string]json.RawMessage{"streaming": json.RawMessage("  null \n")}}); err != nil {
		t.Fatalf("padded null failed: %v", err)
	}
	if c.ModelRegistry.Model("a").Params.Streaming != nil {
		t.Fatal("padded null did not clear streaming param")
	}
}

func TestParameterRulesContextOnlyLimitMatchesEffectiveParams(t *testing.T) {
	c := registry(t)
	c.ModelRegistry.Models[0].Discovered = map[string]config.ModelMetadata{
		"models.dev": {
			Limits: config.TokenLimits{Context: 8192},
		},
	}
	if err := c.BindRegistry(""); err != nil {
		t.Fatal(err)
	}
	v := Models(c, "p", "")[0]
	rule := v.ParameterRules["max_tokens"]
	if rule.Maximum == nil || *rule.Maximum != 8192 || rule.Source != "catalog" {
		t.Fatalf("max_tokens rule = %+v, want maximum=8192 source=catalog", rule)
	}
	if v.EffectiveParams.MaxTokens == nil || *v.EffectiveParams.MaxTokens != 8192 {
		t.Fatalf("EffectiveParams.MaxTokens = %v, want 8192", v.EffectiveParams.MaxTokens)
	}
	if err := Update(c, "a", RegistryModelInput{Params: map[string]json.RawMessage{"max_tokens": json.RawMessage("9000")}}); err == nil {
		t.Fatal("accepted max_tokens above context-only catalog limit")
	}
}

func TestAccountAntigravityUsesProviderMetadataDefaultBase(t *testing.T) {
	c := registry(t)
	name := "Code Assist"
	proto := "antigravity"
	authType := "oauth"
	id, err := Account(c, "", AccountInput{Name: &name, Protocol: &proto, AuthType: &authType})
	if err != nil {
		t.Fatalf("Account(antigravity) error = %v", err)
	}
	p := c.ModelRegistry.Provider(id)
	if p == nil || p.APIBase != "https://cloudcode-pa.googleapis.com" {
		t.Fatalf("antigravity account = %+v, want default APIBase", p)
	}
}
