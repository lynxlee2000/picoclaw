// PicoClaw - Ultra-lightweight personal AI agent

package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	integrationtools "github.com/sipeed/picoclaw/pkg/tools/integration"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/agent/interfaces"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/constants"
	runtimeevents "github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/session"
	"github.com/sipeed/picoclaw/pkg/tools"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
	"github.com/sipeed/picoclaw/pkg/transcript"
	"github.com/sipeed/picoclaw/pkg/utils"
)

// toolStep tells the batch driver what to do after a call was handled.
type toolStep uint8

const (
	// toolStepContinue goes on with the next call.
	toolStepContinue toolStep = iota
	// toolStepStop leaves the batch: the calls that did not run are already
	// persisted as skipped.
	toolStepStop
	// toolStepBreak ends the tool phase at once (ToolControlBreak, without
	// publishing the batch messages to the turn).
	toolStepBreak
)

type preparedKind uint8

const (
	preparedRun     preparedKind = iota // execute the tool
	preparedRespond                     // a BeforeTool hook answered instead of the tool
	preparedDenied                      // the turn profile, a hook or an approval refused the call
)

type stagedPresentation struct {
	presentation bus.Presentation
	fallback     string
}

// preparedCall is one tool call after the prepare phase. Only run touches the
// tool concurrently; everything else happens on the turn goroutine, in the
// original call order.
type preparedCall struct {
	index int
	tc    providers.ToolCall
	kind  preparedKind

	// name and args are the call after BeforeTool hooks. loopArgs is the copy
	// recorded for loop detection, taken before the tool can mutate args.
	toolUseID           string
	name                string
	args                map[string]any
	loopArgs            map[string]any
	portableHookAllowed bool

	denyContent         string                 // preparedDenied
	denyHint            string                 // preparedDenied: what would unblock the action
	hookResult          *toolshared.ToolResult // preparedRespond
	execCtx             context.Context        // preparedRun
	outputRelay         *toolOutputStreamRelay // preparedRun, structured activity only
	asyncCallback       toolshared.AsyncCallback
	stagedPresentations []stagedPresentation

	result               *toolshared.ToolResult // set by run
	duration             time.Duration
	started, interrupted bool
}

// toolBatch executes the tool calls of one LLM response. A call goes through
// prepare (hooks, approval, feedback), run (the tool itself) and finish (after
// hooks, delivery, history). The planner groups calls so that only run of
// consecutive, compatible calls overlaps; prepare and finish always stay on the
// turn goroutine in call order, so history, loop detection and events do not
// depend on completion order.
type toolBatch struct {
	writeErr  error
	id        string // stable across partial, terminal and asynchronous results
	al        *AgentLoop
	ctx       context.Context
	turnCtx   context.Context
	ts        *turnState
	exec      *turnExecution
	iteration int
	calls     []providers.ToolCall

	messages            []providers.Message
	feedback            *toolFeedbackBatch
	toolMessages        int // tool messages appended so far; the last one carries the budget notice
	postToolHookContext []string

	loopStatus     loopStatus
	loopCount      int
	loopTool       string
	loopFailure    bool   // the loop is a tool failing, not an identical call repeated
	loopDenied     bool   // the loop is a tool denied by approval or policy
	loopDenyReason string // last denial of the tool that ended the turn
	loopDenyHint   string // unblock step for the last denial
}

func (b *toolBatch) recordLoopCall(toolName string, toolArgs map[string]any, result string, failed bool) bool {
	status, count := b.ts.recordToolCall(toolName, toolArgs, result)
	if !failed {
		b.ts.clearToolDenial(toolName)
	}
	failure := false
	if fStatus, fCount := b.ts.recordToolFailure(toolName, failed); fStatus > status {
		status, count, failure = fStatus, fCount, true
	}
	if status > b.loopStatus {
		b.loopStatus = status
		b.loopCount = count
		b.loopTool = toolName
		b.loopFailure = failure
		b.loopDenied = false
	}
	return status == loopStatusCritical
}

// recordDeniedCall counts a denied call and reports a critical block once the
// same tool has been denied too many times in this turn.
func (b *toolBatch) recordDeniedCall(pc *preparedCall) bool {
	status, count := b.ts.recordToolDenial(pc.name)
	if status > b.loopStatus {
		b.loopStatus = status
		b.loopCount = count
		b.loopTool = pc.name
		b.loopFailure = false
		b.loopDenied = true
		b.loopDenyReason = pc.denyContent
		b.loopDenyHint = pc.denyHint
	}
	return status == loopStatusCritical
}

// persistSkippedToolCall emits the skip event, appends the synthetic tool
// message to the turn and persists it to the session store.
func (b *toolBatch) persistSkippedToolCall(tc providers.ToolCall, reason, message, state string) {
	b.al.emitEvent(
		runtimeevents.KindAgentToolExecSkipped,
		b.ts.eventMeta("runTurn", "turn.tool.skipped"),
		ToolExecSkippedPayload{Tool: tc.Name, Reason: reason},
	)
	b.appendToolMessage(providers.Message{
		Role:       "tool",
		Content:    message,
		ToolCallID: tc.ID,
	}, tc.Name, state)
}

// abandon closes call i when the turn ends before it is finished (hard abort
// or hook abort): the call gets a terminal event, so no ToolExecStart stays
// open, and a tool message, so its tool_call ID is not left unanswered in the
// history that a hook abort keeps.
func (b *toolBatch) abandon(i int) {
	if b.ts.stoppedByUser() {
		b.persistSkippedToolCall(b.calls[i], "user stopped before execution", skippedByStop, "skipped")
		return
	}
	b.persistSkippedToolCall(b.calls[i], "turn aborted", "No result recorded: the turn was aborted.", "stopped")
}

func (b *toolBatch) skipRemainingForLoop(start int) {
	const reason = "critical repeated tool-call loop detected"
	const message = "Skipped because a repeated tool-call loop was detected."
	for j := start; j < len(b.calls); j++ {
		b.persistSkippedToolCall(b.calls[j], reason, message, "stopped")
	}
}

