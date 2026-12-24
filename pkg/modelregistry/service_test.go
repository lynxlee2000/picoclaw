package modelregistry

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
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
	if err := Declare(c, "a", map[string]string{"vision": "provider manual, 2026 section 2"}, "admin"); err != nil {
		t.Fatal(err)
	}
	c.Agents.Defaults.Auxiliary.Vision = "a"
	if err := ValidateChange(registry(t), c, ""); err != nil {
		t.Fatal(err)
	}
	if m := Models(c, "p", "vision"); len(m) != 1 || m[0].ID != "a" {
		t.Fatal("documented vision should be eligible")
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
	if err := Declare(c, "a", map[string]string{"vision": "old manual"}, "admin"); err == nil {
		t.Fatal("overrode a known denial")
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
	c.ModelRegistry.Models[0].Declarations = map[string]config.CapabilityDeclaration{"vision": {Document: "a"}}
	base := "http://127.0.0.1:3344/v1/"
	if _, err := Account(c, "p", protocol.AccountInput{APIBase: &base}); err != nil {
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
		err := Update(c, models[i].ID, protocol.RegistryModelInput{Params: map[string]json.RawMessage{"temperature": json.RawMessage("0")}})
		if err == nil {
			t.Fatal("saved ignored temperature")
		}
	}
	if err := Update(c, "a", protocol.RegistryModelInput{Params: map[string]json.RawMessage{"streaming": json.RawMessage("null")}}); err != nil {
		t.Fatal(err)
	}
	if got := Models(c, "p", "")[0].ParameterRules["streaming"].Source; got != "default" {
		t.Fatal("clearing override did not restore default")
	}
}
