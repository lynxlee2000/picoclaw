package agent

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/redact"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

// keepStoppedTurn runs on the turn owner after the cancelled call returns.
// Never invoke the model or retry a tool here. Keep the journal as the source
// of truth, including original record IDs and any steering already consumed.
func (al *AgentLoop) keepStoppedTurn(ctx context.Context, ts *turnState, exec *turnExecution) error {
	ts.setPhase(TurnPhaseAborted)
	ts.sealTurnUsage()
	var stream *streamingChunkPublisher
	var batchID, partial, thought string
	if exec != nil {
		batchID, stream = exec.toolBatchID, exec.streamingPublisher
		if stream != nil {
			partial = redact.Content(stream.partial)
			if al.supportsActivity(ts.channel) {
				thought = redact.Content(stream.reasoning)
			}
			defer stream.flushStopped(ctx, partial, thought)
		}
		// Dequeued between iterations but not yet injected. The initial
		// continuation batch already belongs to this turn.
		if ts.currentIteration() > 0 && len(exec.pendingMessages) > 0 {
			withdrawn := make(withdrawnInputs)
			for _, input := range exec.pendingMessages {
				withdrawn.add(input.origin)
			}
			al.reportWithdrawals(withdrawn)
			own := withdrawn[inputDestination{ts.channel, ts.chatID}]
			ts.cancelledInputIDs = append(ts.cancelledInputIDs, own...)
		}
	}
	if ts.opts.NoHistory || ts.agent.Sessions == nil {
		return nil
	}
	// Replay the buffered receipts, never the calls. An append error must
	// not cause a completed action to be labelled as never dispatched.
	if exec != nil {
		for len(exec.pendingReceipts) > 0 {
			r := exec.pendingReceipts[0]
			if err := r.commit(ctx, al, ts, batchID); err != nil {
				return fmt.Errorf("save executed tool result %q: %w", r.entry.ToolCallID, err)
			}
			exec.pendingReceipts = exec.pendingReceipts[1:]
		}
	}
	entries := ts.persistedMessagesSnapshot()
	if len(ts.opts.InitialSteeringMessages) > 0 && len(entries) < len(ts.opts.InitialSteeringMessages) {
		// A continuation owns the batch as soon as it starts. Prompt assembly
		// or ingestion can be interrupted before the first iteration.
		for _, pm := range ts.opts.InitialSteeringMessages[len(entries):] {
			if err := ts.appendEntry(ctx, al, pm.Entry); err != nil {
				return err
			}
			entries = append(entries, pm.Message)
		}
	} else if len(entries) == 0 && ts.currentIteration() == 0 {
		// Stop may win the race with prompt assembly after RUN_STARTED.
		input := ts.inputEntry()
		if strings.TrimSpace(input.Content) != "" || len(input.Attachments)+len(input.Media) > 0 {
			if err := ts.appendEntry(ctx, al, input); err != nil {
				return err
			}
			entries = []providers.Message{input.Message}
		}
	}
	if len(entries) == 0 {
		return nil
	}
	if err := al.closeStoppedCalls(ctx, ts, batchID, entries); err != nil {
		return err
	}
	cards := ts.summarizedCardCall.Load() || hasCardCall(entries)
	// Finalization may have just committed the complete answer. Do not
	// append a second reply with the same ID.
	last := entries[len(entries)-1]
	if last.Role != "assistant" || len(last.ToolCalls) > 0 {
		reply := transcript.StoppedReply(ts.replyRecordID(), partial, cards)
		reply.Split = al.GetConfig().Agents.Defaults.SplitOnMarker
		reply.ReasoningContent = thought
		reply.Usage = ts.terminalUsage()
		reply.CancelledInputIDs = ts.cancelledInputIDs
		if err := ts.appendEntry(ctx, al, reply); err != nil {
			return err
		}
	}

	// A cancelled provider or tool can have written to the journal just
	// before its context was cancelled during ingestion. Resync independent
	// context engines before admitting the next model call.
	projection, projected := al.contextManager.(contextProjection)
	store := ts.agent.Sessions
	if cards || projected {
		history, err := store.GetHistory(ctx, ts.sessionKey)
		if err != nil {
			return fmt.Errorf("read interrupted session: %w", err)
		}
		if cards {
			ts.mu.RLock()
			prefix := len(ts.restorePointHistory)
			ts.mu.RUnlock()
			if err := store.EditHistory(ctx, ts.sessionKey, transcript.HistoryEdit{
				SourceCount: len(history), Messages: history, RevertCardsAfter: &prefix,
			}); err != nil {
				return fmt.Errorf("restore interrupted cards: %w", err)
			}
			al.refreshSessionView(ctx, ts.channel, ts.chatID)
		}
		if projected {
			if err := projection.Reconcile(ctx, ts.sessionKey, history); err != nil {
				return fmt.Errorf("reconcile interrupted session: %w", err)
			}
		}
	}
	return ts.saveSession(ctx, al)
}

// Update can accept a throttled chunk without broadcasting it. Force the last
// accepted text through the usual split/redaction path before RUN_FINISHED.
// There is no final outbound message to consume the stream deduplication flag.
func (p *streamingChunkPublisher) flushStopped(ctx context.Context, body, thought string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	defer p.ClearFinalizedStreamMarker()
	if !p.Published() && thought == "" {
		p.Cancel(ctx)
		return
	}
	if err := p.FinalizeReasoning(ctx, thought); err != nil {
		logger.WarnCF("agent", "Could not finish stopped thought", map[string]any{"error": err.Error()})
	}
	if p.Published() {
		if err := p.Finalize(ctx, body, nil); err != nil {
			logger.WarnCF("agent", "Could not finish stopped reply", map[string]any{"error": err.Error()})
		}
	}
}

const skippedByStop = "Skipped before execution because the user stopped the turn."

// The tool protocol requires one response per call. A stop can land before
// dispatch, mid-batch or while a call is still running. Match only the tail
// batch because providers can reuse call IDs across iterations.
func (al *AgentLoop) closeStoppedCalls(ctx context.Context, ts *turnState, batchID string, entries []providers.Message) error {
	i := len(entries) - 1
	answered := make(map[string]bool)
	for i >= 0 && entries[i].Role == "tool" {
		answered[entries[i].ToolCallID] = true
		i--
	}
	if i < 0 || entries[i].Role != "assistant" {
		return nil
	}
	for _, call := range entries[i].ToolCalls {
		if call.ID == "" || answered[call.ID] {
			continue
		}
		msg := toolResultPromptMessage(skippedByStop, call.ID, nil)
		resultID := rand.Text()
		if err := ts.appendEntry(
			ctx,
			al,
			transcript.Entry{ID: resultID, Message: msg, ToolState: "skipped"},
		); err != nil {
			return err
		}
		if batchID != "" {
			output := msg.Content
			if name, _ := transcript.VisibleToolCallNameAndArguments(call); !transcript.ToolDetailsVisible(name) {
				output = ""
			}
			al.publishToolResult(ctx, ts, batchID, call.ID, resultID, output, "skipped")
		}
		answered[call.ID] = true
	}
	return nil
}

func hasCardCall(messages []providers.Message) bool {
	for _, m := range messages {
		for _, call := range m.ToolCalls {
			if isGenUITool(call.Name) || call.Function != nil && isGenUITool(call.Function.Name) {
				return true
			}
		}
	}
	return false
}