// A receipt is independent of the code that produced it. Retrying a journal
// write cannot invoke a tool, run hooks again or deliver its media twice.
type toolReceipt struct {
	entry  transcript.Entry
	output string
}

func (r toolReceipt) commit(ctx context.Context, al *AgentLoop, ts *turnState, batchID string) error {
	if err := ts.appendEntry(ctx, al, r.entry); err != nil {
		return err
	}
	al.publishToolResult(ctx, ts, batchID, r.entry.ToolCallID, r.entry.ID, r.output, r.entry.ToolState)
	return nil
}

// appendToolMessage adds msg to the turn and, unless the turn is history-less,
// to the shared journal. The serial batch driver propagates the first failure.
func (b *toolBatch) appendToolMessage(msg providers.Message, name, state string) {
	ctx := b.turnCtx
	if b.ts.stoppedByUser() {
		// The execution context is cancelled. The owner still has to record
		// this batch, including results that arrived before its slowest call.
		ctx = context.WithoutCancel(ctx)
	}
	output := msg.Content
	if !transcript.ToolDetailsVisible(name) {
		output = ""
	}
	b.toolMessages++
	if b.toolMessages == len(b.calls) {
		msg.Content += b.budgetNotice() + b.runBudgetNotice()
	}
	b.messages = append(b.messages, msg)
	receipt := toolReceipt{
		entry:  transcript.Entry{ID: rand.Text(), Message: msg, ToolState: state},
		output: output,
	}
	if b.writeErr == nil {
		b.writeErr = receipt.commit(ctx, b.al, b.ts, b.id)
		if !errors.Is(b.writeErr, errJournalAppend) {
			return // already committed, even if context ingestion failed
		}
	}
	b.exec.pendingReceipts = append(b.exec.pendingReceipts, receipt)
}

// budgetNotice returns the iteration-budget checkpoint the first time the turn
// reaches the agent's warning iteration, "" otherwise. It rides on the last
// tool result of the batch so it is persisted with it and survives compaction
// rebuilds, and it adds no message of its own.
func (b *toolBatch) budgetNotice() string {
	at := b.ts.agent.BudgetWarnAt
	if at == 0 || b.iteration < at || b.exec.budgetWarned {
		return ""
	}
	b.exec.budgetWarned = true
	return "\n\n" + fmt.Sprintf(iterationBudgetWarningTemplate, b.iteration, b.ts.agent.MaxIterations)
}

// runBudgetNotice returns the wall-clock wrap-up once the turn has used the
// warning share of its run budget, "" before that. Like budgetNotice it rides on
// the last tool result and the latch closes only when it is attached, so
// elapsed time with no tool result to carry it retries at the next batch. Only
// root turns count; a sub-turn has no budget of its own.
func (b *toolBatch) runBudgetNotice() string {
	a := b.ts.agent
	if a.RunBudget <= 0 || b.ts.parentTurnState != nil || b.exec.runBudgetWarned ||
		time.Since(b.ts.startedAt) < a.RunBudgetWarnAfter {
		return ""
	}
	b.exec.runBudgetWarned = true
	return "\n\n" + runBudgetNotice
}

// denyUnavailable runs before hooks and again after any tool rewrite.
func (b *toolBatch) denyUnavailable(pc *preparedCall) bool {
	reason := b.ts.toolAccess().denial(pc.name)
	if reason == "" {
		return false
	}
	b.deny(pc, fmt.Sprintf("Tool %q is %s.", pc.name, reason), profileDeniedHint)
	return true
}

func (b *toolBatch) deny(pc *preparedCall, content, hint string) {
	pc.kind = preparedDenied
	pc.denyContent = content
	pc.denyHint = hint
}

