// Wire types follow pkg/controlapi/protocol. The event name discriminates the payload.
export const protocolVersion = "2.0"
type ApprovalMode = "none" | "text" | "interactive"
type TurnStatus = "running" | "completed" | "failed" | "stopped"
type EventTime = number | string

interface UsageTotals {
  requests: number
  turns: number
  input_tokens: number
  output_tokens: number
  total_tokens: number
  cache_read_tokens?: number
  cache_creation_tokens?: number
  cost_usd?: number
}

interface UsageMeta extends UsageTotals {
  model?: string
  context_tokens?: number
  duration_ms?: number
  elapsed_ms?: number
  tool_duration_ms?: number
  tool_calls?: number
  average_ttft_ms?: number
}

interface SteeringInjected {
  turn_id?: string
  initial_count?: number
  count: number
  total_content_len: number
  message_ids?: string[]
}

interface GenUISnapshotContent {
  epoch?: string
  sequence: number
  pendingActions?: string[]
  items: unknown[]
}

interface GenUIDeltaContent {
  epoch: string
  sequence: number
  ops: unknown[]
  previewId?: string
  fallback?: string
}

interface ApprovalActivityContent {
  toolCallId?: string
  token: string
  command?: string
  reason?: string
  expiresAt?: EventTime
  status: string
  text?: string
  notice?: string
}

export interface ToolOutputActivityContent {
  toolCallId: string
  batchId: string
  content: string
  state: string
}

interface ToolFeedbackActivityContent {
  text: string
  state: string
}

export interface Attachment {
  type: string
  filename: string
  url: string
  content_type?: string
}

interface MediaEventValue {
  messageId: string
  role?: string
  content?: string
  attachments: Attachment[]
  modelName?: string
  final?: boolean
  title?: string
  filePath?: string
}

interface FailoverFailure {
  provider: string
  model: string
  display_name: string
  reason: string
  status: number
  message: string
  skipped: boolean
  duration_ms: number
}

interface FailoverInfo {
  failures: FailoverFailure[]
  fallback_provider: string
  fallback_model: string
  fallback_display_name: string
  exhausted: boolean
}

interface ModelFailoverEventValue {
  messageId: string
  summary: string
  failover: FailoverInfo
}

interface SessionCompactionEventValue {
  id?: string
  phase: string
}

interface MessageRetractEventValue {
  messageId: string
  reason?: string
}

interface ToolActivityCap {
  calls?: boolean
  results?: boolean
  live_output?: boolean
  feedback?: boolean
}

interface GenUIClientCap {
  card?: boolean
  canvas?: ("html" | "svg" | "mermaid")[]
}

interface MultimodalClientCap {
  image?: boolean
  audio?: boolean
  video?: boolean
  file?: boolean
}

interface ClientCapabilities {
  streaming?: boolean
  reasoning?: boolean
  tool_activity?: ToolActivityCap
  approvals?: ApprovalMode
  genui?: GenUIClientCap
  multimodal?: MultimodalClientCap
  ephemeral_ui?: string[]
  steering?: boolean
  attachments?: boolean
}

interface ClientHelloPayload {
  protocol_version: string
  capabilities: ClientCapabilities
}

interface InputSendPayload {
  client_msg_id?: string
  content?: string
  attachments?: Attachment[]
  stream?: boolean
}

interface InteractionSubmitPayload {
  client_msg_id: string
  kind: "genui"
  event: {
    instanceId: string
    id: string
    kind: "card" | "canvas"
    revision: number
    name: string
    payload?: Record<string, unknown>
    userMessage?: string
  }
  stream?: boolean
}

interface AgentIdentityCap {
  name?: string
  version?: string
}

interface AgentTransportCap {
  websocket: boolean
  resumable: boolean
  steering: boolean
  idempotent_send: boolean
}

interface AgentToolsCap {
  supported: boolean
  live_output?: boolean
  feedback?: boolean
}

