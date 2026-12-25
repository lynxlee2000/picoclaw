// PicoClaw - Ultra-lightweight personal AI agent

package agent

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
	"github.com/sipeed/picoclaw/pkg/transcript"
	"github.com/sipeed/picoclaw/pkg/usage"
)

// =============================================================================
// TurnPhase - represents the current phase of a turn
// =============================================================================

type TurnPhase string

const (
	TurnPhaseSetup      TurnPhase = "setup"
	TurnPhaseRunning    TurnPhase = "running"
	TurnPhaseTools      TurnPhase = "tools"
	TurnPhaseFinalizing TurnPhase = "finalizing"
	TurnPhaseCompleted  TurnPhase = "completed"
	TurnPhaseAborted    TurnPhase = "aborted"
)

// =============================================================================
// Control signals - returned from Pipeline methods to drive runTurn's coordinator loop
// =============================================================================

type Control int

const (
	// ControlContinue tells the coordinator to jump back to the top of the turn loop
	// (equivalent to the original "goto turnLoop").
	ControlContinue Control = iota
	// ControlBreak tells the coordinator to exit the turn loop and proceed to Finalize.
	ControlBreak
	// ControlToolLoop tells the coordinator to execute the tool loop.
	ControlToolLoop
)

// ToolControl signals returned from ExecuteTools to drive tool loop iteration.
type ToolControl int

const (
	// ToolControlContinue tells the tool loop to jump to the next iteration
	// (pendingMessages arrived, SubTurn results, etc.).
	ToolControlContinue ToolControl = iota
	// ToolControlBreak tells the tool loop to exit and return to the coordinator.
	ToolControlBreak
)

// =============================================================================
// turnResult - returned from runTurn
// =============================================================================

type turnResult struct {
	finalContent string
	modelName    string
	status       TurnEndStatus
	followUps    []bus.InboundMessage
	// messages is the final model-visible conversation for a SubTurn. It is
	// captured only for child turns so a finished child can be continued.
	messages []providers.Message
}

// =============================================================================
// ActiveTurnInfo - public info about an active turn
// =============================================================================

type ActiveTurnInfo struct {
	TurnID       string
	ChildID      string
	Label        string
	Goal         string
	Model        string
	AgentID      string
	SessionKey   string
	Channel      string
	ChatID       string
	UserMessage  string
	Phase        TurnPhase
	Iteration    int
	StartedAt    time.Time
	Depth        int
	ParentTurnID string
	ChildTurnIDs []string
}

// =============================================================================
// turnExecution - mutable state that persists across turn loop iterations
// =============================================================================

type turnExecution struct {
	// Core message state (accumulates throughout the turn)
	messages         []providers.Message // built from ContextBuilder, grows per-iteration
	loopWarnings     []providers.Message // turn-local warnings restored after context compaction
	pendingMessages  steeringBatch       // steering/SubTurn messages awaiting injection
	pendingReceipts  []toolReceipt       // executed calls awaiting journal commit, in call order
	history          []providers.Message // from ContextManager.Assemble
	summary          string
	currentTurnStart int

	// Only a direct answer carries its reasoning into the final record.
	// A tool request already owns its reasoning in the journal.
	finalContent   string
	finalReasoning string

	// Iteration tracking
	iteration       int
	budgetWarned    bool // the iteration-budget checkpoint was already sent this turn
	runBudgetWarned bool // the run-budget wrap-up notice was already sent this turn

	// Per-iteration state set by Pipeline.PreLLM
	activeCandidates  []providers.FallbackCandidate
	activeModel       string
	activeModelConfig *config.ModelConfig
	activeProvider    providers.LLMProvider
	usedLight         bool

	// Active-model context and tool-result budgets. They follow the model that
	// actually serves the turn, including a routing light model or a fallback
	// candidate, so a smaller window never inherits the primary's limits.
	contextWindow         int
	contextWindowKnown    bool
	maxTokens             int
	toolResultBudgetRunes int
	toolTurnBudgetRunes   int

	// Mid-turn routing guards. toolIterationStreak counts consecutive
	// light-model responses that requested tools.
	toolIterationStreak int
	escalatedToPrimary  bool
	// imageRouteDisabled is set once the image model failed and the turn fell
	// back to the base model, so later iterations do not route to it again.
	imageRouteDisabled bool
	// textToolCallRetries counts correction retries after a tool call written as text.
	textToolCallRetries int

	// LLM call per-iteration state
	response            *providers.LLMResponse
	normalizedToolCalls []providers.ToolCall
	toolBatchID         string
	allResponsesHandled bool
	handledAttachments  []providers.Attachment
	streamingPublisher  *streamingChunkPublisher
	streamingFallback   bool
	suppressReasoning   bool
	callMessages        []providers.Message
	providerToolDefs    []providers.ToolDefinition
	llmModel            string
	llmModelName        string
	llmOpts             map[string]any
	gracefulTerminal    bool
	useNativeSearch     bool
	ownedProviders      []providers.LLMProvider
	// lastContextUsageNotified deduplicates live context-window updates so a
	// retried request with an unchanged prompt does not resend the event.
	lastContextUsageNotified *bus.ContextUsage

	// Abort signaling for coordinator (set by Pipeline methods)
	abortedByHardAbort bool // true when hard abort triggered during LLM/tools
	abortedByHook      bool // true when HookActionAbortTurn triggered
	tokenBudgetBlocked bool // true when token budget blocked the turn before LLM call

	// Portable Stop hook continuation state (Agent Plugins 1.1.0 §7.3.8).
	stopContinuationActive  bool
	stopContinuationCount   int
	pendingStopContinuation bool
	// portableHookContext holds the bounded formatted SessionStart /
	// UserPromptSubmit context merged into the active turn's initial user
	// message so mid-turn compaction rebuilds re-attach it without loss.
	portableHookContext string
}

