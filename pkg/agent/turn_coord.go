// PicoClaw - Ultra-lightweight personal AI agent

package agent

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/sipeed/picoclaw/pkg/channels"
	runtimeevents "github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

func (al *AgentLoop) runTurn(
	ctx context.Context,
	ts *turnState,
	pipeline *Pipeline,
) (result turnResult, err error) {
	turnCtx, turnCancel := context.WithCancel(ctx)
	defer turnCancel()
	ts.setTurnCancel(turnCancel)

	// Steering and graceful interrupts may extend a turn past MaxIterations so
	// the user can redirect a long task. Keep that extension bounded: without
	// an absolute cap a steering message can keep a degenerate loop alive
	// forever.
	iterationHardCap := steeringIterationHardCap(ts.agent.MaxIterations)

	// Inject turnState and AgentLoop into context so tools (e.g. spawn) can retrieve them.
	turnCtx = withTurnState(turnCtx, ts)
	turnCtx = WithAgentLoop(turnCtx, al)

	if !al.registerActiveTurn(ctx, ts) {
		return turnResult{}, ErrSessionBusy
	}
	defer func() { al.releaseTurn(ts.sessionKey, ts, err) }()

	if !ts.opts.NoHistory && ts.agent.Sessions != nil {
		dispatch := ts.opts.Dispatch
		ensureSessionMetadata(ts.agent.Sessions, ts.sessionKey, dispatch.SessionScope, dispatch.SessionAliases)
		if err = ts.refreshRestorePointFromSession(ts.agent); err != nil {
			// Registration already claimed the starting inputs. No journal
			// entries or typing events exist yet to account for them.
			if ts.parentTurnState == nil && ts.hardAbortRequested() {
				unstarted := make(withdrawnInputs)
				if len(ts.opts.InitialSteeringMessages) == 0 {
					unstarted.add(dispatch.InboundContext)
				}
				for _, input := range ts.opts.InitialSteeringMessages {
					unstarted.add(input.origin)
				}
				al.reportWithdrawals(unstarted)
			}
			return turnResult{}, err
		}
	}

	var exec *turnExecution
	defer func() {
		// Only child turns need their final conversation retained for a later
		// continuation; root turns must not pay the extra slice.
		if exec == nil || ts.parentTurnState == nil {
			return
		}
		result.messages = turnHistoryMessages(exec.messages, result.finalContent)
	}()

	var progress channels.TurnProgress
	turnStatus := TurnEndStatusCompleted
	// Only a root execution owns the chat indicator. A queued request can
	// become a steer, and subturns may share the parent's destination.
	if id := ts.opts.Dispatch.UserRecordID(); id != "" && ts.parentTurnState == nil {
		ch := al.channel(ts.channel)
		progress, _ = ch.(channels.TurnProgress)
		if reporter, ok := ch.(channels.TurnLifecycle); ok {
			finish := reporter.BeginTurn(
				channels.TurnStart{
					ChatID:    ts.chatID,
					TurnID:    id,
					RunID:     ts.opts.Dispatch.InboundContext.RunID,
					StartedAt: ts.startedAt,
				},
			)
			if delivery, _ := ctx.Value(turnDeliveryKey{}).(*turnDelivery); delivery != nil {
				end := finish
				finish = func(outcome channels.TurnResult) {
					delivery.replyID = ts.replyRecordID()
					delivery.finish = func() { end(outcome) }
				}
			}
			defer func() {
				if recovered := recover(); recovered != nil {
					finish(channels.TurnResult{Status: transcript.TurnFailed})
					panic(recovered)
				}
				outcome := channels.TurnResult{Status: transcript.TurnCompleted}
				if ts.stoppedByUser() {
					outcome.CancelledInputIDs = ts.cancelledInputIDs
				}
				switch {
				case turnStatus == TurnEndStatusAborted || turnStatus == TurnEndStatusStopped:
					outcome.Status = transcript.TurnStopped
				case turnStatus == TurnEndStatusError:
					outcome.Status = transcript.TurnFailed
				}
				if usage := ts.terminalUsage(); usage != nil {
					outcome.ElapsedMS = usage.ElapsedMS
					outcome.Usage = usage.TokenUsage()
				}
				finish(outcome)
			}()
		}
	}
	defer func() {
		// Cancellation can surface as a setup, provider or finalization error.
		// Settle once on the owner goroutine, after its last session write.
		if turnStatus == TurnEndStatusAborted || !al.scheduler.beginFinalization(ts) {
			if ts.stoppedByUser() {
				turnStatus = TurnEndStatusStopped
				err = al.keepStoppedTurn(context.WithoutCancel(turnCtx), ts, exec)
				if err != nil {
					turnStatus = TurnEndStatusError
				}
				result = turnResult{status: turnStatus}
			} else {
				turnStatus = TurnEndStatusAborted
				result, err = al.abortTurn(ts)
			}
		} else if errors.Is(err, errSessionWrite) {
			turnStatus = TurnEndStatusError
			if len(ts.persistedMessagesSnapshot()) > 0 {
				_, restoreErr := al.abortTurn(ts)
				err = errors.Join(err, restoreErr)
			}
		} else if ts.committedStatus == "" && (err != nil || turnStatus == TurnEndStatusError) {
			turnStatus = TurnEndStatusError
			if ts.parentTurnState == nil && ts.opts.Dispatch.UserRecordID() != "" && len(ts.persistedMessagesSnapshot()) > 0 {
				// Preserve a failed outcome without manufacturing model-visible
				// text or exposing a provider error to the transcript.
				failure := transcript.Entry{TurnStatus: transcript.TurnFailed, Message: providers.Message{
					Role: "assistant", Usage: ts.terminalUsage(),
				}}
				if exec != nil {
					failure.ModelName = exec.llmModelName
				}
				if writeErr := ts.appendEntry(context.WithoutCancel(turnCtx), al, failure); writeErr != nil {
					err = errors.Join(err, writeErr)
				}
			}
		}

		// AppendEntry is durable. A subsequent compact or transport error
		// belongs to the caller, not to the turn's history or live outcome.
		if ts.committedStatus != "" && err != nil {
			turnStatus = TurnEndStatusCompleted
			if ts.committedStatus == transcript.TurnStopped {
				turnStatus = TurnEndStatusStopped
			}
			result.status = turnStatus
			err = fmt.Errorf("%w: %w", errAfterCommit, err)
		}

		// A SubTurn (and a CLI root turn) never ends before its async children,
		// whatever the exit path (iteration cap, loop guard, hook abort, ...).
		if ts.parentTurnState != nil || ts.joinSubTurns {
			if dropped := ts.joinChildren(turnCtx, func(s string) string { return s }); len(dropped) > 0 {
				logger.WarnCF("agent", "SubTurn ended with unread child results", map[string]any{
					"agent_id": ts.agentID,
					"turn_id":  ts.turnID,
					"dropped":  len(dropped),
				})
			}
		}

		attemptedSkills := ts.attemptedSkillsSnapshot()
		skillContextSnapshots := ts.skillContextSnapshotsSnapshot()
		finalSuccessfulPath := []string(nil)
		if turnStatus == TurnEndStatusCompleted {
			if latest := ts.latestSkillContextSnapshot(); len(latest) > 0 {
				finalSuccessfulPath = latest
			} else {
				finalSuccessfulPath = append([]string(nil), attemptedSkills...)
			}
		}
		al.emitEvent(
			runtimeevents.KindAgentTurnEnd,
			ts.eventMeta("runTurn", "turn.end"),
			TurnEndPayload{
				Status:                turnStatus,
				Workspace:             ts.workspace,
				Iterations:            ts.currentIteration(),
				Duration:              time.Since(ts.startedAt),
				FinalContentLen:       ts.finalContentLen(),
				UserMessage:           ts.userMessage,
				FinalContent:          ts.finalContentSnapshot(),
				ActiveSkills:          append([]string(nil), ts.activeSkills...),
				AttemptedSkills:       attemptedSkills,
				FinalSuccessfulPath:   finalSuccessfulPath,
				SkillContextSnapshots: skillContextSnapshots,
				ToolKinds:             ts.toolKindsSnapshot(),
				ToolExecutions:        ts.toolExecutionsSnapshot(),
			},
		)

		// Mark the turn as finished so that late SubTurn results are reported as
		// orphans and direct child turns observe that the parent ended. Hard aborts
		// already finished the turn (directly or through the parent cascade).
		if !ts.isFinished.Load() {
			ts.Finish(ts.hardAbortRequested())
		}
		if ts.parentTurnState == nil && ts.opts.NoHistory {
			al.portableHooks.deleteSession(ts.agentID, ts.sessionKey)
		}
	}()

	if ts.hardAbortRequested() {
		turnStatus = TurnEndStatusAborted
		return turnResult{}, nil
	}

	al.emitEvent(
		runtimeevents.KindAgentTurnStart,
		ts.eventMeta("runTurn", "turn.start"),
		TurnStartPayload{
			UserMessage: ts.userMessage,
			MediaCount:  len(ts.media),
		},
	)

	// Discovery tools stay unlocked for a configured number of conversational
	// turns. Tick once per turn, at the start, so a tool discovered during a
	// turn remains callable for that entire turn (including later tool-loop
	// iterations). Ticking per iteration would decrement it before the model
	// could use it, making ttl=1 unusable.
	if ts.agent != nil && ts.agent.Tools != nil {
		ts.agent.Tools.TickTTL()
	}

	// SetupTurn extracts the one-time initialization phase.
	exec, err = pipeline.SetupTurn(turnCtx, ts)
	if err != nil {
		return turnResult{}, err
	}
	defer exec.closeOwnedProviders()

	// Convenience references to exec fields used throughout the turn loop.
	messages := exec.messages
	mediaOpts := mediaResolveOptionsFor(pipeline.Cfg)
	finalContent := exec.finalContent

	// Model calls (including wrap-up) and tool execution are separate steps.
	// A tool can finish the run itself, without another model invocation.
	callModel := func(iteration int) (Control, error) {
		ts.setPhase(TurnPhaseRunning)
		if progress != nil {
			defer progress.BeginStep(ts.chatID, ts.opts.Dispatch.UserRecordID(), channels.StepModel, iteration)()
		}
		return pipeline.CallLLM(ctx, turnCtx, ts, exec, iteration)
	}
	executeTools := func(iteration int) (ToolControl, error) {
		if progress != nil {
			defer progress.BeginStep(ts.chatID, ts.opts.Dispatch.UserRecordID(), channels.StepTools, iteration)()
		}
		return pipeline.ExecuteTools(ctx, turnCtx, ts, exec, iteration)
	}

	// The graceful terminal iteration runs without tools and only once, so it
	// may use the iteration at the cap itself.
	for ts.currentIteration() < ts.agent.MaxIterations ||
		(ts.currentIteration() < iterationHardCap && (len(exec.pendingMessages) > 0 || exec.pendingStopContinuation)) ||
		(ts.currentIteration() <= iterationHardCap && func() bool {
			graceful, _ := ts.gracefulInterruptRequested()
			return graceful
		}()) {
		exec.pendingStopContinuation = false
		if ts.hardAbortRequested() {
			turnStatus = TurnEndStatusAborted
			return turnResult{}, nil
		}

		iteration := ts.currentIteration() + 1
		ts.setIteration(iteration)
		ts.setPhase(TurnPhaseRunning)

		if iteration == 1 && !ts.opts.SkipInitialSteeringPoll {
			exec.pendingMessages = append(exec.pendingMessages, al.scheduler.dequeueScope(ts.sessionKey)...)
		}

		// Check if parent turn has ended (SubTurn support from HEAD)
		if ts.parentTurnState != nil && ts.IsParentEnded() {
			if !ts.critical {
				logger.InfoCF("agent", "Parent turn ended, non-critical SubTurn exiting gracefully", map[string]any{
					"agent_id":  ts.agentID,
					"iteration": iteration,
					"turn_id":   ts.turnID,
				})
				break
			}
			logger.InfoCF("agent", "Parent turn ended, critical SubTurn continues running", map[string]any{
				"agent_id":  ts.agentID,
				"iteration": iteration,
				"turn_id":   ts.turnID,
			})
		}

		// Poll for pending SubTurn results (from HEAD)
		if ts.pendingResults != nil {
			select {
			case result, ok := <-ts.pendingResults:
				if ok && result != nil && result.ForLLM != "" {
					content := al.GetConfig().FilterSensitiveData(result.ForLLM)
					msg := subTurnResultPromptMessage(content)
					exec.pendingMessages = append(exec.pendingMessages, turnInput{Entry: transcript.Entry{Message: msg}})
				}
			default:
				// No results available
			}
		}

		// Keep uncommitted inputs on the execution until each append succeeds.
		// Stop can then withdraw the remaining suffix even if an append failed.
		if pendingMessages := exec.pendingMessages; len(pendingMessages) > 0 {
			pending := make([]providers.Message, len(pendingMessages))
			for i, e := range pendingMessages {
				pending[i] = e.Message
			}
			resolvedPending := resolveMediaRefsWithOptions(pending, al.getMediaStore(), mediaOpts, 0)
			totalContentLen := 0
			initialCount := 0
			var messageIDs []string
			for i, pm := range pendingMessages {
				initial := iteration == 1 && i < len(ts.opts.InitialSteeringMessages)
				if formatted := formatPortableHookContext(pm.hookContext); formatted != "" {
					resolvedPending[i].Content += "\n\n" + formatted
				}
				if pm.origin != nil && pm.origin.MessageID != "" {
					messageIDs = append(messageIDs, pm.origin.MessageID)
					if initial {
						initialCount++
					}
				}
				messages = append(messages, userMessageForModel(resolvedPending[i]))
				totalContentLen += len(pm.Content)
				if !initial {
					pm.Entry.Steered = pm.origin != nil && pm.Role == "user"
					if err = ts.appendEntry(turnCtx, al, pm.Entry); err != nil {
						if !errors.Is(err, errJournalAppend) {
							exec.pendingMessages = exec.pendingMessages[1:] // already journaled
						}
						return turnResult{}, err
					}
				}
				exec.pendingMessages = exec.pendingMessages[1:]
				logger.InfoCF("agent", "Injected steering message into context",
					map[string]any{
						"agent_id":    ts.agent.ID,
						"iteration":   iteration,
						"content_len": len(pm.Content),
						"media_count": len(pm.Media),
					})
			}
			al.scheduler.steeringInjected(ts)
			if progress != nil {
				progress.SteeringInjected(ts.chatID, ts.opts.Dispatch.UserRecordID(), initialCount, len(pendingMessages), totalContentLen, messageIDs)
			}
			al.emitEvent(
				runtimeevents.KindAgentSteeringInjected,
				ts.eventMeta("runTurn", "turn.steering.injected"),
				SteeringInjectedPayload{
					TurnID:          ts.opts.Dispatch.UserRecordID(),
					InitialCount:    initialCount,
					MessageIDs:      messageIDs,
					Count:           len(pendingMessages),
					TotalContentLen: totalContentLen,
				},
			)
			// A batch is injected once, including on a continuation turn.
			exec.pendingMessages = nil
		}
		// Always sync messages into exec.messages so CallLLM sees the updated state
		exec.messages = messages

		// Compact synchronously when the prompt reached the summarize threshold,
		// at turn start or mid tool loop, so the turn continues from there.
		pipeline.CompactBeforeLLM(turnCtx, ts, exec)

		logger.DebugCF("agent", "LLM iteration",
			map[string]any{
				"agent_id":  ts.agent.ID,
				"iteration": iteration,
				"max":       ts.agent.MaxIterations,
			})

		ctrl, callErr := callModel(iteration)
		if callErr != nil {
			turnStatus = TurnEndStatusError
			return turnResult{}, callErr
		}
		messages = exec.messages
		finalContent = exec.finalContent

		switch ctrl {
		case ControlContinue:
			continue
		case ControlBreak:
			// Stop before finalization on hard abort.
			if exec.abortedByHardAbort {
				turnStatus = TurnEndStatusAborted
				return turnResult{}, nil
			}
			// Hook abort (HookActionAbortTurn): sets TurnEndStatusError, returns error
			if exec.abortedByHook {
				turnStatus = TurnEndStatusError
				return turnResult{}, fmt.Errorf("hook requested turn abort")
			}
			// Agent Plugins 1.1.0 §7.3.8 (Stop): runs when the root agent
			// completed a response normally and would otherwise yield control.
			// Evaluate before emptyResponseFallback so fallback prose is never
			// fed back into the model conversation on continuation.
			if ts.parentTurnState == nil && !exec.tokenBudgetBlocked && !ts.stoppedByUser() {
				if shouldContinue, reasons := al.runPortableStop(turnCtx, ts, exec.stopContinuationActive); shouldContinue {
					hasDraft := finalContent != "" || exec.finalReasoning != "" || len(exec.handledAttachments) > 0
					if steerMsgs := al.scheduler.dequeueScope(ts.sessionKey); len(steerMsgs) > 0 {
						logger.InfoCF("plugins", "Portable Stop continuation superseded by newer user input", map[string]any{
							"agent_id": ts.agent.ID,
							"session":  ts.sessionKey,
						})
						if hasDraft {
							assistantMsg := providers.Message{
								Role:             "assistant",
								Content:          finalContent,
								ModelName:        exec.llmModelName,
								ReasoningContent: exec.finalReasoning,
								Attachments:      exec.handledAttachments,
							}
							if exec.streamingPublisher != nil {
								if !ts.opts.NoHistory {
									entry := transcript.Entry{
										Message: assistantMsg,
										ID:      ts.replyRecordID(),
										Split:   pipeline.Cfg.Agents.Defaults.SplitOnMarker,
									}
									if err = ts.appendEntry(turnCtx, al, entry); err != nil {
										cancelConfiguredStreamingLLM(turnCtx, exec)
										turnStatus = TurnEndStatusError
										return turnResult{status: TurnEndStatusError}, err
									}
								}
								contextUsage, _ := al.currentContextUsage(ts.toolAccess(), ts.sessionKey)
								_ = finalizeConfiguredStreamingLLM(turnCtx, ts, exec, finalContent, contextUsage)
								ts.nextReplyID = rand.Text()
							}
							messages = append(messages, assistantMsg)
							exec.messages = messages
						} else if exec.streamingPublisher != nil {
							cancelConfiguredStreamingLLM(turnCtx, exec)
						}
						exec.finalContent = ""
						exec.finalReasoning = ""
						exec.handledAttachments = nil
						finalContent = ""
						exec.pendingMessages = append(exec.pendingMessages, steerMsgs...)
						continue
					}
					if turnCtx.Err() == nil && !ts.hardAbortRequested() && !exec.gracefulTerminal &&
						exec.stopContinuationCount < maxPortableStopContinuations &&
						ts.currentIteration() < iterationHardCap {
						var assistantMsg providers.Message
						if hasDraft {
							assistantMsg = providers.Message{
								Role:             "assistant",
								Content:          finalContent,
								ModelName:        exec.llmModelName,
								ReasoningContent: exec.finalReasoning,
								Attachments:      exec.handledAttachments,
							}
							messages = append(messages, assistantMsg)
						}
						persistedDraft := false
						if exec.streamingPublisher != nil {
							if hasDraft {
								if !ts.opts.NoHistory {
									entry := transcript.Entry{
										Message: assistantMsg,
										ID:      ts.replyRecordID(),
										Split:   pipeline.Cfg.Agents.Defaults.SplitOnMarker,
									}
									if err = ts.appendEntry(turnCtx, al, entry); err != nil {
										cancelConfiguredStreamingLLM(turnCtx, exec)
										turnStatus = TurnEndStatusError
										return turnResult{status: TurnEndStatusError}, err
									}
									persistedDraft = true
								}
								contextUsage, _ := al.currentContextUsage(ts.toolAccess(), ts.sessionKey)
								_ = finalizeConfiguredStreamingLLM(turnCtx, ts, exec, finalContent, contextUsage)
								ts.nextReplyID = rand.Text()
							} else {
								cancelConfiguredStreamingLLM(turnCtx, exec)
							}
						}

						contMsg := providers.Message{
							Role:    "user",
							Content: formatPortableStopContinuation(reasons),
						}
						messages = append(messages, contMsg)
						exec.messages = messages
						if hasDraft && !persistedDraft {
							exec.loopWarnings = append(exec.loopWarnings, assistantMsg, contMsg)
						} else {
							exec.loopWarnings = append(exec.loopWarnings, contMsg)
						}
						exec.stopContinuationCount++
						exec.stopContinuationActive = true
						exec.pendingStopContinuation = true
						exec.finalContent = ""
						exec.finalReasoning = ""
						exec.handledAttachments = nil
						finalContent = ""
						continue
					}
					logger.WarnCF("plugins", "Portable Stop hook continuation not honored due to execution boundary", map[string]any{
						"agent_id":           ts.agent.ID,
						"session":            ts.sessionKey,
						"continuation_count": exec.stopContinuationCount,
						"iteration":          ts.currentIteration(),
					})
				}
			}
			// Ensure an empty response falls back to a user-facing message,
			// with a dedicated hint when the model was cut off by max_tokens.
			if finalContent == "" {
				finalContent = emptyResponseFallback(ts)
			}
			var finalizeErr error
			result, finalizeErr = pipeline.Finalize(ctx, turnCtx, ts, exec, turnStatus, finalContent)
			if finalizeErr != nil {
				turnStatus = TurnEndStatusError
			}
			return result, finalizeErr
		case ControlToolLoop:
			// Execute tools via Pipeline
			toolCtrl, toolErr := executeTools(iteration)
			if toolErr != nil {
				return turnResult{}, toolErr
			}
			switch toolCtrl {
			case ToolControlContinue:
				// Re-read exec.messages since ExecuteTools may have updated it
				// (added tool results/skipped messages) before returning ControlContinue
				messages = exec.messages
				continue
			case ToolControlBreak:
				// Stop before finalization on hard abort.
				if exec.abortedByHardAbort {
					turnStatus = TurnEndStatusAborted
					return turnResult{}, nil
				}
				// Hook abort (HookActionAbortTurn): sets TurnEndStatusError, returns error
				if exec.abortedByHook {
					turnStatus = TurnEndStatusError
					return turnResult{}, fmt.Errorf("hook requested turn abort")
				}
				// ExecuteTools may provide a terminal response (for example when
				// repeated tool-call loop detection stops the turn).
				if exec.finalContent != "" {
					finalContent = exec.finalContent
				}
				// ExecuteTools returned ControlBreak:
				// - allResponsesHandled=true: finalize without DefaultResponse (exec.finalContent empty)
				// - allResponsesHandled=false: coordinator applies DefaultResponse before finalize
				if exec.allResponsesHandled {
					finalContent = ""
				}
				var finalizeErr error
				result, finalizeErr = pipeline.Finalize(ctx, turnCtx, ts, exec, turnStatus, finalContent)
				if finalizeErr != nil {
					turnStatus = TurnEndStatusError
				}
				return result, finalizeErr
			}
		}
	}

	// Budget spent while the model still wanted tools: grant one tool-less call
	// so it can summarize instead of the turn ending on a canned message. It is
	// not a guarantee of completion, only a way to close the turn. History is
	// passed as-is; the request is transient (not persisted) like other
	// graceful-terminal hints. A failed call falls through to toolLimitResponse.
	if finalContent == "" && ts.agent.MaxIterations > 0 && ts.currentIteration() >= ts.agent.MaxIterations &&
		ts.requestIterationLimitSummary() {
		logger.InfoCF("agent", "Iteration budget exhausted; requesting wrap-up summary", map[string]any{
			"agent_id":  ts.agent.ID,
			"iteration": ts.currentIteration(),
			"max":       ts.agent.MaxIterations,
		})
		iteration := ts.currentIteration() + 1
		ts.setIteration(iteration)
		if _, graceErr := callModel(iteration); graceErr != nil {
			logger.WarnCF("agent", "Wrap-up summary call failed", map[string]any{
				"agent_id": ts.agent.ID,
				"error":    graceErr.Error(),
			})
		} else if !exec.abortedByHook && !exec.abortedByHardAbort {
			finalContent = exec.finalContent
		}
	}

	if ts.hardAbortRequested() {
		turnStatus = TurnEndStatusAborted
		return turnResult{}, nil
	}
	// The hard cap can end the turn with steering already pulled off the
	// queue. Hand it back so the post-turn continuation still delivers it.
	if ts.parentTurnState == nil {
		al.scheduler.requeue(ts.sessionKey, exec.pendingMessages)
		exec.pendingMessages = nil
	}

	if finalContent == "" {
		if ts.currentIteration() >= ts.agent.MaxIterations && ts.agent.MaxIterations > 0 {
			finalContent = toolLimitResponse
		} else {
			finalContent = emptyResponseFallback(ts)
		}
	}

	// Check hard abort before finalizing (may have been set during tool execution)
	if ts.hardAbortRequested() {
		turnStatus = TurnEndStatusAborted
		return turnResult{}, nil
	}

	result, err = pipeline.Finalize(ctx, turnCtx, ts, exec, turnStatus, finalContent)
	if err != nil {
		turnStatus = TurnEndStatusError
	}
	return result, err
}

