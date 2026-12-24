// PicoClaw - Ultra-lightweight personal AI agent

package agent

import (
	"github.com/sipeed/picoclaw/pkg/agent/interfaces"
	"github.com/sipeed/picoclaw/pkg/audio/asr"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/media"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
)

func (al *AgentLoop) RegisterTool(tool toolshared.Tool) {
	registry := al.GetRegistry()
	for _, agentID := range registry.ListAgentIDs() {
		if agent, ok := registry.GetAgent(agentID); ok {
			agent.Tools.Register(tool)
		}
	}
}

func (al *AgentLoop) SetChannelManager(cm *channels.Manager) {
	al.mu.Lock()
	defer al.mu.Unlock()
	if cm == nil {
		al.channelManager = nil
		return
	}
	al.channelManager = cm
}

func (al *AgentLoop) getChannelManager() interfaces.ChannelManager {
	if al == nil {
		return nil
	}
	al.mu.RLock()
	defer al.mu.RUnlock()
	return al.channelManager
}

// The manager can be replaced on Gateway reload. Resolve a capability
// from one snapshot and never hold the loop lock during a channel callback.
func (al *AgentLoop) channel(name string) channels.Channel {
	manager := al.getChannelManager()
	if manager == nil || name == "" {
		return nil
	}
	ch, ok := manager.GetChannel(name)
	if !ok {
		return nil
	}
	return ch
}

func (al *AgentLoop) supportsActivity(channel string) bool {
	return channels.SessionCapabilitiesFor(al.GetConfig(), channel).StructuredActivity()
}

// GetRegistry returns the current agent registry.
func (al *AgentLoop) GetRegistry() *AgentRegistry {
	al.mu.RLock()
	defer al.mu.RUnlock()
	return al.registry
}

// GetConfig returns the current configuration.
func (al *AgentLoop) GetConfig() *config.Config {
	al.mu.RLock()
	defer al.mu.RUnlock()
	return al.cfg
}

func (al *AgentLoop) configAndRegistry() (*config.Config, *AgentRegistry) {
	al.mu.RLock()
	defer al.mu.RUnlock()
	return al.cfg, al.registry
}

func (al *AgentLoop) getMediaStore() media.MediaStore {
	al.mu.RLock()
	defer al.mu.RUnlock()
	return al.mediaStore
}

func bindRegistryMediaStore(registry *AgentRegistry, s media.MediaStore) {
	if registry == nil {
		return
	}
	for _, agentID := range registry.ListAgentIDs() {
		if agent, ok := registry.GetAgent(agentID); ok && agent != nil && agent.Tools != nil {
			agent.Tools.SetMediaStore(s)
		}
	}
}

// SetMediaStore shares a media store with the agent and its tools.
func (al *AgentLoop) SetMediaStore(s media.MediaStore) {
	al.mu.Lock()
	al.mediaStore = s
	registry := al.registry
	al.mu.Unlock()

	// Propagate store to all registered tools that can emit media (including send_tts).
	bindRegistryMediaStore(registry, s)
}

// SetTranscriber selects the transcriber for incoming voice messages.
func (al *AgentLoop) SetTranscriber(t asr.Transcriber) {
	al.mu.Lock()
	defer al.mu.Unlock()
	al.transcriber = t
}

// Transcriber snapshots the current ASR provider, including configuration reloads.
func (al *AgentLoop) Transcriber() asr.Transcriber {
	t, _ := al.transcriptionRuntime()
	return t
}

func (al *AgentLoop) transcriptionRuntime() (asr.Transcriber, media.MediaStore) {
	al.mu.RLock()
	defer al.mu.RUnlock()
	if al.cfg != nil && al.cfg.Voice.Provider == "local" {
		return nil, al.mediaStore
	}
	return al.transcriber, al.mediaStore
}

// SetReloadFunc registers the configuration reload callback.
func (al *AgentLoop) SetReloadFunc(fn func() error) {
	al.mu.Lock()
	defer al.mu.Unlock()
	al.reloadFunc = fn
}

func (al *AgentLoop) getReloadFunc() func() error {
	al.mu.RLock()
	defer al.mu.RUnlock()
	return al.reloadFunc
}

// RecordLastChannel records the last active channel for this workspace.
func (al *AgentLoop) RecordLastChannel(channel string) error {
	if al.state == nil {
		return nil
	}
	return al.state.SetLastChannel(channel)
}

// GetStartupInfo returns information about loaded tools and skills for logging.
func (al *AgentLoop) GetStartupInfo() map[string]any {
	info := make(map[string]any)

	registry := al.GetRegistry()
	agent := registry.GetDefaultAgent()
	if agent == nil {
		return info
	}

	// Tools info
	toolsList := agent.Tools.List()
	info["tools"] = map[string]any{
		"count": len(toolsList),
		"names": toolsList,
	}

	// Skills info
	info["skills"] = agent.ContextBuilder.GetSkillsInfo()

	// Agents info
	info["agents"] = map[string]any{
		"count": len(registry.ListAgentIDs()),
		"ids":   registry.ListAgentIDs(),
	}

	return info
}

// DictationRuntime takes both fields under the same lock as the reload swap.
func (al *AgentLoop) DictationRuntime() (config.VoiceConfig, asr.Transcriber) {
	al.mu.RLock()
	defer al.mu.RUnlock()
	voice := al.cfg.Voice.Effective()
	if voice.Provider == "local" {
		return voice, nil
	}
	return voice, al.transcriber
}