func (exec *turnExecution) closeOwnedProviders() {
	if exec == nil || len(exec.ownedProviders) == 0 {
		return
	}
	owned := make(providerSet)
	owned.add(exec.ownedProviders...)
	owned.close()
	exec.ownedProviders = nil
}

// newTurnExecution creates a turnExecution initialized from turnState and options.
func newTurnExecution(
	agent *AgentInstance,
	opts processOptions,
	history []providers.Message,
	summary string,
	messages []providers.Message,
) *turnExecution {
	return &turnExecution{
		history:               history,
		summary:               summary,
		messages:              messages,
		pendingMessages:       append(steeringBatch(nil), opts.InitialSteeringMessages...),
		currentTurnStart:      len(messages),
		iteration:             0,
		contextWindow:         agent.ContextWindow,
		contextWindowKnown:    agent.ContextWindowKnown,
		maxTokens:             agent.MaxTokens,
		toolResultBudgetRunes: agent.MaxInlineResultRunes,
		toolTurnBudgetRunes:   agent.ToolTurnBudgetRunes,
	}
}

// turnTiming holds wall-clock metrics that belong to the whole turn rather
// than any individual provider response.
type turnTiming struct {
	toolDuration time.Duration
	toolCalls    int
	ttftTotal    time.Duration
	ttftSamples  int
	elapsed      time.Duration
	sealed       bool
}

// =============================================================================
// turnState - the full state for a turn, constructed once per turn
// =============================================================================

// The first streamed assistant message uses the request's reply ID. Once
// that message invokes a tool it owns the ID in the journal; the next model
// invocation needs a new one even though it belongs to the same run.
func (ts *turnState) replyRecordID() string {
	if ts.nextReplyID != "" {
		return ts.nextReplyID
	}
	return ts.opts.Dispatch.ReplyRecordID()
}

type turnState struct {
	nextReplyID     string
	surfaceFailures atomic.Int32
	mu              sync.RWMutex

	agent   *AgentInstance
	opts    processOptions
	profile config.EffectiveTurnProfile
	scope   turnEventScope

	turnID            string
	childID           string // registry handle for sub-turns; empty for root turns
	label             string // display label supplied by the spawning tool
	goal              string // goal supplied by the spawning tool
	agentID           string
	sessionKey        string
	activeSkills      []string
	attemptedSkills   []string
	skillContextTrace []SkillContextSnapshot
	toolKinds         []string
	toolExecutions    []ToolExecutionRecord
	turnCtx           *TurnContext

	channel     string
	chatID      string
	workspace   string
	userMessage string
	media       []string

	phase        TurnPhase
	iteration    int
	startedAt    time.Time
	lastActivity time.Time
	finalContent string

	// Timeout metadata. timedOut is set by the inactivity watchdog or when the
	// wall-clock deadline fires during finalization, so the outcome can report
	// the phase and how long the child had been idle.
	timedOut            bool
	timeoutReason       string
	timeoutPhase        string
	timeoutLastEventAge time.Duration

	followUps []bus.InboundMessage

	gracefulInterrupt     bool
	gracefulInterruptHint string
	gracefulTerminalUsed  bool
	gracefulPrompt        string // overrides the default interrupt hint text
	hardAbort             bool
	userStopped           bool
	cancelledInputIDs     []string
	providerCancel        context.CancelFunc
	turnCancel            context.CancelFunc

	restorePointHistory []providers.Message
	restorePointSummary string
	// restoreSummaryPinned freezes restorePointSummary once the session summary
	// holds part of this turn, so a rollback does not keep the aborted work.
	restoreSummaryPinned bool
	persistedMessages    []providers.Message
	surfaceOwner         *surfaceOwner
	committedStatus      transcript.TurnStatus // terminal journal entry, owned by the turn goroutine

	// SubTurn support (from HEAD)
	depth          int                         // SubTurn depth (0 for root turn)
	parentTurnID   string                      // Parent turn ID (empty for root turn)
	childTurnIDs   []string                    // Child turn IDs
	pendingResults chan *toolshared.ToolResult // Channel for SubTurn results
	concurrencySem chan struct{}               // Semaphore for limiting concurrent SubTurns
	children       sync.WaitGroup              // Async children a SubTurn must join before finishing
	joinSubTurns   bool                        // Root turns in CLI mode join spawned children
	isFinished     atomic.Bool                 // Whether this turn has finished

	// Additional SubTurn fields
	ctx        context.Context    // Context for this turn
	cancelFunc context.CancelFunc // Cancel function for this turn's context
	critical   bool               // Whether this SubTurn should continue after parent ends
	// suppressResultDelivery is set when the parent explicitly stops this
	// child. The stop acknowledgement is the only result the parent needs; the
	// canceled child remains visible in spawn_status.
	suppressResultDelivery atomic.Bool
	parentTurnState        *turnState    // Reference to parent turnState
	parentEnded            atomic.Bool   // Whether parent has ended
	closeOnce              sync.Once     // Ensures pendingResults channel is closed once
	finishedChan           chan struct{} // Closed when turn finishes

	// Token budget tracking
	tokenBudget      *atomic.Int64        // Shared token budget counter
	lastFinishReason string               // Last LLM finish_reason
	turnUsage        *providers.UsageInfo // Aggregated usage across all LLM calls in the turn
	timing           turnTiming

	// Back-reference to the owning AgentLoop (set on every turn, used for hard abort cascade)
	al *AgentLoop

	// Tool-loop detection is scoped to a single turn.
	loopDetectionHistory []uint64
	loopDetectionNext    int
	loopDetectionConfig  config.LoopDetectionConfig
	loopFailureTool      string // tool of the current run of failed calls
	loopFailureCount     int
	deniedToolCounts     map[string]int // denied calls per tool this turn
	loopWebSearches      int            // web_search calls let through this turn
	loopSubagents        int            // spawn, subagent and delegate calls let through this turn

	// Latest explanation shown in compact tool feedback (channels that cannot
	// edit messages), used to avoid repeating it on every tool call.
	lastToolFeedbackExplanation string

	// modelFailoverNotified deduplicates per-turn model failure notices shown
	// in the Web UI activity panel. The key ignores volatile fields such as the
	// remaining cooldown or duration so one broken candidate is reported once.
	modelFailoverNotified map[string]struct{}
}