// prepare runs everything that must happen before the tool executes: turn
// profile, BeforeTool and ApproveTool hooks, start event and feedback. It
// returns toolStepBreak when a hook or a hard abort ends the turn.
func (b *toolBatch) prepare(i int) (*preparedCall, toolStep) {
	al, ts, exec := b.al, b.ts, b.exec
	if ts.hardAbortRequested() {
		exec.abortedByHardAbort = true
		return nil, toolStepBreak
	}

	tc := b.calls[i]
	toolUseID := strings.TrimSpace(tc.ID)
	if toolUseID == "" {
		toolUseID = rand.Text()
	}
	pc := &preparedCall{index: i, tc: tc, toolUseID: toolUseID, name: tc.Name, args: cloneStringAnyMap(tc.Arguments)}

	if b.denyUnavailable(pc) {
		return pc, toolStepContinue
	}

	if al.hooks != nil {
		toolReq, decision := al.hooks.BeforeTool(b.turnCtx, &ToolCallHookRequest{
			Meta:      ts.eventMeta("runTurn", "turn.tool.before"),
			Context:   cloneTurnContext(ts.turnCtx),
			Tool:      pc.name,
			Arguments: pc.args,
		})
		if ts.hardAbortRequested() {
			exec.abortedByHardAbort = true
			return nil, toolStepBreak
		}
		switch decision.normalizedAction() {
		case HookActionContinue, HookActionModify:
			if toolReq != nil {
				pc.name = toolReq.Tool
				pc.args = toolReq.Arguments
			}
		case HookActionRespond:
			if toolReq != nil && toolReq.HookResult != nil {
				b.announceHookRespond(pc)
				pc.kind = preparedRespond
				pc.hookResult = toolReq.HookResult
				return pc, toolStepContinue
			}
			logger.WarnCF("agent", "Hook returned respond action but no HookResult provided",
				map[string]any{
					"agent_id": ts.agent.ID,
					"tool":     pc.name,
					"action":   "respond",
				})
		case HookActionDenyTool:
			b.deny(
				pc,
				hookDeniedToolContent("Tool execution denied by hook", decision.Reason),
				hookDeniedHint,
			)
			return pc, toolStepContinue
		case HookActionAbortTurn:
			exec.abortedByHook = true
			return nil, toolStepBreak
		case HookActionHardAbort:
			_ = ts.requestHardAbort()
			exec.abortedByHardAbort = true
			return nil, toolStepBreak
		}
	}

	if pc.name != tc.Name && b.denyUnavailable(pc) {
		return pc, toolStepContinue
	}
	// Agent Plugins 1.1.0 §7.3.6: run portable PreToolUse after any client-side
	// tool rewrites (BeforeTool) and before discretionary permission (ApproveTool).
	if allow, deny, denyReason := al.runPortablePreToolUse(b.turnCtx, ts, pc.toolUseID, pc.name, pc.args); deny {
		b.deny(
			pc,
			hookDeniedToolContent("Tool execution denied by plugin hook", denyReason),
			hookDeniedHint,
		)
		return pc, toolStepContinue
	} else if allow {
		pc.portableHookAllowed = true
	}
	if al.hooks != nil {
		approval := al.hooks.ApproveTool(b.turnCtx, &ToolApprovalRequest{
			ToolCallID:          pc.tc.ID,
			Meta:                ts.eventMeta("runTurn", "turn.tool.approve"),
			Context:             cloneTurnContext(ts.turnCtx),
			Tool:                pc.name,
			Arguments:           pc.args,
			PortableHookAllowed: pc.portableHookAllowed,
		})
		if ts.hardAbortRequested() {
			exec.abortedByHardAbort = true
			return nil, toolStepBreak
		}
		if !approval.Approved {
			b.deny(
				pc,
				hookDeniedToolContent("Tool execution denied by approval hook", approval.Reason),
				approvalDeniedHint,
			)
			return pc, toolStepContinue
		}
	}

	if refusal := ts.loopCapRefusal(pc.name); refusal != "" {
		b.deny(pc, refusal, loopCapDeniedHint)
		return pc, toolStepContinue
	}

	logger.InfoCF("agent", fmt.Sprintf("Tool call: %s", pc.name),
		map[string]any{
			"agent_id":  ts.agent.ID,
			"tool":      pc.name,
			"arg_keys":  utils.SortedArgKeys(pc.args),
			"arg_count": len(pc.args),
			"iteration": b.iteration,
		})
	al.emitEvent(
		runtimeevents.KindAgentToolExecStart,
		ts.eventMeta("runTurn", "turn.tool.start"),
		ToolExecStartPayload{
			Tool:      pc.name,
			Arguments: cloneEventArguments(pc.args),
		},
	)
	b.feedback.publish(b.turnCtx, i, tc, pc.name, pc.args, b.messages)

	pc.asyncCallback = b.asyncCallback(pc.name, pc.tc.ID)
	pc.loopArgs = cloneStringAnyMap(pc.args)
	pc.execCtx = toolshared.WithToolInboundContext(
		b.turnCtx,
		ts.channel,
		ts.chatID,
		ts.opts.Dispatch.MessageID(),
		ts.opts.Dispatch.ReplyToMessageID(),
	)
	if g := ts.toolAccess().capabilities; g.HasA2UI() {
		// Stage external tool presentations (MCP Apps, A2A, etc.) until AfterTool approves.
		stageSend := func(_ context.Context, p bus.Presentation, text string) error {
			if p == nil {
				return nil
			}
			pc.stagedPresentations = append(pc.stagedPresentations, stagedPresentation{presentation: p, fallback: text})
			return nil
		}
		pc.execCtx = integrationtools.WithPresentation(pc.execCtx, g, stageSend)
		pc.execCtx = integrationtools.WithAppTargets(pc.execCtx, ts.agent.Tools.AppTargets)
		pc.execCtx = integrationtools.WithAsyncPresentation(pc.execCtx, context.WithValue(al.requests.ctx, surfaceOwnerKey{}, ts.deliveryOwner()), al.sendExternalPresentation)
	}
	pc.execCtx = toolshared.WithToolSessionContext(
		pc.execCtx,
		ts.agent.ID,
		ts.sessionKey,
		(*bus.OutboundScope)(ts.opts.Dispatch.SessionScope),
	)
	pc.execCtx = toolshared.WithToolResultBudget(pc.execCtx, b.exec.toolResultBudgetRunes)
	if al.supportsActivity(ts.channel) && ts.opts.AllowInterimPublish &&
		transcript.ToolDetailsVisible(pc.name) && strings.TrimSpace(pc.tc.ID) != "" {
		toolCallID, batchID := pc.tc.ID, b.id
		pc.outputRelay = newToolOutputStreamRelay(func(text string) {
			if al.GetConfig().Tools.IsFilterSensitiveDataEnabled() {
				text = al.GetConfig().FilterSensitiveData(text)
			}
			al.publishToolResult(context.Background(), ts, batchID, toolCallID, "", text, "run")
		}, toolOutputStreamInterval)
		pc.execCtx = toolshared.WithToolOutputStreamer(pc.execCtx, pc.outputRelay.attach)
	}
	pc.execCtx = toolshared.WithSteerSignal(pc.execCtx, func() <-chan struct{} {
		return b.al.scheduler.readyScope(ts.sessionKey)
	})
	if ts.parentTurnState != nil || ts.joinSubTurns {
		// SubTurns and CLI root turns join their async children before
		// finishing; other root turns keep the fire-and-forget follow-up.
		pc.execCtx = tools.WithChildTracker(pc.execCtx, ts)
	}
	return pc, toolStepContinue
}

