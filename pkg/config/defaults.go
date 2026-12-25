// PicoClaw - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 PicoClaw contributors

package config

import (
	"encoding/json"
	"path/filepath"

	"github.com/sipeed/picoclaw/pkg"
	modeltypes "github.com/sipeed/picoclaw/pkg/modelregistry/types"
)

const DefaultModelMaxTokens = modeltypes.DefaultModelMaxTokens

// DefaultConfig returns the default configuration for PicoClaw.
func DefaultConfig() *Config {
	workspacePath := filepath.Join(GetHome(), pkg.WorkspaceName)

	return &Config{
		Version: CurrentVersion,
		// Isolation is opt-in so existing installations keep their current behavior
		// until the user explicitly enables subprocess sandboxing.
		Isolation: IsolationConfig{},
		Agents: AgentsConfig{
			Defaults: AgentDefaults{
				Workspace:                 workspacePath,
				RestrictToWorkspace:       true,
				MaxTokens:                 DefaultModelMaxTokens,
				MaxToolIterations:         50,
				MaxToolBudgetWarningRatio: DefaultMaxToolBudgetWarningRatio,
				RunBudgetWarningThreshold: DefaultRunBudgetWarningThreshold,
				SummarizeMessageThreshold: 20,
				SummarizeTokenPercent:     75,
				SteeringMode:              "one-at-a-time",
				MaxParallelTurns:          5,
				MaxParallelToolCalls:      4,
				MaxBootstrapChars:         DefaultMaxBootstrapChars,
				MaxBootstrapTotalChars:    DefaultMaxBootstrapTotalChars,
				ToolFeedback: ToolFeedbackConfig{
					MaxArgsLength: 300,
				},
				LoopDetection: LoopDetectionConfig{
					Enabled:                  true,
					RepeatThreshold:          DefaultLoopDetectionRepeatThreshold,
					CriticalThreshold:        DefaultLoopDetectionCriticalThreshold,
					WindowSize:               DefaultLoopDetectionWindowSize,
					FailureRepeatThreshold:   DefaultLoopDetectionFailureRepeatThreshold,
					FailureCriticalThreshold: DefaultLoopDetectionFailureCriticalThreshold,
					MaxWebSearches:           DefaultLoopDetectionMaxWebSearches,
					MaxSubagents:             DefaultLoopDetectionMaxSubagents,
				},
				Memory: MemoryConfig{
					Enabled:               true,
					MemoryCharLimit:       DefaultMemoryCharLimit,
					UserCharLimit:         DefaultUserCharLimit,
					DailyNotesEnabled:     true,
					RecentDailyNotesCount: DefaultRecentDailyNotesCount,
					DailyNotesCharLimit:   DefaultDailyNotesCharLimit,
				},
				MaxLLMRetries:           2,
				LLMRetryBackoffSecs:     2,
				LLMRetryOnEmptyContent:  true,
				LLMRetryOnFinishReasons: []string{"length"},
			},
		},
		Session: SessionConfig{
			Dimensions: []string{"chat"},
			// Pruning is opt-in and left at its zero value (disabled, every
			// threshold 0) so no data is ever deleted unexpectedly and an
			// untouched config round-trips without a "prune" block. See the
			// recommended values in the SessionPruneConfig documentation.
			// Vacuum and the check interval fall back to their documented
			// defaults through VacuumEnabled and EffectiveCheckIntervalMinutes.
		},
		Evolution: EvolutionConfig{
			Mode:                 "observe",
			MinTaskCount:         2,
			MinSuccessRatio:      0.7,
			ColdPathTrigger:      "after_turn",
			ReviewEveryTurns:     10,
			ReviewEveryToolCalls: 10,
			MinIdleMinutes:       15,
			IntervalHours:        24,
			MaxInputChars:        64_000,
			MaxCallsPerRun:       64,
			SkipWhenBusy:         true,
		},
		Channels: defaultChannels(),
		Hooks: HooksConfig{
			Enabled: true,
			Defaults: HookDefaultsConfig{
				ObserverTimeoutMS:    500,
				InterceptorTimeoutMS: 5000,
				ApprovalTimeoutMS:    60000,
			},
		},
		ModelRegistry: NewModelRegistry(),
		Gateway: GatewayConfig{
			ControlPlane:  ControlPlaneConfig{Enabled: true, AuthRequired: true},
			Host:          "localhost",
			Port:          18790,
			HotReload:     false,
			LogLevel:      DefaultGatewayLogLevel,
			LogMaxSizeMB:  DefaultGatewayLogMaxSizeMB,
			LogMaxBackups: DefaultGatewayLogMaxBackups,
		},
		Events: EventsConfig{
			Logging: defaultEventLoggingConfig(),
		},
		Tools: ToolsConfig{
			FilterSensitiveData: true,
			FilterMinLength:     8,
			ArtifactMaxFiles:    DefaultArtifactMaxFiles,
			ArtifactMaxAgeHours: DefaultArtifactMaxAgeHours,
			MediaCleanup: MediaCleanupConfig{
				ToolConfig: ToolConfig{
					Enabled: true,
				},
				MaxAge:   30,
				Interval: 5,
			},
			Web: WebToolsConfig{
				ToolConfig: ToolConfig{
					Enabled: true,
				},
				Provider:         "auto",
				MultiConcurrency: 3,
				PreferNative:     true,
				FetchLimitBytes:  10 * 1024 * 1024, // 10MB by default
				Format:           "plaintext",
				Brave: BraveConfig{
					MaxResults: 5,
				},
				Tavily: TavilyConfig{
					MaxResults: 5,
				},
				Kagi: KagiConfig{
					BaseURL:    "https://kagi.com/api/v1/search",
					MaxResults: 5,
				},
				Keenable: KeenableConfig{
					BaseURL:    "https://api.keenable.ai",
					MaxResults: 5,
				},
				Sogou: SogouConfig{
					Enabled:    true,
					MaxResults: 5,
				},
				DuckDuckGo: DuckDuckGoConfig{
					MaxResults: 5,
				},
				Gemini: GeminiSearchConfig{
					Model:      "gemini-2.5-flash",
					MaxResults: 5,
				},
				Perplexity: PerplexityConfig{
					MaxResults: 5,
				},
				SearXNG: SearXNGConfig{
					MaxResults: 5,
				},
				GLMSearch: GLMSearchConfig{
					BaseURL:      "https://open.bigmodel.cn/api/paas/v4/web_search",
					SearchEngine: "search_std",
					MaxResults:   5,
				},
				BaiduSearch: BaiduSearchConfig{
					BaseURL:    "https://qianfan.baidubce.com/v2/ai_search/web_search",
					MaxResults: 10,
				},
			},
			Cron: CronToolsConfig{
				ToolConfig: ToolConfig{
					Enabled: true,
				},
				ExecTimeoutMinutes: 5,
				AllowCommand:       true,
			},
			Exec: ExecConfig{
				ToolConfig: ToolConfig{
					Enabled: true,
				},
				EnableDenyPatterns:     true,
				RiskThreshold:          "medium",
				UnknownCommandPolicy:   ExecUnknownCommandAsk,
				TimeoutSeconds:         DefaultExecTimeoutSeconds,
				MaxOutputChars:         DefaultExecMaxOutputChars,
				ApprovalTimeoutSeconds: DefaultExecApprovalTimeoutSeconds,
			},
			Skills: SkillsToolsConfig{
				ToolConfig: ToolConfig{
					Enabled: true,
				},
				Registries: SkillsRegistriesConfig{
					&SkillRegistryConfig{
						Name:    "clawhub",
						Enabled: true,
						BaseURL: "https://clawhub.ai",
						Param:   map[string]any{},
					},
					&SkillRegistryConfig{
						Name:    "github",
						Enabled: true,
						BaseURL: "https://github.com",
						Param:   map[string]any{},
					},
				},
				MaxConcurrentSearches: 2,
			},
			SendFile: ToolConfig{
				Enabled: true,
			},
			SendTTS: ToolConfig{},
			MCP: MCPConfig{
				ToolConfig: ToolConfig{},
				Discovery: ToolDiscoveryConfig{
					TTL:              5,
					MaxSearchResults: 5,
				},
				MaxInlineTextChars: DefaultMCPMaxInlineTextChars,
				Servers:            map[string]MCPServerConfig{},
			},
			AppendFile: ToolConfig{
				Enabled: true,
			},
			EditFile: ToolConfig{
				Enabled: true,
			},
			FindSkills: ToolConfig{
				Enabled: true,
			},
			I2C: ToolConfig{},
			InstallSkill: ToolConfig{
				Enabled: true,
			},
			ListDir: ToolConfig{
				Enabled: true,
			},
			LoadImage: ToolConfig{
				Enabled: true,
			},
			LoadVideo: LoadVideoToolConfig{
				ToolConfig:     ToolConfig{}, // needs a video-capable model
				TimeoutSeconds: DefaultLoadVideoTimeoutSeconds,
				Temperature: func() *float64 {
					v := DefaultLoadVideoTemperature
					return &v
				}(),
			},
			Message: MessageToolsConfig{
				ToolConfig: ToolConfig{
					Enabled: true,
				},
			},
			Reaction: ToolConfig{},
			RenderA2UI: ToolConfig{
				Enabled: true,
			},
			ReadA2UICatalog: ToolConfig{
				Enabled: true,
			},
			ReadFile: ReadFileToolConfig{
				Enabled:         true,
				Mode:            ReadFileModeAuto,
				MaxReadFileSize: 64 * 1024, // 64KB
				MaxLines:        DefaultReadFileMaxLines,
				MaxLineLength:   DefaultReadFileMaxLineLength,
			},
			Serial:      ToolConfig{},
			SearchFiles: ToolConfig{Enabled: true},
			Spawn: ToolConfig{
				Enabled: true,
			},
			Todo:        ToolConfig{},
			SpawnStatus: ToolConfig{},
			SPI:         ToolConfig{},
			Subagent: ToolConfig{
				Enabled: true,
			},
			WebFetch: ToolConfig{
				Enabled: true,
			},
			WriteFile: ToolConfig{
				Enabled: true,
			},
		},
		Heartbeat: HeartbeatConfig{
			Enabled:  true,
			Interval: 30,
		},
		Devices: DevicesConfig{
			MonitorUSB: true,
		},
		Voice: VoiceConfig{}.Effective(),
		BuildInfo: BuildInfo{
			Version:   Version,
			GitCommit: GitCommit,
			BuildTime: BuildTime,
			GoVersion: GoVersion,
		},
	}
}

