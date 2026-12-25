// PicoClaw - Ultra-lightweight personal AI agent
// Inspired by and based on nanobot: https://github.com/HKUDS/nanobot
// License: MIT
//
// Copyright (c) 2026 PicoClaw contributors

package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sipeed/picoclaw/pkg/agent/interfaces"
	"github.com/sipeed/picoclaw/pkg/audio/asr"
	"github.com/sipeed/picoclaw/pkg/audio/tts"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/commands"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/constants"
	runtimeevents "github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/media"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/redact"
	"github.com/sipeed/picoclaw/pkg/state"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
	"github.com/sipeed/picoclaw/pkg/utils"
)

type AgentLoop struct {
	// Core dependencies
	bus      interfaces.MessageBus
	cfg      *config.Config
	registry *AgentRegistry
	state    *state.Manager

	// Runtime event system
	runtimeEvents      runtimeevents.Bus
	ownsRuntimeEvents  bool
	runtimeEventLogMu  sync.RWMutex
	runtimeEventLogger *runtimeEventLogger
	runtimeEventLogSub runtimeevents.Subscription
	hooks              *HookManager

	// Runtime state
	running        atomic.Bool
	stopCh         chan struct{}
	stopOnce       sync.Once
	contextManager ContextManager
	// usageAnchors keeps the last provider-reported prompt size per session so
	// compaction can use real usage instead of re-estimating history.
	usageAnchors   *usageAnchorStore
	tokenBudget    *dailyTokenBudget
	fallback       *providers.FallbackChain
	channelManager interfaces.ChannelManager
	mediaStore     media.MediaStore
	transcriber    asr.Transcriber
	ttsProvider    tts.TTSProvider
	cmdRegistry    *commands.Registry
	mcp            mcpRuntime
	plugins        pluginRuntime
	portableHooks  portableHookRegistry
	evolution      *evolutionBridge
	hookRuntime    hookRuntime
	scheduler      sessionScheduler
	pendingSkills  sync.Map
	voiceModes     sync.Map

	sessionModelsMu sync.Mutex
	sessionModels   map[sessionModelKey]*sessionModelOverride
	sessionThinking map[sessionModelKey]ThinkingLevel

	// pendingExecApprovals maps approval tokens to the user waiting for an
	// answer when exec cannot classify a command.
	pendingExecApprovals sync.Map
	mu                   sync.RWMutex
	reloadMu             sync.Mutex

	// workerSem limits concurrent turn processing workers.
	workerSem chan struct{}

	subTurnCounter atomic.Int64
	recentSubTurns *subagentRecentStore

	turnSeq atomic.Uint64

	requests requestGroup

	reloadFunc func() error

	providerFactory func(*config.ModelConfig) (providers.LLMProvider, string, error)
}

// processOptions configures how a message is processed
type processOptions struct {
	Dispatch                 DispatchRequest // Normalized routed request boundary for this turn
	SenderDisplayName        string          // Current sender display name for dynamic context
	ForcedSkills             []string        // Skills explicitly requested for this message
	PortableHookContext      []string        // Additional context returned by portable UserPromptSubmit hooks
	TurnProfile              config.EffectiveTurnProfile
	SystemPromptOverride     string // Override the default system prompt (Used by SubTurns)
	InitialSteeringMessages  steeringBatch
	DefaultResponse          string              // Response when LLM returns empty
	EnableSummary            bool                // Whether to trigger summarization
	SendResponse             bool                // Whether to send response via bus
	AllowInterimPublish      bool                // Whether tool-call interim text can be published when SendResponse is false
	SuppressToolFeedback     bool                // Whether to suppress inline tool feedback messages
	SuppressSubagentGuidance bool                // Whether to omit the "when to delegate" prompt block (leaf sub-turns)
	NoHistory                bool                // If true, don't load session history (for heartbeat)
	TokenBudgetExempt        bool                // If true, neither charge nor block daily token budgets (heartbeat)
	SeedHistory              []providers.Message // Optional history used when NoHistory is set (SubTurn continuation)
	SkipInitialSteeringPoll  bool                // If true, skip the steering poll at loop start (used by Continue)
	JoinSubTurns             bool                // Root turn waits for spawned children before answering (CLI)
}

