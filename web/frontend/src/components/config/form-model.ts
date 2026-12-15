export type JsonRecord = Record<string, unknown>

export interface CoreConfigForm {
  workspace: string
  restrictToWorkspace: boolean
  splitOnMarker: boolean
  toolFeedbackEnabled: boolean
  toolFeedbackMaxArgsLength: string
  toolFeedbackSeparateMessages: boolean
  execEnabled: boolean
  allowRemote: boolean
  enableDenyPatterns: boolean
  customDenyPatternsText: string
  customAllowPatternsText: string
  execTimeoutSeconds: string
  allowCommand: boolean
  cronExecTimeoutMinutes: string
  maxTokens: string
  contextWindow: string
  auxiliaryCompaction: string
  auxiliaryVision: string
  imageGenerateModelName: string
  maxToolIterations: string
  summarizeTokenPercent: string
  turnProfile: TurnProfileForm
  dmScope: string
  heartbeatEnabled: boolean
  heartbeatInterval: string
  devicesEnabled: boolean
  monitorUSB: boolean
  evolutionEnabled: boolean
  evolutionMode: string
  evolutionStateDir: string
  evolutionMinTaskCount: string
  evolutionMinSuccessRatio: string
  evolutionColdPathTrigger: string
  evolutionColdPathTimesText: string
}

export type TurnProfileMode = "default" | "off" | "custom"

export interface TurnProfileForm {
  enabled: boolean
  historyMode: Exclude<TurnProfileMode, "custom">
  systemPromptMode: Exclude<TurnProfileMode, "custom">
  skillsMode: TurnProfileMode
  skillsAllowText: string
  toolsMode: TurnProfileMode
  toolsAllowText: string
}

export interface LauncherForm {
  port: string
  publicAccess: boolean
  allowedCIDRsText: string
  allowLocalhostBypass: boolean
  trustedProxyCIDRsText: string
  dashboardPassword: string
  dashboardPasswordConfirm: string
}

export const DM_SCOPE_OPTIONS = [
  {
    value: "per-channel-peer",
    labelKey: "pages.config.session_scope_per_channel_peer",
    labelDefault: "Per Channel + Peer",
    descKey: "pages.config.session_scope_per_channel_peer_desc",
    descDefault: "Separate context for each user in each channel.",
  },
  {
    value: "per-channel",
    labelKey: "pages.config.session_scope_per_channel",
    labelDefault: "Per Channel",
    descKey: "pages.config.session_scope_per_channel_desc",
    descDefault: "One shared context per channel.",
  },
  {
    value: "per-peer",
    labelKey: "pages.config.session_scope_per_peer",
    labelDefault: "Per Peer",
    descKey: "pages.config.session_scope_per_peer_desc",
    descDefault: "One context per user across channels.",
  },
  {
    value: "global",
    labelKey: "pages.config.session_scope_global",
    labelDefault: "Global",
    descKey: "pages.config.session_scope_global_desc",
    descDefault: "All messages share one global context.",
  },
] as const

export const EMPTY_FORM: CoreConfigForm = {
  workspace: "",
  restrictToWorkspace: true,
  splitOnMarker: false,
  toolFeedbackEnabled: false,
  toolFeedbackMaxArgsLength: "300",
  toolFeedbackSeparateMessages: false,
  execEnabled: true,
  allowRemote: true,
  enableDenyPatterns: true,
  customDenyPatternsText: "",
  customAllowPatternsText: "",
  execTimeoutSeconds: "0",
  allowCommand: true,
  cronExecTimeoutMinutes: "5",
  maxTokens: "32768",
  contextWindow: "",
  auxiliaryCompaction: "",
  auxiliaryVision: "",
  imageGenerateModelName: "",
  maxToolIterations: "50",
  summarizeTokenPercent: "75",
  turnProfile: {
    enabled: false,
    historyMode: "default",
    systemPromptMode: "default",
    skillsMode: "default",
    skillsAllowText: "",
    toolsMode: "default",
    toolsAllowText: "",
  },
  dmScope: "per-channel-peer",
  heartbeatEnabled: true,
  heartbeatInterval: "30",
  devicesEnabled: false,
  monitorUSB: true,
  evolutionEnabled: false,
  evolutionMode: "observe",
  evolutionStateDir: "",
  evolutionMinTaskCount: "2",
  evolutionMinSuccessRatio: "0.7",
  evolutionColdPathTrigger: "after_turn",
  evolutionColdPathTimesText: "",
}