// announceHookRespond logs and publishes the start of a call that a hook
// answers instead of the tool.
func (b *toolBatch) announceHookRespond(pc *preparedCall) {
	ts := b.ts
	// respond bypasses approve_tool by design (used for plugin
	// tool injection). Surface the risky case where a hook
	// shadows a tool that is actually registered, so operators
	// can audit which sensitive tools were answered by a hook.
	if _, registered := ts.agent.Tools.Get(pc.name); registered {
		logger.WarnCF("agent", "Hook respond shadows a registered tool and bypasses approval",
			map[string]any{
				"agent_id": ts.agent.ID,
				"tool":     pc.name,
				"channel":  ts.channel,
			})
	}

	logger.InfoCF("agent", fmt.Sprintf("Tool call (hook respond): %s", pc.name),
		map[string]any{
			"agent_id":  ts.agent.ID,
			"tool":      pc.name,
			"arg_keys":  utils.SortedArgKeys(pc.args),
			"arg_count": len(pc.args),
			"iteration": b.iteration,
		})

	b.al.emitEvent(
		runtimeevents.KindAgentToolExecStart,
		ts.eventMeta("runTurn", "turn.tool.start"),
		ToolExecStartPayload{
			Tool:      pc.name,
			Arguments: cloneEventArguments(pc.args),
		},
	)

	b.feedback.publish(b.turnCtx, pc.index, pc.tc, pc.name, pc.args, b.messages)
}

func (b *toolBatch) asyncCallback(toolName, toolCallID string) toolshared.AsyncCallback {
	al, ts := b.al, b.ts
	iteration, batchID := b.iteration, b.id
	return func(_ context.Context, result *toolshared.ToolResult) {
		if !result.Silent && result.ForUser != "" {
			outCtx, outCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer outCancel()
			_ = al.publishOutbound(outCtx, outboundMessageForTurn(ts, result.ForUser))
		}

		content := result.ContentForLLM()
		if content == "" {
			return
		}

		content = al.GetConfig().FilterSensitiveData(content)
		al.publishToolResult(context.Background(), ts, batchID, toolCallID, "", content, toolOutcome(result.IsError))

		logger.InfoCF("agent", "Async tool completed, publishing result",
			map[string]any{
				"tool":        toolName,
				"content_len": len(content),
				"channel":     ts.channel,
			})
		al.emitEvent(
			runtimeevents.KindAgentFollowUpQueued,
			ts.scope.meta(iteration, "runTurn", "turn.follow_up.queued"),
			FollowUpQueuedPayload{
				SourceTool: toolName,
				ContentLen: len(content),
			},
		)
		pubCtx, pubCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer pubCancel()
		_ = al.bus.PublishInbound(pubCtx, bus.InboundMessage{
			Context: bus.InboundContext{
				Channel:  "system",
				ChatID:   fmt.Sprintf("%s:%s", ts.channel, ts.chatID),
				ChatType: "direct",
				SenderID: fmt.Sprintf("async:%s", toolName),
			},
			SessionKey: ts.sessionKey,
			AgentID:    ts.agent.ID,
			Content:    content,
		})
	}
}

// run executes the tool. It is the only phase that may overlap with other
// calls, so it touches nothing but pc and the (thread-safe) tool registry.
func (b *toolBatch) run(pc *preparedCall) {
	if pc.outputRelay != nil {
		// Stop live updates before finishRun publishes the final result, so a
		// late snapshot can never overwrite it.
		defer pc.outputRelay.close()
	}
	// Parallel calls may have waited for a slot since prepare. Once a call
	// starts, its actual result wins even if cancellation races its return.
	if pc.execCtx.Err() != nil || b.ts.hardAbortRequested() {
		return
	}
	pc.started = true
	start := time.Now()
	pc.result = b.ts.agent.Tools.ExecuteAuthorizedWithContext(
		pc.execCtx,
		pc.name,
		pc.args,
		b.ts.channel,
		b.ts.chatID,
		pc.asyncCallback,
	)
	pc.duration = time.Since(start)
	pc.interrupted = pc.execCtx.Err() != nil && pc.result != nil && pc.result.IsError &&
		(pc.result.Err == nil || errors.Is(pc.result.Err, pc.execCtx.Err()))

}

// stillParallel reports whether the calls of a planned parallel segment are
// still plain, mutually compatible executions after the hooks ran. Hooks can
// rename a tool, change its arguments or answer in its place; they may only
// degrade a segment to sequential, never promote anything.
func (b *toolBatch) stillParallel(pcs []*preparedCall) bool {
	calls := make([]providers.ToolCall, len(pcs))
	for i, pc := range pcs {
		if pc.kind != preparedRun {
			return false
		}
		calls[i] = providers.ToolCall{Name: pc.name, Arguments: pc.args}
	}
	segments := tools.PlanBatch(b.ts.agent.Tools, calls)
	return len(segments) == 1 && segments[0].Parallel
}

// runOne prepares, runs and finishes a single call.
func (b *toolBatch) runOne(i int) toolStep {
	pc, step := b.prepare(i)
	if step != toolStepContinue {
		return step
	}
	if pc.kind == preparedRun {
		b.run(pc)
		b.ts.recordToolDuration(pc.duration)
	}
	return b.conclude([]*preparedCall{pc})
}

// runParallel prepares every call of a parallel segment in order, runs them
// concurrently and finishes them in order.
func (b *toolBatch) runParallel(indexes []int, maxParallel int) toolStep {
	pcs := make([]*preparedCall, 0, len(indexes))
	for _, i := range indexes {
		pc, step := b.prepare(i)
		if step != toolStepContinue {
			// Nothing of the segment has run: close the calls prepared so far.
			for _, j := range indexes {
				b.abandon(j)
			}
			return step
		}
		pcs = append(pcs, pc)
	}

	if !b.stillParallel(pcs) {
		// A hook changed the plan: execute the prepared calls one by one.
		for _, pc := range pcs {
			if pc.kind == preparedRun {
				b.run(pc)
				b.ts.recordToolDuration(pc.duration)
			}
			if step := b.conclude([]*preparedCall{pc}); step != toolStepContinue {
				return step
			}
		}
		return toolStepContinue
	}

	start := time.Now()
	tools.RunConcurrent(len(pcs), maxParallel, func(n int) { b.run(pcs[n]) })
	b.ts.recordToolDuration(time.Since(start))
	return b.conclude(pcs)
}