const (
	defaultResponse            = "The model returned an empty response. This may indicate a provider error or token limit."
	panicNoticeMessage         = "I hit an internal error while processing your message and could not finish. Please send it again."
	truncatedResponse          = "The model hit the token limit (`max_tokens`) and the response was truncated before any final text. Increase `max_tokens` in config.json or shorten the request, then try again."
	toolLimitResponse          = "I've reached `max_tool_iterations` without a final response. Increase `max_tool_iterations` in config.json if this task needs more tool steps."
	loopDetectionResponse      = "I stopped because the same tool call was repeated too many times without making progress. Try refining the request or adjusting `loop_detection` in config.json."
	loopFailureResponse        = "I stopped because the same tool kept failing without progress. Try refining the request or adjusting `loop_detection` in config.json."
	handledToolResponseSummary = "Requested output delivered via tool attachment."
	sessionKeyAgentPrefix      = "agent:"
	providerReloadGracePeriod  = 30 * time.Second
	metadataKeyMessageKind     = bus.MessageKindKey
	metadataKeyToolCalls       = "tool_calls"
	metadataKeyToolCallID      = "tool_call_id"
	metadataKeyModelFailover   = "model_failover"
	metadataKeyOutboundKind    = "outbound_kind"
	messageKindThought         = bus.KindThought
	messageKindToolFeedback    = bus.KindToolFeedback
	messageKindToolCalls       = bus.KindToolCalls
	messageKindToolResult      = bus.KindToolResult
	messageKindApproval        = bus.KindApproval
	messageKindApprovalNotice  = bus.KindApprovalNotice
	messageKindModelFailover   = bus.KindModelFailover
	outboundKindFinal          = "final"
	metadataKeyApprovalToken   = "approval_token"
	metadataKeyApprovalStatus  = "approval_status"
	metadataKeyApprovalCommand = "approval_command"
	metadataKeyApprovalReason  = "approval_reason"
	metadataKeyApprovalExpires = "approval_expires_at"
	metadataKeyAccountID       = "account_id"
	metadataKeyGuildID         = "guild_id"
	metadataKeyTeamID          = "team_id"
	metadataKeyReplyToMessage  = "reply_to_message_id"
	metadataKeyParentPeerKind  = "parent_peer_kind"
	metadataKeyParentPeerID    = "parent_peer_id"
	metadataKeyInputAudio      = "voice_input_audio"
)

// budgetNoticePrefix opens the iteration-budget checkpoint notice. The pruner
// recognizes it to keep the notice from inflating a result's size.
const budgetNoticePrefix = "[SYSTEM NOTICE — iteration budget checkpoint]"

// iterationBudgetWarningTemplate is appended (as plain text, not a system
// message) to the last tool result of the iteration that crosses the
// max_tool_budget_warning_ratio threshold. Args: iterations used, maximum.
const iterationBudgetWarningTemplate = budgetNoticePrefix + " You have used %d of %d iterations. Checkpoint durable progress now, then continue the task; do not stop solely because of this warning."

// runBudgetNotice is appended (as plain text, not a system message) to the last
// tool result of the first batch that finishes after run_budget_warning_threshold
// of the wall-clock run budget has elapsed. Nothing is interrupted.
const runBudgetNotice = "SYSTEM NOTICE — Run time budget nearly exhausted. Stop new discovery/verification work now. Produce the required final answer from the state you already have, completing only mandatory writes."

// maxIterationsSummaryRequest is the user message sent on the one tool-less
// grace call granted when the iteration budget runs out.
const maxIterationsSummaryRequest = "You've reached the maximum number of tool-calling iterations allowed. Please provide a final response summarizing what you've found and accomplished so far, without calling any more tools."