export const EMPTY_LAUNCHER_FORM: LauncherForm = {
  port: "18800",
  publicAccess: false,
  allowedCIDRsText: "",
  allowLocalhostBypass: true,
  trustedProxyCIDRsText: "",
  dashboardPassword: "",
  dashboardPasswordConfirm: "",
}

function asRecord(value: unknown): JsonRecord {
  if (value && typeof value === "object" && !Array.isArray(value)) {
    return value as JsonRecord
  }
  return {}
}

function asString(value: unknown): string {
  return typeof value === "string" ? value : ""
}

function asBool(value: unknown): boolean {
  return value === true
}

function asNumberString(value: unknown, fallback: string): string {
  if (typeof value === "number" && Number.isFinite(value)) {
    return String(value)
  }
  if (typeof value === "string" && value.trim() !== "") {
    return value
  }
  return fallback
}

function toTurnProfileMode(value: unknown): TurnProfileMode {
  if (value === "off" || value === "custom") {
    return value
  }
  return "default"
}

function toBasicTurnProfileMode(
  value: unknown,
): Exclude<TurnProfileMode, "custom"> {
  return value === "off" ? "off" : "default"
}

function allowListText(value: unknown): string {
  if (!Array.isArray(value)) {
    return ""
  }
  return value
    .filter((item): item is string => typeof item === "string")
    .join("\n")
}

function mapTurnProfile(value: unknown): TurnProfileForm {
  const profile = asRecord(value)
  const history = asRecord(profile.history)
  const systemPrompt = asRecord(profile.system_prompt)
  const skills = asRecord(profile.skills)
  const tools = asRecord(profile.tools)

  return {
    enabled: asBool(profile.enabled),
    historyMode: toBasicTurnProfileMode(history.mode),
    systemPromptMode: toBasicTurnProfileMode(systemPrompt.mode),
    skillsMode: toTurnProfileMode(skills.mode),
    skillsAllowText: allowListText(skills.allow),
    toolsMode: toTurnProfileMode(tools.mode),
    toolsAllowText: allowListText(tools.allow),
  }
}

