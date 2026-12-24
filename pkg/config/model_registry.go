package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sipeed/picoclaw/pkg/credential"
)

const RegistryVersion = 1

// Slices preserve the operator's selection order. IDs are independent of that order.
type ModelRegistry struct {
	SchemaVersion int               `json:"schema_version"`
	Providers     []ProviderAccount `json:"providers"`
	Models        []RegisteredModel `json:"models"`
	GlobalParams  ModelParams       `json:"global_params"`
}

type ProviderAccount struct {
	ID         string `json:"provider_id"`
	Name       string `json:"name"`
	Protocol   string `json:"protocol"`
	APIBase    string `json:"api_base"`
	AuthType   string `json:"auth_type"`
	Generation uint64 `json:"generation"`
}

// ProviderSecret holds references only. Resolved values live in the runtime projection.
type ProviderSecret struct {
	Keys  []string `yaml:"api_keys,omitempty" json:"-"`
	OAuth string   `yaml:"oauth,omitempty" json:"-"`
}

type CapabilityDeclaration struct {
	Document string    `json:"document"`
	By       string    `json:"by"`
	At       time.Time `json:"at"`
}

type RegisteredModel struct {
	ID           string                           `json:"model_id"`
	ProviderID   string                           `json:"provider_id"`
	UpstreamID   string                           `json:"upstream_id"`
	Name         string                           `json:"name"`
	Enabled      bool                             `json:"enabled"`
	Source       string                           `json:"source"`
	Missing      bool                             `json:"missing,omitempty"`
	LastSeen     *time.Time                       `json:"last_seen,omitempty"`
	Upstream     PurposeEvidence                  `json:"upstream_evidence,omitempty"`
	Gateway      PurposeEvidence                  `json:"gateway_evidence,omitempty"`
	Declarations map[string]CapabilityDeclaration `json:"declarations,omitempty"`
	Params       ModelParams                      `json:"params"`
	Fallbacks    []string                         `json:"fallbacks,omitempty"`
}

type ModelParams struct {
	Temperature         *float64 `json:"temperature,omitempty"`
	MaxTokens           *int     `json:"max_tokens,omitempty"`
	ContextWindow       *int     `json:"context_window,omitempty"`
	RPM                 *int     `json:"rpm,omitempty"`
	RequestTimeout      *int     `json:"request_timeout,omitempty"`
	ThinkingLevel       *string  `json:"thinking_level,omitempty"`
	MaxTokensField      *string  `json:"max_tokens_field,omitempty"`
	ToolSchemaTransform *string  `json:"tool_schema_transform,omitempty"`
	Streaming           *bool    `json:"streaming,omitempty"`
}

func NewModelRegistry() *ModelRegistry {
	return &ModelRegistry{SchemaVersion: RegistryVersion, Providers: []ProviderAccount{}, Models: []RegisteredModel{}}
}

func (r *ModelRegistry) Provider(id string) *ProviderAccount {
	if r != nil {
		for i := range r.Providers {
			if r.Providers[i].ID == id {
				return &r.Providers[i]
			}
		}
	}
	return nil
}
func (r *ModelRegistry) Model(id string) *RegisteredModel {
	if r != nil {
		for i := range r.Models {
			if r.Models[i].ID == id {
				return &r.Models[i]
			}
		}
	}
	return nil
}
func (m RegisteredModel) Evidence() PurposeEvidence {
	out := m.Upstream.Merge(m.Gateway)
	for p, d := range m.Declarations {
		if _, known := out[p]; !known && strings.TrimSpace(d.Document) != "" {
			out[p] = true
		}
	}
	return out
}
func (p ModelParams) Inherit(g ModelParams) ModelParams {
	if p.Temperature == nil {
		p.Temperature = g.Temperature
	}
	if p.MaxTokens == nil {
		p.MaxTokens = g.MaxTokens
	}
	if p.ContextWindow == nil {
		p.ContextWindow = g.ContextWindow
	}
	return p
}

// ParameterChoices supplies the closed sets used for validation and editing.
func ParameterChoices(name string) []string {
	switch name {
	case "thinking_level":
		return []string{"off", "low", "medium", "high", "xhigh", "adaptive"}
	case "max_tokens_field":
		return []string{"max_tokens", "max_completion_tokens"}
	case "tool_schema_transform":
		return []string{"simple"}
	case "streaming":
		return []string{"true", "false"}
	}
	return nil
}