// =============================================================================
// turnState constructors and active turn management
// =============================================================================

func newTurnState(agent *AgentInstance, opts processOptions, scope turnEventScope) *turnState {
	// Cron origin survives in SenderID when a scheduled turn spawns a subturn.
	// The session key also identifies a scheduled root turn if sender metadata is absent;
	// with a real sender it is a user continuing a cron session, who keeps the tool.
	senderID := opts.Dispatch.SenderID()
	if agent != nil && agent.Tools != nil &&
		(senderID == "cron" || (senderID == "" && strings.HasPrefix(opts.Dispatch.SessionKey, cronSessionKeyPrefix))) {
		cronAgent := *agent
		cronAgent.Tools = agent.Tools.CloneWithout("cron")
		agent = &cronAgent
	}

	ts := &turnState{
		agent:               agent,
		opts:                opts,
		profile:             opts.TurnProfile,
		scope:               scope,
		turnID:              scope.turnID,
		agentID:             agent.ID,
		sessionKey:          opts.Dispatch.SessionKey,
		activeSkills:        activeSkillNames(agent, opts),
		turnCtx:             cloneTurnContext(scope.context),
		channel:             opts.Dispatch.Channel(),
		chatID:              opts.Dispatch.ChatID(),
		workspace:           agent.Workspace,
		userMessage:         opts.Dispatch.UserMessage,
		media:               append([]string(nil), opts.Dispatch.Media...),
		phase:               TurnPhaseSetup,
		startedAt:           time.Now(),
		lastActivity:        time.Now(),
		loopDetectionConfig: agent.LoopDetection.Normalized(),
	}

	return ts
}

// activeTurnMessageCountForSession returns the active turn's protected message
// count for a session, or zero when no turn is running.
func (al *AgentLoop) activeTurnMessageCountForSession(sessionKey string) int {
	if al == nil {
		return 0
	}
	ts := al.getActiveTurnState(sessionKey)
	if ts == nil {
		return 0
	}
	return activeTurnMessageCount(ts, nil)
}

func (al *AgentLoop) GetActiveTurnBySession(sessionKey string) *ActiveTurnInfo {
	ts := al.getActiveTurnState(sessionKey)
	if ts == nil {
		return nil
	}
	info := ts.snapshot()
	return &info
}

// =============================================================================
// turnState - getters and setters
// =============================================================================

// GetActiveTurnTree returns the active root turn of sessionKey followed by its
// still-running descendant SubTurns (subagents), depth-first. The root is always
// the first element. Children that already finished are skipped. Returns nil when
// the session has no active turn.
func (al *AgentLoop) GetActiveTurnTree(sessionKey string) []ActiveTurnInfo {
	root := al.getActiveTurnState(sessionKey)
	if root == nil {
		return nil
	}

	var tree []ActiveTurnInfo
	var walk func(ts *turnState)
	walk = func(ts *turnState) {
		info := ts.snapshot()
		tree = append(tree, info)
		for _, childID := range info.ChildTurnIDs {
			// SubTurns are registered under their own turn ID, not the session key.
			if child := al.getActiveTurnState(childID); child != nil {
				walk(child)
			}
		}
	}
	walk(root)

	// Async spawns outlive the turn that started them, so a later root (e.g. the
	// /subagents command itself) no longer lists them in childTurnIDs. Attach
	// them to the current root.
	for _, child := range al.scheduler.activeTurns() {
		prev := child.parentTurnState
		if prev == nil || prev == root || prev.parentTurnState != nil || prev.sessionKey != sessionKey {
			continue
		}
		start := len(tree)
		walk(child)
		tree[start].ParentTurnID = tree[0].TurnID
	}
	return tree
}

