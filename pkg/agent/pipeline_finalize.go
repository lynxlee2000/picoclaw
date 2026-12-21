// PicoClaw - Ultra-lightweight personal AI agent

package agent

import (
	"context"
	"errors"

	"github.com/sipeed/picoclaw/pkg/bus"
	runtimeevents "github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

// JSONL appends are durable before Save compacts the journal. Report a
// maintenance failure separately so the committed reply can still be sent.
func (ts *turnState) saveSession(ctx context.Context, al *AgentLoop) error {
	err := ts.agent.Sessions.Save(ctx, ts.sessionKey)
	if err != nil {
		al.emitEvent(runtimeevents.KindAgentError, ts.eventMeta("runTurn", "turn.error"),
			ErrorPayload{Stage: "session_save", Message: err.Error()})
	}
	return err
}

// Finalize handles turn finalization, either:
// - Early return when allResponsesHandled=true (ExecuteTools already finalized)
// - Normal finalization for allResponsesHandled=false (sets finalContent, saves session, compact)
func (p *Pipeline) Finalize(
	ctx context.Context,
	turnCtx context.Context,
	ts *turnState,
	exec *turnExecution,
	turnStatus TurnEndStatus,
	finalContent string,
) (turnResult, error) {
	al := p.al
	ts.sealTurnUsage()

	// When allResponsesHandled=true, ExecuteTools already finalized
	// (added handledToolResponseSummary, saved session, set phase to Completed).
	// But still check for hard abort - if requested, abort the turn.
	if exec.allResponsesHandled {
		if ts.hardAbortRequested() {
			return turnResult{status: TurnEndStatusAborted}, nil
		}
		ts.setPhase(TurnPhaseCompleted)
		return turnResult{
			finalContent: finalContent,
			modelName:    exec.llmModelName,
			status:       turnStatus,
			followUps:    append([]bus.InboundMessage(nil), ts.followUps...),
		}, nil
	}

	if !al.scheduler.beginFinalization(ts) {
		return turnResult{status: TurnEndStatusAborted}, nil
	}
	ts.setFinalContent(finalContent)
	var saveErr error
	if !ts.opts.NoHistory {
		finalMsg := providers.Message{
			Role:             "assistant",
			Content:          finalContent,
			ModelName:        exec.llmModelName,
			ReasoningContent: exec.finalReasoning,
			Attachments:      exec.handledAttachments,
			Usage:            ts.terminalUsage(),
		}
		entry := transcript.Entry{
			Message:    finalMsg,
			ID:         ts.replyRecordID(),
			TurnStatus: transcript.TurnCompleted,
			Split:      p.Cfg.Agents.Defaults.SplitOnMarker,
		}
		if err := ts.appendEntry(turnCtx, al, entry); err != nil {
			cancelConfiguredStreamingLLM(turnCtx, exec)
			return turnResult{status: TurnEndStatusError}, err
		}
		if saveErr = ts.saveSession(ctx, al); saveErr != nil && ts.committedStatus == "" {
			cancelConfiguredStreamingLLM(turnCtx, exec)
			return turnResult{status: TurnEndStatusError}, saveErr
		}
	}

	if !ts.opts.NoHistory && ts.opts.EnableSummary && saveErr == nil {
		// Post-turn compaction reshapes the shared session for later turns, so
		// it sizes to the agent's own window, not to whichever model (a light
		// tier, an escalation or a fallback) happened to answer this turn.
		al.contextManager.Compact(
			turnCtx,
			&CompactRequest{
				tools:      ts.toolAccess(),
				SessionKey: ts.sessionKey,
				Reason:     ContextCompressReasonSummarize,
				Budget:     usableContextTokens(ts.agent),
			},
		)
		forgetSeenReads(ts.agent, ts.sessionKey)
	}

	contextUsage, _ := al.currentContextUsage(ts.toolAccess(), ts.sessionKey)
	streamErr := finalizeConfiguredStreamingLLM(turnCtx, ts, exec, finalContent, contextUsage)
	// If streaming never became visible, use the interim publish path
	// so the final answer is still delivered outside normal SendResponse.
	if ((streamErr != nil && !isConfiguredStreamingVisibleError(streamErr)) || exec.streamingFallback) &&
		!ts.opts.SendResponse && ts.opts.AllowInterimPublish && finalContent != "" {
		msg := outboundMessageForTurnWithOptions(ts, finalContent, outboundTurnMessageOptions{
			modelName: exec.llmModelName,
		})
		msg.ContextUsage = contextUsage
		msg.Usage = ts.GetTurnUsage().TokenUsage()
		msg.Context.ReplyRecordID = ts.replyRecordID()
		markFinalOutbound(&msg)
		_ = al.publishOutbound(turnCtx, msg)
	}
	if streamErr != nil && isConfiguredStreamingVisibleError(streamErr) {
		ts.setPhase(TurnPhaseCompleted)
		return turnResult{
			finalContent: finalContent,
			status:       TurnEndStatusError,
			followUps:    append([]bus.InboundMessage(nil), ts.followUps...),
		}, errors.Join(saveErr, streamErr)
	}
	ts.setPhase(TurnPhaseCompleted)
	return turnResult{
		finalContent: finalContent,
		modelName:    exec.llmModelName,
		status:       turnStatus,
		followUps:    append([]bus.InboundMessage(nil), ts.followUps...),
	}, saveErr
}