func defaultChannels() ChannelsConfig {
	defs := map[string]any{
		"whatsapp": map[string]any{
			"settings": map[string]any{
				"bridge_url": "ws://localhost:3001",
			},
		},
		"telegram": map[string]any{
			"typing":      map[string]any{"enabled": true},
			"placeholder": map[string]any{"enabled": true, "text": []string{"Thinking... 💭"}},
			"settings": map[string]any{
				"use_markdown_v2":      false,
				"media_group_delay_ms": 500,
			},
		},
		"feishu":  map[string]any{},
		"discord": map[string]any{},
		"maixcam": map[string]any{
			"settings": map[string]any{"host": "0.0.0.0", "port": 18790},
		},
		"qq": map[string]any{
			"settings": map[string]any{"max_message_length": 2000},
		},
		"dingtalk": map[string]any{},
		"slack":    map[string]any{},
		"matrix": map[string]any{
			"group_trigger": map[string]any{"mention_only": true},
			"placeholder":   map[string]any{"enabled": true, "text": []string{"Thinking... 💭"}},
			"settings": map[string]any{
				"homeserver":     "https://matrix.org",
				"join_on_invite": true,
			},
		},
		"deltachat": map[string]any{
			"group_trigger": map[string]any{"mention_only": true},
			"settings": map[string]any{
				"email":            "@nine.testrun.org",
				"display_name":     "PicoClaw Bot",
				"avatar_image":     "",
				"data_dir":         "",
				"rpc_server_path":  "",
				"join_invite_link": "",
				"show_invite_link": true,
				"allow_crosspost":  false,
			},
		},
		"line": map[string]any{
			"group_trigger": map[string]any{"mention_only": true},
			"settings": map[string]any{
				"webhook_host": "0.0.0.0",
				"webhook_port": 18791,
				"webhook_path": "/webhook/line",
			},
		},
		"onebot": map[string]any{
			"settings": map[string]any{
				"ws_url":             "ws://127.0.0.1:3001",
				"reconnect_interval": 5,
			},
		},
		"wecom": map[string]any{
			"settings": map[string]any{
				"websocket_url":         "wss://openws.work.weixin.qq.com",
				"send_thinking_message": true,
			},
		},
		"weixin": map[string]any{
			"settings": map[string]any{
				"base_url":     "https://ilinkai.weixin.qq.com/",
				"cdn_base_url": "https://novac2c.cdn.weixin.qq.com/c2c",
			},
		},
		"pico": map[string]any{
			"settings": map[string]any{
				"ping_interval":   15,
				"read_timeout":    25,
				"max_connections": 64,
				"streaming":       map[string]any{"enabled": true},
			},
		},
		"a2a": map[string]any{
			"settings": map[string]any{
				"host":                  "127.0.0.1",
				"port":                  9900,
				"name":                  "PicoClaw",
				"description":           "",
				"max_body_bytes":        1 << 20,
				"rate_limit_per_minute": 60,
				"max_tasks":             256,
				"max_concurrent":        4,
				"task_timeout_seconds":  300,
				"push_allow_private":    false,
				"streaming":             map[string]any{"enabled": false},
			},
		},
		"irc": map[string]any{
			"settings": map[string]any{
				"server":   "",
				"tls":      true,
				"nick":     "picoclaw",
				"channels": []string{},
			},
		},
	}

	channels := make(ChannelsConfig, len(defs))
	for name, def := range defs {
		data, err := json.Marshal(def)
		if err != nil {
			continue
		}
		bc := &Channel{}
		if err := json.Unmarshal(data, bc); err != nil {
			continue
		}
		bc.SetName(name)
		if bc.Type == "" {
			bc.Type = name
		}
		channels[name] = bc
	}
	return channels
}
