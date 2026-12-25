// PicoClaw - Ultra-lightweight personal AI agent

package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/commands"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/plugins"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
	"github.com/sipeed/picoclaw/pkg/usage"
)

func (al *AgentLoop) handleCommand(
	ctx context.Context,
	msg bus.InboundMessage,
	agent *AgentInstance,
	opts *processOptions,
) (string, bool) {
	if !commands.HasCommandPrefix(msg.Content) {
		return "", false
	}

	if !al.commandsEnabledForChannel(msg.Channel) {
		return commandsDisabledReply, true
	}

	// Commands that perform their own LLM work must respect the daily token
	// budgets too; administrative and read-only commands stay available.
	if name, ok := commands.CommandName(msg.Content); ok && (name == "compact" || name == "learn") {
		if notice, _ := al.tokenBudgetBlockedNotice(
			opts.Dispatch.SessionKey,
			opts.Dispatch.Channel(),
			opts.Dispatch.SenderID(),
		); notice != "" {
			return notice, true
		}
	}

	if matched, handled, reply := al.applyExplicitSkillCommand(msg.Content, agent, opts); matched {
		return reply, handled
	}

	// Custom commands expand into a normal user prompt and continue through the
	// regular agent turn instead of replying directly. A command that expands to
	// an empty prompt replies with a clear error instead of falling through to
	// the model as raw slash text.
	if found, reply := al.expandCustomCommand(msg, agent, opts); found {
		if reply != "" {
			return reply, true
		}
		return "", false
	}

	if al.cmdRegistry == nil {
		return "", false
	}

	rt := al.buildCommandsRuntime(ctx, agent, opts, msg.Channel)
	executor := commands.NewExecutor(al.cmdRegistry, rt)

	var commandReply string
	result := executor.Execute(ctx, commands.Request{
		Channel:  msg.Channel,
		ChatID:   msg.ChatID,
		SenderID: msg.SenderID,
		Text:     msg.Content,
		Reply: func(text string) error {
			commandReply = text
			return nil
		},
	})

	switch result.Outcome {
	case commands.OutcomeHandled:
		if result.Err != nil {
			return mapCommandError(result), true
		}
		if commandReply != "" {
			return commandReply, true
		}
		return "", true
	default: // OutcomePassthrough — let the message fall through to LLM
		return "", false
	}
}

const commandsDisabledReply = "Commands are disabled for this channel."

func (al *AgentLoop) commandsEnabledForChannel(channel string) bool {
	cfg := al.GetConfig()
	if cfg == nil {
		return true
	}
	channelCfg := cfg.Channels.GetForInbound(channel)
	if channelCfg == nil {
		return true
	}
	return channelCfg.CommandsAreEnabled()
}

// expandCustomCommand rewrites a user-defined prompt command into its expanded
// template and stores it in opts so the normal turn continues with that text.
// Built-in commands always take precedence. It returns matched=true with a
// user-facing reply when the command expands to an empty prompt.
func (al *AgentLoop) expandCustomCommand(
	msg bus.InboundMessage,
	agent *AgentInstance,
	opts *processOptions,
) (matched bool, reply string) {
	if opts == nil {
		return false, ""
	}
	command, expanded, found := al.resolveCustomCommand(msg.Content, agent)
	if !found {
		return false, ""
	}
	if strings.TrimSpace(expanded) == "" {
		return true, customCommandEmptyPromptReply(command.Name)
	}

	opts.Dispatch.UserMessage = expanded
	logger.InfoCF("agent", "Expanded custom command", map[string]any{
		"command": command.Name,
		"source":  command.Source,
	})
	return true, ""
}