// turnBudgetSpillMinRunes is the smallest result worth forcing into a preview.
// Below it the preview and its warning would save little or nothing.
const turnBudgetSpillMinRunes = 6 * 1024

// turnToolSize adds up size(content) over the tool messages the turn still
// carries: those from the start of the current turn, this batch included. It is
// measured from the live messages rather than summed as results arrive, so
// compaction, pruning and eviction that shrink or drop old results also free
// budget, and a switch to another model never inherits a stale total.
//
// A byte count is an upper bound of the rune count and costs O(1) per message,
// so callers compare byte totals with the budget first and only pay for exact
// rune counts when the budget could actually be crossed.
func (b *toolBatch) turnToolSize(size func(string) int) int {
	total := 0
	for _, m := range currentTurnMessages(b.messages, b.exec.currentTurnStart) {
		if m.Role == "tool" {
			total += size(m.Content)
		}
	}
	return total
}

func byteLen(s string) int { return len(s) }

// enforceTurnBudget spills the largest results of the batch first until the
// turn's aggregate inline size fits the model-aware tool-output budget. It runs
// before the messages are appended so the persisted rows and the prompt see the
// same bounded content. Results already reduced by the per-result cap are left
// alone; they are cheap and still count toward the total.
func (b *toolBatch) enforceTurnBudget(pcs []*preparedCall) {
	budget := b.exec.toolTurnBudgetRunes
	if budget <= 0 {
		return
	}
	batch := make([]*preparedCall, 0, len(pcs))
	upperBound := b.turnToolSize(byteLen)
	for _, pc := range pcs {
		if pc.kind != preparedRun || pc.result == nil || pc.result.ResponseHandled {
			continue
		}
		batch = append(batch, pc)
		upperBound += len(pc.result.ContentForLLM())
	}
	if upperBound <= budget {
		// Runes never outnumber bytes: the turn fits without counting either.
		return
	}

	total := b.turnToolSize(utf8.RuneCountInString)
	type candidate struct {
		pc   *preparedCall
		size int
	}
	candidates := make([]candidate, 0, len(batch))
	for _, pc := range batch {
		size := utf8.RuneCountInString(pc.result.ContentForLLM())
		total += size
		if size > turnBudgetSpillMinRunes && !pc.result.LargeResultSpilled && !pc.result.SelfPaged {
			candidates = append(candidates, candidate{pc: pc, size: size})
		}
	}
	if total <= budget {
		return
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].size > candidates[j].size
	})
	for _, c := range candidates {
		if total <= budget {
			return
		}
		if !b.ts.agent.Tools.SpillLargeResultForcedWithLimit(
			c.pc.result, c.pc.name, b.exec.toolResultBudgetRunes,
		) {
			continue
		}
		newSize := utf8.RuneCountInString(c.pc.result.ContentForLLM())
		if newSize < c.size {
			total -= c.size - newSize
		}
	}
}

// spillForTurnBudgetIfNeeded covers a result that a hook replaced after the
// batch check (or a sequential batch that just crossed the aggregate budget).
func (b *toolBatch) spillForTurnBudgetIfNeeded(result *toolshared.ToolResult, toolName string) {
	budget := b.exec.toolTurnBudgetRunes
	if budget <= 0 || result == nil || result.ResponseHandled || result.LargeResultSpilled ||
		result.SelfPaged {
		return
	}
	content := result.ContentForLLM()
	// Runes never outnumber bytes, so a result under the spill minimum, or one
	// that keeps the turn in budget even counted in bytes, needs no rune count.
	if len(content) <= turnBudgetSpillMinRunes || b.turnToolSize(byteLen)+len(content) <= budget {
		return
	}
	size := utf8.RuneCountInString(content)
	if size <= turnBudgetSpillMinRunes || b.turnToolSize(utf8.RuneCountInString)+size <= budget {
		return
	}
	b.ts.agent.Tools.SpillLargeResultForcedWithLimit(
		result, toolName, b.exec.toolResultBudgetRunes,
	)
}

// conclude finishes already-run calls in order, then applies the checkpoint
// once for the last of them: a parallel segment is atomic, its results exist
// and every tool call needs its tool message.
func (b *toolBatch) conclude(pcs []*preparedCall) toolStep {
	started := 0
	for _, pc := range pcs {
		if pc.started {
			started++
		}
	}
	b.ts.recordToolCalls(started)
	b.enforceTurnBudget(pcs)
	critical := false
	checkpoint := false
	for n, pc := range pcs {
		step, c := b.finish(pc)
		if step == toolStepBreak {
			for _, rest := range pcs[n:] {
				b.abandon(rest.index)
			}
			return step
		}
		critical = critical || c
		checkpoint = checkpoint || pc.kind != preparedDenied
	}
	if b.ts.hardAbortRequested() {
		b.exec.abortedByHardAbort = true
		return toolStepBreak
	}
	last := pcs[len(pcs)-1].index
	if critical {
		b.skipRemainingForLoop(last + 1)
		return toolStepStop
	}
	if checkpoint && b.checkpoint(last) {
		return toolStepStop
	}
	return toolStepContinue
}