// ListActiveTurns returns snapshots of every registered active turn, including
// root turns and nested SubTurns. Callers that only care about subagents should
// filter on Depth > 0. The result is ordered by start time, then turn ID, so a
// status endpoint can render a stable list while polling.
func (al *AgentLoop) ListActiveTurns() []ActiveTurnInfo {
	active := al.scheduler.activeTurns()
	turns := make([]ActiveTurnInfo, 0, len(active))
	for _, ts := range active {
		turns = append(turns, ts.snapshot())
	}
	sort.Slice(turns, func(i, j int) bool {
		if !turns[i].StartedAt.Equal(turns[j].StartedAt) {
			return turns[i].StartedAt.Before(turns[j].StartedAt)
		}
		return turns[i].TurnID < turns[j].TurnID
	})
	return turns
}

func (ts *turnState) visibleUserMessage() string {
	if ts.opts.Dispatch.Interaction() != nil {
		return ""
	}
	return ts.userMessage
}

func (ts *turnState) snapshot() ActiveTurnInfo {
	ts.mu.RLock()
	defer ts.mu.RUnlock()

	model := ""
	if ts.agent != nil {
		model = ts.agent.Model
	}

	return ActiveTurnInfo{
		TurnID:       ts.turnID,
		ChildID:      ts.childID,
		Label:        ts.label,
		Goal:         ts.goal,
		Model:        model,
		AgentID:      ts.agentID,
		SessionKey:   ts.sessionKey,
		Channel:      ts.channel,
		ChatID:       ts.chatID,
		UserMessage:  ts.visibleUserMessage(),
		Phase:        ts.phase,
		Iteration:    ts.iteration,
		StartedAt:    ts.startedAt,
		Depth:        ts.depth,
		ParentTurnID: ts.parentTurnID,
		ChildTurnIDs: append([]string(nil), ts.childTurnIDs...),
	}
}

func (ts *turnState) setPhase(phase TurnPhase) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.phase = phase
	ts.lastActivity = time.Now()
}

func (ts *turnState) setIteration(iteration int) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.iteration = iteration
	ts.lastActivity = time.Now()
}

func (ts *turnState) lastActivityAge() time.Duration {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	if ts.lastActivity.IsZero() {
		return 0
	}
	return time.Since(ts.lastActivity)
}

func (ts *turnState) markTimedOut(reason string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.timedOut {
		return
	}
	ts.timedOut = true
	ts.timeoutReason = reason
	ts.timeoutPhase = string(ts.phase)
	if !ts.lastActivity.IsZero() {
		ts.timeoutLastEventAge = time.Since(ts.lastActivity)
	}
}

func (ts *turnState) timeoutDetails() (phase string, lastEventAge time.Duration, reason string, ok bool) {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.timeoutPhase, ts.timeoutLastEventAge, ts.timeoutReason, ts.timedOut
}

func (ts *turnState) currentIteration() int {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.iteration
}

func (ts *turnState) setFinalContent(content string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.finalContent = content
}

func (ts *turnState) finalContentLen() int {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return len(ts.finalContent)
}

func (ts *turnState) finalContentSnapshot() string {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.finalContent
}

func (ts *turnState) recordToolKind(tool string) {
	tool = strings.TrimSpace(tool)
	if tool == "" {
		return
	}

	ts.mu.Lock()
	defer ts.mu.Unlock()

	for _, existing := range ts.toolKinds {
		if existing == tool {
			return
		}
	}
	ts.toolKinds = append(ts.toolKinds, tool)
}

func (ts *turnState) toolKindsSnapshot() []string {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return append([]string(nil), ts.toolKinds...)
}

func (ts *turnState) recordToolExecution(tool string, success bool, errorSummary string, skillNames []string) {
	tool = strings.TrimSpace(tool)
	if tool == "" {
		return
	}

	ts.recordToolKind(tool)

	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.toolExecutions = append(ts.toolExecutions, ToolExecutionRecord{
		Name:         tool,
		Success:      success,
		ErrorSummary: strings.TrimSpace(errorSummary),
		SkillNames:   append([]string(nil), skillNames...),
	})
}

func (ts *turnState) toolExecutionsSnapshot() []ToolExecutionRecord {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	if len(ts.toolExecutions) == 0 {
		return nil
	}

	out := make([]ToolExecutionRecord, 0, len(ts.toolExecutions))
	for _, exec := range ts.toolExecutions {
		out = append(out, ToolExecutionRecord{
			Name:         exec.Name,
			Success:      exec.Success,
			ErrorSummary: exec.ErrorSummary,
			SkillNames:   append([]string(nil), exec.SkillNames...),
		})
	}
	return out
}

func (ts *turnState) recordAttemptedSkills(skillNames []string) {
	if len(skillNames) == 0 {
		return
	}

	ts.mu.Lock()
	defer ts.mu.Unlock()

	for _, skillName := range skillNames {
		skillName = strings.TrimSpace(skillName)
		if skillName == "" {
			continue
		}
		seen := false
		for _, existing := range ts.attemptedSkills {
			if existing == skillName {
				seen = true
				break
			}
		}
		if seen {
			continue
		}
		ts.attemptedSkills = append(ts.attemptedSkills, skillName)
	}
}