// emptyResponseFallback selects the user-facing content used when a turn ends
// without any assistant text or tool calls. When the model was cut off by the
// output token limit, a dedicated message is returned so the user knows to raise
// max_tokens instead of seeing the generic provider-error hint.
func emptyResponseFallback(ts *turnState) string {
	// Internal turns (heartbeat, subturn) opt out of user-facing fallbacks by
	// leaving DefaultResponse empty; preserve that behavior.
	if ts.opts.DefaultResponse == "" {
		return ""
	}
	if isTruncatedFinishReason(ts.GetLastFinishReason()) {
		return truncatedResponse
	}
	return ts.opts.DefaultResponse
}

// isTruncatedFinishReason reports whether a provider finish_reason means the
// model stopped because it reached the output token limit. Providers normalize
// the raw value to "length" (Anthropic/Bedrock/Gemini, and the OpenAI-compatible
// streaming path) or "truncated" (OpenAI-compatible non-streaming).
func isTruncatedFinishReason(reason string) bool {
	return reason == "length" || reason == "truncated"
}

func (al *AgentLoop) Run(ctx context.Context) error {
	if mb, ok := al.bus.(*bus.MessageBus); ok {
		untrack := mb.TrackInbound(al.reserveInput)
		defer untrack()
	}
	al.running.Store(true)
	al.startPlugins()
	defer al.running.Store(false)

	if err := al.ensureHooksInitialized(ctx); err != nil {
		return err
	}
	if err := al.ensureMCPInitialized(ctx); err != nil {
		al.warnMCPInitFailure(err)
	}

	al.receiveTurns(ctx)
	return nil
}

func (al *AgentLoop) Stop() {
	al.running.Store(false)
	al.stopOnce.Do(func() {
		if al.requests.cancel != nil {
			al.requests.cancel()
		}
		if al.stopCh != nil {
			close(al.stopCh)
		}
	})
}

// Close releases resources held by agent session stores. Call after Stop.
func (al *AgentLoop) Close() {
	al.Stop()
	al.scheduler.drain(true)
	al.requests.wait(context.Background(), 0)
	al.reloadMu.Lock()
	defer al.reloadMu.Unlock()
	al.tokenBudget.Flush()
	al.clearSessionModelOverrides()
	al.portableHooks.clearSessions()
	al.closePlugins(true)
	mcpManager := al.mcp.takeManager()

	if mcpManager != nil {
		if err := mcpManager.Close(); err != nil {
			logger.ErrorCF("agent", "Failed to close MCP manager",
				map[string]any{
					"error": err.Error(),
				})
		}
	}
	evolution := al.currentEvolutionBridge()
	if evolution != nil {
		if err := evolution.Close(); err != nil {
			logger.ErrorCF("agent", "Failed to close evolution bridge",
				map[string]any{
					"error": err.Error(),
				})
		}
	}

	al.GetRegistry().Close()
	if al.hooks != nil {
		al.hooks.Close()
	}
	al.closeRuntimeEventLogger()
	if al.runtimeEvents != nil && al.ownsRuntimeEvents {
		if err := al.runtimeEvents.Close(); err != nil {
			logger.ErrorCF("agent", "Failed to close runtime event bus",
				map[string]any{
					"error": err.Error(),
				})
		}
	}

	if closer, ok := al.contextManager.(interface{ Close() error }); ok {
		if err := closer.Close(); err != nil {
			logger.ErrorCF("agent", "Failed to close context manager",
				map[string]any{
					"error": err.Error(),
				})
		}
	}
}

type turnEventScope struct {
	agentID    string
	sessionKey string
	turnID     string
	context    *TurnContext
}