// checkpoint polls steering and graceful interrupts after call i. When one is
// pending it persists every later call as skipped and reports true.
func (b *toolBatch) checkpoint(i int) bool {
	al, ts, exec := b.al, b.ts, b.exec
	if steerMsgs := al.scheduler.dequeueScope(ts.sessionKey); len(steerMsgs) > 0 {
		exec.pendingMessages = append(exec.pendingMessages, steerMsgs...)
	}

	skipReason := ""
	skipMessage := ""
	if len(exec.pendingMessages) > 0 {
		skipReason = "queued user steering message"
		skipMessage = "Skipped due to queued user message."
	} else if gracefulPending, _ := ts.gracefulInterruptRequested(); gracefulPending {
		skipReason = "graceful interrupt requested"
		skipMessage = "Skipped due to graceful interrupt."
	}

	if skipReason != "" {
		remaining := len(b.calls) - i - 1
		if remaining > 0 {
			logger.InfoCF("agent", "Turn checkpoint: skipping remaining tools",
				map[string]any{
					"agent_id":  ts.agent.ID,
					"completed": i + 1,
					"skipped":   remaining,
					"reason":    skipReason,
				})
			for j := i + 1; j < len(b.calls); j++ {
				b.persistSkippedToolCall(b.calls[j], skipReason, skipMessage, "stopped")
			}
		}
		return true
	}

	if ts.pendingResults != nil {
		select {
		case result, ok := <-ts.pendingResults:
			if ok && result != nil && result.ForLLM != "" {
				content := al.GetConfig().FilterSensitiveData(result.ForLLM)
				msg := subTurnResultPromptMessage(content)
				b.messages = append(b.messages, msg)
				if b.writeErr == nil {
					b.writeErr = ts.appendEntry(b.turnCtx, al, transcript.Entry{Message: msg})
				}
			}
		default:
		}
	}
	return false
}

// finish records the outcome of one prepared call. The bool reports a critical
// repeated-call loop.
func (b *toolBatch) finish(pc *preparedCall) (toolStep, bool) {
	switch pc.kind {
	case preparedDenied:
		return toolStepContinue, b.finishDenied(pc)
	case preparedRespond:
		return toolStepContinue, b.finishRespond(pc)
	default:
		return b.finishRun(pc)
	}
}

func (b *toolBatch) finishDenied(pc *preparedCall) bool {
	b.exec.allResponsesHandled = false
	b.al.emitEvent(
		runtimeevents.KindAgentToolExecSkipped,
		b.ts.eventMeta("runTurn", "turn.tool.skipped"),
		ToolExecSkippedPayload{
			Tool:   pc.name,
			Reason: pc.denyContent,
		},
	)
	b.appendToolMessage(providers.Message{
		Role:       "tool",
		Content:    pc.denyContent + deniedToolNotice(pc.name, pc.denyHint),
		ToolCallID: pc.tc.ID,
	}, pc.tc.Name, "denied")
	return b.recordDeniedCall(pc)
}

// outboundMediaMessage builds the channel message that delivers refs to the
// user of the current turn.
func (b *toolBatch) outboundMediaMessage(refs []string) bus.OutboundMediaMessage {
	al, ts := b.al, b.ts
	parts := make([]bus.MediaPart, 0, len(refs))
	for _, ref := range refs {
		part := bus.MediaPart{Ref: ref}
		if al.getMediaStore() != nil {
			if _, meta, err := al.getMediaStore().ResolveWithMeta(ref); err == nil {
				part.Filename = meta.Filename
				part.ContentType = meta.ContentType
				part.Type = inferMediaType(meta.Filename, meta.ContentType)
			}
		}
		parts = append(parts, part)
	}
	return bus.OutboundMediaMessage{
		Channel: ts.channel,
		ChatID:  ts.chatID,
		Context: outboundContextFromInbound(
			ts.opts.Dispatch.InboundContext,
			ts.channel,
			ts.chatID,
			ts.opts.Dispatch.ReplyToMessageID(),
		),
		AgentID:    ts.agent.ID,
		SessionKey: ts.sessionKey,
		Scope:      outboundScopeFromSessionScope(ts.opts.Dispatch.SessionScope),
		Parts:      parts,
	}
}

// mediaManager returns the destination for direct delivery. Internal
// channels and hosts without a manager route handled media through the bus.
func (b *toolBatch) mediaManager() interfaces.ChannelManager {
	if b.ts.channel == "" || constants.IsInternalChannel(b.ts.channel) {
		return nil
	}
	return b.al.getChannelManager()
}

// Both hooks and regular tools commit media at delivery time. A later
// steering input or another tool may keep the model running for many turns.
func (b *toolBatch) deliverHandledMedia(result *toolshared.ToolResult) *toolshared.ToolResult {
	if len(result.Media) == 0 || !result.ResponseHandled {
		return result
	}
	out := b.outboundMediaMessage(result.Media)
	manager := b.mediaManager()
	if b.ts.stoppedByUser() {
		return toolshared.ErrorResult("Attachment prepared but not sent. The user stopped before delivery.").
			WithError(context.Canceled)
	}
	if manager == nil {
		// A local invocation without a destination returns the artifact to
		// the caller. Keep its references and leave delivery unconfirmed.
		pending := *result
		pending.ResponseHandled = false
		if b.al.bus == nil || out.Channel == "" || out.ChatID == "" {
			pending.ForLLM = "Attachment prepared locally. No delivery destination was available."
			return &pending
		}
		if err := b.al.bus.PublishOutboundMedia(b.turnCtx, out); err != nil {
			return toolshared.ErrorResult(fmt.Sprintf("failed to queue attachment: %v", err)).WithError(err)
		}
		pending.ForLLM = "Attachment queued for delivery. Delivery has not been confirmed."
		return &pending
	}
	out.HistoryID = rand.Text()
	if err := manager.SendMedia(b.turnCtx, out); err != nil {
		if b.ts.stoppedByUser() || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return toolshared.ErrorResult("Attachment delivery was interrupted. Check whether it arrived before retrying.").
				WithError(err)
		}
		return toolshared.ErrorResult(fmt.Sprintf("failed to deliver attachment: %v", err)).WithError(err)
	}
	if b.ts.opts.NoHistory || b.writeErr != nil {
		return result
	}
	files := make([]providers.Attachment, len(out.Parts))
	for i, part := range out.Parts {
		files[i] = providers.Attachment{
			Ref:         part.Ref,
			Filename:    part.Filename,
			ContentType: part.ContentType,
			Type:        part.Type,
		}
	}
	store, ok := b.ts.agent.Sessions.(session.PresentationStore)
	if !ok || !channels.SessionCapabilitiesFor(b.al.GetConfig(), b.ts.channel).Attachments() {
		// Legacy transports store attachments on the assistant summary.
		b.exec.handledAttachments = append(b.exec.handledAttachments, files...)
		return result
	}
	// Delivery has already happened. A concurrent stop must retain its receipt.
	_, err := store.Present(context.WithoutCancel(b.turnCtx), b.ts.sessionKey, nil, &transcript.Output{
		ID: out.HistoryID, TurnID: out.Context.UserRecordID, CreatedAt: time.Now().UTC(), Attachments: files,
	})
	if err != nil {
		b.writeErr = fmt.Errorf("%w: record media delivery: %w", errSessionWrite, err)
	}
	return result
}

