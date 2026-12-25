// PicoClaw - Ultra-lightweight personal AI agent

package agent

import (
	"context"
	"strings"

	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

// SetupTurn extracts the one-time initialization phase, returning a
// turnExecution populated with history, messages, and candidate selection.
// It replaces lines 56-145 of the original runTurn.
func (p *Pipeline) SetupTurn(ctx context.Context, ts *turnState) (*turnExecution, error) {
	cfg := p.Cfg
	mediaOpts := mediaResolveOptionsFor(cfg)

	// Only the stored journal captured by newTurnState can serve as a rollback
	// point. The prompt may contain just a subset of that history.
	var history []providers.Message
	var summary string
	if ts.opts.NoHistory {
		if len(ts.opts.SeedHistory) > 0 {
			history = append([]providers.Message(nil), ts.opts.SeedHistory...)
		}
	} else {
		// A continuation has already claimed these inputs. Record them before
		// the potentially slow context assembly, then inject them once as
		// current inputs (including their media) in the first iteration.
		for _, input := range ts.opts.InitialSteeringMessages {
			if err := ts.appendEntry(ctx, p.al, input.Entry); err != nil {
				return nil, err
			}
		}
		if resp, err := p.ContextManager.Assemble(ctx, &AssembleRequest{
			tools:      ts.toolAccess(),
			SessionKey: ts.sessionKey,
			Budget:     ts.agent.ContextWindow,
			MaxTokens:  ts.agent.MaxTokens,
		}); err == nil && resp != nil {
			history = priorHistory(resp.History, ts.opts.InitialSteeringMessages)
			summary = resp.Summary
		} else if err != nil {
			warnSessionStoreError(ts.sessionKey, "assemble", err)
		}
	}
	summary = p.al.augmentSummaryWithSubagents(ts.sessionKey, summary)

	contextualSkills := ts.activeSkills
	if ts.agent.ContextBuilder != nil {
		contextualSkills = ts.agent.ContextBuilder.ResolveActiveSkillsForContext(ts.activeSkills)
	}
	ts.recordSkillContextSnapshot(skillContextTriggerInitialBuild, contextualSkills)
	entry := ts.inputEntry()
	current := userMessageForModel(entry.Message)
	hasInput := strings.TrimSpace(current.Content) != "" || len(current.Media) > 0
	initialPromptReq := promptBuildRequestForTurn(ts, history, summary, current.Content, current.Media, cfg)
	initialPromptReq.ActiveSkills = append([]string(nil), contextualSkills...)
	messages := ts.agent.ContextBuilder.BuildMessagesFromPrompt(initialPromptReq)
	currentTurnStart := len(messages)
	if hasInput {
		currentTurnStart = len(messages) - 1
	}

	messages = resolveMediaRefsWithOptions(messages, p.MediaStore, mediaOpts, currentTurnStart)

	// Agent Plugins 1.1.0 §7.3.4 (SessionStart) and §7.3.5 (UserPromptSubmit):
	// Run SessionStart once for a new root session before its first model
	// request, then include all returned additional_context values before the
	// proactive context budget check so hook context is accounted for.
	var portableContexts []string
	if ts.parentTurnState == nil && len(history) == 0 && summary == "" {
		ssCtx, _ := p.al.runPortableSessionStart(ctx, ts)
		portableContexts = append(portableContexts, ssCtx...)
	}
	if len(ts.opts.PortableHookContext) > 0 {
		portableContexts = append(portableContexts, ts.opts.PortableHookContext...)
	}
	formattedHookContext := formatPortableHookContext(portableContexts)
	messages, standaloneHookMsg := attachTurnPortableHookContext(messages, hasInput, formattedHookContext)

	if !ts.opts.NoHistory {
		toolDefs := ts.providerTools()
		if isOverContextBudgetForProvider(
			ts.agent.Provider,
			ts.agent.ContextWindow,
			messages,
			toolDefs,
			ts.agent.MaxTokens,
		) {
			logger.WarnCF("agent", "Proactive compression: context budget exceeded before LLM call",
				map[string]any{"session_key": ts.sessionKey})
			if err := p.ContextManager.Compact(ctx, &CompactRequest{
				tools:              ts.toolAccess(),
				SessionKey:         ts.sessionKey,
				Reason:             ContextCompressReasonProactive,
				Budget:             usableContextTokens(ts.agent),
				ActiveTurnMessages: len(ts.opts.InitialSteeringMessages),
			}); err != nil {
				logger.WarnCF("agent", "Proactive compact failed", map[string]any{
					"session_key": ts.sessionKey,
					"error":       err.Error(),
				})
			} else {
				p.invalidateUsageAnchor(ts)
			}
			forgetSeenReads(ts.agent, ts.sessionKey)
			warnSessionStoreError(ts.sessionKey, "refresh rollback point", ts.refreshRestorePointFromSession(ts.agent))
			if resp, err := p.ContextManager.Assemble(ctx, &AssembleRequest{
				tools:      ts.toolAccess(),
				SessionKey: ts.sessionKey,
				Budget:     ts.agent.ContextWindow,
				MaxTokens:  ts.agent.MaxTokens,
			}); err == nil && resp != nil {
				history = priorHistory(resp.History, ts.opts.InitialSteeringMessages)
				summary = resp.Summary
			} else if err != nil {
				warnSessionStoreError(ts.sessionKey, "assemble", err)
			}
			summary = p.al.augmentSummaryWithSubagents(ts.sessionKey, summary)
			originalHistoryCount := len(history)
			var fit bool
			history, messages, fit = trimHistoryToFitContextWindowForProvider(
				ts.agent.Provider,
				history,
				func(trimmedHistory []providers.Message) []providers.Message {
					rebuildPromptReq := promptBuildRequestForTurn(
						ts,
						trimmedHistory,
						summary,
						current.Content,
						current.Media,
						cfg,
					)
					rebuildPromptReq.ActiveSkills = append([]string(nil), contextualSkills...)
					rebuilt := ts.agent.ContextBuilder.BuildMessagesFromPrompt(rebuildPromptReq)
					rebuiltCurrentTurnStart := len(rebuilt)
					if hasInput {
						rebuiltCurrentTurnStart = len(rebuilt) - 1
					}
					rebuilt = resolveMediaRefsWithOptions(rebuilt, p.MediaStore, mediaOpts, rebuiltCurrentTurnStart)
					rebuilt, _ = attachTurnPortableHookContext(rebuilt, hasInput, formattedHookContext)
					return rebuilt
				},
				ts.agent.ContextWindow,
				toolDefs,
				ts.agent.MaxTokens,
			)
			currentTurnStart = len(messages)
			if hasInput || standaloneHookMsg {
				currentTurnStart = len(messages) - 1
			}
			if dropped := originalHistoryCount - len(history); dropped > 0 {
				logger.WarnCF("agent", "Trimmed rebuilt history after proactive compaction", map[string]any{
					"session_key":     ts.sessionKey,
					"dropped_msgs":    dropped,
					"remaining_msgs":  len(history),
					"context_window":  ts.agent.ContextWindow,
					"max_tokens":      ts.agent.MaxTokens,
					"still_overlimit": !fit,
				})
			} else if !fit {
				logger.WarnCF("agent", "Context still exceeds budget "+
					"after proactive compaction rebuild", map[string]any{
					"session_key":    ts.sessionKey,
					"history_msgs":   len(history),
					"context_window": ts.agent.ContextWindow,
					"max_tokens":     ts.agent.MaxTokens,
				})
			}
		}
	}

	if !ts.opts.NoHistory && hasInput {
		if err := ts.appendEntry(ctx, p.al, entry); err != nil {
			return nil, err
		}
		if !entry.ModelOnly && len(history) == 0 && summary == "" {
			p.al.startSessionTitle(ctx, ts, entry.Message)
		}
	}

	// Model routing scores the turn against the assembled session history
	// (not the rendered prompt): ConversationDepth and RecentToolCalls must
	// reflect real prior conversation, not the system prompt or the current
	// user message that BuildMessagesFromPrompt injects. hasMedia carries the
	// structured attachments, which the classifier cannot see in the text.
	activeCandidates, activeModel, usedLight := p.al.selectCandidates(
		ts.agent,
		ts.userMessage,
		history,
		ts.opts.Dispatch.HasMedia(),
	)
	activeProvider := ts.agent.Provider
	if usedLight && ts.agent.LightProvider != nil {
		activeProvider = ts.agent.LightProvider
	}
	activeModelName := strings.TrimSpace(ts.agent.Model)
	if usedLight {
		activeModelName = strings.TrimSpace(lightModelName(ts.agent, true))
	}
	activeModelName = resolvedCandidateModelName(activeCandidates, activeModelName)

	exec := newTurnExecution(
		ts.agent,
		ts.opts,
		history,
		summary,
		messages,
	)

	if standaloneHookMsg {
		exec.loopWarnings = append(exec.loopWarnings, providers.Message{Role: "user", Content: formattedHookContext})
	} else if formattedHookContext != "" {
		exec.portableHookContext = formattedHookContext
	}

	exec.currentTurnStart = currentTurnStart
	exec.activeCandidates = activeCandidates
	exec.activeModel = activeModel
	modelCfg := resolveActiveModelConfig(
		p.Cfg,
		ts.agent.Workspace,
		activeCandidates,
		activeModel,
		p.Cfg.Agents.Defaults.Provider,
	)
	exec.setActiveModelConfig(modelCfg, p.Cfg, ts.agent)
	exec.llmModelName = activeModelName
	exec.activeProvider = activeProvider
	exec.usedLight = usedLight

	return exec, nil
}

func attachTurnPortableHookContext(
	messages []providers.Message,
	hasInput bool,
	formatted string,
) (out []providers.Message, appendedStandalone bool) {
	if formatted == "" {
		return messages, false
	}
	if hasInput && len(messages) > 0 && messages[len(messages)-1].Role == "user" {
		messages[len(messages)-1].Content += "\n\n" + formatted
		return messages, false
	}
	return append(messages, providers.Message{Role: "user", Content: formatted}), true
}

// A budgeted history can contain only a suffix of the starting batch.
// Compare the model projection because Seahorse stores uploads inline.
func priorHistory(history []providers.Message, batch steeringBatch) []providers.Message {
	for len(history) > 0 && len(batch) > 0 {
		last := userMessageForModel(history[len(history)-1])
		input := userMessageForModel(batch[len(batch)-1].Message)
		if !messagesEquivalent(last, input) {
			break
		}
		history = history[:len(history)-1]
		batch = batch[:len(batch)-1]
	}
	return history
}

func (ts *turnState) inputEntry() transcript.Entry {
	msg := userPromptMessage(ts.userMessage, ts.media)
	msg.Attachments = ts.opts.Dispatch.Attachments
	return transcript.Entry{
		Message:   msg,
		ID:        ts.opts.Dispatch.UserRecordID(),
		ModelOnly: ts.opts.Dispatch.Interaction() != nil,
	}
}