// expandCustomCommandContent expands a custom command before it is queued as a
// steering message during an active turn. Built-in slash commands are left
// untouched so tryHandleActiveTurnCommand can keep its current behavior. When
// the command expands to an empty prompt it returns a user-facing reply instead
// of enqueuing raw slash text.
func (al *AgentLoop) expandCustomCommandContent(content, agentID string) (expanded, reply string) {
	registry := al.GetRegistry()
	if registry == nil {
		return content, ""
	}
	agent, ok := registry.GetAgent(agentID)
	if !ok || agent == nil {
		agent = registry.GetDefaultAgent()
	}
	if agent == nil {
		return content, ""
	}
	command, expanded, found := al.resolveCustomCommand(content, agent)
	if !found {
		return content, ""
	}
	if strings.TrimSpace(expanded) == "" {
		return "", customCommandEmptyPromptReply(command.Name)
	}
	return expanded, ""
}

func customCommandEmptyPromptReply(name string) string {
	return fmt.Sprintf(
		"Command /%s produced an empty prompt. Check that the required arguments are provided and that the template contains prompt text.",
		name,
	)
}

func (al *AgentLoop) resolveCustomCommand(
	content string,
	agent *AgentInstance,
) (commands.CustomCommand, string, bool) {
	if agent == nil || strings.TrimSpace(agent.Workspace) == "" {
		return commands.CustomCommand{}, "", false
	}

	cmdName, ok := commands.CommandName(content)
	if !ok {
		return commands.CustomCommand{}, "", false
	}
	if al.cmdRegistry != nil {
		if _, builtin := al.cmdRegistry.Lookup(cmdName); builtin {
			return commands.CustomCommand{}, "", false
		}
	}

	command, found := commands.LookupCustomCommand(
		commands.LoadCustomCommands(agent.Workspace),
		cmdName,
	)
	if !found {
		return commands.CustomCommand{}, "", false
	}

	expanded := commands.ExpandCustomCommandTemplate(
		command.Template,
		commands.CommandArguments(content),
	)
	return command, expanded, true
}

// commandDefinitions returns built-in commands plus custom command metadata for
// help output and command palettes.
func (al *AgentLoop) commandDefinitions(agent *AgentInstance, channel string) []commands.Definition {
	if !al.commandsEnabledForChannel(channel) {
		return nil
	}
	defs := commands.BuiltinDefinitions()
	if al.cmdRegistry != nil {
		defs = al.cmdRegistry.Definitions()
	}
	if agent != nil && strings.TrimSpace(agent.Workspace) != "" {
		defs = commands.MergeCustomCommandDefinitions(
			defs,
			commands.LoadCustomCommands(agent.Workspace),
		)
	}
	return defs
}

func (al *AgentLoop) applyExplicitSkillCommand(
	raw string,
	agent *AgentInstance,
	opts *processOptions,
) (matched bool, handled bool, reply string) {
	cmdName, ok := commands.CommandName(raw)
	if !ok || cmdName != "use" {
		return false, false, ""
	}

	if agent == nil || agent.ContextBuilder == nil {
		return true, true, commandsUnavailableSkillMessage()
	}

	raw = strings.TrimSpace(raw)
	end := strings.IndexFunc(raw, unicode.IsSpace)
	if end < 0 {
		return true, true, buildUseCommandHelp(agent)
	}

	// Only the first argument is a skill list. Keep whitespace within the
	// actual message (including Markdown lists and fenced code) intact.
	arg, message := strings.TrimSpace(raw[end:]), ""
	if i := strings.IndexFunc(arg, unicode.IsSpace); i >= 0 {
		arg, message = arg[:i], strings.TrimSpace(arg[i:])
	}
	if strings.EqualFold(arg, "clear") || strings.EqualFold(arg, "off") {
		if opts != nil {
			al.clearPendingSkills(opts.Dispatch.SessionKey)
		}
		return true, true, "Cleared pending skill override."
	}

	// Resolve the entire selection against one catalog snapshot before
	// changing this turn or the session's pending selection.
	available := agent.ContextBuilder.ListSkillNames()
	var selected []string
	for name := range strings.SplitSeq(arg, ",") {
		if name == "" {
			return true, true, buildUseCommandHelp(agent)
		}
		i := slices.IndexFunc(available, func(installed string) bool { return strings.EqualFold(installed, name) })
		if i < 0 {
			return true, true, fmt.Sprintf("Unknown skill: %s\nUse /list skills to see installed skills.", name)
		}
		if !slices.Contains(selected, available[i]) {
			selected = append(selected, available[i])
		}
	}

	if message == "" && (opts == nil || !opts.Dispatch.HasMedia()) {
		if opts == nil || strings.TrimSpace(opts.Dispatch.SessionKey) == "" {
			return true, true, commandsUnavailableSkillMessage()
		}
		al.setPendingSkills(opts.Dispatch.SessionKey, selected)
		if len(selected) > 1 {
			return true, true, fmt.Sprintf(
				"Skills %s are armed for your next message. Use /use clear to cancel.",
				strings.Join(selected, ", "),
			)
		}
		return true, true, fmt.Sprintf(
			"Skill %q is armed for your next message. Send your next prompt normally, or use /use clear to cancel.",
			selected[0],
		)
	}

	if opts != nil {
		opts.ForcedSkills = append(opts.ForcedSkills, selected...)
		opts.Dispatch.UserMessage = message
	}

	return true, false, ""
}