func (al *AgentLoop) abortTurn(ts *turnState) (turnResult, error) {
	ts.setPhase(TurnPhaseAborted)
	if !ts.opts.NoHistory {
		if err := ts.restoreSession(ts.agent); err != nil {
			al.emitEvent(
				runtimeevents.KindAgentError,
				ts.eventMeta("abortTurn", "turn.error"),
				ErrorPayload{
					Stage:   "session_restore",
					Message: err.Error(),
				},
			)
			return turnResult{}, err
		}
		// The turn context has already been canceled. Publish the restored
		// view only after storage has committed the rollback.
		if ts.depth == 0 {
			al.refreshSessionView(context.Background(), ts.channel, ts.chatID)
		}
	}
	return turnResult{status: TurnEndStatusAborted}, nil
}

// selectCandidates returns the model candidates and resolved model name to use
// for a conversation turn. When model routing is configured and the incoming
// message scores below the complexity threshold, it returns the light model
// candidates instead of the primary ones.
//
// The returned (candidates, model) pair is used for all LLM calls within one
// turn — tool follow-up iterations use the same tier as the initial call so
// that a multi-step tool chain doesn't switch models mid-way.
func (al *AgentLoop) selectCandidates(
	agent *AgentInstance,
	userMsg string,
	history []providers.Message,
	hasMedia bool,
) (candidates []providers.FallbackCandidate, model string, usedLight bool) {
	if agent.Router == nil || len(agent.LightCandidates) == 0 {
		return agent.Candidates, resolvedCandidateModel(agent.Candidates, agent.Model), false
	}

	_, usedLight, score := agent.Router.SelectModelWithMedia(userMsg, history, agent.Model, hasMedia)
	if !usedLight {
		logger.DebugCF("agent", "Model routing: primary model selected",
			map[string]any{
				"agent_id":  agent.ID,
				"score":     score,
				"threshold": agent.Router.Threshold(),
			})
		return agent.Candidates, resolvedCandidateModel(agent.Candidates, agent.Model), false
	}

	logger.InfoCF("agent", "Model routing: light model selected",
		map[string]any{
			"agent_id":    agent.ID,
			"light_model": agent.Router.LightModel(),
			"score":       score,
			"threshold":   agent.Router.Threshold(),
		})
	return agent.LightCandidates, resolvedCandidateModel(agent.LightCandidates, agent.Router.LightModel()), true
}

