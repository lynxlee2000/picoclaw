package providers

import (
	"context"
	"errors"
	"fmt"
	"maps"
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
	case "openai", "openai-responses", "litellm", "openrouter", "groq", "zhipu", "gemini", "nvidia",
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

// HasAdapter checks transport support independently of discovered capabilities.
func HasAdapter(protocol, method, purpose string) bool {
	protocol = NormalizeProvider(protocol)
	if method == "oauth" {
		return (protocol == "openai" || protocol == "anthropic" || protocol == "antigravity") && (purpose == config.PurposeChat || purpose == config.PurposeVision)
	}
	switch purpose {
	case config.PurposeChat, config.PurposeVision:
		return IsDefaultModelProvider(protocol) && IsHTTPAPIProtocol(protocol)
	case config.PurposeImage:
		return protocol == "openai" || protocol == "openai-responses" || protocol == "gemini" || protocol == "openrouter"
	case config.PurposeASR:
		return TranscriptionAdapter(protocol, "") != ""
	case config.PurposeVideo:
		return IsHTTPAPIProtocol(protocol) && !slices.Contains([]string{"anthropic", "anthropic-messages", "alibaba-coding-anthropic", "azure", "gemini", "elevenlabs", "bedrock", "github-copilot"}, protocol)
	case config.PurposeTTS:
		return protocol == "mimo" || protocol == "openai" || protocol == "openai-responses" || protocol == "groq" || protocol == "litellm"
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
	effectiveProtocol := mc.Provider
	if mc.Account != nil && mc.Account.ChatFormat != "" && mc.Account.ChatFormat != "openai" &&
		(purpose == config.PurposeChat || purpose == config.PurposeVision || purpose == config.PurposeVideo) {
		effectiveProtocol = mc.Account.ChatFormat
	}
	if !HasAdapter(effectiveProtocol, mc.AuthMethod, purpose) || purpose == config.PurposeASR && TranscriptionAdapter(mc.Provider, mc.Model) == "" {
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
		var provider LLMProvider
		switch protocol {
		case "openai":
			grant := auth.AccountGrant(mc.Account)
			provider = oauthprovider.NewCodexProviderWithTokenSource(grant.AccessToken, grant.AccountID, source)
		case "anthropic":
			userAgent := mc.UserAgent
			if userAgent == "" {
				userAgent = fmt.Sprintf("PicoClaw/%s", config.Version)
			}
			provider = anthropicmessages.NewProviderWithOptions(
				"",
				"",
				userAgent,
				mc.RequestTimeout,
				anthropicmessages.WithProxy(mc.Proxy),
				anthropicmessages.WithCustomHeaders(mc.CustomHeaders),
				anthropicmessages.WithTokenSource(func() (string, error) { t, _, err := source(); return t, err }),
			)
		case "antigravity":
			provider = oauthprovider.NewAccountAntigravityProvider(source)
		default:
			return nil, "", errors.New("OAuth adapter unavailable")
		}
		return finalizeProviderFromConfig(provider, id, mc)
	}
	// Only chat changes format. Discovery, media adapters and authentication
	// continue to use the original provider and account endpoint.
	if format := mc.Account.ChatFormat; format != "" && format != "openai" {
		chat := *mc
		chat.Provider = format
		if protocol == "deepseek" && format == "anthropic-messages" && strings.TrimRight(mc.APIBase, "/") == getDefaultAPIBase("deepseek") {
			chat.APIBase = "https://api.deepseek.com/anthropic"
		}
		return createProviderFromConfig(&chat)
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
	if supported := p.model.Metadata.Reasoning; supported != nil && !*supported {
		return false
	}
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

func collectMessagePurposes(messages []Message) (purposes []string, hasAudio bool) {
	add := func(kind string) {
		if kind == config.PurposeASR {
			hasAudio = true
		}
		if !slices.Contains(purposes, kind) {
			purposes = append(purposes, kind)
		}
	}
	for _, m := range messages {
		for _, media := range m.Media {
			lower := strings.ToLower(strings.TrimSpace(media))
			switch {
			case strings.HasPrefix(lower, "data:audio/"):
				add(config.PurposeASR)
			case strings.HasPrefix(lower, "data:video/"):
				add(config.PurposeVideo)
			default:
				add(config.PurposeVision)
			}
		}
		for _, att := range m.Attachments {
			attType := strings.ToLower(strings.TrimSpace(att.Type))
			contentType := strings.ToLower(strings.TrimSpace(att.ContentType))
			switch {
			case attType == "image" || strings.HasPrefix(contentType, "image/"):
				add(config.PurposeVision)
			case attType == "audio" || strings.HasPrefix(contentType, "audio/"):
				add(config.PurposeASR)
			case attType == "video" || strings.HasPrefix(contentType, "video/"):
				add(config.PurposeVideo)
			}
		}
	}
	if len(purposes) == 0 {
		purposes = []string{config.PurposeChat}
	}
	return purposes, hasAudio
}

func (p *registeredProvider) call(ctx context.Context, messages []Message, tools []ToolDefinition, model string, opts map[string]any, onText func(string), onEvent func(StreamChunk)) (*LLMResponse, error) {
	if model != "" && model != p.model.Model && model != p.model.ModelName {
		return nil, errors.New("model does not match account binding")
	}
	purposes, hasAudio := collectMessagePurposes(messages)
	for _, kind := range purposes {
		if reason := UseProblem(p.model, kind); reason != "" {
			return nil, fmt.Errorf("model %s: %s", kind, reason)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, kind := range purposes {
		if err := p.model.CheckBinding(kind); err != nil {
			return nil, err
		}
	}
	// A fallback may have a different parameter set from the primary model.
	// Never mutate the caller's options shared with another candidate.
	metadata := p.model.Metadata
	if metadata.ToolCall != nil && !*metadata.ToolCall {
		tools = nil
	}
	if len(opts) > 0 {
		opts = maps.Clone(opts)
		if metadata.Temperature != nil && !*metadata.Temperature {
			delete(opts, "temperature")
		}
		if level, ok := opts["thinking_level"].(string); ok && !slices.Contains(metadata.ThinkingChoices(), level) {
			delete(opts, "thinking_level")
		}
		if n, ok := opts["max_tokens"].(int); ok && metadata.Limits.Output > 0 && n > metadata.Limits.Output {
			opts["max_tokens"] = metadata.Limits.Output
		}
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
			attemptCtx := ctx
			var cancel context.CancelFunc
			if p.model.RequestTimeout > 0 {
				attemptCtx, cancel = context.WithTimeout(ctx, time.Duration(p.model.RequestTimeout)*time.Second)
			}
			resp, last = client.Chat(attemptCtx, messages, tools, p.model.Model, opts)
			if cancel != nil {
				cancel()
			}
		}
		if last == nil {
			return resp, nil
		}
		if errors.Is(last, context.Canceled) {
			return resp, context.Canceled
		}
		if errors.Is(last, context.DeadlineExceeded) {
			return resp, context.DeadlineExceeded
		}
		if emitted || resp != nil || hasAudio {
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
// Preserve stable, non-sensitive sentinel reasons needed by compaction and
// multimodal fallback handling.
func publicRequestError(err error, mc *config.ModelConfig) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	msg := strings.ToLower(err.Error())
	failure := ClassifyError(err, mc.Provider, mc.Model)
	safe := safePublicErrorMessage(msg, failure)
	if failure == nil {
		return safe
	}
	return &FailoverError{
		Reason: failure.Reason, Status: failure.Status, Provider: mc.Provider, Model: mc.ModelName,
		BillingUnverified: failure.BillingUnverified, Wrapped: safe,
	}
}

func safePublicErrorMessage(lowerMsg string, failure *FailoverError) error {
	if IsImageDimensionError(lowerMsg) {
		return errors.New("image dimensions exceed max")
	}
	if IsImageSizeError(lowerMsg) {
		return errors.New("image exceeds maximum allowed size (mb)")
	}
	if failure == nil || failure.Reason == FailoverFormat {
		if isVisionUnsupportedMessage(lowerMsg) {
			return errors.New("model does not support image input")
		}
	}
	if failure == nil || failure.Reason == FailoverContextOverflow || failure.Reason == FailoverFormat {
		if isContextOverflowMessage(lowerMsg) {
			return errors.New("model request failed: context_length_exceeded")
		}
	}
	return errors.New("model request failed")
}

func isVisionUnsupportedMessage(msg string) bool {
	if strings.Contains(msg, "no endpoints found that support image input") ||
		strings.Contains(msg, "does not support image input") ||
		strings.Contains(msg, "does not support image inputs") ||
		strings.Contains(msg, "does not support images") ||
		strings.Contains(msg, "image input is not supported") ||
		strings.Contains(msg, "images are not supported") ||
		strings.Contains(msg, "does not support vision") ||
		strings.Contains(msg, "unsupported content type: image_url") {
		return true
	}
	if strings.Contains(msg, "image_url") && strings.Contains(msg, "invalid") {
		return true
	}
	if strings.Contains(msg, "unknown variant") && strings.Contains(msg, "image_url") {
		return true
	}
	return false
}

func isContextOverflowMessage(msg string) bool {
	if matchesAny(msg, contextOverflowPatterns) ||
		strings.Contains(msg, "context window") ||
		strings.Contains(msg, "context_window") {
		return true
	}
	if strings.Contains(msg, "max_tokens") &&
		(strings.Contains(msg, "context") || strings.Contains(msg, "exceed") || strings.Contains(msg, "limit")) {
		return true
	}
	if strings.Contains(msg, "invalidparameter") &&
		(strings.Contains(msg, "token") || strings.Contains(msg, "length") || strings.Contains(msg, "context") || strings.Contains(msg, "exceed")) {
		return true
	}
	return false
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
