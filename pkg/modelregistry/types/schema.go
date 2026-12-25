package types

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

const (
	PurposeChat   = "chat"
	PurposeVision = "vision"
	PurposeImage  = "image_generation"
	PurposeASR    = "transcription"
	PurposeTTS    = "tts"
	PurposeVideo  = "video"

	DefaultModelMaxTokens = 32768
	UpstreamSource        = "upstream"
)

func ModelPurposes() []string {
	return []string{PurposeChat, PurposeVision, PurposeImage, PurposeASR, PurposeTTS, PurposeVideo}
}

type ProviderAccount struct {
	ID         string `json:"provider_id"`
	Name       string `json:"name"`
	Protocol   string `json:"protocol"`
	ChatFormat string `json:"chat_format,omitempty"`
	APIBase    string `json:"api_base"`
	AuthType   string `json:"auth_type"`
	Generation uint64 `json:"generation"`
}

type RegisteredModel struct {
	Overrides  ModelOverrides           `json:"capability_overrides,omitzero"`
	ID         string                   `json:"model_id"`
	ProviderID string                   `json:"provider_id"`
	UpstreamID string                   `json:"upstream_id"`
	Name       string                   `json:"name"`
	Enabled    bool                     `json:"enabled"`
	Source     string                   `json:"source"`
	Missing    bool                     `json:"missing,omitempty"`
	LastSeen   *time.Time               `json:"last_seen,omitempty"`
	Upstream   PurposeEvidence          `json:"upstream_evidence,omitempty"`
	Discovered map[string]ModelMetadata `json:"metadata_by_source,omitempty"`
	Params     ModelParams              `json:"params"`
	Fallbacks  []string                 `json:"fallbacks,omitempty"`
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

type ModelReference struct {
	ModelID string `json:"model_id"`
	Purpose string `json:"purpose"`
	Path    string `json:"path"`
}

// Modalities distinguishes a missing list from a provider's exhaustive list.
// Some providers explicitly advertise that a list is only partial.
type Modalities struct {
	Input          []string        `json:"input_modalities,omitempty"`
	Output         []string        `json:"output_modalities,omitempty"`
	InputComplete  *bool           `json:"input_modalities_complete,omitempty"`
	OutputComplete *bool           `json:"output_modalities_complete,omitempty"`
	Capabilities   map[string]bool `json:"capabilities,omitempty"`
}

// PurposeEvidence is a three-state set. An absent entry is unknown, not false.
type PurposeEvidence map[string]bool

func (e PurposeEvidence) Merge(other PurposeEvidence) PurposeEvidence {
	out := maps.Clone(e)
	if out == nil {
		out = PurposeEvidence{}
	}
	for k, v := range other {
		if old, known := out[k]; !known || old {
			out[k] = v
		}
	}
	return out
}

func hasModality(items []string, modality string) bool {
	for _, v := range items {
		if strings.EqualFold(strings.TrimSpace(v), modality) {
			return true
		}
	}
	return false
}

func (m Modalities) Evidence() PurposeEvidence {
	out := PurposeEvidence{}
	for _, p := range ModelPurposes() {
		if ok, exists := m.Capabilities[p]; exists {
			out[p] = ok
		}
	}
	test := func(items []string, complete *bool, modality, purpose string, positive bool) {
		if len(items) == 0 {
			return
		}
		if hasModality(items, modality) {
			if positive {
				out = out.Merge(PurposeEvidence{purpose: true})
			}
			return
		}
		if complete == nil || *complete {
			out[purpose] = false
		}
	}
	test(m.Input, m.InputComplete, "image", PurposeVision, true)
	test(m.Input, m.InputComplete, "video", PurposeVideo, true)
	test(m.Input, m.InputComplete, "audio", PurposeASR, false)
	test(m.Output, m.OutputComplete, "image", PurposeImage, true)
	test(m.Output, m.OutputComplete, "audio", PurposeTTS, false)
	test(m.Output, m.OutputComplete, "text", PurposeChat, false)
	test(m.Output, m.OutputComplete, "text", PurposeASR, false)
	return out
}

// ModelMetadata describes the model, independent of account credentials,
// user overrides and the transports implemented by this Gateway. A nil flag
// is unknown, and a zero token limit means the source did not specify one.
type ModelMetadata struct {
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Family      string `json:"family,omitempty"`
	Kind        string `json:"kind,omitempty"`
	CanonicalID string `json:"canonical_id,omitempty"`
	Status      string `json:"status,omitempty"`
	Released    string `json:"released,omitempty"`
	Updated     string `json:"updated,omitempty"`
	Knowledge   string `json:"knowledge,omitempty"`
	Modalities
	Limits           TokenLimits       `json:"limits,omitzero"`
	Reasoning        *bool             `json:"reasoning,omitempty"`
	ReasoningOptions []ReasoningOption `json:"reasoning_options,omitempty"`
	ToolCall         *bool             `json:"tool_call,omitempty"`
	StructuredOutput *bool             `json:"structured_output,omitempty"`
	Temperature      *bool             `json:"temperature,omitempty"`
	Attachment       *bool             `json:"attachment,omitempty"`
	OpenWeights      *bool             `json:"open_weights,omitempty"`
	Pricing          *TokenPricing     `json:"pricing,omitempty"`
}

type TokenLimits struct {
	Context int `json:"context,omitempty"`
	Input   int `json:"input,omitempty"`
	Output  int `json:"output,omitempty"`
}

type ReasoningOption struct {
	Type   string   `json:"type"`
	Values []string `json:"values,omitempty"`
	Min    *int     `json:"min,omitempty"`
	Max    *int     `json:"max,omitempty"`
}

// TokenPricing is the base price in USD per million tokens. Zero is a price.
type TokenPricing struct {
	Input       *float64 `json:"input,omitempty"`
	Output      *float64 `json:"output,omitempty"`
	CacheRead   *float64 `json:"cache_read,omitempty"`
	CacheWrite  *float64 `json:"cache_write,omitempty"`
	Reasoning   *float64 `json:"reasoning,omitempty"`
	InputAudio  *float64 `json:"input_audio,omitempty"`
	OutputAudio *float64 `json:"output_audio,omitempty"`
}

// HasData excludes empty entries from a successful match.
func (m ModelMetadata) HasData() bool {
	return m.Name != "" || m.Family != "" || m.Description != "" || m.Kind != "" || m.CanonicalID != "" ||
		m.Status != "" || m.Released != "" || m.Updated != "" || m.Knowledge != "" ||
		m.HasCapabilities() || m.OpenWeights != nil || m.Pricing != nil
}

// Purpose decisions belong here, not in the vendor's decoder. An embedding
// model can advertise text output and image input without being a chat model.
func (m ModelMetadata) Evidence() PurposeEvidence {
	if m.Kind != "" && m.Kind != "chat" && m.Kind != "model" {
		result := PurposeEvidence{PurposeChat: false, PurposeVision: false, PurposeVideo: false}
		if use, ok := specializedPurpose[m.Kind]; ok {
			result[use] = true
		} else if !slices.Contains([]string{"embedding", "reranking", "video", "realtime"}, m.Kind) {
			return (Modalities{Capabilities: m.Capabilities}).Evidence()
		}
		return result.Merge(Modalities{Capabilities: m.Capabilities}.Evidence())
	}
	out := m.Modalities.Evidence()
	if m.Kind == "chat" || hasModality(m.Input, "text") && hasModality(m.Output, "text") {
		out = out.Merge(PurposeEvidence{PurposeChat: true})
	}
	genericKind := m.Kind == "" || m.Kind == "model"
	if genericKind && len(m.Input) == 1 && hasModality(m.Input, "audio") && hasModality(m.Output, "text") && (m.InputComplete == nil || *m.InputComplete) {
		out = out.Merge(PurposeEvidence{PurposeASR: true, PurposeChat: false})
	}
	if genericKind && len(m.Output) == 1 && hasModality(m.Output, "audio") && hasModality(m.Input, "text") && (m.OutputComplete == nil || *m.OutputComplete) {
		out = out.Merge(PurposeEvidence{PurposeTTS: true})
	}
	return out
}

var specializedPurpose = map[string]string{"image": PurposeImage, "speech": PurposeTTS, "transcription": PurposeASR}

// Fill only missing fields. Modalities and reasoning settings stay paired
// with the completeness flag and options from the same source.
func (m *ModelMetadata) Fill(other ModelMetadata) {
	if m.Capabilities == nil {
		m.Capabilities = other.Capabilities
	}
	m.Name = cmp.Or(m.Name, other.Name)
	m.Description = cmp.Or(m.Description, other.Description)
	m.Family = cmp.Or(m.Family, other.Family)
	m.Kind = cmp.Or(m.Kind, other.Kind)
	m.CanonicalID = cmp.Or(m.CanonicalID, other.CanonicalID)
	m.Status = cmp.Or(m.Status, other.Status)
	m.Released = cmp.Or(m.Released, other.Released)
	m.Updated = cmp.Or(m.Updated, other.Updated)
	m.Knowledge = cmp.Or(m.Knowledge, other.Knowledge)
	if len(m.Input) == 0 {
		m.Input, m.InputComplete = other.Input, other.InputComplete
	}
	if len(m.Output) == 0 {
		m.Output, m.OutputComplete = other.Output, other.OutputComplete
	}
	m.Limits.Context = cmp.Or(m.Limits.Context, other.Limits.Context)
	m.Limits.Input = cmp.Or(m.Limits.Input, other.Limits.Input)
	m.Limits.Output = cmp.Or(m.Limits.Output, other.Limits.Output)
	m.Reasoning = cmp.Or(m.Reasoning, other.Reasoning)
	if m.Reasoning != nil && !*m.Reasoning {
		m.ReasoningOptions = nil
	} else if len(m.ReasoningOptions) == 0 {
		m.ReasoningOptions = other.ReasoningOptions
	}
	m.Temperature = cmp.Or(m.Temperature, other.Temperature)
	m.ToolCall = cmp.Or(m.ToolCall, other.ToolCall)
	m.StructuredOutput = cmp.Or(m.StructuredOutput, other.StructuredOutput)
	m.Attachment = cmp.Or(m.Attachment, other.Attachment)
	m.OpenWeights = cmp.Or(m.OpenWeights, other.OpenWeights)
	m.Pricing = cmp.Or(m.Pricing, other.Pricing)
}

// Metadata resolves the provider first, then fills gaps in stable source order.
func (m RegisteredModel) Metadata() ModelMetadata { return m.Overrides.Apply(m.CatalogMetadata()) }

func (m RegisteredModel) CatalogMetadata() ModelMetadata {
	result := m.Discovered[UpstreamSource]
	for _, name := range slices.Sorted(maps.Keys(m.Discovered)) {
		if name != UpstreamSource {
			result.Fill(m.Discovered[name])
		}
	}
	return result
}

func (m RegisteredModel) Evidence() PurposeEvidence {
	return m.resolveEvidence(nil)
}

// EvidenceWithSources keeps the source displayed by clients consistent with
// the actual decision, including when two public catalogs disagree.
func (m RegisteredModel) EvidenceWithSources() (PurposeEvidence, map[string]string) {
	sources := map[string]string{}
	return m.resolveEvidence(sources), sources
}

func (m RegisteredModel) resolveEvidence(sources map[string]string) PurposeEvidence {
	out := m.Upstream.Merge(nil)
	if sources != nil {
		for use := range out {
			sources[use] = UpstreamSource
		}
	}
	for name, metadata := range m.Discovered {
		if name == UpstreamSource {
			continue
		}
		for use, value := range metadata.Evidence() {
			if _, known := m.Upstream[use]; known {
				continue
			}
			old, known := out[use]
			if known && !old && value {
				continue
			}
			if sources != nil && (!known || old != value || name < sources[use]) {
				sources[use] = name
			}
			out[use] = value
		}
	}
	if len(m.Overrides.Input) > 0 || len(m.Overrides.Output) > 0 {
		md := m.Metadata()
		edited := md.Evidence()
		if len(md.Input) > 0 && !hasModality(md.Input, "text") {
			edited[PurposeChat] = false
		}
		for _, use := range ModelPurposes() {
			switch use {
			case PurposeVision, PurposeVideo, PurposeASR:
				if len(m.Overrides.Input) == 0 {
					continue
				}
			case PurposeImage, PurposeTTS:
				if len(m.Overrides.Output) == 0 {
					continue
				}
			case PurposeChat:
				// Only override PurposeChat on a single-sided edit when Input explicitly removes text,
				// or when both Input and Output were explicitly overridden.
				if len(m.Overrides.Input) == 0 || (len(m.Overrides.Output) == 0 && edited[PurposeChat]) {
					continue
				}
			}
			value, known := edited[use]
			if !known && (use == PurposeASR || use == PurposeTTS) {
				value = false
				known = true
			}
			if !known {
				continue
			}
			out[use] = value
			if sources != nil {
				sources[use] = "override"
			}
		}
	}
	return out
}

func (m ModelMetadata) ThinkingChoices() []string {
	if m.Reasoning != nil && !*m.Reasoning {
		return nil
	}
	choices := ParameterChoices("thinking_level")
	for _, option := range m.ReasoningOptions {
		if option.Type != "effort" || len(option.Values) == 0 {
			continue
		}
		return slices.DeleteFunc(choices, func(level string) bool {
			if level == "off" {
				level = "none"
			}
			return !slices.Contains(option.Values, level)
		})
	}
	// A toggle or numeric token budget is not an effort scale.
	if len(m.ReasoningOptions) > 0 {
		return nil
	}
	return choices
}

// Estimated or advertised limits are ceilings, never a request to generate
// the maximum possible output. Stored user preferences remain untouched.
func (m ModelMetadata) EffectiveParams(p ModelParams) ModelParams {
	if limit := m.Limits.Context; limit > 0 && (p.ContextWindow == nil || *p.ContextWindow > limit) {
		p.ContextWindow = &limit
	}
	if m.Limits.Output > 0 || m.Limits.Context > 0 {
		n := DefaultModelMaxTokens
		if p.MaxTokens != nil {
			n = *p.MaxTokens
		}
		if m.Limits.Output > 0 {
			n = min(n, m.Limits.Output)
		}
		if p.ContextWindow != nil {
			n = min(n, *p.ContextWindow)
		}
		p.MaxTokens = &n
	}
	if m.Temperature != nil && !*m.Temperature {
		p.Temperature = nil
	}
	if p.ThinkingLevel != nil && !slices.Contains(m.ThinkingChoices(), *p.ThinkingLevel) {
		p.ThinkingLevel = nil
	}
	if m.ToolCall != nil && !*m.ToolCall {
		p.ToolSchemaTransform = nil
	}
	return p
}

// HasCapabilities excludes catalog entries that only echo an ID or display name.
func (m ModelMetadata) HasCapabilities() bool {
	return len(m.Input)+len(m.Output)+len(m.Capabilities) > 0 || m.Kind != "" && m.Kind != "model" || m.Limits != (TokenLimits{}) ||
		m.Reasoning != nil || len(m.ReasoningOptions) > 0 || m.ToolCall != nil || m.StructuredOutput != nil || m.Temperature != nil || m.Attachment != nil
}

// ModelOverrides stores only edits. Nil inherits the latest catalog value.
// Modalities are complete sets when supplied.
type ModelOverrides struct {
	Input            []string `json:"input,omitempty"`
	Output           []string `json:"output,omitempty"`
	Reasoning        *bool    `json:"reasoning,omitempty"`
	Efforts          []string `json:"efforts,omitempty"`
	ToolCall         *bool    `json:"tool_call,omitempty"`
	StructuredOutput *bool    `json:"structured_output,omitempty"`
	Temperature      *bool    `json:"temperature,omitempty"`
	Attachment       *bool    `json:"attachment,omitempty"`
}

func (o ModelOverrides) Valid() bool {
	valid := func(items, allowed []string) bool {
		for i, x := range items {
			if !slices.Contains(allowed, x) || slices.Contains(items[:i], x) {
				return false
			}
		}
		return true
	}
	return valid(o.Input, []string{"text", "image", "audio", "video", "pdf"}) && valid(o.Output, []string{"text", "image", "audio", "video"}) && valid(o.Efforts, ParameterChoices("thinking_level"))
}

func (o ModelOverrides) Apply(md ModelMetadata) ModelMetadata {
	if len(o.Input) > 0 {
		md.Input = slices.Clone(o.Input)
		md.InputComplete = nil
	}
	if len(o.Output) > 0 {
		md.Output = slices.Clone(o.Output)
		md.OutputComplete = nil
	}
	if len(o.Input) > 0 && len(o.Output) > 0 {
		md.Kind = ""
		md.Capabilities = nil
	} else if (len(o.Input) > 0 || len(o.Output) > 0) && (md.Kind == "" || md.Kind == "chat" || md.Kind == "model") {
		md.Kind = ""
		md.Capabilities = nil
	}
	if o.Reasoning != nil {
		md.Reasoning = o.Reasoning
	}
	if len(o.Efforts) > 0 {
		levels := slices.Clone(o.Efforts)
		for i, level := range levels {
			if level == "off" {
				levels[i] = "none"
			}
		}
		md.ReasoningOptions = []ReasoningOption{{Type: "effort", Values: levels}}
	}
	if md.Reasoning != nil && !*md.Reasoning {
		md.ReasoningOptions = nil
	}
	if o.ToolCall != nil {
		md.ToolCall = o.ToolCall
	}
	if o.StructuredOutput != nil {
		md.StructuredOutput = o.StructuredOutput
	}
	if o.Temperature != nil {
		md.Temperature = o.Temperature
	}
	if o.Attachment != nil {
		md.Attachment = o.Attachment
	}
	return md
}

func (o ModelOverrides) Custom() bool {
	return len(o.Input)+len(o.Output)+len(o.Efforts) > 0 || o.ToolCall != nil || o.Reasoning != nil || o.Temperature != nil || o.StructuredOutput != nil || o.Attachment != nil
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

// ProtocolFamily groups alternate request formats for the same provider.
// Credentials still require an identical base URL and authentication method.
func ProtocolFamily(id string) string {
	switch id {
	case "openai-responses":
		return "openai"
	case "anthropic-messages":
		return "anthropic"
	case "alibaba-coding-anthropic":
		return "alibaba-coding"
	}
	return id
}

// GenericChatFormats lists the portable HTTP formats for providers without
// their own protocol family. The empty override retains vendor-specific
// Chat Completions behavior (reasoning, tool calls, and request defaults).
func GenericChatFormats(provider string) []string {
	switch ProtocolFamily(provider) {
	case "openai", "anthropic", "alibaba-coding", "gemini", "azure", "bedrock",
		"antigravity", "elevenlabs", "opencode-go", "github-copilot":
		return nil
	}
	return []string{"openai", "openai-responses", "anthropic-messages", "gemini"}
}

func (p ProviderAccount) ValidChatFormat() bool {
	return p.ChatFormat == "" || p.AuthType != "oauth" && slices.Contains(GenericChatFormats(p.Protocol), p.ChatFormat)
}

func (p ProviderAccount) ChatProtocol() string {
	if p.ChatFormat == "" || p.ChatFormat == "openai" {
		return p.Protocol
	}
	return p.ChatFormat
}