// resolveContextManager selects the ContextManager implementation based on config.
func (al *AgentLoop) resolveContextManager() ContextManager {
	name := al.GetConfig().Agents.Defaults.ContextManager
	switch name {
	case "seahorse":
		cm, err := newSeahorseContextManager(al)
		if err != nil {
			logger.WarnCF("agent", "Failed to create context manager, falling back to legacy", map[string]any{
				"name":  name,
				"error": err.Error(),
			})
			return &legacyContextManager{al: al}
		}
		return cm
	default:
		if name != "" && name != "legacy" {
			logger.WarnCF("agent", "Unknown context manager, falling back to legacy", map[string]any{
				"name": name,
			})
		}
		return &legacyContextManager{al: al}
	}
}

// steeringIterationHardCap bounds how far steering/graceful interrupts can
// extend a turn beyond MaxIterations. The extra room is intentionally generous
// for normal redirects but finite, so a model that keeps looping cannot burn
// tokens indefinitely.
func steeringIterationHardCap(maxIterations int) int {
	if maxIterations <= 0 {
		return 0
	}
	hardCap := maxIterations * 3
	if floor := maxIterations + 20; floor > hardCap {
		hardCap = floor
	}
	return hardCap
}

// turnHistoryMessages copies the child conversation and makes sure the final
// assistant answer is included even when NoHistory skipped session persistence.
func turnHistoryMessages(messages []providers.Message, finalContent string) []providers.Message {
	out := append([]providers.Message(nil), messages...)
	if finalContent == "" {
		return out
	}
	if len(out) > 0 {
		last := out[len(out)-1]
		if last.Role == "assistant" && last.Content == finalContent {
			return out
		}
	}
	return append(out, providers.Message{Role: "assistant", Content: finalContent})
}