export function buildFormFromConfig(config: unknown): CoreConfigForm {
  const root = asRecord(config)
  const agents = asRecord(root.agents)
  const defaults = asRecord(agents.defaults)
  const session = asRecord(root.session)
  const heartbeat = asRecord(root.heartbeat)
  const devices = asRecord(root.devices)
  const evolution = asRecord(root.evolution)
  const tools = asRecord(root.tools)
  const cron = asRecord(tools.cron)
  const exec = asRecord(tools.exec)
  const imageGenerate = asRecord(tools.image_generate)
  const toolFeedback = asRecord(defaults.tool_feedback)
  const auxiliary = asRecord(defaults.auxiliary)

  return {
    workspace: asString(defaults.workspace) || EMPTY_FORM.workspace,
    restrictToWorkspace:
      defaults.restrict_to_workspace === undefined
        ? EMPTY_FORM.restrictToWorkspace
        : asBool(defaults.restrict_to_workspace),
    splitOnMarker:
      defaults.split_on_marker === undefined
        ? EMPTY_FORM.splitOnMarker
        : asBool(defaults.split_on_marker),
    toolFeedbackEnabled:
      toolFeedback.enabled === undefined
        ? EMPTY_FORM.toolFeedbackEnabled
        : asBool(toolFeedback.enabled),
    toolFeedbackMaxArgsLength: asNumberString(
      toolFeedback.max_args_length,
      EMPTY_FORM.toolFeedbackMaxArgsLength,
    ),
    toolFeedbackSeparateMessages:
      toolFeedback.separate_messages === undefined
        ? EMPTY_FORM.toolFeedbackSeparateMessages
        : asBool(toolFeedback.separate_messages),
    execEnabled:
      exec.enabled === undefined
        ? EMPTY_FORM.execEnabled
        : asBool(exec.enabled),
    allowRemote:
      exec.allow_remote === undefined
        ? EMPTY_FORM.allowRemote
        : asBool(exec.allow_remote),
    enableDenyPatterns:
      exec.enable_deny_patterns === undefined
        ? EMPTY_FORM.enableDenyPatterns
        : asBool(exec.enable_deny_patterns),
    customDenyPatternsText: Array.isArray(exec.custom_deny_patterns)
      ? exec.custom_deny_patterns
          .filter((value): value is string => typeof value === "string")
          .join("\n")
      : EMPTY_FORM.customDenyPatternsText,
    customAllowPatternsText: Array.isArray(exec.custom_allow_patterns)
      ? exec.custom_allow_patterns
          .filter((value): value is string => typeof value === "string")
          .join("\n")
      : EMPTY_FORM.customAllowPatternsText,
    execTimeoutSeconds: asNumberString(
      exec.timeout_seconds,
      EMPTY_FORM.execTimeoutSeconds,
    ),
    allowCommand:
      cron.allow_command === undefined
        ? EMPTY_FORM.allowCommand
        : asBool(cron.allow_command),
    cronExecTimeoutMinutes: asNumberString(
      cron.exec_timeout_minutes,
      EMPTY_FORM.cronExecTimeoutMinutes,
    ),
    maxTokens: asNumberString(defaults.max_tokens, EMPTY_FORM.maxTokens),
    contextWindow:
      defaults.context_window === 0 || defaults.context_window === "0"
        ? EMPTY_FORM.contextWindow
        : asNumberString(defaults.context_window, EMPTY_FORM.contextWindow),
    auxiliaryCompaction: asString(auxiliary.compaction),
    auxiliaryVision: asString(auxiliary.vision),
    imageGenerateModelName: asString(imageGenerate.model_name),
    maxToolIterations: asNumberString(
      defaults.max_tool_iterations,
      EMPTY_FORM.maxToolIterations,
    ),
    summarizeTokenPercent: asNumberString(
      defaults.summarize_token_percent,
      EMPTY_FORM.summarizeTokenPercent,
    ),
    turnProfile: mapTurnProfile(defaults.turn_profile),
    dmScope: asString(session.dm_scope) || EMPTY_FORM.dmScope,
    heartbeatEnabled:
      heartbeat.enabled === undefined
        ? EMPTY_FORM.heartbeatEnabled
        : asBool(heartbeat.enabled),
    heartbeatInterval: asNumberString(
      heartbeat.interval,
      EMPTY_FORM.heartbeatInterval,
    ),
    devicesEnabled:
      devices.enabled === undefined
        ? EMPTY_FORM.devicesEnabled
        : asBool(devices.enabled),
    monitorUSB:
      devices.monitor_usb === undefined
        ? EMPTY_FORM.monitorUSB
        : asBool(devices.monitor_usb),
    evolutionEnabled:
      evolution.enabled === undefined
        ? EMPTY_FORM.evolutionEnabled
        : asBool(evolution.enabled),
    evolutionMode: asString(evolution.mode) || EMPTY_FORM.evolutionMode,
    evolutionStateDir:
      asString(evolution.state_dir) || EMPTY_FORM.evolutionStateDir,
    evolutionMinTaskCount: asNumberString(
      evolution.min_task_count,
      EMPTY_FORM.evolutionMinTaskCount,
    ),
    evolutionMinSuccessRatio: asNumberString(
      evolution.min_success_ratio,
      EMPTY_FORM.evolutionMinSuccessRatio,
    ),
    evolutionColdPathTrigger:
      asString(evolution.cold_path_trigger) ||
      EMPTY_FORM.evolutionColdPathTrigger,
    evolutionColdPathTimesText: Array.isArray(evolution.cold_path_times)
      ? evolution.cold_path_times
          .filter((value): value is string => typeof value === "string")
          .join("\n")
      : EMPTY_FORM.evolutionColdPathTimesText,
  }
}