func (ts *turnState) attemptedSkillsSnapshot() []string {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return append([]string(nil), ts.attemptedSkills...)
}

func (ts *turnState) recordSkillContextSnapshot(trigger string, skillNames []string) {
	if len(skillNames) == 0 {
		return
	}

	filtered := make([]string, 0, len(skillNames))
	for _, skillName := range skillNames {
		skillName = strings.TrimSpace(skillName)
		if skillName == "" {
			continue
		}
		filtered = append(filtered, skillName)
	}
	if len(filtered) == 0 {
		return
	}

	ts.recordAttemptedSkills(filtered)

	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.skillContextTrace = append(ts.skillContextTrace, SkillContextSnapshot{
		Sequence:   len(ts.skillContextTrace) + 1,
		Trigger:    trigger,
		SkillNames: append([]string(nil), filtered...),
	})
}

func (ts *turnState) latestSkillContextSnapshot() []string {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	if len(ts.skillContextTrace) == 0 {
		return nil
	}
	return append([]string(nil), ts.skillContextTrace[len(ts.skillContextTrace)-1].SkillNames...)
}

func (ts *turnState) skillContextSnapshotsSnapshot() []SkillContextSnapshot {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	if len(ts.skillContextTrace) == 0 {
		return nil
	}

	snapshots := make([]SkillContextSnapshot, 0, len(ts.skillContextTrace))
	for _, snapshot := range ts.skillContextTrace {
		snapshots = append(snapshots, SkillContextSnapshot{
			Sequence:   snapshot.Sequence,
			Trigger:    snapshot.Trigger,
			SkillNames: append([]string(nil), snapshot.SkillNames...),
		})
	}
	return snapshots
}

func (ts *turnState) setTurnCancel(cancel context.CancelFunc) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.turnCancel = cancel
}

func (ts *turnState) setProviderCancel(cancel context.CancelFunc) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.providerCancel = cancel
}

func (ts *turnState) clearProviderCancel(_ context.CancelFunc) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.providerCancel = nil
}

// requestIterationLimitSummary arms the one tool-less terminal call used to
// wrap up a turn whose iteration budget is spent.
func (ts *turnState) requestIterationLimitSummary() bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.hardAbort {
		return false
	}
	ts.gracefulInterrupt = true
	ts.gracefulPrompt = maxIterationsSummaryRequest
	return true
}

func (ts *turnState) gracefulInterruptRequested() (bool, string) {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.gracefulInterrupt && !ts.gracefulTerminalUsed, ts.gracefulInterruptHint
}

func (ts *turnState) markGracefulTerminalUsed() {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.gracefulTerminalUsed = true
}

func (ts *turnState) requestHardAbort() bool {
	cancel := ts.reserveCancellation(abortAndRollback, nil)
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

// Reserve the outcome while the scheduler still owns the admission lock.
// Invoke context callbacks only after both locks have been released.
func (ts *turnState) reserveCancellation(mode sessionControlMode, cancelledInputIDs []string) context.CancelFunc {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.hardAbort || mode == stopAndKeepProgress &&
		(ts.phase == TurnPhaseFinalizing || ts.phase == TurnPhaseCompleted || ts.isFinished.Load()) {
		return nil
	}
	ts.hardAbort = true
	ts.userStopped = mode == stopAndKeepProgress
	ts.cancelledInputIDs = cancelledInputIDs
	turnCancel := ts.turnCancel
	providerCancel := ts.providerCancel
	return func() {
		if providerCancel != nil {
			providerCancel()
		}
		if turnCancel != nil {
			turnCancel()
		}
	}
}

func (ts *turnState) stoppedByUser() bool {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.userStopped
}

func (ts *turnState) hardAbortRequested() bool {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.hardAbort
}

func (ts *turnState) eventMeta(source, tracePath string) HookMeta {
	snap := ts.snapshot()
	return HookMeta{
		AgentID:              snap.AgentID,
		TurnID:               snap.TurnID,
		SessionKey:           snap.SessionKey,
		Iteration:            snap.Iteration,
		Source:               source,
		TracePath:            tracePath,
		turnContext:          cloneTurnContext(ts.turnCtx),
		suppressToolFeedback: ts.opts.SuppressToolFeedback,
	}
}

func (ts *turnState) captureRestorePoint(history []providers.Message, summary string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.restorePointHistory = append([]providers.Message(nil), history...)
	if !ts.restoreSummaryPinned {
		ts.restorePointSummary = summary
	}
}

// pinRestoreSummary sets the summary a rollback restores to summary, the last
// one free of this turn, and keeps it there for the rest of the turn.
func (ts *turnState) pinRestoreSummary(summary string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if !ts.restoreSummaryPinned {
		ts.restorePointSummary = summary
		ts.restoreSummaryPinned = true
	}
}

func (ts *turnState) recordPersistedMessage(msg providers.Message) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.persistedMessages = append(ts.persistedMessages, msg)
}

// replacePersistedMessages rewrites the turn's persisted-message record after
// compaction replaced part of the turn in the session.
func (ts *turnState) replacePersistedMessages(msgs []providers.Message) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.persistedMessages = append([]providers.Message(nil), msgs...)
}