func (p ModelParams) Validate(global bool) error {
	if p.Temperature != nil && (*p.Temperature < 0 || *p.Temperature > 2) {
		return errors.New("temperature must be in [0, 2]")
	}
	for k, v := range map[string]*int{"max_tokens": p.MaxTokens, "context_window": p.ContextWindow, "rpm": p.RPM, "request_timeout": p.RequestTimeout} {
		if v != nil && (*v < 1 || *v > 2147483647) {
			return fmt.Errorf("%s must be a positive 32-bit integer", k)
		}
	}
	if p.MaxTokens != nil && p.ContextWindow != nil && *p.MaxTokens > *p.ContextWindow {
		return errors.New("max_tokens exceeds context_window")
	}
	if global && (p.RPM != nil || p.RequestTimeout != nil || p.ThinkingLevel != nil || p.MaxTokensField != nil || p.ToolSchemaTransform != nil || p.Streaming != nil) {
		return errors.New("only temperature, max_tokens and context_window are global")
	}
	for name, value := range map[string]*string{"thinking_level": p.ThinkingLevel, "max_tokens_field": p.MaxTokensField, "tool_schema_transform": p.ToolSchemaTransform} {
		if value != nil && !slices.Contains(ParameterChoices(name), *value) {
			return fmt.Errorf("invalid %s", name)
		}
	}
	return nil
}

func (r *ModelRegistry) Validate() error {
	if r == nil || r.SchemaVersion != RegistryVersion {
		return errors.New("unsupported model_registry.schema_version")
	}
	if err := r.GlobalParams.Validate(true); err != nil {
		return fmt.Errorf("model_registry.global_params: %w", err)
	}
	ids := map[string]bool{}
	pairs := map[[2]string]bool{}
	for i, p := range r.Providers {
		if p.ID == "" || ids[p.ID] || strings.TrimSpace(p.Name) == "" || p.Protocol == "" || strings.ContainsAny(p.ID, "/ \t\r\n") {
			return fmt.Errorf("model_registry.providers[%d]: invalid or duplicate account", i)
		}
		ids[p.ID] = true
		if p.AuthType != "api_key" && p.AuthType != "oauth" && p.AuthType != "none" {
			return fmt.Errorf("model_registry.providers[%d].auth_type invalid", i)
		}
		u, err := url.Parse(p.APIBase)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("model_registry.providers[%d].api_base invalid", i)
		}
	}
	for i, m := range r.Models {
		if r.Provider(m.ProviderID) == nil {
			return fmt.Errorf("model_registry.models[%d].provider_id missing", i)
		}
		pair := [2]string{m.ProviderID, strings.TrimSpace(m.UpstreamID)}
		if m.ID == "" || ids[m.ID] || strings.ContainsAny(m.ID, "/ \t\r\n") || pair[1] == "" || pair[1] != m.UpstreamID || pairs[pair] {
			return fmt.Errorf("model_registry.models[%d]: invalid or duplicate model", i)
		}
		ids[m.ID] = true
		pairs[pair] = true
		if err := m.Params.Inherit(r.GlobalParams).Validate(false); err != nil {
			return fmt.Errorf("model_registry.models[%d].params: %w", i, err)
		}
		if err := (&ModelConfig{ModelName: m.ID, Model: m.UpstreamID}).Validate(); err != nil {
			return fmt.Errorf("model_registry.models[%d].upstream_id: %w", i, err)
		}
	}
	visiting, done := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(id string) error {
		if visiting[id] {
			return fmt.Errorf("model_registry.models[%s].fallbacks: cycle", id)
		}
		if done[id] {
			return nil
		}
		m := r.Model(id)
		if m == nil {
			return fmt.Errorf("missing model %s", id)
		}
		visiting[id] = true
		for j, next := range m.Fallbacks {
			if slices.Contains(m.Fallbacks[:j], next) {
				return fmt.Errorf("model_registry.models[%s].fallbacks[%d]: duplicate", id, j)
			}
			if err := visit(next); err != nil {
				return fmt.Errorf("model_registry.models[%s].fallbacks[%d]: %w", id, j, err)
			}
		}
		delete(visiting, id)
		done[id] = true
		return nil
	}
	for _, m := range r.Models {
		if err := visit(m.ID); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) HasRegistry() bool {
	// In-process callers can inject their own model list without a disk registry.
	return c != nil && c.ModelRegistry != nil && (len(c.ModelRegistry.Models) > 0 || len(c.ModelList) == 0)
}

func validReference(v string) bool {
	return strings.HasPrefix(v, credential.FileScheme) || strings.HasPrefix(v, credential.EncScheme)
}

func (c *Config) RegistryKeys(pid string) SecureStrings {
	var result SecureStrings
	resolver := credential.NewResolver(filepath.Dir(c.registryPath))
	for _, v := range c.ProviderSecrets[pid].Keys {
		if !validReference(v) {
			continue
		}
		key, err := resolver.Resolve(v)
		key = strings.TrimSpace(key)
		if err != nil || key == "" || slices.ContainsFunc(result, func(k *SecureString) bool { return k.String() == key }) {
			continue
		}
		result = append(result, &SecureString{raw: v, resolved: key})
	}
	return result
}