export function parseIntField(
  rawValue: string,
  label: string,
  options: { min?: number; max?: number } = {},
): number {
  const value = Number(rawValue)
  if (!Number.isInteger(value)) {
    throw new Error(`${label} must be an integer.`)
  }
  if (options.min !== undefined && value < options.min) {
    throw new Error(`${label} must be >= ${options.min}.`)
  }
  if (options.max !== undefined && value > options.max) {
    throw new Error(`${label} must be <= ${options.max}.`)
  }
  return value
}

export function parseFloatField(
  rawValue: string,
  label: string,
  options: { min?: number; max?: number } = {},
): number {
  const value = Number(rawValue)
  if (!Number.isFinite(value)) {
    throw new Error(`${label} must be a number.`)
  }
  if (options.min !== undefined && value < options.min) {
    throw new Error(`${label} must be >= ${options.min}.`)
  }
  if (options.max !== undefined && value > options.max) {
    throw new Error(`${label} must be <= ${options.max}.`)
  }
  return value
}

export function parseCIDRText(raw: string): string[] {
  if (!raw.trim()) {
    return []
  }
  return raw
    .split(/[\n,]/)
    .map((v) => v.trim())
    .filter((v) => v.length > 0)
}

export function parseMultilineList(raw: string): string[] {
  if (!raw.trim()) {
    return []
  }
  return raw
    .split("\n")
    .map((value) => value.trim())
    .filter((value) => value.length > 0)
}

export function parseJSONObjectField(
  rawValue: string,
  label: string,
): Record<string, string> {
  const trimmed = rawValue.trim()
  if (trimmed === "") {
    return {}
  }

  let parsed: unknown
  try {
    parsed = JSON.parse(trimmed)
  } catch {
    throw new Error(`${label} must be valid JSON.`)
  }

  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new Error(`${label} must be a JSON object.`)
  }

  const entries = Object.entries(parsed as Record<string, unknown>)
  const result: Record<string, string> = {}
  for (const [key, value] of entries) {
    if (typeof value !== "string") {
      throw new Error(`${label}.${key} must be a string.`)
    }
    result[key] = value
  }
  return result
}

export function buildTurnProfilePatch(
  profile: TurnProfileForm,
): Record<string, unknown> {
  const result: Record<string, unknown> = {
    enabled: profile.enabled,
    history: { mode: profile.historyMode },
    system_prompt: { mode: profile.systemPromptMode },
    skills: { mode: profile.skillsMode },
    tools: { mode: profile.toolsMode },
  }

  if (profile.skillsMode === "custom") {
    result.skills = {
      mode: "custom",
      allow: parseMultilineList(profile.skillsAllowText),
    }
  }
  if (profile.toolsMode === "custom") {
    result.tools = {
      mode: "custom",
      allow: parseMultilineList(profile.toolsAllowText),
    }
  }

  return result
}

