// Package modelregistry contains the shared account and model operations.
// Mutations are applied to a private configuration candidate before commit.
package modelregistry

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/providers/common"
)

type Problem struct {
	Status     int                     `json:"-"`
	Code       string                  `json:"error"`
	Field      string                  `json:"field,omitempty"`
	References []config.ModelReference `json:"references,omitempty"`
}

func (e *Problem) Error() string { return e.Code + " " + e.Field }
func Invalid(field string) error { return &Problem{Status: 400, Code: "invalid_field", Field: field} }
func Missing(kind string) error  { return &Problem{Status: 404, Code: kind + "_not_found"} }
func Conflict(code string, refs []config.ModelReference) error {
	return &Problem{Status: 409, Code: code, References: refs}
}

func Account(c *config.Config, id string, in AccountInput) (string, error) {
	r := c.ModelRegistry
	var existing *config.ProviderAccount
	create := id == ""
	var prev config.ProviderAccount
	if create {
		prev = config.ProviderAccount{ID: "p_" + rand.Text(), AuthType: "api_key", Generation: 1}
	} else {
		existing = r.Provider(id)
		if existing == nil {
			return "", Missing("provider")
		}
		prev = *existing
	}
	next := prev
	if in.Name != nil {
		next.Name = strings.TrimSpace(*in.Name)
	}
	if in.Protocol != nil {
		next.Protocol = providers.NormalizeProvider(*in.Protocol)
	}
	if next.Protocol != prev.Protocol {
		next.ChatFormat = ""
	}
	if in.ChatFormat != nil {
		next.ChatFormat = strings.TrimSpace(*in.ChatFormat)
	}
	if in.APIBase != nil {
		next.APIBase = strings.TrimRight(strings.TrimSpace(*in.APIBase), "/")
	}
	if in.AuthType != nil {
		next.AuthType = strings.TrimSpace(*in.AuthType)
	}
	if next.Name == "" || len([]rune(next.Name)) > 120 || strings.ContainsAny(next.Name, "\r\n") {
		return "", Invalid("name")
	}
	if !providers.IsSupportedModelProvider(next.Protocol) || !providers.IsHTTPAPIProtocol(next.Protocol) && next.Protocol != "antigravity" && next.Protocol != "elevenlabs" {
		return "", Invalid("protocol")
	}
	if !next.ValidChatFormat() {
		return "", Invalid("chat_format")
	}
	if next.APIBase == "" {
		next.APIBase = providers.DefaultAPIBaseForProtocol(next.Protocol)
	}
	u, err := url.Parse(next.APIBase)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || u.Scheme != "https" && u.Scheme != "http" {
		return "", Invalid("api_base")
	}
	u.Host = strings.ToLower(u.Host)
	next.APIBase = u.String()
	switch next.AuthType {
	case "api_key":
		if next.Protocol == "antigravity" {
			return "", Invalid("auth_type")
		}
	case "none":
		if !providers.Authenticated(&config.ModelConfig{APIBase: next.APIBase, Provider: next.Protocol, AuthMethod: "none"}) {
			return "", Invalid("auth_type")
		}
	case "oauth":
		if !providers.HasAdapter(next.Protocol, next.AuthType, config.PurposeChat) {
			return "", Invalid("auth_type")
		}
		if base := providers.DefaultAPIBaseForProtocol(next.Protocol); base != "" && next.APIBase != strings.TrimRight(base, "/") {
			return "", Invalid("api_base")
		}
	default:
		return "", Invalid("auth_type")
	}
	sameFamily := !create && next.APIBase == prev.APIBase && next.AuthType == prev.AuthType && config.ProtocolFamily(next.Protocol) == config.ProtocolFamily(prev.Protocol)
	rebind := !create && !sameFamily
	if sameFamily {
		if next.Protocol != prev.Protocol || next.ChatFormat != prev.ChatFormat {
			next.Generation++
		}
	} else if rebind {
		ids := IDs(r, id)
		if refs := c.ReferencesTo(ids...); len(refs) > 0 {
			return "", Conflict("model_in_use", refs)
		}
		next.Generation++
	}
	if in.KeyAction == "" && len(in.APIKeys) > 0 {
		in.KeyAction = "replace"
	}
	if in.KeyAction != "replace" && in.KeyAction != "update" && len(in.APIKeys) > 0 {
		return "", Invalid("api_keys")
	}
	if len(in.RemoveSlots) > 0 && in.KeyAction != "update" {
		return "", Invalid("remove_slots")
	}
	var (
		hasSecretUpdate bool
		deleteSecret    bool
		nextSecret      config.ProviderSecret
	)
	switch in.KeyAction {
	case "", "keep":
	case "update":
		// Empty slots retain the existing protected value. Never round-trip
		// masked strings, or move saved keys to another endpoint.
		var keys []string
		if !rebind {
			keys = slices.Clone(c.ProviderSecrets[id].Keys)
		}
		if create || next.AuthType != "api_key" || len(keys) == 0 || len(in.APIKeys) < len(keys) {
			return "", Invalid("api_keys")
		}
		removed := make(map[int]bool, len(in.RemoveSlots))
		for _, i := range in.RemoveSlots {
			if i < 0 || i >= len(keys) || removed[i] || in.APIKeys[i] != "" {
				return "", Invalid("remove_slots")
			}
			removed[i] = true
		}
		slotPlain := make([]string, len(keys))
		existingPlain := make(map[string]int, len(keys))
		for i := range keys {
			if removed[i] {
				continue
			}
			if val, err := c.RegistryKeyAt(id, i); err == nil && val != "" {
				slotPlain[i] = val
				if strings.TrimSpace(in.APIKeys[i]) == "" {
					existingPlain[val] = i
				}
			}
		}
		keysChanged := len(removed) > 0
		for i, value := range in.APIKeys {
			trimmed := strings.TrimSpace(value)
			if trimmed == "" {
				continue
			}
			if prevIdx, dup := existingPlain[trimmed]; dup && prevIdx != i {
				if i < len(keys) && slotPlain[i] != "" {
					if _, oldDup := existingPlain[slotPlain[i]]; oldDup {
						removed[i] = true
						keysChanged = true
					} else {
						existingPlain[slotPlain[i]] = i
					}
				}
				continue
			}
			secret, err := config.ProtectKeys([]string{trimmed})
			if err != nil || len(secret.Keys) != 1 {
				code := "invalid_field"
				if err != nil {
					code = err.Error()
				}
				return "", &Problem{Status: 400, Code: code, Field: "api_keys"}
			}
			if i < len(keys) {
				if slotPlain[i] != "" {
					if idx, ok := existingPlain[slotPlain[i]]; ok && idx == i {
						delete(existingPlain, slotPlain[i])
					}
				}
				if keys[i] != secret.Keys[0] {
					keys[i] = secret.Keys[0]
					keysChanged = true
				}
				slotPlain[i] = trimmed
				existingPlain[trimmed] = i
			} else {
				existingPlain[trimmed] = len(keys)
				keys = append(keys, secret.Keys[0])
				keysChanged = true
			}
		}
		if keysChanged {
			kept := keys[:0]
			for i, key := range keys {
				if !removed[i] {
					kept = append(kept, key)
				}
			}
			hasSecretUpdate = true
			if len(kept) == 0 {
				deleteSecret = true
			} else {
				nextSecret = config.ProviderSecret{Keys: kept}
			}
			next.Generation++
		}
	case "replace":
		if next.AuthType != "api_key" {
			return "", Invalid("auth_type")
		}
		secret, err := config.ProtectKeys(in.APIKeys)
		if err != nil {
			return "", &Problem{Status: 400, Code: err.Error(), Field: "api_keys"}
		}
		hasSecretUpdate = true
		nextSecret = secret
		next.Generation++
	case "clear":
		hasSecretUpdate = true
		deleteSecret = true
		next.Generation++
	default:
		return "", Invalid("key_action")
	}

	if create {
		r.Providers = append(r.Providers, next)
	} else {
		*existing = next
		if rebind {
			delete(c.ProviderSecrets, id)
			for i := range r.Models {
				m := &r.Models[i]
				if m.ProviderID == id {
					m.Missing = true
					m.LastSeen = nil
					m.Upstream = nil
					m.Discovered = nil
					m.Overrides = config.ModelOverrides{}
					m.Enabled = false
				}
			}
		}
	}
	if hasSecretUpdate {
		if deleteSecret {
			delete(c.ProviderSecrets, next.ID)
		} else {
			if c.ProviderSecrets == nil {
				c.ProviderSecrets = map[string]config.ProviderSecret{}
			}
			c.ProviderSecrets[next.ID] = nextSecret
		}
	}
	return next.ID, nil
}