func (ts *turnState) persistedMessagesSnapshot() []providers.Message {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return append([]providers.Message(nil), ts.persistedMessages...)
}

// Read the committed prefix once after admission and again after compaction.
// An unsuccessful read must not replace a valid rollback point with empty data.
func (ts *turnState) refreshRestorePointFromSession(agent *AgentInstance) error {
	ctx := context.Background()
	history, err := agent.Sessions.GetHistory(ctx, ts.sessionKey)
	if err != nil {
		return fmt.Errorf("load session history: %w", err)
	}
	summary, err := agent.Sessions.GetSummary(ctx, ts.sessionKey)
	if err != nil {
		return fmt.Errorf("load session summary: %w", err)
	}
	matched := matchingTurnMessageTail(history, ts.persistedMessagesSnapshot())
	ts.captureRestorePoint(history[:len(history)-matched], summary)
	return nil
}

var errSessionWrite = errors.New("session write failed")
var errJournalAppend = errors.New("journal append failed")
var errAfterCommit = errors.New("turn already committed")

// appendEntry is the only way a turn commits a message. Advance the rollback
// boundary and the context projection only after the journal accepts it.
func (ts *turnState) appendEntry(ctx context.Context, al *AgentLoop, entry transcript.Entry) error {
	if ts.opts.NoHistory {
		return nil
	}
	// The initiating input's journal ID is stable across retries and reloads.
	// Every injected input, intermediate step and final reply shares it.
	entry.TurnID = ts.opts.Dispatch.UserRecordID()
	if err := ts.agent.Sessions.AppendEntry(ctx, ts.sessionKey, entry); err != nil {
		return fmt.Errorf("%w: %w: append %s: %w", errSessionWrite, errJournalAppend, entry.Role, err)
	}
	if entry.TurnStatus == transcript.TurnFailed {
		return nil // a display-only outcome, not an assistant prompt
	}
	ts.recordPersistedMessage(entry.Message)
	if manager := al.contextManager; manager != nil {
		if err := manager.Ingest(ctx, &IngestRequest{SessionKey: ts.sessionKey, Message: entry.Message}); err != nil {
			if ts.stoppedByUser() && ctx.Err() != nil {
				return nil // keepStoppedTurn reconciles this already committed entry
			}
			return fmt.Errorf("%w: ingest %s: %w", errSessionWrite, entry.Role, err)
		}
	}
	if entry.TurnID != "" && entry.TurnStatus != "" {
		ts.committedStatus = entry.TurnStatus
	}
	return nil
}

func (ts *turnState) restoreSession(agent *AgentInstance) error {
	ts.closeSurfaceDelivery()
	ts.mu.RLock()
	history := append([]providers.Message(nil), ts.restorePointHistory...)
	summary := stripSubagentRoster(ts.restorePointSummary)
	ts.mu.RUnlock()

	// restoreSession has no context of its own; restoring only touches the
	// local session store, so a background context is used.
	ctx := withTurnState(context.Background(), ts)
	if err := replaceSession(ctx, agent.Sessions, ts.sessionKey, history, summary); err != nil {
		return err
	}
	if ts.al != nil {
		if projection, ok := ts.al.contextManager.(contextProjection); ok {
			return projection.Reconcile(ctx, ts.sessionKey, history)
		}
	}
	return nil
}

func matchingTurnMessageTail(history, persisted []providers.Message) int {
	maxMatch := min(len(history), len(persisted))
	for size := maxMatch; size > 0; size-- {
		if messageSlicesEquivalent(history[len(history)-size:], persisted[len(persisted)-size:]) {
			return size
		}
	}
	return 0
}

func splitHistoryForActiveTurn(
	history []providers.Message,
	persisted []providers.Message,
) ([]providers.Message, []providers.Message) {
	matched := matchingTurnMessageTail(history, persisted)
	if matched <= 0 {
		return append([]providers.Message(nil), history...), nil
	}

	stable := append([]providers.Message(nil), history[:len(history)-matched]...)
	protected := append([]providers.Message(nil), history[len(history)-matched:]...)
	return stable, protected
}

func messageSlicesEquivalent(a, b []providers.Message) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !messagesEquivalent(a[i], b[i]) {
			return false
		}
	}
	return true
}

func messagesEquivalent(a, b providers.Message) bool {
	return reflect.DeepEqual(normalizeMessageForComparison(a), normalizeMessageForComparison(b))
}

func normalizeMessageForComparison(msg providers.Message) providers.Message {
	msg.PromptLayer = ""
	msg.PromptSlot = ""
	msg.PromptSource = ""
	// The session store stamps CreatedAt on what it keeps; the turn's own record
	// of the same message has none.
	msg.CreatedAt = nil

	if len(msg.Media) == 0 {
		msg.Media = nil
	}
	if len(msg.Attachments) == 0 {
		msg.Attachments = nil
	}
	if len(msg.SystemParts) == 0 {
		msg.SystemParts = nil
	} else {
		msg.SystemParts = append([]providers.ContentBlock(nil), msg.SystemParts...)
		for i := range msg.SystemParts {
			msg.SystemParts[i].PromptLayer = ""
			msg.SystemParts[i].PromptSlot = ""
			msg.SystemParts[i].PromptSource = ""
		}
	}
	if len(msg.ToolCalls) == 0 {
		msg.ToolCalls = nil
	} else {
		msg.ToolCalls = append([]providers.ToolCall(nil), msg.ToolCalls...)
		for i := range msg.ToolCalls {
			msg.ToolCalls[i].Name = ""
			msg.ToolCalls[i].Arguments = nil
			msg.ToolCalls[i].ThoughtSignature = ""
			if msg.ToolCalls[i].Function != nil {
				fn := *msg.ToolCalls[i].Function
				fn.ThoughtSignature = ""
				msg.ToolCalls[i].Function = &fn
			}
		}
	}

	return msg
}