// ReloadProviderAndConfig atomically swaps the provider and config with proper synchronization.
// It uses a context to allow timeout control from the caller.
// Returns an error if the reload fails or context is canceled.
func (al *AgentLoop) ReloadProviderAndConfig(
	ctx context.Context,
	provider providers.LLMProvider,
	cfg *config.Config,
) error {
	al.reloadMu.Lock()
	defer al.reloadMu.Unlock()
	// Validate inputs
	if provider == nil {
		return fmt.Errorf("provider cannot be nil")
	}
	if cfg == nil {
		return fmt.Errorf("config cannot be nil")
	}

	// Build the new hook set before mutating live state. A broken hook must
	// abort the reload while the previous gate is still mounted.
	newHooks, err := al.buildConfiguredHooks(ctx, cfg)
	if err != nil {
		return fmt.Errorf("configure hooks: %w", err)
	}
	defer func() { closeHookRegistrations(newHooks) }()

	var registry *AgentRegistry
	func() {
		defer func() {
			if r := recover(); r != nil {
				logger.RecoverPanicNoExit(r)
				logger.ErrorCF("agent", "Panic during registry creation",
					map[string]any{"panic": r})
				registry = nil
			}
		}()
		registry = newAgentRegistry(cfg, provider, al.GetRegistry())
	}()
	if registry == nil {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("context canceled during registry creation: %w", err)
		}
		return fmt.Errorf("registry creation failed")
	}

	installed := false
	defer func() {
		if !installed {
			registry.discard(al.GetRegistry(), provider)
		}
	}()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("context canceled after registry creation: %w", err)
	}

	// Ensure shared tools are re-registered on the new registry and bound to the
	// active media store before the registry becomes visible to live turns.
	registerSharedTools(al, cfg, al.bus, registry, provider)
	if s := al.getMediaStore(); s != nil {
		bindRegistryMediaStore(registry, s)
	}

	newEvolution, evolutionErr := newEvolutionBridge(registry, cfg, provider)
	if evolutionErr != nil {
		logger.WarnCF("agent", "Failed to reinitialize evolution bridge during reload",
			map[string]any{"error": evolutionErr.Error()})
	}
	if newEvolution != nil {
		newEvolution.setCurrentCheck(al.isCurrentEvolutionBridge)
		if err := newEvolution.subscribeRuntimeEvents(al.runtimeEvents.Channel()); err != nil {
			logger.WarnCF("agent", "Failed to subscribe reloaded evolution bridge to runtime events",
				map[string]any{"error": err.Error()})
		}
	}

	if err := al.hookRuntime.replace(al, newHooks); err != nil {
		if newEvolution != nil {
			if closeErr := newEvolution.Close(); closeErr != nil {
				logger.WarnCF("agent", "Failed to close reinitialized evolution bridge after hook replacement failure",
					map[string]any{"error": closeErr.Error()})
			}
		}
		return fmt.Errorf("reinitialize hooks: %w", err)
	}
	newHooks = nil
	configureHookManagerFromConfig(al.hooks, cfg)

	newTranscriber := asr.DetectTranscriber(cfg)

	// Atomically swap the config, registry, and transcriber under write lock
	// so readers see a single consistent runtime generation (e.g. switching
	// voice.provider to "local" disables cloud ASR immediately).
	al.mu.Lock()
	al.registry.mu.Lock()
	al.registry.retired = true
	al.registry.mu.Unlock()
	activeTurns := al.scheduler.runningCompletions()
	oldEvolution := al.evolution

	// Store new values
	al.cfg = cfg
	al.registry = registry
	al.transcriber = newTranscriber
	installed = true
	al.evolution = newEvolution

	// Also update fallback chain with new config; rebuild rate limiter registry.
	al.fallback = providers.NewFallbackChain(providers.NewCooldownTracker(), newRateLimiterRegistry(registry))
	unused := registry.install(&al.requests, al.fallback)
	al.mu.Unlock()
	// The reloaded config is live: swap the exact-masking set with it, so a
	// rotated key is masked and a retired one is dropped.
	redact.SetSecrets(cfg.SensitiveValues())
	if runtimeContext, ok := al.contextManager.(interface{ registerTools(loop *AgentLoop) }); ok {
		runtimeContext.registerTools(al)
	}
	if dropped := al.reloadSessionModelOverrides(cfg, registry); dropped > 0 {
		logger.WarnCF("agent", "Reload reset session model overrides to the configured model",
			map[string]any{"sessions": dropped})
	}
	al.refreshRuntimeEventLogger(cfg)

	// An interrupted reload must release the old MCP processes instead of
	// leaving them attached to a runtime that is being torn down.
	oldMCPManager := al.mcp.getManager()
	al.closePlugins(false)
	if err := ctx.Err(); err != nil {
		al.mcp.reset()
		if oldMCPManager != nil {
			_ = oldMCPManager.CloseWithContext(ctx)
		}
		// The replacement registry is live. The caller now owns its provider.
		logger.Warnf("Reload stopped after installing the replacement provider: %v", err)
	}

	if oldEvolution != nil {
		if err := oldEvolution.Close(); err != nil {
			logger.WarnCF("agent", "Failed to close previous evolution bridge during reload",
				map[string]any{"error": err.Error()})
		}
	}

	// Reuse live MCP connections when the connection-relevant configuration did
	// not change. Rebuilding tool registries is cheap; reconnecting ten servers
	// on a small board is not.
	mcpCfg, workspacePath, mcpReady := al.mcpInitializationConfig()
	reuseMCP := false
	if mcpReady {
		signature := mcpConnectionSignature(cfg, mcpCfg, workspacePath)
		reuseMCP = al.mcp.matchesSignature(signature)
	}
	if reuseMCP {
		logger.InfoCF("agent", "Reusing existing MCP server connections after reload",
			map[string]any{"servers": len(mcpCfg.Servers)})
		if err := al.registerMCPTools(oldMCPManager, mcpCfg); err != nil {
			logger.WarnCF("agent", "Failed to re-register MCP tools after reload",
				map[string]any{"error": err.Error()})
		}
	} else {
		al.mcp.reset()
		if oldMCPManager != nil {
			if err := oldMCPManager.CloseWithContext(ctx); err != nil {
				logger.WarnCF("agent", "Failed to close previous MCP manager during reload",
					map[string]any{"error": err.Error()})
			}
		}
		if err := al.ensureMCPInitialized(ctx); err != nil {
			logger.WarnCF("agent", "MCP failed to reinitialize after reload",
				map[string]any{"error": err.Error()})
		}
	}
	al.startPlugins()

	unused.close()
	waitForTurns(ctx, activeTurns)

	logger.InfoCF("agent", "Provider and config reloaded successfully",
		map[string]any{
			"model": cfg.Agents.Defaults.GetModelName(),
		})

	return nil
}

