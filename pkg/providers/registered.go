package providers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/auth"
	"github.com/sipeed/picoclaw/pkg/config"
	anthropicmessages "github.com/sipeed/picoclaw/pkg/providers/anthropic_messages"
	oauthprovider "github.com/sipeed/picoclaw/pkg/providers/oauth"
)

// ElevenLabsTranscriptionModelID is the model handled by the Scribe adapter.
const ElevenLabsTranscriptionModelID = "scribe_v1"

// TranscriptionAdapter is shared by model eligibility and by ASR dispatch.
// It describes available transports only. Capability and authentication are
// checked separately, before a transport can be used.
func TranscriptionAdapter(protocol, model string) string {
	protocol = NormalizeProvider(protocol)
	if protocol == "elevenlabs" {
		if model == "" || model == ElevenLabsTranscriptionModelID {
			return "elevenlabs"
		}
		return ""
	}
	switch protocol {
	case "azure":
		return "audio-model"
	case "openai", "litellm", "openrouter", "groq", "zhipu", "gemini", "nvidia",
		"ollama", "moonshot", "shengsuanyun", "deepseek", "cerebras",
		"vivgrid", "volcengine", "vllm", "qwen-portal", "qwen-intl", "qwen-us",
		"mistral", "avian", "minimax", "longcat", "modelscope", "novita",
		"alibaba-coding", "zai", "mimo":
		if strings.Contains(strings.ToLower(model), "whisper") || model == "gpt-4o-transcribe" || model == "gpt-4o-mini-transcribe" {
			return "whisper"
		}
		if protocol != "mimo" {
			return "audio-model"
		}
		if model == "" {
			return "whisper"
		}
	}
	return ""
}

// HasAdapter is independent of capability evidence. A document cannot
// manufacture a transport that the Gateway doesn't implement.
func HasAdapter(protocol, method, purpose string) bool {
	protocol = NormalizeProvider(protocol)
	if method == "oauth" {
		return (protocol == "openai" || protocol == "anthropic" || protocol == "antigravity") && (purpose == config.PurposeChat || purpose == config.PurposeVision)
	}
	switch purpose {
	case config.PurposeChat, config.PurposeVision:
		return IsDefaultModelProvider(protocol) && IsHTTPAPIProtocol(protocol)
	case config.PurposeImage:
		return protocol == "openai" || protocol == "gemini" || protocol == "openrouter"
	case config.PurposeASR:
		return TranscriptionAdapter(protocol, "") != ""
	case config.PurposeVideo:
		return IsHTTPAPIProtocol(protocol) && !slices.Contains([]string{"anthropic", "anthropic-messages", "alibaba-coding-anthropic", "azure", "gemini", "elevenlabs", "bedrock", "github-copilot"}, protocol)
	case config.PurposeTTS:
		return protocol == "mimo" || protocol == "openai" || protocol == "groq" || protocol == "litellm"
	}
	return false
}

func Authenticated(mc *config.ModelConfig) bool {
	if mc == nil {
		return false
	}
	protocol, _ := ExtractProtocol(mc)
	switch mc.AuthMethod {
	case "oauth":
		grant := auth.AccountGrant(mc.Account)
		return grant != nil && (!grant.IsExpired() || grant.RefreshToken != "" && (protocol == "openai" || protocol == "antigravity"))
	case "none":
		return IsHTTPAPIProtocol(protocol) && !requiresAPIKeyForEndpoint(protocol, mc.APIBase)
	default:
		for _, k := range mc.APIKeys {
			if strings.TrimSpace(k.String()) != "" {
				return true
			}
		}
		return false
	}
}

// UseProblem returns a stable public reason. Unmanaged in-process providers
// (for example injected providers) have no registry metadata.
func UseProblem(mc *config.ModelConfig, purpose string) string {
	if mc == nil {
		return "unknown_model"
	}
	if mc.Account == nil {
		return ""
	}
	if !mc.Enabled {
		return "disabled"
	}
	if valid, known := mc.Uses[purpose]; known && !valid {
		return "capability_denied"
	}
	if !HasAdapter(mc.Provider, mc.AuthMethod, purpose) || purpose == config.PurposeASR && TranscriptionAdapter(mc.Provider, mc.Model) == "" {
		return "no_adapter"
	}
	if !mc.Uses[purpose] {
		return "capability_unknown"
	}
	if !Authenticated(mc) {
		return "authentication_unavailable"
	}
	return ""
}

func Eligible(cfg *config.Config, id, purpose string) bool {
	mc, err := cfg.GetModelConfig(id)
	return err == nil && UseProblem(mc, purpose) == ""
}

func accountProvider(mc *config.ModelConfig) (LLMProvider, string, error) {
	protocol, id := ExtractProtocol(mc)
	if !Authenticated(mc) {
		return nil, "", errors.New("model account is not authenticated")
	}
	if mc.AuthMethod == "oauth" {
		source := auth.AccountTokenSource(mc.Account, protocol)
		switch protocol {
		case "openai":
			grant := auth.AccountGrant(mc.Account)
			return oauthprovider.NewCodexProviderWithTokenSource(grant.AccessToken, grant.AccountID, source), id, nil
		case "anthropic":
			return anthropicmessages.NewProviderWithOptions("", "", "", mc.RequestTimeout, anthropicmessages.WithTokenSource(func() (string, error) { t, _, err := source(); return t, err })), id, nil
		case "antigravity":
			return oauthprovider.NewAccountAntigravityProvider(source), id, nil
		}
		return nil, "", errors.New("OAuth adapter unavailable")
	}
	return createProviderFromConfig(mc)
}