func (ts *turnState) interruptHintMessage() providers.Message {
	_, hint := ts.gracefulInterruptRequested()
	ts.mu.RLock()
	prompt := ts.gracefulPrompt
	ts.mu.RUnlock()
	if prompt != "" {
		return interruptPromptMessage(prompt)
	}
	content := "Interrupt requested. Stop scheduling tools and provide a short final summary."
	if hint != "" {
		content += "\n\nInterrupt hint: " + hint
	}
	return interruptPromptMessage(content)
}

// =============================================================================
// SubTurn-related methods
// =============================================================================

// Finish marks the turn as finished, signals waiting SubTurns and cancels the
// turn context.
func (ts *turnState) Finish(isHardAbort bool) {
	ts.isFinished.Store(true)

	// Close the finished signal exactly once. pendingResults is intentionally
	// left open: concurrent SubTurn deliveries may still be sending on it and
	// closing it here would race with deliverSubTurnResult, turning valid
	// deliveries into recovered "send on closed channel" panics. The channel is
	// reclaimed by the GC together with the turn state.
	ts.closeOnce.Do(func() {
		ts.mu.Lock()
		if ts.finishedChan == nil {
			ts.finishedChan = make(chan struct{})
		}
		close(ts.finishedChan)
		ts.mu.Unlock()
	})

	// Any graceful finish must signal direct children so nested SubTurns can
	// observe parent completion and decide whether to stop or continue.
	if !isHardAbort {
		ts.parentEnded.Store(true)
	}

	// Cancel the turn context.
	ts.mu.RLock()
	cancelFunc := ts.cancelFunc
	var children []string
	if isHardAbort && ts.al != nil {
		children = append([]string(nil), ts.childTurnIDs...)
	}
	ts.mu.RUnlock()

	if cancelFunc != nil {
		cancelFunc()
	}

	// Hard abort cascades both the hard-abort flag and context cancellation to
	// all child turns so descendants consistently report TurnEndStatusAborted.
	for _, childID := range children {
		if child := ts.al.getActiveTurnState(childID); child != nil {
			child.abort()
		}
	}
}

// Finished returns whether the turn has finished
func (ts *turnState) Finished() chan struct{} {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.finishedChan == nil {
		ts.finishedChan = make(chan struct{})
	}
	return ts.finishedChan
}

// IsParentEnded checks if the parent turn has ended
func (ts *turnState) IsParentEnded() bool {
	if ts.parentTurnState == nil {
		return false
	}
	return ts.parentTurnState.parentEnded.Load()
}

// GetLastFinishReason returns the last LLM finish_reason
func (ts *turnState) GetLastFinishReason() string {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.lastFinishReason
}

// SetLastFinishReason sets the last LLM finish_reason
func (ts *turnState) SetLastFinishReason(reason string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.lastFinishReason = reason
}