export function buildConfigPatch(
  form: CoreConfigForm,
): Record<string, unknown> {
  const workspace = form.workspace.trim()
  const dmScope = form.dmScope.trim()

  if (!workspace) {
    throw new Error("Workspace path is required.")
  }
  if (!dmScope) {
    throw new Error("Session scope is required.")
  }

  const maxTokens = parseIntField(form.maxTokens, "Max tokens", {
    min: 1,
  })
  const contextWindow = form.contextWindow.trim()
    ? parseIntField(form.contextWindow, "Context window", { min: 1 })
    : null
  const maxToolIterations = parseIntField(
    form.maxToolIterations,
    "Max tool iterations",
    { min: 1 },
  )
  const toolFeedbackMaxArgsLength = parseIntField(
    form.toolFeedbackMaxArgsLength,
    "Tool feedback max args length",
    { min: 0 },
  )
  const summarizeTokenPercent = parseIntField(
    form.summarizeTokenPercent,
    "Summarize token percent",
    { min: 1, max: 100 },
  )
  const turnProfile = buildTurnProfilePatch(form.turnProfile)
  const heartbeatInterval = parseIntField(
    form.heartbeatInterval,
    "Heartbeat interval",
    { min: 1 },
  )
  const cronExecTimeoutMinutes = parseIntField(
    form.cronExecTimeoutMinutes,
    "Cron exec timeout",
    { min: 0 },
  )
  const evolutionMinTaskCount = parseIntField(
    form.evolutionMinTaskCount,
    "Evolution minimum task count",
    { min: 1 },
  )
  const evolutionMinSuccessRatio = parseFloatField(
    form.evolutionMinSuccessRatio,
    "Evolution minimum success ratio",
    { min: 0.01, max: 1 },
  )
  const execConfigPatch: Record<string, unknown> = {
    enabled: form.execEnabled,
  }

  if (form.execEnabled) {
    execConfigPatch.allow_remote = form.allowRemote
    execConfigPatch.enable_deny_patterns = form.enableDenyPatterns
    execConfigPatch.custom_allow_patterns = parseMultilineList(
      form.customAllowPatternsText,
    )
    execConfigPatch.custom_deny_patterns = parseMultilineList(
      form.customDenyPatternsText,
    )
    execConfigPatch.timeout_seconds = parseIntField(
      form.execTimeoutSeconds,
      "Exec timeout",
      { min: 0 },
    )
  }

  return {
    agents: {
      defaults: {
        workspace,
        restrict_to_workspace: form.restrictToWorkspace,
        split_on_marker: form.splitOnMarker,
        tool_feedback: {
          enabled: form.toolFeedbackEnabled,
          max_args_length: toolFeedbackMaxArgsLength,
          separate_messages: form.toolFeedbackSeparateMessages,
        },
        max_tokens: maxTokens,
        context_window: contextWindow,
        auxiliary: {
          compaction: form.auxiliaryCompaction.trim(),
          vision: form.auxiliaryVision.trim(),
        },
        max_tool_iterations: maxToolIterations,
        summarize_token_percent: summarizeTokenPercent,
        turn_profile: turnProfile,
      },
    },
    session: {
      dm_scope: dmScope,
    },
    evolution: {
      enabled: form.evolutionEnabled,
      mode: form.evolutionMode,
      state_dir:
        form.evolutionStateDir.trim() === ""
          ? null
          : form.evolutionStateDir.trim(),
      min_task_count: evolutionMinTaskCount,
      min_success_ratio: evolutionMinSuccessRatio,
      cold_path_trigger: form.evolutionColdPathTrigger,
      cold_path_times: parseMultilineList(form.evolutionColdPathTimesText),
    },
    tools: {
      cron: {
        allow_command: form.allowCommand,
        exec_timeout_minutes: cronExecTimeoutMinutes,
      },
      exec: execConfigPatch,
      image_generate: {
        model_name: form.imageGenerateModelName.trim(),
      },
    },
    heartbeat: {
      enabled: form.heartbeatEnabled,
      interval: heartbeatInterval,
    },
    devices: {
      enabled: form.devicesEnabled,
      monitor_usb: form.monitorUSB,
    },
  }
}

export function buildLauncherConfigPatch(launcherForm: LauncherForm) {
  const port = parseIntField(launcherForm.port, "Service port", {
    min: 1,
    max: 65535,
  })
  const allowedCIDRs = parseCIDRText(launcherForm.allowedCIDRsText)
  const trustedProxyCIDRs = parseCIDRText(launcherForm.trustedProxyCIDRsText)

  return {
    port,
    public: launcherForm.publicAccess,
    allowed_cidrs: allowedCIDRs,
    allow_localhost_bypass: launcherForm.allowLocalhostBypass,
    trusted_proxy_cidrs: trustedProxyCIDRs,
  }
}