func (al *AgentLoop) buildCommandsRuntime(
	ctx context.Context,
	agent *AgentInstance,
	opts *processOptions,
	channel string,
) *commands.Runtime {
	registry := al.viewFor(ctx).registry
	cfg := registry.cfg
	rt := &commands.Runtime{
		Config:       cfg,
		VoiceMode:    al.voiceMode(opts.Dispatch.SessionKey),
		ListAgentIDs: registry.ListAgentIDs,
		ListDefinitions: func() []commands.Definition {
			return al.commandDefinitions(agent, channel)
		},
		ListMCPServers: func(ctx context.Context) []commands.MCPServerInfo {
			if cfg == nil {
				return nil
			}

			if len(cfg.Tools.MCP.Servers) == 0 {
				return nil
			}

			if err := al.ensureMCPInitialized(ctx); err != nil {
				logger.WarnCF("agent", "Failed to refresh MCP status for command",
					map[string]any{
						"error": err.Error(),
					})
			}

			connected := make(map[string]int)
			if manager := al.mcp.getManager(); manager != nil {
				for serverName, conn := range manager.GetServers() {
					connected[serverName] = len(conn.Tools)
				}
			}

			servers := make([]commands.MCPServerInfo, 0, len(cfg.Tools.MCP.Servers))
			for serverName, serverCfg := range cfg.Tools.MCP.Servers {
				toolCount, isConnected := connected[serverName]
				servers = append(servers, commands.MCPServerInfo{
					Name:      serverName,
					Enabled:   serverCfg.Enabled,
					Deferred:  serverCfg.EffectiveDeferred(cfg.Tools.MCP.Discovery.Enabled),
					Connected: isConnected,
					ToolCount: toolCount,
				})
			}

			sort.Slice(servers, func(i, j int) bool {
				return strings.ToLower(servers[i].Name) < strings.ToLower(servers[j].Name)
			})

			return servers
		},
		ListMCPTools: func(ctx context.Context, serverName string) ([]commands.MCPToolInfo, error) {
			if cfg == nil {
				return nil, fmt.Errorf("command unavailable: config not loaded")
			}

			serverName = strings.TrimSpace(serverName)
			if serverName == "" {
				return nil, fmt.Errorf("server name is required")
			}

			resolvedName := ""
			var serverCfg config.MCPServerConfig
			for name, candidate := range cfg.Tools.MCP.Servers {
				if strings.EqualFold(name, serverName) {
					resolvedName = name
					serverCfg = candidate
					break
				}
			}
			if resolvedName == "" {
				return nil, fmt.Errorf("MCP server '%s' is not configured", serverName)
			}
			if !serverCfg.Enabled {
				return nil, fmt.Errorf("MCP server '%s' is configured but disabled", resolvedName)
			}
			if !cfg.Tools.IsToolEnabled("mcp") {
				return nil, fmt.Errorf("MCP integration is disabled")
			}

			if err := al.ensureMCPInitialized(ctx); err != nil {
				logger.WarnCF("agent", "Failed to initialize MCP runtime for command",
					map[string]any{
						"server": resolvedName,
						"error":  err.Error(),
					})
			}

			manager := al.mcp.getManager()
			if manager == nil {
				return nil, fmt.Errorf("MCP server '%s' is configured but not connected", resolvedName)
			}

			conn, ok := manager.GetServer(resolvedName)
			if !ok {
				return nil, fmt.Errorf("MCP server '%s' is configured but not connected", resolvedName)
			}

			toolInfos := make([]commands.MCPToolInfo, 0, len(conn.Tools))
			for _, tool := range conn.Tools {
				if tool == nil {
					continue
				}
				name := strings.TrimSpace(tool.Name)
				if name == "" {
					continue
				}

				description := strings.TrimSpace(tool.Description)
				if description == "" {
					description = fmt.Sprintf("MCP tool from %s server", resolvedName)
				}

				toolInfos = append(toolInfos, commands.MCPToolInfo{
					Name:        name,
					Description: description,
					Parameters:  summarizeMCPToolParameters(tool.InputSchema),
				})
			}
			sort.Slice(toolInfos, func(i, j int) bool {
				return toolInfos[i].Name < toolInfos[j].Name
			})
			return toolInfos, nil
		},
		GetEnabledChannels: func() []string {
			manager := al.getChannelManager()
			if manager == nil {
				return nil
			}
			return manager.GetEnabledChannels()
		},
		ListPlugins: func(ctx context.Context) []commands.PluginInfo {
			if cfg == nil {
				return nil
			}

			al.waitPlugins(ctx)
			items := plugins.Inventory(cfg.Plugins, cfg.WorkspacePath(), al.PluginStatuses())
			infos := make([]commands.PluginInfo, 0, len(items))
			for _, item := range items {
				infos = append(infos, commands.PluginInfo{
					ID:          item.ID,
					Name:        item.Name,
					DisplayName: item.DisplayName,
					Root:        item.Root,
					State:       item.State,
					Diagnostics: item.Diagnostics,
				})
			}
			return infos
		},
		GetActiveTurnTree: func() []commands.TurnInfo {
			if opts == nil {
				return nil
			}
			tree := al.GetActiveTurnTree(opts.Dispatch.SessionKey)
			if len(tree) == 0 {
				return nil
			}
			turns := make([]commands.TurnInfo, 0, len(tree))
			for _, info := range tree {
				turns = append(turns, commands.TurnInfo{
					TurnID:       info.TurnID,
					ChildID:      info.ChildID,
					Label:        info.Label,
					Goal:         info.Goal,
					ParentTurnID: info.ParentTurnID,
					AgentID:      info.AgentID,
					UserMessage:  info.UserMessage,
					Phase:        string(info.Phase),
					StartedAt:    info.StartedAt,
				})
			}
			return turns
		},
		SwitchChannel: func(value string) error {
			manager := al.getChannelManager()
			if manager == nil {
				return fmt.Errorf("channel manager not initialized")
			}
			if _, exists := manager.GetChannel(value); !exists && value != "cli" {
				return fmt.Errorf("channel '%s' not found or not enabled", value)
			}
			return nil
		},
		SetVoiceMode: func(mode string) error {
			return al.setVoiceMode(opts.Dispatch.SessionKey, mode)
		},
	}
	rt.StopActiveTurn = func() (commands.StopResult, error) {
		if opts == nil {
			return commands.StopResult{}, fmt.Errorf("process options not available")
		}
		return al.stopActiveTurnForSession(opts.Dispatch.SessionKey)
	}
	rt.TriggerEvolution = func(focus string) error {
		bridge := al.currentEvolutionBridge()
		if bridge == nil {
			return fmt.Errorf("evolution is not initialized")
		}
		workspace := ""
		if agent != nil {
			workspace = agent.Workspace
		}
		return bridge.TriggerLearn(workspace, focus)
	}
	rt.ReloadConfig = func() error {
		fn := al.getReloadFunc()
		if fn == nil {
			return fmt.Errorf("reload not configured")
		}
		return fn()
	}
	if agent != nil {
		if agent.ContextBuilder != nil {
			rt.ListSkillNames = agent.ContextBuilder.ListSkillNames
		}
		sessionKey := ""
		if opts != nil {
			sessionKey = opts.Dispatch.SessionKey
		}
		sessionModelID := sessionModelKey{agentID: agent.ID, sessionKey: sessionKey}
		rt.GetModelInfo = func() (string, string) {
			if override := al.sessionModel(sessionModelID); override != nil {
				return override.model,
					resolvedCandidateProvider(override.candidates, cfg.Agents.Defaults.Provider)
			}
			return agent.Model, resolvedCandidateProvider(agent.Candidates, cfg.Agents.Defaults.Provider)
		}
		rt.SwitchModel = func(value string) (string, error) {
			value = strings.TrimSpace(value)
			if !modelListContains(cfg, value) {
				return "", fmt.Errorf("unknown or disabled model ID %q", value)
			}

			next, err := newModelRuntimeBuilder(
				cfg,
				&cfg.Agents.Defaults,
				agent.Workspace,
				al.providerFactory,
			).build(value, agent.Fallbacks)
			if err != nil {
				return "", err
			}
			oldModel, err := registry.swapModel(agent, next)
			if err != nil {
				return "", err
			}
			// An explicit /model wins over a model the session selected through
			// the self tool.
			al.clearSessionModelOverride(sessionModelID)
			return oldModel, nil
		}

		rt.ClearHistory = func() error {
			if opts == nil {
				return fmt.Errorf("process options not available")
			}
			// /clear can arrive before any turn has persisted session scope
			// metadata (runAgentLoop records it per turn), so record it here to
			// let the ContextManager resolve which agent owns the session.
			ensureSessionMetadata(
				agent.Sessions,
				opts.Dispatch.SessionKey,
				opts.Dispatch.SessionScope,
				opts.Dispatch.SessionAliases,
			)
			if err := al.contextManager.Clear(ctx, opts.Dispatch.SessionKey); err != nil {
				return err
			}
			if ch, ok := al.channel(opts.Dispatch.Channel()).(channels.SessionClearCapable); ok {
				ch.NotifySessionCleared(opts.Dispatch.ChatID(), opts.Dispatch.MessageID())
			}
			al.refreshSessionView(ctx, opts.Dispatch.Channel(), opts.Dispatch.ChatID())
			al.clearSessionEphemeralState(agent, opts.Dispatch.SessionKey)
			return nil
		}

		rt.CompactContext = func(focus string, force bool) (commands.CompactOutcome, error) {
			if opts == nil {
				return commands.CompactOutcome{}, fmt.Errorf("process options not available")
			}
			// Manual compaction runs outside the normal turn context, so the
			// channel and chat come from the dispatch request. This keeps the
			// Web UI compaction indicator working for /compact too.
			channel := opts.Dispatch.Channel()
			chatID := opts.Dispatch.ChatID()
			al.notifyCompactionStateForTarget(channel, chatID, channels.CompactionStateRunning)
			// Same as /clear: the owning agent must be resolvable from the session.
			ensureSessionMetadata(
				agent.Sessions,
				opts.Dispatch.SessionKey,
				opts.Dispatch.SessionScope,
				opts.Dispatch.SessionAliases,
			)
			access := toolsForRequest(al.GetConfig(), agent, opts.TurnProfile, opts.Dispatch.InboundContext, opts.NoHistory)
			before, _ := al.currentContextUsage(access, opts.Dispatch.SessionKey)
			outcome := &commands.CompactOutcome{}
			defer func() {
				state := channels.CompactionStateIdle
				if outcome.Compacted {
					state = channels.CompactionStateCompleted
				}
				al.notifyCompactionStateForTarget(channel, chatID, state)
			}()
			if before != nil {
				outcome.TokensBefore = before.HistoryTokens
			}
			err := al.contextManager.Compact(ctx, &CompactRequest{
				tools:              access,
				SessionKey:         opts.Dispatch.SessionKey,
				Reason:             ContextCompressReasonManual,
				Budget:             usableContextTokens(agent),
				ActiveTurnMessages: al.activeTurnMessageCountForSession(opts.Dispatch.SessionKey),
				Instructions:       focus,
				Force:              force,
				Outcome:            outcome,
			})
			if err == nil {
				al.invalidateUsageAnchor(agent.ID, opts.Dispatch.SessionKey)
			}
			forgetSeenReads(agent, opts.Dispatch.SessionKey)
			after, _ := al.currentContextUsage(access, opts.Dispatch.SessionKey)
			if after != nil {
				outcome.TokensAfter = after.HistoryTokens
			}
			if errors.Is(err, ErrNothingToCompact) {
				if outcome.Reason == "" {
					outcome.Reason = commands.CompactReasonNoCandidates
				}
				return *outcome, nil
			}
			if err != nil {
				return commands.CompactOutcome{}, err
			}
			if outcome.Reason == "" {
				outcome.Reason = commands.CompactReasonCompacted
			}
			return *outcome, nil
		}

		rt.GetContextStats = func() *commands.ContextStats {
			if opts == nil || agent.Sessions == nil {
				return nil
			}
			access := toolsForRequest(al.GetConfig(), agent, opts.TurnProfile, opts.Dispatch.InboundContext, opts.NoHistory)
			contextUsage, messageCount := al.currentContextUsage(access, opts.Dispatch.SessionKey)
			if contextUsage == nil {
				return nil
			}
			return &commands.ContextStats{
				UsedTokens:        contextUsage.UsedTokens,
				TotalTokens:       contextUsage.TotalTokens,
				HistoryTokens:     contextUsage.HistoryTokens,
				CompressAtTokens:  contextUsage.CompressAtTokens,
				SummarizeAtTokens: contextUsage.SummarizeAtTokens,
				UsedPercent:       contextUsage.UsedPercent,
				MessageCount:      messageCount,
			}
		}

		rt.GetUsageStats = func() (*usage.Summary, error) {
			if opts == nil {
				return nil, nil
			}
			return sessionUsageSummary(ctx, agent, opts.Dispatch.SessionKey)
		}
	}
	return rt
}