interface AgentStateCap {
  persistent_sessions: boolean
  history_pagination: boolean
  fork: boolean
}

interface AgentReasoningCap {
  supported: boolean
  streaming: boolean
}

interface AgentMultimodalCap {
  input?: string[]
  output?: string[]
}

interface AgentMultiAgentCap {
  subagents: boolean
}

interface AgentHITLCap {
  approvals: boolean
  interrupts: boolean
  exact_turn_stop: boolean
}

interface AgentGenUICap {
  card?: boolean
  canvas?: ("html" | "svg" | "mermaid")[]
}

interface AgentCapabilities {
  protocol_version: string
  identity?: AgentIdentityCap
  transport?: AgentTransportCap
  tools?: AgentToolsCap
  state?: AgentStateCap
  reasoning?: AgentReasoningCap
  multimodal?: AgentMultimodalCap
  multi_agent?: AgentMultiAgentCap
  human_in_the_loop?: AgentHITLCap
  genui?: AgentGenUICap
}

interface ServerHelloPayload {
  protocol_version: string
  agent_capabilities: AgentCapabilities
  negotiated_capabilities: ClientCapabilities
}

interface InputAckPayload {
  client_msg_id: string
  user_record_id?: string
  deduplicated?: boolean
  control?: string
}

interface InputRejectedPayload {
  request_id?: string
  code: string
  message?: string
  retryable?: boolean
}

interface InputCancelledPayload {
  cancelled_input_ids: string[]
}

interface InteractionDonePayload {
  request_id: string
}

interface SessionClearedPayload {
  request_id?: string
}

interface SessionActivityPayload {
  event: string
  final?: boolean
  started_at?: EventTime
}

interface RunStartedPayload {
  threadId: string
  runId: string
  startedAt?: EventTime
  resumed?: boolean
}

interface RunFinishedPayload {
  threadId: string
  runId: string
  status: TurnStatus
  elapsedMs?: number
  cancelledInputIds?: string[]
  usage?: UsageMeta
}

interface RunErrorPayload {
  threadId?: string
  runId?: string
  code?: string
  message: string
  elapsedMs?: number
  usage?: UsageMeta
}

interface StepPayload {
  stepName: string
  iteration?: number
  modelName?: string
}

interface TextMessageStartPayload {
  messageId: string
  role: string
  modelName?: string
  placeholder?: boolean
  tag?: string
  queued?: boolean
  steered?: boolean
}

interface TextMessageContentPayload {
  messageId: string
  delta: string
  snapshot?: boolean
}

interface ChatContextUsage {
  used_tokens: number
  total_tokens: number
  history_tokens?: number
  compress_at_tokens?: number
  summarize_at_tokens?: number
  used_percent: number
}

interface Source {
  url: string
  title: string
  snippet: string
}

interface TextMessageEndPayload {
  messageId: string
  final?: boolean
  modelName?: string
  usage?: UsageMeta
  contextUsage?: ChatContextUsage
  sources?: Source[]
  tag?: string
}

interface ReasoningLifecyclePayload {
  messageId: string
}

interface ReasoningMessageStartPayload {
  messageId: string
  role: string
  modelName?: string
}

interface ReasoningMessageContentPayload {
  messageId: string
  delta: string
  snapshot?: boolean
}

interface ReasoningMessageEndPayload {
  messageId: string
  state?: string
}

interface ToolCallStartPayload {
  toolCallId: string
  toolCallName: string
  parentMessageId?: string
  batchId?: string
  position?: number
  explanation?: string
}

interface ToolCallArgsPayload {
  toolCallId: string
  batchId?: string
  position?: number
  delta: string
}

interface ToolCallEndPayload {
  toolCallId: string
  batchId?: string
  position?: number
}

export interface ToolCallResultPayload {
  messageId: string
  toolCallId: string
  batchId?: string
  content: string
  state?: string
  filePath?: string
}