func IDs(r *config.ModelRegistry, pid string) []string {
	ids := []string{}
	for _, m := range r.Models {
		if m.ProviderID == pid {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

func Accounts(c *config.Config) []AccountView {
	out := []AccountView{}
	for _, p := range c.ModelRegistry.Providers {
		secret := c.ProviderSecrets[p.ID]
		a := AccountView{ProviderAccount: p, Configured: p.AuthType == "none" || len(secret.Keys) > 0 || secret.OAuth != "", CanFetch: providers.IsModelProviderFetchable(p.Protocol) && p.AuthType != "oauth"}
		for _, m := range c.ModelRegistry.Models {
			if m.ProviderID == p.ID {
				a.ModelCount++
				if m.Enabled {
					a.EnabledCount++
				}
			}
		}
		out = append(out, a)
	}
	return out
}

func parameters(p *config.ProviderAccount, m *config.RegisteredModel) []string {
	out := []string{"request_timeout"}
	evidence := m.Evidence()
	chat, known := evidence[config.PurposeChat]
	if !providers.HasAdapter(p.Protocol, p.AuthType, config.PurposeChat) || known && !chat && !evidence[config.PurposeVision] {
		return out
	}
	out = append(out, "max_tokens", "context_window", "rpm", "streaming")
	// These adapters either reject temperature or fix it on the wire.
	metadata := m.Metadata()
	id := strings.ToLower(m.UpstreamID)
	if (metadata.Temperature == nil || *metadata.Temperature) && !common.ModelDeprecatesTemperature(id) && !(strings.Contains(id, "kimi") && strings.Contains(id, "k2")) && !(p.AuthType == "oauth" && p.Protocol == "openai") {
		out = append(out, "temperature")
	}
	thinkingChoices := metadata.ThinkingChoices()
	if p.Protocol == "openai" && p.AuthType == "oauth" {
		thinkingChoices = slices.DeleteFunc(thinkingChoices, func(value string) bool { return value == "adaptive" })
	}
	if len(thinkingChoices) > 0 && p.Protocol != "azure" && p.Protocol != "antigravity" {
		out = append(out, "thinking_level")
	}
	if p.AuthType != "oauth" {
		if metadata.ToolCall == nil || *metadata.ToolCall {
			out = append(out, "tool_schema_transform")
		}
		if !slices.Contains([]string{"anthropic", "anthropic-messages", "alibaba-coding-anthropic", "gemini", "azure", "opencode-go"}, p.ChatProtocol()) {
			out = append(out, "max_tokens_field")
		}
	}
	return out
}

func exceedsLimit(own, global *int, limit int) bool {
	if own != nil {
		return *own > limit
	}
	return global != nil && *global > limit
}

func catalogMaxTokensLimit(limits config.TokenLimits) int {
	limit := limits.Output
	if limits.Context > 0 && (limit == 0 || limits.Context < limit) {
		limit = limits.Context
	}
	return limit
}

func parameterRules(v *ModelView, global config.ModelParams) map[string]ParameterRule {
	m := v.Params
	own := map[string]bool{
		"temperature": m.Temperature != nil, "max_tokens": m.MaxTokens != nil, "context_window": m.ContextWindow != nil,
		"rpm": m.RPM != nil, "request_timeout": m.RequestTimeout != nil, "thinking_level": m.ThinkingLevel != nil,
		"max_tokens_field": m.MaxTokensField != nil, "tool_schema_transform": m.ToolSchemaTransform != nil, "streaming": m.Streaming != nil,
	}
	inherited := map[string]bool{"temperature": global.Temperature != nil, "max_tokens": global.MaxTokens != nil, "context_window": global.ContextWindow != nil}
	rules := make(map[string]ParameterRule, len(v.Parameters))
	zero, one, two, maxInt := 0, 1, 2, 2147483647
	for _, field := range v.Parameters {
		rule := ParameterRule{Source: "default", Choices: config.ParameterChoices(field)}
		if own[field] {
			rule.Source = "model"
		} else if inherited[field] {
			rule.Source = "global"
		}
		if field == "temperature" {
			rule.Minimum, rule.Maximum = &zero, &two
		} else if len(rule.Choices) == 0 {
			rule.Minimum, rule.Maximum = &one, &maxInt
		}
		if field == "thinking_level" {
			rule.Choices = v.Metadata.ThinkingChoices()
		}
		if limit := v.Metadata.Limits.Context; field == "context_window" && limit > 0 {
			rule.Maximum = &limit
			if rule.Source == "default" || exceedsLimit(v.Params.ContextWindow, global.ContextWindow, limit) {
				rule.Source = "catalog"
			}
		}
		if field == "max_tokens" {
			limit := catalogMaxTokensLimit(v.Metadata.Limits)
			if limit > 0 {
				rule.Maximum = &limit
				if (rule.Source == "default" && limit < config.DefaultModelMaxTokens) || exceedsLimit(v.Params.MaxTokens, global.MaxTokens, limit) {
					rule.Source = "catalog"
				}
			}
		}
		if field == "thinking_level" && v.Protocol == "openai" && v.AuthType == "oauth" {
			rule.Choices = slices.DeleteFunc(rule.Choices, func(value string) bool { return value == "adaptive" })
		}
		rules[field] = rule
	}
	return rules
}

func Models(c *config.Config, pid, purpose string) []ModelView {
	out := []ModelView{}
	for _, m := range c.ModelRegistry.Models {
		if pid != "" && m.ProviderID != pid {
			continue
		}
		p := c.ModelRegistry.Provider(m.ProviderID)
		if p == nil {
			continue
		}
		v := ModelView{RegisteredModel: m, AuthType: p.AuthType, ProviderName: p.Name, Protocol: p.Protocol, Eligible: []string{}, Problems: map[string]string{}, EffectiveParams: m.Params.Inherit(c.ModelRegistry.GlobalParams), Parameters: parameters(p, &m)}
		v.Metadata = m.Metadata()
		v.EffectiveParams = v.Metadata.EffectiveParams(v.EffectiveParams)
		v.Capabilities, v.CapabilitySources = m.EvidenceWithSources()
		v.ParameterRules = parameterRules(&v, c.ModelRegistry.GlobalParams)
		if !slices.Contains(v.Parameters, "temperature") {
			v.EffectiveParams.Temperature = nil
		}
		if !slices.Contains(v.Parameters, "max_tokens") {
			v.EffectiveParams.MaxTokens = nil
			v.EffectiveParams.ContextWindow = nil
		}
		mc, _ := c.GetModelConfig(m.ID)
		for _, use := range config.ModelPurposes() {
			reason := providers.UseProblem(mc, use)
			if !m.Enabled {
				reason = "disabled"
			}
			if reason != "" {
				v.Problems[use] = reason
			} else {
				v.Eligible = append(v.Eligible, use)
			}
		}
		if purpose == "" || slices.Contains(v.Eligible, purpose) {
			out = append(out, v)
		}
	}
	return out
}

func PatchParams(current *config.ModelParams, fields map[string]json.RawMessage, allowed []string) error {
	b, err := json.Marshal(current)
	if err != nil {
		return err
	}
	var values map[string]json.RawMessage
	if err = json.Unmarshal(b, &values); err != nil {
		return err
	}
	for k, v := range fields {
		if !slices.Contains(allowed, k) {
			return Invalid("params." + k)
		}
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			delete(values, k)
		} else {
			values[k] = v
		}
	}
	b, err = json.Marshal(values)
	if err != nil {
		return Invalid("params")
	}
	var next config.ModelParams
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err = d.Decode(&next); err != nil {
		return Invalid("params")
	}
	if err = next.Validate(false); err != nil {
		return Invalid("params." + err.Error())
	}
	*current = next
	return nil
}

func (catalogs Catalogs) Add(c *config.Config, pid string, in RegistryModelInput) (string, error) {
	r := c.ModelRegistry
	p := r.Provider(pid)
	if p == nil {
		return "", Missing("provider")
	}
	id := strings.TrimSpace(in.UpstreamID)
	if id == "" || in.Enabled != nil && *in.Enabled {
		return "", Invalid("upstream_id_or_enabled")
	}
	for _, m := range r.Models {
		if m.ProviderID == pid && m.UpstreamID == id {
			return "", Conflict("duplicate_model", nil)
		}
	}
	m := config.RegisteredModel{ID: "m_" + rand.Text(), Name: id, ProviderID: pid, UpstreamID: id, Source: "manual"}
	catalogs.Apply(&m)
	r.Models = append(r.Models, m)
	in.UpstreamID = ""
	return m.ID, Update(c, m.ID, in)
}

func Update(c *config.Config, id string, in RegistryModelInput) error {
	m := c.ModelRegistry.Model(id)
	if m == nil {
		return Missing("model")
	}
	if in.UpstreamID != "" {
		return Invalid("upstream_id")
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if len([]rune(name)) > 120 || strings.ContainsAny(name, "\r\n") {
			return Invalid("name")
		}
		if name == "" {
			name = m.UpstreamID
		}
		m.Name = name
	}
	if in.Enabled != nil {
		if !*in.Enabled && m.Enabled {
			if refs := c.ReferencesTo(id); len(refs) > 0 {
				return Conflict("model_in_use", refs)
			}
		}
		m.Enabled = *in.Enabled
	}
	if in.Overrides != nil {
		if !in.Overrides.Valid() {
			return Invalid("capability_overrides")
		}
		m.Overrides = *in.Overrides
	}
	if in.Params != nil {
		p := c.ModelRegistry.Provider(m.ProviderID)
		next := m.Params
		if err := PatchParams(&next, in.Params, parameters(p, m)); err != nil {
			return err
		}
		metadata := m.Metadata()
		if _, changed := in.Params["thinking_level"]; changed && next.ThinkingLevel != nil && !slices.Contains(metadata.ThinkingChoices(), *next.ThinkingLevel) {
			return Invalid("params.thinking_level")
		}
		if limit := catalogMaxTokensLimit(metadata.Limits); limit > 0 {
			if _, changed := in.Params["max_tokens"]; changed && next.MaxTokens != nil && *next.MaxTokens > limit {
				return Invalid("params.max_tokens")
			}
		}
		if _, changed := in.Params["context_window"]; changed && metadata.Limits.Context > 0 && next.ContextWindow != nil && *next.ContextWindow > metadata.Limits.Context {
			return Invalid("params.context_window")
		}
		if p.AuthType == "oauth" && p.Protocol == "openai" && next.ThinkingLevel != nil && *next.ThinkingLevel == "adaptive" {
			return Invalid("params.thinking_level")
		}
		m.Params = next
	}
	if in.Fallbacks != nil {
		m.Fallbacks = slices.Clone(*in.Fallbacks)
	}
	return nil
}

func SetDefault(c *config.Config, primary string, chain []string) error {
	if primary == "" && len(chain) > 0 {
		return Invalid("fallback_chain")
	}
	for i, id := range chain {
		if id == "" || id == primary || slices.Contains(chain[:i], id) {
			return Invalid("fallback_chain")
		}
	}
	// An explicit choice revalidates the entire chain, including retained
	// members whose authorization or catalog evidence may have expired.
	var invalid []config.ModelReference
	if primary != "" && !providers.Eligible(c, primary, config.PurposeChat) {
		invalid = append(invalid, config.ModelReference{ModelID: primary, Purpose: config.PurposeChat, Path: "agents.defaults.model_name"})
	}
	for i, id := range chain {
		if !providers.Eligible(c, id, config.PurposeChat) {
			invalid = append(invalid, config.ModelReference{ModelID: id, Purpose: config.PurposeChat, Path: fmt.Sprintf("agents.defaults.model_fallbacks[%d]", i)})
		}
	}
	if len(invalid) > 0 {
		return Conflict("model_not_eligible", invalid)
	}
	c.Agents.Defaults.ModelName = primary
	c.Agents.Defaults.ModelFallbacks = slices.Clone(chain)
	return nil
}

// validateChains also applies to generic configuration edits. An explicit
// fallback cannot point back to its primary via another model's fallbacks.
func validateChains(c *config.Config) error {
	check := func(primary string, chain []string, field string, required, nested bool) error {
		if required && primary == "" && len(chain) != 0 {
			return Invalid(field)
		}
		visited := make(map[string]bool)
		var loops func(string) bool
		loops = func(id string) bool {
			if id == primary {
				return true
			}
			if !nested || visited[id] {
				return false
			}
			visited[id] = true
			m := c.ModelRegistry.Model(id)
			return m != nil && slices.ContainsFunc(m.Fallbacks, loops)
		}
		for i, id := range chain {
			if id == "" || slices.Contains(chain[:i], id) || loops(id) {
				return Invalid(fmt.Sprintf("%s[%d]", field, i))
			}
		}
		return nil
	}
	d := c.Agents.Defaults
	if err := check(d.ModelName, d.ModelFallbacks, "agents.defaults.model_fallbacks", true, true); err != nil {
		return err
	}
	if err := check(d.GetImageModel(), d.ImageModelFallbacks, "agents.defaults.image_model_fallbacks", true, false); err != nil {
		return err
	}
	for i, a := range c.Agents.List {
		if a.Model != nil {
			if err := check(a.Model.Primary, a.Model.Fallbacks, fmt.Sprintf("agents.list[%d].model.fallbacks", i), false, true); err != nil {
				return err
			}
		}
		if a.Subagents != nil && a.Subagents.Model != nil {
			m := a.Subagents.Model
			if err := check(m.Primary, m.Fallbacks, fmt.Sprintf("agents.list[%d].subagents.model.fallbacks", i), false, true); err != nil {
				return err
			}
		}
	}
	return nil
}

// ValidateChange permits retaining or removing an already-invalid selection
// while rejecting new invalid references. This keeps repair controls usable.
func ValidateChange(before, after *config.Config, path string) error {
	if err := after.BindRegistry(path); err != nil {
		return Invalid(err.Error())
	}
	if err := validateChains(after); err != nil {
		return err
	}
	old := before.ModelReferences()
	for _, ref := range after.ModelReferences() {
		if slices.Contains(old, ref) {
			continue
		}
		m := after.ModelRegistry.Model(ref.ModelID)
		if m == nil {
			return Invalid(ref.Path)
		}
		if !providers.Eligible(after, ref.ModelID, ref.Purpose) {
			return Conflict("model_not_eligible", []config.ModelReference{ref})
		}
	}
	if img := after.Tools.ImageGenerate; img.Enabled && (!before.Tools.ImageGenerate.Enabled || before.Tools.ImageGenerate.ModelName != img.ModelName) {
		if img.ModelName == "" {
			return Invalid("tools.image_generate.model_name")
		}
		if !providers.Eligible(after, img.ModelName, config.PurposeImage) {
			return Conflict("model_not_eligible", []config.ModelReference{{ModelID: img.ModelName, Purpose: config.PurposeImage, Path: "tools.image_generate.model_name"}})
		}
	}
	return nil
}

func Delete(c *config.Config, pid, mid string) error {
	r := c.ModelRegistry
	ids := []string{mid}
	if pid != "" {
		if r.Provider(pid) == nil {
			return Missing("provider")
		}
		ids = IDs(r, pid)
	} else if r.Model(mid) == nil {
		return Missing("model")
	}
	if refs := c.ReferencesTo(ids...); len(refs) > 0 {
		return Conflict("model_in_use", refs)
	}
	r.Models = slices.DeleteFunc(r.Models, func(m config.RegisteredModel) bool { return slices.Contains(ids, m.ID) })
	if pid != "" {
		r.Providers = slices.DeleteFunc(r.Providers, func(p config.ProviderAccount) bool { return p.ID == pid })
		delete(c.ProviderSecrets, pid)
	}
	return nil
}

func Merge(c *config.Config, pid string, entries []providers.UpstreamModelEntry, now time.Time) error {
	return Catalogs(nil).Merge(c, pid, entries, now)
}

func (catalogs Catalogs) Merge(c *config.Config, pid string, entries []providers.UpstreamModelEntry, now time.Time) error {
	r := c.ModelRegistry
	p := r.Provider(pid)
	if p == nil {
		return Missing("provider")
	}
	indexes := map[string]int{}
	for i, m := range r.Models {
		if m.ProviderID == pid {
			indexes[m.UpstreamID] = i
			r.Models[i].Missing = true
		}
	}
	seen := map[string]config.PurposeEvidence{}
	for _, item := range entries {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		metadata := item.ModelMetadata()
		evidence := metadata.Evidence()
		if old, ok := seen[id]; ok {
			evidence = old.Merge(evidence)
		}
		seen[id] = evidence
		i, exists := indexes[id]
		if !exists {
			name := strings.TrimSpace(item.Name)
			if name == "" {
				name = id
			}
			i = len(r.Models)
			indexes[id] = i
			r.Models = append(r.Models, config.RegisteredModel{ID: "m_" + rand.Text(), Name: name, ProviderID: pid, UpstreamID: id, Source: "catalog"})
		}
		m := &r.Models[i]
		catalogs.Apply(m)
		if metadata.HasData() {
			if m.Discovered == nil {
				m.Discovered = map[string]config.ModelMetadata{}
			}
			metadata.Fill(m.Discovered[config.UpstreamSource])
			m.Discovered[config.UpstreamSource] = metadata
		}
		m.Missing = false
		m.LastSeen = &now
		if m.Upstream == nil {
			m.Upstream = config.PurposeEvidence{}
		}
		for use, value := range evidence {
			m.Upstream[use] = value
		}
	}
	return nil
}
