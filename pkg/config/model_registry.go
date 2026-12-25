package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sipeed/picoclaw/pkg/credential"
	modeltypes "github.com/sipeed/picoclaw/pkg/modelregistry/types"
)

const RegistryVersion = 1

// Slices preserve the operator's selection order. IDs are independent of that order.
type ModelRegistry struct {
	SchemaVersion int               `json:"schema_version"`
	Providers     []ProviderAccount `json:"providers"`
	Models        []RegisteredModel `json:"models"`
	GlobalParams  ModelParams       `json:"global_params"`
}

type (
	ProviderAccount = modeltypes.ProviderAccount
	RegisteredModel = modeltypes.RegisteredModel
	ModelParams     = modeltypes.ModelParams
)

// ProviderSecret stores literal credentials or references in .security.yml only.
type ProviderSecret struct {
	Keys  []string `yaml:"api_keys,omitempty" json:"-"`
	OAuth string   `yaml:"oauth,omitempty" json:"-"`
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

// ParameterChoices supplies the closed sets used for validation and editing.
func ParameterChoices(name string) []string {
	return modeltypes.ParameterChoices(name)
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
		if !p.ValidChatFormat() {
			return fmt.Errorf("model_registry.providers[%d].chat_format invalid", i)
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
		if !m.Overrides.Valid() {
			return fmt.Errorf("model_registry.models[%d].capability_overrides invalid", i)
		}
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

// RegistryKeyAt resolves exactly one stored slot. RegistryKeys deduplicates
// values and skips missing references, so its indices are not editor slots.
func (c *Config) RegistryKeyAt(pid string, index int) (string, error) {
	keys := c.ProviderSecrets[pid].Keys
	if index < 0 || index >= len(keys) {
		return "", errors.New("unknown key slot")
	}
	key, err := credential.NewResolver(filepath.Dir(c.registryPath)).Resolve(keys[index])
	return strings.TrimSpace(key), err
}

// RegistryKeyPreviews preserves slot order even for unresolved references.
// Never expose the original value, a credential file path or ciphertext.
func (c *Config) RegistryKeyPreviews(pid string) []string {
	keys := c.ProviderSecrets[pid].Keys
	previews := make([]string, len(keys))
	for i := range keys {
		previews[i] = "••••••••"
		key, err := c.RegistryKeyAt(pid, i)
		if err == nil {
			runes := []rune(strings.TrimSpace(key))
			if len(runes) >= 12 {
				previews[i] += string(runes[len(runes)-4:])
			}
		}
	}
	return previews
}

func (c *Config) RegistryKeys(pid string) SecureStrings {
	var result SecureStrings
	resolver := credential.NewResolver(filepath.Dir(c.registryPath))
	for _, v := range c.ProviderSecrets[pid].Keys {
		key, err := resolver.Resolve(v)
		key = strings.TrimSpace(key)
		if err != nil || key == "" || slices.ContainsFunc(result, func(k *SecureString) bool { return k.String() == key }) {
			continue
		}
		result = append(result, &SecureString{raw: v, resolved: key})
	}
	return result
}

// RegistryOAuth resolves the stored OAuth grant for provider pid directly from
// ProviderSecrets without relying on enabled models in ModelList.
func (c *Config) RegistryOAuth(pid string) *SecureString {
	if c == nil {
		return nil
	}
	v := c.ProviderSecrets[pid].OAuth
	if v == "" {
		return nil
	}
	data, err := credential.NewResolver(filepath.Dir(c.registryPath)).Resolve(v)
	if err != nil || !json.Valid([]byte(data)) {
		return nil
	}
	return &SecureString{raw: v, resolved: data}
}

// ProtectProviderCredential preserves literal values when encryption is not configured.
// With a passphrase, encryption failures must never downgrade to plaintext.
func ProtectProviderCredential(pass, value string) (string, error) {
	if pass == "" {
		return value, nil
	}
	return credential.Encrypt(pass, "", value)
}

// ProtectKeys accepts raw key material only. A remote caller cannot use a key
// field as a request to read an arbitrary credential file on the Gateway.
func ProtectKeys(values []string) (ProviderSecret, error) {
	var s ProviderSecret
	pass := credential.PassphraseProvider()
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
		enc, err := ProtectProviderCredential(pass, v)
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
	ChatFormat string
	ID         string
	Generation uint64
	ConfigPath string
	Revision   uint64
	OAuth      *SecureString
	oauthMu    sync.RWMutex
	oauth      *SecureString
	oauthSet   bool
	cursor     atomic.Uint64
}

// GetOAuth returns the latest OAuth credential for this account.
func (a *RuntimeAccount) GetOAuth() *SecureString {
	if a == nil {
		return nil
	}
	a.oauthMu.RLock()
	defer a.oauthMu.RUnlock()
	if a.oauthSet {
		return a.oauth
	}
	return a.OAuth
}

// SetOAuth caches an updated OAuth credential on this account without mutating
// the initial OAuth field read during config redaction setup.
func (a *RuntimeAccount) SetOAuth(oauth *SecureString) {
	if a == nil {
		return
	}
	a.oauthMu.Lock()
	a.oauth = oauth
	a.oauthSet = true
	a.oauthMu.Unlock()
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
			a = &RuntimeAccount{ID: p.ID, ChatFormat: p.ChatFormat, Generation: p.Generation, ConfigPath: c.registryPath, Revision: c.Revision}
			accounts[p.ID] = a
			if p.AuthType == "api_key" {
				keys[p.ID] = c.RegistryKeys(p.ID)
			}
			if p.AuthType == "oauth" {
				a.OAuth = c.RegistryOAuth(p.ID)
			}
		}
		metadata := m.Metadata()
		params := metadata.EffectiveParams(m.Params.Inherit(r.GlobalParams))
		mc := &ModelConfig{ModelName: m.ID, Provider: p.Protocol, Model: m.UpstreamID, APIBase: p.APIBase, AuthMethod: p.AuthType, Account: a, Uses: m.Evidence(), Metadata: metadata,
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

// ProtocolFamily groups alternate request formats for the same provider.
// Credentials still require an identical base URL and authentication method.
func ProtocolFamily(id string) string {
	return modeltypes.ProtocolFamily(id)
}

// GenericChatFormats lists the portable HTTP formats for providers without
// their own protocol family. The empty override retains vendor-specific
// Chat Completions behavior (reasoning, tool calls, and request defaults).
func GenericChatFormats(provider string) []string {
	return modeltypes.GenericChatFormats(provider)
}