// ProtectKeys accepts raw key material only. A remote caller cannot use a key
// field as a request to read an arbitrary credential file on the Gateway.
func ProtectKeys(values []string) (ProviderSecret, error) {
	var s ProviderSecret
	pass := credential.PassphraseProvider()
	if pass == "" {
		return s, errors.New("credential_store_locked")
	}
	seen := map[string]bool{}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		if validReference(v) || strings.ContainsAny(v, "\r\n") {
			return s, errors.New("invalid_key")
		}
		seen[v] = true
		enc, err := credential.Encrypt(pass, "", v)
		if err != nil {
			return ProviderSecret{}, errors.New("credential_store_unavailable")
		}
		s.Keys = append(s.Keys, enc)
	}
	if len(s.Keys) == 0 {
		return s, errors.New("empty_key_group")
	}
	return s, nil
}

// RuntimeAccount is shared by all enabled models belonging to one account.
// Only real requests advance its cursor.
type RuntimeAccount struct {
	ID         string
	Generation uint64
	ConfigPath string
	Revision   uint64
	OAuth      *SecureString
	cursor     atomic.Uint64
}

func (a *RuntimeAccount) Next(n int) int {
	if a == nil || n < 2 {
		return 0
	}
	return int((a.cursor.Add(1) - 1) % uint64(n))
}
func (m *ModelConfig) Supports(purpose string) bool {
	return m != nil && (m.Account == nil || m.Uses[purpose])
}

func valueOrZero[T any](p *T) (out T) {
	if p != nil {
		return *p
	}
	return out
}

func (c *Config) BindRegistry(path string) error {
	r := c.ModelRegistry
	if r == nil {
		return nil
	}
	if err := r.Validate(); err != nil {
		return err
	}
	if path != "" {
		c.registryPath = path
	}
	// These are execution limits only. Old agents.defaults sampling fields
	// have no serialization binding and cannot restore a cleared override.
	c.Agents.Defaults.MaxTokens = DefaultModelMaxTokens
	if r.GlobalParams.MaxTokens != nil {
		c.Agents.Defaults.MaxTokens = *r.GlobalParams.MaxTokens
	}
	c.Agents.Defaults.ContextWindow = valueOrZero(r.GlobalParams.ContextWindow)
	c.Agents.Defaults.Temperature = r.GlobalParams.Temperature
	accounts := map[string]*RuntimeAccount{}
	keys := map[string]SecureStrings{}
	runtime := make(SecureModelList, 0, len(r.Models))
	for _, m := range r.Models {
		if !m.Enabled {
			continue
		}
		p := r.Provider(m.ProviderID)
		a := accounts[p.ID]
		if a == nil {
			a = &RuntimeAccount{ID: p.ID, Generation: p.Generation, ConfigPath: c.registryPath, Revision: c.Revision}
			accounts[p.ID] = a
			if p.AuthType == "api_key" {
				keys[p.ID] = c.RegistryKeys(p.ID)
			}
			if v := c.ProviderSecrets[p.ID].OAuth; p.AuthType == "oauth" && validReference(v) {
				if data, err := credential.NewResolver(filepath.Dir(c.registryPath)).Resolve(v); err == nil && json.Valid([]byte(data)) {
					a.OAuth = &SecureString{raw: v, resolved: data}
				}
			}
		}
		params := m.Params.Inherit(r.GlobalParams)
		mc := &ModelConfig{ModelName: m.ID, Provider: p.Protocol, Model: m.UpstreamID, APIBase: p.APIBase, AuthMethod: p.AuthType, Account: a, Uses: m.Evidence(),
			APIKeys: keys[p.ID], Enabled: true, Fallbacks: slices.Clone(m.Fallbacks),
			Temperature: params.Temperature, MaxTokens: valueOrZero(params.MaxTokens), ContextWindow: valueOrZero(params.ContextWindow),
			RPM: valueOrZero(params.RPM), RequestTimeout: valueOrZero(params.RequestTimeout), ThinkingLevel: valueOrZero(params.ThinkingLevel),
			MaxTokensField: valueOrZero(params.MaxTokensField), ToolSchemaTransform: valueOrZero(params.ToolSchemaTransform)}
		mc.Streaming.Enabled = valueOrZero(params.Streaming)
		runtime = append(runtime, mc)
	}
	c.ModelList = runtime
	return nil
}

// RequestKey is used by non-chat transports at the actual point of dispatch.
func (m *ModelConfig) RequestKey() string {
	if len(m.APIKeys) == 0 {
		return ""
	}
	return m.APIKeys[m.Account.Next(len(m.APIKeys))].String()
}