func summarizeMCPToolParameters(schema any) []commands.MCPToolParameterInfo {
	properties := toolshared.SchemaProperties(schema)
	if len(properties) == 0 {
		return nil
	}
	params := make([]commands.MCPToolParameterInfo, 0, len(properties))
	for _, property := range properties {
		params = append(params, commands.MCPToolParameterInfo{
			Name:        property.Name,
			Type:        property.Type,
			Description: property.Description,
			Required:    property.Required,
		})
	}
	return params
}

func (al *AgentLoop) setPendingSkills(sessionKey string, skillNames []string) {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" || len(skillNames) == 0 {
		return
	}

	filtered := make([]string, 0, len(skillNames))
	for _, name := range skillNames {
		name = strings.TrimSpace(name)
		if name != "" {
			filtered = append(filtered, name)
		}
	}
	if len(filtered) == 0 {
		return
	}

	al.pendingSkills.Store(sessionKey, filtered)
}

func (al *AgentLoop) takePendingSkills(sessionKey string) []string {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return nil
	}

	value, ok := al.pendingSkills.LoadAndDelete(sessionKey)
	if !ok {
		return nil
	}

	skills, ok := value.([]string)
	if !ok {
		return nil
	}

	return append([]string(nil), skills...)
}

func (al *AgentLoop) clearPendingSkills(sessionKey string) {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return
	}
	al.pendingSkills.Delete(sessionKey)
}