type Activity = { messageId?: string } & (
  | { activityType: "approval"; content: ApprovalActivityContent }
  | { activityType: "tool_feedback"; content: ToolFeedbackActivityContent }
  | { activityType: "tool_output"; content: ToolOutputActivityContent }
  | {
      activityType: "genui-snapshot"
      content: GenUISnapshotContent
    }
  | { activityType: "genui-delta"; content: GenUIDeltaContent }
  | {
      activityType: "genui-preview"
      content: {
        previewId: string
        kind: "card" | "canvas"
        state: "streaming" | "clear"
        title?: string
        revision: number
        card?: unknown
        canvasChunk?: string
        canvasKind?: string
      }
    }
)

type Custom =
  | { name: "picoclaw.media"; value: MediaEventValue }
  | { name: "picoclaw.context_usage"; value: ChatContextUsage }
  | { name: "picoclaw.model_failover"; value: ModelFailoverEventValue }
  | { name: "picoclaw.session_compaction"; value: SessionCompactionEventValue }
  | { name: "picoclaw.steering_injected"; value: SteeringInjected }
  | { name: "picoclaw.message.retract"; value: MessageRetractEventValue }

interface Payloads {
  "client.hello": ClientHelloPayload
  "input.send": InputSendPayload
  "interaction.submit": InteractionSubmitPayload
  ping: undefined
  "server.hello": ServerHelloPayload
  "input.ack": InputAckPayload
  "input.rejected": InputRejectedPayload
  "input.cancelled": InputCancelledPayload
  "interaction.done": InteractionDonePayload
  "session.cleared": SessionClearedPayload
  "session.activity": SessionActivityPayload
  pong: undefined
  RUN_STARTED: RunStartedPayload
  RUN_FINISHED: RunFinishedPayload
  RUN_ERROR: RunErrorPayload
  STEP_STARTED: StepPayload
  STEP_FINISHED: StepPayload
  TEXT_MESSAGE_START: TextMessageStartPayload
  TEXT_MESSAGE_CONTENT: TextMessageContentPayload
  TEXT_MESSAGE_END: TextMessageEndPayload
  REASONING_START: ReasoningLifecyclePayload
  REASONING_MESSAGE_START: ReasoningMessageStartPayload
  REASONING_MESSAGE_CONTENT: ReasoningMessageContentPayload
  REASONING_MESSAGE_END: ReasoningMessageEndPayload
  REASONING_END: ReasoningLifecyclePayload
  TOOL_CALL_START: ToolCallStartPayload
  TOOL_CALL_ARGS: ToolCallArgsPayload
  TOOL_CALL_END: ToolCallEndPayload
  TOOL_CALL_RESULT: ToolCallResultPayload
  ACTIVITY_SNAPSHOT: Activity & { replace?: boolean }
  ACTIVITY_DELTA: Activity
  CUSTOM: Custom
}

export type StreamFrame = {
  [K in keyof Payloads]: {
    type: K
    id?: string
    turn_id?: string
    session_id?: string
    timestamp?: number
  } & (Payloads[K] extends undefined
    ? { payload?: never }
    : { payload: Payloads[K] })
}[keyof Payloads]

export function clientHello(observer: boolean): StreamFrame {
  const capabilities: ClientCapabilities = observer
    ? { ephemeral_ui: ["session_activity"] }
    : {
        streaming: true,
        reasoning: true,
        tool_activity: {
          calls: true,
          results: true,
          feedback: true,
          live_output: true,
        },
        approvals: "interactive",
        genui: { card: true, canvas: ["html", "svg", "mermaid"] },
        multimodal: { image: true, audio: true, video: true, file: true },
        attachments: true,
        steering: true,
        ephemeral_ui: [
          "context_usage",
          "compaction",
          "model_failover",
          "session_activity",
        ],
      }
  return {
    type: "client.hello",
    payload: { protocol_version: protocolVersion, capabilities },
  }
}