// runAgentLoop remains the top-level shell that starts a turn and publishes
// any post-turn work. runTurn owns the full turn lifecycle.
func (al *AgentLoop) runAgentLoop(
	ctx context.Context,
	agent *AgentInstance,
	opts processOptions,
) (string, error) {
	ctx, release, err := al.requests.enter(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	opts, err = al.turnOptions(ctx, opts)
	if err != nil {
		return "", err
	}
	return al.runPreparedTurn(ctx, agent, opts)
}

// Command dispatch has already resolved the policy for a routed message.
func (al *AgentLoop) runPreparedTurn(ctx context.Context, agent *AgentInstance, opts processOptions) (string, error) {
	if agent != nil && opts.Dispatch.SessionKey != "" {
		if in := opts.Dispatch.InboundContext; in != nil {
			if modelID := strings.TrimSpace(in.ModelID); modelID != "" {
				if err := al.setSessionModel(agent.ID, opts.Dispatch.SessionKey, modelID, agent); err != nil {
					logger.WarnCF("agent", "Ignoring invalid per-run model override", map[string]any{
						"agent_id":    agent.ID,
						"session_key": opts.Dispatch.SessionKey,
						"model_id":    modelID,
						"error":       err.Error(),
					})
				}
			}
			if level := strings.TrimSpace(in.ThinkingLevel); level != "" {
				if err := al.setSessionThinking(agent.ID, opts.Dispatch.SessionKey, level); err != nil {
					logger.WarnCF("agent", "Ignoring invalid per-run thinking override", map[string]any{
						"agent_id":       agent.ID,
						"session_key":    opts.Dispatch.SessionKey,
						"thinking_level": level,
						"error":          err.Error(),
					})
				}
			}
		}
		if override := al.acquireSessionModelOverride(sessionModelKey{
			agentID: agent.ID, sessionKey: opts.Dispatch.SessionKey,
		}); override != nil {
			ctx = al.requests.withModel(ctx, func() { al.releaseSessionModelOverride(override) })
			defer al.requests.release(ctx)
			agent = override.apply(agent)
		}
	}

	// Record last channel for heartbeat notifications (skip internal channels and cli)
	if opts.Dispatch.Channel() != "" &&
		opts.Dispatch.ChatID() != "" &&
		!constants.IsInternalChannel(opts.Dispatch.Channel()) {
		channelKey := fmt.Sprintf("%s:%s", opts.Dispatch.Channel(), opts.Dispatch.ChatID())
		if recordErr := al.RecordLastChannel(channelKey); recordErr != nil {
			logger.WarnCF(
				"agent",
				"Failed to record last channel",
				map[string]any{"error": recordErr.Error()},
			)
		}
	}

	turnScope := al.newTurnEventScope(
		agent.ID,
		opts.Dispatch.SessionKey,
		newTurnContext(opts.Dispatch.InboundContext, opts.Dispatch.RouteResult, opts.Dispatch.SessionScope),
	)
	ts := newTurnState(agent, opts, turnScope)

	// Every turn owns its SubTurn result channel and concurrency semaphore.
	// Without them, SubTurns spawned by root turns bypass the concurrency limit
	// and async results can never be delivered back to the turn.
	rtCfg := al.getSubTurnConfig()
	ts.pendingResults = make(chan *toolshared.ToolResult, subTurnPendingResultsBuffer)
	ts.concurrencySem = make(chan struct{}, rtCfg.maxConcurrent)
	// Needed by Finish(true) to cascade a hard abort to this turn's SubTurns.
	ts.al = al
	ts.joinSubTurns = opts.JoinSubTurns

	pipeline := al.pipelineFor(ctx)
	result, err := al.runTurn(ctx, ts, pipeline)
	if err != nil && ts.committedStatus == "" {
		return "", err
	}
	if result.status == TurnEndStatusAborted || result.status == TurnEndStatusStopped {
		return "", err
	}

	for _, followUp := range result.followUps {
		if pubErr := al.bus.PublishInbound(ctx, followUp); pubErr != nil {
			logger.WarnCF("agent", "Failed to publish follow-up after turn",
				map[string]any{
					"turn_id": ts.turnID,
					"error":   pubErr.Error(),
				})
		}
	}

	if opts.SendResponse && result.finalContent != "" {
		agentID, sessionKey, scope := outboundTurnMetadata(
			agent.ID,
			opts.Dispatch.SessionKey,
			opts.Dispatch.SessionScope,
		)
		contextUsage, _ := al.currentContextUsage(ts.toolAccess(), opts.Dispatch.SessionKey)
		msg := bus.OutboundMessage{
			Context: outboundContextFromInbound(
				opts.Dispatch.InboundContext,
				opts.Dispatch.Channel(),
				opts.Dispatch.ChatID(),
				opts.Dispatch.ReplyToMessageID(),
			),
			AgentID:      agentID,
			SessionKey:   sessionKey,
			Scope:        scope,
			Content:      result.finalContent,
			ContextUsage: contextUsage,
			Usage:        al.latestAssistantUsage(ctx, opts.Dispatch.SessionKey, result.finalContent),
		}
		if modelName := strings.TrimSpace(result.modelName); modelName != "" {
			if msg.Context.Raw == nil {
				msg.Context.Raw = make(map[string]string, 1)
			}
			msg.Context.Raw["model_name"] = modelName
		}
		msg.Context.ReplyRecordID = ts.replyRecordID()
		markFinalOutbound(&msg)
		al.publishOutbound(ctx, msg)
		if opts.Dispatch.InboundContext != nil {
			al.sendVoiceResponseIfEnabled(ctx, agent, opts, result.finalContent)
		}
	}

	if result.finalContent != "" {
		responsePreview := utils.Truncate(result.finalContent, 120)
		logger.InfoCF("agent", fmt.Sprintf("Response: %s", responsePreview),
			map[string]any{
				"agent_id":     agent.ID,
				"session_key":  opts.Dispatch.SessionKey,
				"iterations":   ts.currentIteration(),
				"final_length": len(result.finalContent),
			})
	}

	return result.finalContent, err
}