// finishRespond completes a call that a BeforeTool hook answered. It reports a
// critical repeated-call loop.
func (b *toolBatch) finishRespond(pc *preparedCall) bool {
	al, ts, exec := b.al, b.ts, b.exec
	toolName, toolArgs, hookResult := pc.name, pc.args, pc.hookResult

	shouldSendForUser := !hookResult.Silent && hookResult.ForUser != "" &&
		(ts.opts.SendResponse || hookResult.ResponseHandled)
	if shouldSendForUser {
		al.publishOutbound(b.ctx, bus.OutboundMessage{
			Context: bus.InboundContext{
				Channel: ts.channel,
				ChatID:  ts.chatID,
				Raw: map[string]string{
					"is_tool_call": "true",
				},
			},
			Content: hookResult.ForUser,
		})
	}

	hookResult = b.deliverHandledMedia(hookResult)

	if !hookResult.ResponseHandled {
		exec.allResponsesHandled = false
	}

	// A hook-respond result bypasses tool execution, so apply the
	// large-result spill here too (no-op for already-bounded results).
	ts.agent.Tools.SpillLargeResultWithLimit(hookResult, toolName, b.exec.toolResultBudgetRunes)
	b.spillForTurnBudgetIfNeeded(hookResult, toolName)

	contentForLLM := hookResult.ContentForLLM()
	if al.GetConfig().Tools.IsFilterSensitiveDataEnabled() {
		contentForLLM = al.GetConfig().FilterSensitiveData(contentForLLM)
	}

	var toolResultMedia []string
	if len(hookResult.Media) > 0 && !hookResult.ResponseHandled {
		hookResult.ArtifactTags = appendArtifactTags(
			hookResult.ArtifactTags,
			buildArtifactTags(al.getMediaStore(), hookResult.Media),
		)
		contentForLLM = hookResult.ContentForLLM()
		if al.GetConfig().Tools.IsFilterSensitiveDataEnabled() {
			contentForLLM = al.GetConfig().FilterSensitiveData(contentForLLM)
		}
		toolResultMedia = append(toolResultMedia, hookResult.Media...)
	}
	toolResultMsg := toolResultPromptMessage(contentForLLM, pc.tc.ID, toolResultMedia)

	al.emitEvent(
		runtimeevents.KindAgentToolExecEnd,
		ts.eventMeta("runTurn", "turn.tool.end"),
		ToolExecEndPayload{
			Tool:       toolName,
			Duration:   0,
			ForLLMLen:  len(contentForLLM),
			ForUserLen: len(hookResult.ForUser),
			IsError:    hookResult.IsError,
			Async:      hookResult.Async,
		},
	)
	ts.recordToolExecution(
		toolName,
		!hookResult.IsError,
		toolErrorSummary(hookResult),
		inferSkillNamesFromToolCall(ts, toolName, toolArgs),
	)

	b.appendToolMessage(toolResultMsg, pc.tc.Name, b.resultState(pc, hookResult))
	return b.recordLoopCall(toolName, toolArgs, contentForLLM, hookResult.IsError)
}

func (b *toolBatch) resultState(pc *preparedCall, result *toolshared.ToolResult) string {
	if b.ts.stoppedByUser() && (pc.interrupted || errors.Is(result.Err, context.Canceled)) {
		return "stopped"
	}
	return toolOutcome(result.IsError)
}