// registeredProvider keeps routing identity separate from the upstream model.
// It is also the final media gate for direct calls and fallback candidates.
type registeredProvider struct {
	model   *config.ModelConfig
	clients []LLMProvider
}

func CreateProviderFromConfig(mc *config.ModelConfig) (LLMProvider, string, error) {
	if mc == nil || mc.Account == nil {
		return createProviderFromConfig(mc)
	}
	if !mc.Enabled {
		return nil, "", errors.New("model is disabled")
	}
	p := &registeredProvider{model: mc}
	for i := 0; i < max(1, len(mc.APIKeys)); i++ {
		copy := *mc
		if len(mc.APIKeys) > 0 {
			copy.APIKeys = config.SecureStrings{mc.APIKeys[i]}
		}
		client, _, err := accountProvider(&copy)
		if err != nil {
			p.Close()
			return nil, "", err
		}
		p.clients = append(p.clients, client)
	}
	return p, mc.Model, nil
}

func (p *registeredProvider) GetDefaultModel() string { return p.model.Model }
func (p *registeredProvider) Close() {
	for _, v := range p.clients {
		if c, ok := v.(StatefulProvider); ok {
			c.Close()
		}
	}
}
func (p *registeredProvider) SupportsThinking() bool {
	c, ok := p.clients[0].(ThinkingCapable)
	return ok && c.SupportsThinking()
}
func (p *registeredProvider) SupportsNativeSearch() bool {
	c, ok := p.clients[0].(NativeSearchCapable)
	return ok && c.SupportsNativeSearch()
}
func (p *registeredProvider) ReplaysReasoningContent() bool {
	c, ok := p.clients[0].(ReasoningReplayCapable)
	return ok && c.ReplaysReasoningContent()
}

func (p *registeredProvider) call(ctx context.Context, messages []Message, tools []ToolDefinition, model string, opts map[string]any, onText func(string), onEvent func(StreamChunk)) (*LLMResponse, error) {
	if model != "" && model != p.model.Model && model != p.model.ModelName {
		return nil, errors.New("model does not match account binding")
	}
	purpose := config.PurposeChat
	for _, m := range messages {
		for _, media := range m.Media {
			kind := config.PurposeVision
			if strings.HasPrefix(media, "data:audio/") {
				kind = config.PurposeASR
			}
			if reason := UseProblem(p.model, kind); reason != "" {
				return nil, fmt.Errorf("model %s: %s", kind, reason)
			}
			purpose = kind
		}
		for _, att := range m.Attachments {
			if att.Type == "image" || strings.HasPrefix(att.ContentType, "image/") {
				purpose = config.PurposeVision
			}
		}
	}
	if reason := UseProblem(p.model, purpose); reason != "" {
		return nil, fmt.Errorf("model %s: %s", purpose, reason)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := p.model.CheckBinding(purpose); err != nil {
		return nil, err
	}
	if p.model.RequestTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(p.model.RequestTimeout)*time.Second)
		defer cancel()
	}
	start := p.model.Account.Next(len(p.clients))
	var last error
	for i := range p.clients {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		client := p.clients[(start+i)%len(p.clients)]
		emitted := false
		var resp *LLMResponse
		if stream, ok := client.(StreamingEventProvider); ok && onEvent != nil {
			resp, last = stream.ChatStreamEvents(ctx, messages, tools, p.model.Model, opts, func(c StreamChunk) { emitted = true; onEvent(c) })
		} else if stream, ok := client.(StreamingProvider); ok && onText != nil {
			resp, last = stream.ChatStream(ctx, messages, tools, p.model.Model, opts, func(c string) { emitted = true; onText(c) })
		} else {
			resp, last = client.Chat(ctx, messages, tools, p.model.Model, opts)
		}
		if last == nil {
			return resp, nil
		}
		if emitted || resp != nil || purpose == config.PurposeASR {
			// Unclassified so that the outer fallback chain cannot replay it.
			return resp, errors.New("model request interrupted")
		}
		last = publicRequestError(last, p.model)
		failure := ClassifyError(last, p.model.Provider, p.model.Model)
		if failure == nil || !slices.Contains([]FailoverReason{FailoverAuth, FailoverRateLimit, FailoverBilling, FailoverOverloaded}, failure.Reason) {
			break
		}
	}
	return nil, last
}

// Classify before discarding transport details. The inner error can contain
// response bodies, reflected credentials, headers, and private endpoints.
func publicRequestError(err error, mc *config.ModelConfig) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	safe := errors.New("model request failed")
	failure := ClassifyError(err, mc.Provider, mc.Model)
	if failure == nil {
		return safe
	}
	return &FailoverError{
		Reason: failure.Reason, Status: failure.Status, Provider: mc.Provider, Model: mc.ModelName,
		BillingUnverified: failure.BillingUnverified, Wrapped: safe,
	}
}

func (p *registeredProvider) Chat(ctx context.Context, m []Message, t []ToolDefinition, id string, o map[string]any) (*LLMResponse, error) {
	return p.call(ctx, m, t, id, o, nil, nil)
}
func (p *registeredProvider) ChatStream(ctx context.Context, m []Message, t []ToolDefinition, id string, o map[string]any, fn func(string)) (*LLMResponse, error) {
	return p.call(ctx, m, t, id, o, fn, nil)
}
func (p *registeredProvider) ChatStreamEvents(ctx context.Context, m []Message, t []ToolDefinition, id string, o map[string]any, fn func(StreamChunk)) (*LLMResponse, error) {
	return p.call(ctx, m, t, id, o, nil, fn)
}
