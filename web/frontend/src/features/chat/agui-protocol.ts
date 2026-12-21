import type { AGUIEventByType, AgentCapabilities } from "@ag-ui/core"

import type { ClientEvent, Delta, Preview, Snapshot } from "../genui/types"

// Pico session control version. Run events use AG-UI 1.0.
export const protocolVersion = "3.0"
type ApprovalMode = "none" | "text" | "interactive"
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
  libs?: string[]
  inlineCanvas?: boolean
  splitStage?: boolean
  mcpApps?: boolean
  protocols?: string[]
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

interface InteractionSubmitPayload {
  client_msg_id: string
  kind: "genui" | "mcp_app"
  event: ClientEvent
  stream?: boolean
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
  status?: "completed" | "stopped" | "failed"
  started_at?: EventTime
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

// AG-UI owns the event fields. Pico-specific data is carried in metadata
// or in typed CUSTOM and ACTIVITY documents.
interface PicoMetadata {
  sessionId?: string
  turnId?: string
  startedAt?: EventTime
  resumed?: boolean
  elapsedMs?: number
  cancelledInputIds?: string[]
  metrics?: UsageMeta
  sources?: Source[]
  contextUsage?: ChatContextUsage
  modelName?: string
  placeholder?: boolean
  tag?: string
  queued?: boolean
  steered?: boolean
  iteration?: number
  state?: string
  explanation?: string
  providerCallId?: string
  filePath?: string
}

type Events = {
  [K in keyof AGUIEventByType as `${K}`]: Omit<
    AGUIEventByType[K],
    "type" | "metadata"
  > & {
    type: `${K}`
    metadata?: PicoMetadata
  }
}

type Activity = { messageId: string } & (
  | { activityType: "approval"; content: ApprovalActivityContent }
  | { activityType: "tool_feedback"; content: ToolFeedbackActivityContent }
  | { activityType: "tool_output"; content: ToolOutputActivityContent }
  | {
      activityType: "genui-snapshot"
      content: Snapshot
    }
  | { activityType: "genui-delta"; content: Delta }
  | {
      activityType: "genui-preview"
      content: Preview
    }
)

type Custom =
  | {
      name: "picoclaw.mcp_rpc"
      value: { instanceId: string; revision: number; response: unknown }
    }
  | { name: "picoclaw.media"; value: MediaEventValue }
  | { name: "picoclaw.context_usage"; value: ChatContextUsage }
  | { name: "picoclaw.model_failover"; value: ModelFailoverEventValue }
  | { name: "picoclaw.session_compaction"; value: SessionCompactionEventValue }
  | { name: "picoclaw.steering_injected"; value: SteeringInjected }
  | { name: "picoclaw.message.retract"; value: MessageRetractEventValue }
  | {
      name: "picoclaw.message.replace"
      value: {
        messageId: string
        role: "assistant" | "reasoning"
        content: string
      }
    }

interface Payloads {
  "client.hello": ClientHelloPayload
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
}

type SessionControl = {
  [K in keyof Payloads]: {
    type: K
    id?: string
    turn_id?: string
    session_id?: string
    timestamp?: number
    metadata?: never
  } & (Payloads[K] extends undefined
    ? { payload?: never }
    : { payload: Payloads[K] })
}[keyof Payloads]

type ExecutionEvent =
  | Events[
      | "RUN_STARTED"
      | "RUN_FINISHED"
      | "RUN_ERROR"
      | "STEP_STARTED"
      | "STEP_FINISHED"
      | "TEXT_MESSAGE_START"
      | "TEXT_MESSAGE_CONTENT"
      | "TEXT_MESSAGE_END"
      | "REASONING_START"
      | "REASONING_MESSAGE_START"
      | "REASONING_MESSAGE_CONTENT"
      | "REASONING_MESSAGE_END"
      | "REASONING_END"
      | "TOOL_CALL_START"
      | "TOOL_CALL_ARGS"
      | "TOOL_CALL_END"
      | "TOOL_CALL_RESULT"
      | "ACTIVITY_DELTA"]
  | (Omit<Events["ACTIVITY_SNAPSHOT"], "content" | "activityType"> & Activity)
  | (Omit<Events["CUSTOM"], "name" | "value"> & Custom)

export type StreamFrame = SessionControl | ExecutionEvent

// The Gateway patches top-level fields of existing approvals and tool
// feedback only. Decode those operations without traversing arbitrary JSON
// pointers or modifying the document supplied by the socket.
export function activityUpdate(
  event: Events["ACTIVITY_DELTA"],
): Activity | undefined {
  if (!Array.isArray(event.patch)) return
  const fields = new Map<string, unknown>()
  for (const op of event.patch) {
    if (
      (op.op !== "add" && op.op !== "replace") ||
      typeof op.path !== "string" ||
      !/^\/(?:[^~/]|~[01])*$/.test(op.path)
    )
      return
    const key = op.path.slice(1).replaceAll("~1", "/").replaceAll("~0", "~")
    fields.set(key, op.value)
  }
  const text = (key: string) => {
    const value = fields.get(key)
    return typeof value === "string" ? value : undefined
  }
  const { activityType, messageId } = event
  const feedback = text("text")
  if (activityType === "tool_feedback" && feedback !== undefined) {
    return {
      activityType,
      messageId,
      content: {
        text: feedback,
        state: text("state") ?? "run",
      },
    }
  }
  if (activityType === "approval") {
    const expiresAt = fields.get("expiresAt")
    return {
      activityType,
      messageId,
      content: {
        token: text("token") ?? "",
        status: text("status") ?? "",
        notice: text("notice"),
        ...(typeof expiresAt === "number" || typeof expiresAt === "string"
          ? { expiresAt }
          : {}),
      },
    }
  }
}

export function clientHello(observer: boolean): StreamFrame {
  const capabilities: ClientCapabilities = observer
    ? { ephemeral_ui: ["session_activity"] }
    : {
        genui: {
          mcpApps: true,
          protocols: ["genui/3", "mcp-apps/1.0"],
          card: true,
          canvas: ["html", "svg", "mermaid"],
          inlineCanvas: true,
          splitStage: true,
          libs: ["ui", "lucide", "chart", "katex", "mermaid", "d3"],
        },
        streaming: true,
        reasoning: true,
        tool_activity: {
          calls: true,
          results: true,
          feedback: true,
          live_output: true,
        },
        approvals: "interactive",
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