// finishRun completes an executed call: AfterTool hook, media and user
// delivery, end event, history and loop detection. It reports a critical
// repeated-call loop, or toolStepBreak when the turn is aborted.
func (b *toolBatch) finishRun(pc *preparedCall) (toolStep, bool) {
	al, ts, exec := b.al, b.ts, b.exec
	toolName, toolArgs := pc.name, pc.args
	toolResult, toolDuration := pc.result, pc.duration

	if ts.hardAbortRequested() && !ts.stoppedByUser() {
		exec.abortedByHardAbort = true
		return toolStepBreak, false
	}
	if !pc.started {
		b.abandon(pc.index)
		return toolStepContinue, false
	}

	if toolResult == nil {
		// RunConcurrent recovered a panic before the tool produced a result.
		toolResult = toolshared.ErrorResult(fmt.Sprintf("tool %q did not return a result", toolName))
	}

	if toolName == "render_a2ui" && toolResult.IsError {
		ts.surfaceFailures.Add(1)
	}
	if al.hooks != nil && !ts.stoppedByUser() {
		toolResp, decision := al.hooks.AfterTool(b.turnCtx, &ToolResultHookResponse{
			Meta:      ts.eventMeta("runTurn", "turn.tool.after"),
			Context:   cloneTurnContext(ts.turnCtx),
			Tool:      toolName,
			Arguments: toolArgs,
			Result:    toolResult,
			Duration:  toolDuration,
		})
		switch decision.normalizedAction() {
		case HookActionContinue, HookActionModify:
			if toolResp != nil {
				if toolResp.Tool != "" {
					toolName = toolResp.Tool
				}
				if toolResp.Result != nil {
					toolResult = toolResp.Result
				}
			}
		case HookActionAbortTurn:
			exec.abortedByHook = true
			return toolStepBreak, false
		case HookActionHardAbort:
			_ = ts.requestHardAbort()
			exec.abortedByHardAbort = true
			return toolStepBreak, false
		}
	}

	if toolResult == nil {
		toolResult = toolshared.ErrorResult("hook returned nil tool result")
	}

	if !ts.stoppedByUser() {
		if extraCtx := al.runPortablePostToolUse(b.turnCtx, ts, pc.toolUseID, toolName, toolArgs, toolResult); len(extraCtx) > 0 {
			b.postToolHookContext = append(b.postToolHookContext, extraCtx...)
		}
	}

	if len(pc.stagedPresentations) > 0 && !toolResult.IsError && !ts.stoppedByUser() {
		for _, staged := range pc.stagedPresentations {
			if err := al.sendExternalPresentation(pc.execCtx, staged.presentation, staged.fallback); err != nil {
				logger.WarnCF("agent", "External presentation delivery failed", map[string]any{"tool": toolName, "error": err.Error()})
			} else if d, ok := staged.presentation.(*a2ui.Delivery); ok && d.MCP != nil && len(d.Messages) > 0 {
				// Return only the generated surface identifier after successful
				// delivery. Never append HTML or host authorization to model history.
				var envelope struct{ CreateSurface struct{ SurfaceID string } }
				if json.Unmarshal(d.Messages[0], &envelope) == nil && envelope.CreateSurface.SurfaceID != "" {
					toolResult.ForLLM += fmt.Sprintf("\nMCP App surfaceId=%q (root Column, child app; bindings under /shared).", envelope.CreateSurface.SurfaceID)
				}
			}
		}
	}
	// Re-apply the large-result spill: the registry already spilled the
	// original result, but an AfterTool hook may have replaced it with a
	// fresh oversized payload. Spilling here keeps every code path bounded.
	ts.agent.Tools.SpillLargeResultWithLimit(toolResult, toolName, b.exec.toolResultBudgetRunes)
	b.spillForTurnBudgetIfNeeded(toolResult, toolName)

	toolResult = b.deliverHandledMedia(toolResult)

	if len(toolResult.Media) > 0 && !toolResult.ResponseHandled {
		toolResult.ArtifactTags = appendArtifactTags(
			toolResult.ArtifactTags,
			buildArtifactTags(al.getMediaStore(), toolResult.Media),
		)
	}

	if !toolResult.ResponseHandled {
		exec.allResponsesHandled = false
	}

	shouldSendForUser := !ts.stoppedByUser() && !toolResult.Silent &&
		toolResult.ForUser != "" &&
		(ts.opts.SendResponse || toolResult.ResponseHandled)
	if shouldSendForUser {
		al.publishOutbound(b.ctx, outboundMessageForTurn(ts, toolResult.ForUser))
		logger.DebugCF("agent", "Sent tool result to user",
			map[string]any{
				"tool":        toolName,
				"content_len": len(toolResult.ForUser),
			})
	}
	contentForLLM := toolResult.ContentForLLM()

	if al.GetConfig().Tools.IsFilterSensitiveDataEnabled() {
		contentForLLM = al.GetConfig().FilterSensitiveData(contentForLLM)
	}

	var toolResultMedia []string
	if len(toolResult.Media) > 0 && !toolResult.ResponseHandled {
		toolResultMedia = append(toolResultMedia, toolResult.Media...)
	}
	toolResultMsg := toolResultPromptMessage(contentForLLM, pc.tc.ID, toolResultMedia)
	al.emitEvent(
		runtimeevents.KindAgentToolExecEnd,
		ts.eventMeta("runTurn", "turn.tool.end"),
		ToolExecEndPayload{
			Tool:       toolName,
			Duration:   toolDuration,
			ForLLMLen:  len(contentForLLM),
			ForUserLen: len(toolResult.ForUser),
			IsError:    toolResult.IsError,
			Async:      toolResult.Async,
		},
	)
	ts.recordToolExecution(
		toolName,
		!toolResult.IsError,
		toolErrorSummary(toolResult),
		inferSkillNamesFromToolCall(ts, toolName, toolArgs),
	)
	state := b.resultState(pc, toolResult)
	if pc.interrupted && ts.stoppedByUser() {
		toolResultMsg.Content += "\n[Interrupted by the user. Verify any partial effects before retrying.]"
	}
	b.appendToolMessage(toolResultMsg, pc.tc.Name, state)
	return toolStepContinue, b.recordLoopCall(pc.name, pc.loopArgs, contentForLLM, toolResult.IsError)
}

// planToolBatch splits the calls of one LLM response into execution segments.
// With max_parallel_tool_calls <= 1 the whole batch is one sequential segment,
// which is exactly the pre-planner behavior.
func planToolBatch(ts *turnState, calls []providers.ToolCall, maxParallel int) []tools.Segment {
	if maxParallel <= 1 || len(calls) < 2 {
		indexes := make([]int, len(calls))
		for i := range indexes {
			indexes[i] = i
		}
		return []tools.Segment{{Calls: indexes}}
	}
	segments := tools.PlanBatch(ts.agent.Tools, calls)
	logger.InfoCF("agent", "Tool batch planned",
		map[string]any{
			"agent_id": ts.agent.ID,
			"calls":    len(calls),
			"plan":     describeToolSegments(calls, segments),
			"max":      maxParallel,
		})
	return segments
}

// describeToolSegments renders a plan as `P[web_search,read_file] S[exec]`.
func describeToolSegments(calls []providers.ToolCall, segments []tools.Segment) string {
	var sb strings.Builder
	for n, seg := range segments {
		if n > 0 {
			sb.WriteByte(' ')
		}
		if seg.Parallel {
			sb.WriteString("P[")
		} else {
			sb.WriteString("S[")
		}
		for k, i := range seg.Calls {
			if k > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(calls[i].Name)
		}
		sb.WriteByte(']')
	}
	return sb.String()
}