// AddUsage accumulates provider-reported usage across the LLM calls that make
// up this turn, including tool-call iterations. model is the model that served
// the call and keys the per-model split kept for multi-model turns.
func (ts *turnState) AddUsage(model string, call *providers.UsageInfo) {
	if ts == nil || call == nil || !call.HasUsage() {
		return
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.turnUsage == nil {
		ts.turnUsage = &providers.UsageInfo{}
	}
	ts.turnUsage.AddCall(call)
	// ContextTokens describes the turn rather than a single provider response:
	// keep the last prompt size so callers can distinguish billed input from
	// the live context window.
	ts.turnUsage.ContextTokens = call.PromptTokens
	ts.turnUsage.ByModel = addModelCall(ts.turnUsage.ByModel, model, call)
}

func (ts *turnState) recordToolDuration(duration time.Duration) {
	if ts == nil || duration <= 0 {
		return
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.timing.toolDuration += duration
}

func (ts *turnState) recordToolCalls(n int) {
	if ts == nil || n <= 0 {
		return
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.timing.toolCalls += n
}

func (ts *turnState) recordTTFT(duration time.Duration) {
	if ts == nil || duration <= 0 {
		return
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.timing.ttftTotal += duration
	ts.timing.ttftSamples++
}

// sealTurnUsage freezes elapsed time before usage is persisted or delivered.
// Session saves and usage reporting must not inflate the displayed turn.
func (ts *turnState) sealTurnUsage() {
	if ts == nil {
		return
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.timing.sealed {
		return
	}
	if !ts.startedAt.IsZero() {
		ts.timing.elapsed = max(0, time.Since(ts.startedAt))
	}
	ts.timing.sealed = true
}

// addModelCall adds one call to the per-model split of a turn, creating the
// model's entry on first use. A call without a model name is recorded under
// usage.UnknownModel, as the usage reports label it.
func addModelCall(split []providers.ModelUsage, model string, call *providers.UsageInfo) []providers.ModelUsage {
	model = strings.TrimSpace(model)
	if model == "" {
		model = usage.UnknownModel
	}
	for i := range split {
		if split[i].Model == model {
			split[i].Usage.AddCall(call)
			return split
		}
	}
	entry := providers.ModelUsage{Model: model}
	entry.Usage.AddCall(call)
	return append(split, entry)
}

// GetTurnUsage returns a copy of the aggregated usage for this turn. The
// per-model split is included only when the turn used more than one model.
func (ts *turnState) GetTurnUsage() *providers.UsageInfo {
	if ts == nil {
		return nil
	}
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	if ts.turnUsage == nil {
		return nil
	}
	usage := *ts.turnUsage
	usage.ByModel = nil
	usage.ToolDurationMS = ts.timing.toolDuration.Milliseconds()
	usage.ToolCalls = ts.timing.toolCalls
	if ts.timing.ttftSamples > 0 {
		usage.AverageTTFTMS = (ts.timing.ttftTotal / time.Duration(ts.timing.ttftSamples)).Milliseconds()
	}
	if ts.timing.sealed {
		usage.ElapsedMS = ts.timing.elapsed.Milliseconds()
	}
	if len(ts.turnUsage.ByModel) > 1 {
		usage.ByModel = append([]providers.ModelUsage(nil), ts.turnUsage.ByModel...)
	}
	return &usage
}

// A cancellation or provider error may precede the first token report.
// Retain the clock even when no billing information was returned.
func (ts *turnState) terminalUsage() *providers.UsageInfo {
	ts.sealTurnUsage()
	usage := ts.GetTurnUsage()
	if usage == nil && ts.opts.Dispatch.UserRecordID() != "" {
		ts.mu.RLock()
		usage = &providers.UsageInfo{ElapsedMS: ts.timing.elapsed.Milliseconds()}
		ts.mu.RUnlock()
	}
	return usage
}

// =============================================================================
// Context helper functions for turnState
// =============================================================================

type turnStateKeyType struct{}

var turnStateKey = turnStateKeyType{}

func withTurnState(ctx context.Context, ts *turnState) context.Context {
	return context.WithValue(ctx, turnStateKey, ts)
}

func turnStateFromContext(ctx context.Context) *turnState {
	ts, _ := ctx.Value(turnStateKey).(*turnState)
	return ts
}

// repeatsToolFeedbackExplanation records explanation as the latest tool
// feedback explanation of this turn and reports whether it equals the previous
// one. Empty explanations are ignored.
func (ts *turnState) repeatsToolFeedbackExplanation(explanation string) bool {
	explanation = strings.TrimSpace(explanation)
	if explanation == "" {
		return false
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	repeated := explanation == ts.lastToolFeedbackExplanation
	ts.lastToolFeedbackExplanation = explanation
	return repeated
}

// markModelFailoverNotified records signature as a model failure already shown
// to the user in this turn and reports whether it is the first occurrence.
func (ts *turnState) markModelFailoverNotified(signature string) bool {
	signature = strings.TrimSpace(signature)
	if signature == "" {
		return false
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.modelFailoverNotified == nil {
		ts.modelFailoverNotified = make(map[string]struct{})
	}
	if _, ok := ts.modelFailoverNotified[signature]; ok {
		return false
	}
	ts.modelFailoverNotified[signature] = struct{}{}
	return true
}

// runBudgetMinCall is the shortest implicit model-call timeout under a run
// budget, so a nearly spent budget never starves the final answer.
const runBudgetMinCall = 60 * time.Second

// implicitCallTimeout caps a non-streaming model call at the run budget still
// left (at least runBudgetMinCall) so a hung call cannot eat the rest of it. It
// returns 0 (no cap) without a budget, in sub-turns, or when the model sets its
// own request_timeout: explicit admin timeouts are never touched.
func (ts *turnState) implicitCallTimeout(mc *config.ModelConfig) time.Duration {
	if ts.agent.RunBudget <= 0 || ts.parentTurnState != nil || (mc != nil && mc.RequestTimeout > 0) {
		return 0
	}
	return max(ts.agent.RunBudget-time.Since(ts.startedAt), runBudgetMinCall)
}

// The async A2A watcher retains only this delivery gate, not the turn's
// conversation or its canceled request context. Normal completion permits
// later deliveries. Abort waits for an in-flight commit and rejects new ones.
type surfaceOwnerKey struct{}
type surfaceOwner struct {
	mu           sync.Mutex
	turnID       string
	sent, closed bool
}

func (ts *turnState) deliveryOwner() *surfaceOwner {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.surfaceOwner == nil {
		ts.surfaceOwner = &surfaceOwner{turnID: ts.opts.Dispatch.UserRecordID()}
	}
	return ts.surfaceOwner
}
func (ts *turnState) closeSurfaceDelivery() bool {
	owner := ts.deliveryOwner()
	owner.mu.Lock()
	defer owner.mu.Unlock()
	owner.closed = true
	return owner.sent
}
