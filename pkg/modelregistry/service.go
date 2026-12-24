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
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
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

func Account(c *config.Config, id string, in protocol.AccountInput) (string, error) {
	r := c.ModelRegistry
	p := r.Provider(id)
	create := id == ""
	if create {
		p = &config.ProviderAccount{ID: "p_" + rand.Text(), AuthType: "api_key", Generation: 1}
	} else if p == nil {
		return "", Missing("provider")
	}
	prev := *p
	if in.Name != nil {
		p.Name = strings.TrimSpace(*in.Name)
	}
	if in.Protocol != nil {
		p.Protocol = providers.NormalizeProvider(*in.Protocol)
	}
	if in.APIBase != nil {
		p.APIBase = strings.TrimRight(strings.TrimSpace(*in.APIBase), "/")
	}
	if in.AuthType != nil {
		p.AuthType = strings.TrimSpace(*in.AuthType)
	}
	if p.Name == "" || len([]rune(p.Name)) > 120 || strings.ContainsAny(p.Name, "\r\n") {
		return "", Invalid("name")
	}
	if !providers.IsSupportedModelProvider(p.Protocol) || !providers.IsHTTPAPIProtocol(p.Protocol) && p.Protocol != "antigravity" && p.Protocol != "elevenlabs" {
		return "", Invalid("protocol")
	}
	if p.APIBase == "" {
		p.APIBase = providers.DefaultAPIBaseForProtocol(p.Protocol)
	}
	if p.Protocol == "antigravity" && p.APIBase == "" {
		p.APIBase = "https://cloudcode-pa.googleapis.com"
	}
	u, err := url.Parse(p.APIBase)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || u.Scheme != "https" && u.Scheme != "http" {
		return "", Invalid("api_base")
	}
	u.Host = strings.ToLower(u.Host)
	p.APIBase = u.String()
	switch p.AuthType {
	case "api_key":
		if p.Protocol == "antigravity" {
			return "", Invalid("auth_type")
		}
	case "none":
		if !providers.Authenticated(&config.ModelConfig{APIBase: p.APIBase, Provider: p.Protocol, AuthMethod: "none"}) {
			return "", Invalid("auth_type")
		}
	case "oauth":
		if !providers.HasAdapter(p.Protocol, p.AuthType, config.PurposeChat) {
			return "", Invalid("auth_type")
		}
		if base := providers.DefaultAPIBaseForProtocol(p.Protocol); base != "" && p.APIBase != strings.TrimRight(base, "/") {
			return "", Invalid("api_base")
		}
	default:
		return "", Invalid("auth_type")
	}
	if !create && (p.APIBase != prev.APIBase || p.Protocol != prev.Protocol || p.AuthType != prev.AuthType) {
		ids := IDs(r, id)
		if refs := c.ReferencesTo(ids...); len(refs) > 0 {
			return "", Conflict("model_in_use", refs)
		}
		delete(c.ProviderSecrets, id)
		p.Generation++
		for i := range r.Models {
			m := &r.Models[i]
			if m.ProviderID == id {
				m.Missing = true
				m.LastSeen = nil
				m.Upstream = nil
				m.Gateway = nil
				m.Declarations = nil
				m.Enabled = false
			}
		}
	}
	if in.KeyAction == "" && len(in.APIKeys) > 0 {
		in.KeyAction = "replace"
	}
	if in.KeyAction != "replace" && len(in.APIKeys) > 0 {
		return "", Invalid("api_keys")
	}
	switch in.KeyAction {
	case "", "keep":
	case "replace":
		if p.AuthType != "api_key" {
			return "", Invalid("auth_type")
		}
		secret, err := config.ProtectKeys(in.APIKeys)
		if err != nil {
			return "", &Problem{Status: 400, Code: err.Error(), Field: "api_keys"}
		}
		if c.ProviderSecrets == nil {
			c.ProviderSecrets = map[string]config.ProviderSecret{}
		}
		c.ProviderSecrets[p.ID] = secret
		p.Generation++
	case "clear":
		delete(c.ProviderSecrets, p.ID)
		p.Generation++
	default:
		return "", Invalid("key_action")
	}
	if create {
		r.Providers = append(r.Providers, *p)
	}
	return p.ID, nil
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

func Accounts(c *config.Config) []protocol.AccountView {
	out := []protocol.AccountView{}
	for _, p := range c.ModelRegistry.Providers {
		secret := c.ProviderSecrets[p.ID]
		a := protocol.AccountView{ProviderAccount: p, Configured: p.AuthType == "none" || len(secret.Keys) > 0 || secret.OAuth != "", CanFetch: providers.IsModelProviderFetchable(p.Protocol) && p.AuthType != "oauth"}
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
	id := strings.ToLower(m.UpstreamID)
	if !common.ModelDeprecatesTemperature(id) && !(strings.Contains(id, "kimi") && strings.Contains(id, "k2")) && !(p.AuthType == "oauth" && p.Protocol == "openai") {
		out = append(out, "temperature")
	}
	if p.Protocol != "azure" && p.Protocol != "antigravity" {
		out = append(out, "thinking_level")
	}
	if p.AuthType != "oauth" {
		out = append(out, "tool_schema_transform")
		if !slices.Contains([]string{"anthropic", "anthropic-messages", "alibaba-coding-anthropic", "gemini", "azure", "opencode-go"}, p.Protocol) {
			out = append(out, "max_tokens_field")
		}
	}
	return out
}

func parameterRules(v *protocol.ModelView, global config.ModelParams) map[string]protocol.ParameterRule {
	m := v.Params
	own := map[string]bool{
		"temperature": m.Temperature != nil, "max_tokens": m.MaxTokens != nil, "context_window": m.ContextWindow != nil,
		"rpm": m.RPM != nil, "request_timeout": m.RequestTimeout != nil, "thinking_level": m.ThinkingLevel != nil,
		"max_tokens_field": m.MaxTokensField != nil, "tool_schema_transform": m.ToolSchemaTransform != nil, "streaming": m.Streaming != nil,
	}
	inherited := map[string]bool{"temperature": global.Temperature != nil, "max_tokens": global.MaxTokens != nil, "context_window": global.ContextWindow != nil}
	rules := make(map[string]protocol.ParameterRule, len(v.Parameters))
	zero, one, two, maxInt := 0, 1, 2, 2147483647
	for _, field := range v.Parameters {
		rule := protocol.ParameterRule{Source: "default", Choices: config.ParameterChoices(field)}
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
		if field == "thinking_level" && v.Protocol == "openai" && v.AuthType == "oauth" {
			rule.Choices = slices.DeleteFunc(rule.Choices, func(value string) bool { return value == "adaptive" })
		}
		rules[field] = rule
	}
	return rules
}

func Models(c *config.Config, pid, purpose string) []protocol.ModelView {
	out := []protocol.ModelView{}
	for _, m := range c.ModelRegistry.Models {
		if pid != "" && m.ProviderID != pid {
			continue
		}
		p := c.ModelRegistry.Provider(m.ProviderID)
		if p == nil {
			continue
		}
		v := protocol.ModelView{RegisteredModel: m, AuthType: p.AuthType, ProviderName: p.Name, Protocol: p.Protocol, Eligible: []string{}, Problems: map[string]string{}, EffectiveParams: m.Params.Inherit(c.ModelRegistry.GlobalParams), Parameters: parameters(p, &m)}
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
		if string(v) == "null" {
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

func Add(c *config.Config, pid string, in protocol.RegistryModelInput) (string, error) {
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
	m := config.RegisteredModel{ID: "m_" + rand.Text(), Name: id, ProviderID: pid, UpstreamID: id, Source: "manual", Gateway: KnownEvidence(p, id)}
	r.Models = append(r.Models, m)
	in.UpstreamID = ""
	return m.ID, Update(c, m.ID, in)
}

func Update(c *config.Config, id string, in protocol.RegistryModelInput) error {
	m := c.ModelRegistry.Model(id)
	if m == nil {
		return Missing("model")
	}
	if in.UpstreamID != "" {
		return Invalid("upstream_id")
	}
	if in.Name != nil {
		m.Name = strings.TrimSpace(*in.Name)
		if m.Name == "" {
			m.Name = m.UpstreamID
		}
	}
	if in.Enabled != nil {
		if !*in.Enabled && m.Enabled {
			if refs := c.ReferencesTo(id); len(refs) > 0 {
				return Conflict("model_in_use", refs)
			}
		}
		m.Enabled = *in.Enabled
	}
	if in.Params != nil {
		p := c.ModelRegistry.Provider(m.ProviderID)
		if err := PatchParams(&m.Params, in.Params, parameters(p, m)); err != nil {
			return err
		}
		if p.AuthType == "oauth" && p.Protocol == "openai" && m.Params.ThinkingLevel != nil && *m.Params.ThinkingLevel == "adaptive" {
			return Invalid("params.thinking_level")
		}
	}
	if in.Fallbacks != nil {
		m.Fallbacks = slices.Clone(*in.Fallbacks)
	}
	return nil
}

// KnownEvidence only covers exact IDs on the adapter's own official endpoint.
// A compatible API or a similar model name is not capability evidence.
func KnownEvidence(p *config.ProviderAccount, id string) config.PurposeEvidence {
	if strings.TrimRight(providers.DefaultAPIBaseForProtocol(p.Protocol), "/") != p.APIBase {
		return nil
	}
	switch p.Protocol {
	case "openai":
		switch id {
		case "whisper-1", "gpt-4o-transcribe", "gpt-4o-mini-transcribe":
			return config.PurposeEvidence{"transcription": true, "chat": false, "vision": false}
		case "gpt-image-1", "dall-e-3":
			return config.PurposeEvidence{"image_generation": true, "chat": false}
		case "gpt-4o", "gpt-4o-mini", "gpt-4.1", "gpt-5.4":
			return config.PurposeEvidence{"chat": true, "vision": true}
		}
	case "elevenlabs":
		if id == providers.ElevenLabsTranscriptionModelID {
			return config.PurposeEvidence{"transcription": true, "chat": false}
		}
	case "groq":
		if id == "whisper-large-v3" || id == "whisper-large-v3-turbo" {
			return config.PurposeEvidence{"transcription": true, "chat": false}
		}
	}
	return nil
}

func Declare(c *config.Config, id string, docs map[string]string, actor string) error {
	m := c.ModelRegistry.Model(id)
	if m == nil {
		return Missing("model")
	}
	p := c.ModelRegistry.Provider(m.ProviderID)
	current := m.Upstream.Merge(m.Gateway)
	next := map[string]config.CapabilityDeclaration{}
	for purpose, doc := range docs {
		doc = strings.TrimSpace(doc)
		if value, known := current[purpose]; known && !value {
			return Conflict("capability_denied", nil)
		} else if known {
			return Invalid("already_known")
		}
		if !providers.HasAdapter(p.Protocol, p.AuthType, purpose) || purpose == config.PurposeASR && providers.TranscriptionAdapter(p.Protocol, m.UpstreamID) == "" {
			return Invalid("no_adapter")
		}
		if doc == "" || len(doc) > 1024 {
			return Invalid("document")
		}
		if link, err := url.Parse(doc); err == nil && link.IsAbs() && (link.User != nil || link.RawQuery != "" || link.Scheme != "https" && link.Scheme != "http") {
			return Invalid("document")
		}
		next[purpose] = config.CapabilityDeclaration{Document: doc, By: actor, At: time.Now().UTC()}
	}
	m.Declarations = next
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
		evidence := item.Evidence()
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
			r.Models = append(r.Models, config.RegisteredModel{ID: "m_" + rand.Text(), Name: name, ProviderID: pid, UpstreamID: id, Source: "catalog", Gateway: KnownEvidence(p, id)})
		}
		m := &r.Models[i]
		m.Missing = false
		m.LastSeen = &now
		if m.Upstream == nil {
			m.Upstream = config.PurposeEvidence{}
		}
		for use, value := range evidence {
			m.Upstream[use] = value
			delete(m.Declarations, use)
		}
	}
	return nil
}
