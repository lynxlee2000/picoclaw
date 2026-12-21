import { toast } from "sonner"

import type { TurnReceipt } from "@/api/sessions"
import {
  normalizeApprovalStatus,
  parseApproval,
  parseModelFailover,
} from "@/features/chat/assistant-message-state"
import {
  awaitingAck,
  confirmInput,
  reconcileDelivery,
  waitingForTurn,
} from "@/features/chat/delivery"
import {
  cancelHistoryLoads,
  recordHistoryDeletion,
  recordHistoryToolResult,
} from "@/features/chat/history"
import { normalizeUnixTimestamp } from "@/features/chat/state"
import {
  type ToolResultPayload,
  mergeToolResult,
} from "@/features/chat/tool-calls"
import { parseContextUsage, parseTokenUsage } from "@/features/chat/usage"
import {
  type ChatAttachment,
  type ChatMessage,
  type MessageDelivery,
  type SessionPatch,
  type SplitSessionState,
  emptyHistory,
  getSessionState,
  invalidateSessionTitles,
  markSessionUnread,
  setSessionRunning,
  updateSessionState,
} from "@/store/chat"

import { project } from "../genui/projection"
import {
  type Attachment,
  type StreamFrame,
  activityUpdate,
} from "./agui-protocol"

let compactionMarkerSeq = 0

function parseAttachments(
  raw: Attachment[] | undefined,
): ChatAttachment[] | undefined {
  if (!Array.isArray(raw)) {
    return undefined
  }

  const attachments: ChatAttachment[] = []
  for (const attachment of raw) {
    if (!attachment || typeof attachment !== "object") {
      continue
    }

    const url = typeof attachment.url === "string" ? attachment.url : ""
    if (!url) {
      continue
    }

    const type =
      attachment.type === "audio" ||
      attachment.type === "video" ||
      attachment.type === "file" ||
      attachment.type === "image"
        ? attachment.type
        : "file"

    const filename =
      typeof attachment.filename === "string" ? attachment.filename : undefined
    const contentType =
      typeof attachment.content_type === "string"
        ? attachment.content_type
        : undefined

    attachments.push({
      type,
      url,
      ...(filename ? { filename } : {}),
      ...(contentType ? { contentType } : {}),
    })
  }

  return attachments.length > 0 ? attachments : undefined
}

function parseStartedAt(
  raw: number | string | undefined,
  timestamp?: number | string,
): number | undefined {
  const numeric = typeof raw === "number" ? raw : Number(raw)
  if (Number.isFinite(numeric) && numeric > 0) {
    return normalizeUnixTimestamp(numeric)
  }
  const fallback = Number(timestamp)
  if (Number.isFinite(fallback) && fallback > 0) {
    return normalizeUnixTimestamp(fallback)
  }
  return undefined
}

export function handlePicoActivityMessage(message: StreamFrame) {
  if (message.type !== "session.activity") {
    return
  }

  const sessionId = message.session_id
  if (!sessionId) {
    return
  }

  const event =
    typeof message.payload?.event === "string" ? message.payload.event : ""
  const completed = message.payload?.status === "completed"
  const startedAt = parseStartedAt(
    message.payload?.started_at,
    message.timestamp,
  )

  // The observer socket carries no turn IDs and can lag the pane socket.
  // Only the pane can end or replace its own identified execution.
  const pane = getSessionState(sessionId)
  const ownsClock = pane?.activeTurnId && pane.isTyping
  switch (event) {
    case "session.cleared":
    case "session.title":
      invalidateSessionTitles()
      break
    case "RUN_STARTED":
      if (!ownsClock) setSessionRunning(sessionId, true, startedAt)
      break
    case "RUN_FINISHED":
      if (completed) markSessionUnread(sessionId)
      if (!ownsClock) setSessionRunning(sessionId, false)
      break
    case "RUN_ERROR":
      if (!ownsClock) setSessionRunning(sessionId, false)
      break
    default:
      break
  }
}

function deliveryFor(kind: ChatMessage["kind"]): MessageDelivery {
  switch (kind) {
    case "approval":
    case "approval_notice":
    case "tool_feedback":
    case "model_failover":
      return "temporary"
    default:
      return "live"
  }
}

function cancelledInputIds(ids: string[] | undefined): string[] {
  return Array.isArray(ids)
    ? ids.filter((id): id is string => typeof id === "string" && id !== "")
    : []
}

const rejectedInputCodes = new Set([
  "delivery_failed",
  "busy",
  "invalid_message",
  "invalid_media",
  "upload_failed",
  "empty_content",
  "read_only",
])

export function handleStreamFrame(
  message: StreamFrame,
  expectedSessionId: string,
) {
  const routing = message.metadata
  const lifecycle =
    message.type === "RUN_STARTED" || message.type === "RUN_FINISHED"
  const sessionId =
    "session_id" in message ? message.session_id : routing?.sessionId
  if (
    (sessionId && sessionId !== expectedSessionId) ||
    (lifecycle && message.threadId !== expectedSessionId)
  )
    return
  const active = getSessionState(expectedSessionId)?.activeTurnId
  const turnId = lifecycle
    ? (routing?.turnId ?? message.runId)
    : "turn_id" in message
      ? (message.turn_id ?? "")
      : (routing?.turnId ?? active ?? "")
  const current = !turnId || !active || turnId === active
  const timestamp = message.timestamp
    ? normalizeUnixTimestamp(Number(message.timestamp))
    : Date.now()
  const updateSession = (patch: SessionPatch) =>
    updateSessionState(expectedSessionId, patch)
  function upsert(
    id: string | undefined,
    patch: (row: ChatMessage) => Partial<ChatMessage> | null,
    commandReply = false,
  ) {
    if (!id) return
    if (commandReply && current) {
      markSessionUnread(expectedSessionId)
      setSessionRunning(expectedSessionId, false)
    }
    updateSession((prev) => {
      const messages = (
        commandReply && turnId
          ? confirmInput(prev.messages, turnId)
          : prev.messages
      ).slice()
      const index = messages.findIndex((row) => row.id === id)
      const row: ChatMessage = messages[index] ?? {
        id,
        timestamp,
        role: "assistant",
        content: "",
        kind: "normal",
      }
      const changes = patch(row)
      if (!changes) return {}
      const next = { ...row, ...changes, ...(turnId ? { turnId } : {}) }
      next.delivery = changes.delivery ?? deliveryFor(next.kind)
      if (index < 0) messages.push(next)
      else messages[index] = next
      return {
        messages,
        ...(commandReply && current
          ? { isTyping: false, isCompacting: false }
          : {}),
      }
    })
  }
  function result(toolCallId: string, output: string, state = "done") {
    if (!toolCallId) return
    const value: ToolResultPayload = { toolCallId, state, output }
    recordHistoryToolResult(expectedSessionId, value)
    updateSession((prev) => ({
      messages: mergeToolResult(prev.messages, value),
    }))
  }
  switch (message.type) {
    case "session.cleared": {
      const payload = message.payload ?? {}
      cancelHistoryLoads(expectedSessionId)
      const reset = (prev: SplitSessionState) => {
        const cut = prev.messages.findIndex(
          (row) => row.id === payload.request_id,
        )
        return {
          messages:
            cut < 0
              ? prev.messages.filter((row) => row.delivery === "pending")
              : prev.messages.slice(cut),
          genui: undefined,
          compactionMarkers: [],
          activeTurnId: undefined,
          isCompacting: false,
          contextUsage: undefined,
          history: { ...emptyHistory },
          historyLoaded: true,
          historyLoadError: false,
        }
      }
      updateSession(reset)
      break
    }
    case "input.cancelled": {
      const ids = cancelledInputIds(message.payload?.cancelled_input_ids)
      if (!ids.length) break
      const prev = getSessionState(expectedSessionId)
      if (!prev) break
      const messages = reconcileDelivery(prev.messages, [], ids)
      // A pre-start withdrawal has no RUN_FINISHED. Do not leave the
      // optimistic indicator running or stop a different execution.
      const idle =
        !active &&
        messages.some((row, i) => row !== prev.messages[i]) &&
        !messages.some(waitingForTurn)
      if (idle) setSessionRunning(expectedSessionId, false)
      updateSession({ messages, ...(idle ? { isTyping: false } : {}) })
      break
    }
    case "input.ack": {
      const payload = message.payload ?? {}
      const id = payload.client_msg_id || message.id
      if (!id) break
      const control =
        payload.control === "stop" || payload.control === "approval_reply"
          ? payload.control
          : undefined
      const prev = getSessionState(expectedSessionId)
      if (!prev) break
      const index = prev.messages.findIndex(
        (row) => row.id === id && row.role === "user",
      )
      if (index < 0) break
      const row = prev.messages[index]
      if (!awaitingAck(row) && !(control && row.delivery === "live")) break
      const messages = prev.messages.slice()
      messages[index] = {
        ...row,
        control,
        delivery: control ? "live" : "accepted",
      }
      const idle = control && !active && !messages.some(waitingForTurn)
      if (idle) setSessionRunning(expectedSessionId, false)
      updateSession({ messages, ...(idle ? { isTyping: false } : {}) })
      break
    }
    case "TEXT_MESSAGE_START":
    case "REASONING_MESSAGE_START": {
      const modelName = message.metadata?.modelName?.trim()
      upsert(message.messageId, (row) => {
        // Committed content can arrive over HTTP at any point in the
        // replay. Edits have their own events and are still applied by ID.
        if (row.delivery === "stored") return null
        return {
          kind:
            message.type === "REASONING_MESSAGE_START" ? "thought" : "normal",
          role: message.role === "user" ? "user" : "assistant",
          delivery: "streaming",
          content: "",
          ...(modelName ? { modelName } : {}),
        }
      })
      break
    }
    case "TEXT_MESSAGE_CONTENT":
    case "REASONING_MESSAGE_CONTENT": {
      if (typeof message.delta !== "string") break
      upsert(message.messageId, (row) => {
        if (row.delivery === "stored") return null
        return {
          delivery: "streaming",
          content: row.content + message.delta,
          kind:
            message.type === "REASONING_MESSAGE_CONTENT"
              ? "thought"
              : (row.kind ?? "normal"),
        }
      })
      break
    }
    case "REASONING_MESSAGE_END":
      upsert(message.messageId, (row) =>
        row.delivery === "streaming" ? { delivery: "live" } : null,
      )
      break
    case "TEXT_MESSAGE_END": {
      const usage = parseTokenUsage({ usage: routing?.metrics })
      const contextUsage = parseContextUsage(routing?.contextUsage)
      if (contextUsage) updateSession({ contextUsage })
      const modelName = routing?.modelName?.trim()
      upsert(
        message.messageId,
        (row) => ({
          delivery: row.delivery === "stored" ? "stored" : "live",
          ...(usage ? { usage } : {}),
          ...(modelName ? { modelName } : {}),
        }),
        !!turnId && turnId !== active,
      )
      break
    }
    case "TOOL_CALL_START": {
      const { toolCallId, toolCallName } = message
      if (!toolCallId) break
      const parent = message.parentMessageId || toolCallId
      upsert(parent + ":tools", (row) => {
        const toolCalls = [...(row.toolCalls ?? [])]
        const i = toolCalls.findIndex((c) => c.id === toolCallId)
        // A replay may restart an open stream, never a journaled call
        // or one whose arguments have already ended.
        if (toolCalls[i]?.state) return null
        const call = {
          id: toolCallId,
          type: "function",
          function: { name: toolCallName, arguments: "" },
          ...(routing?.explanation
            ? { extraContent: { toolFeedbackExplanation: routing.explanation } }
            : {}),
        }
        if (i < 0) toolCalls.push(call)
        else toolCalls[i] = call
        return { kind: "tool_calls", parentMessageId: parent, toolCalls }
      })
      break
    }
    case "TOOL_CALL_ARGS":
    case "TOOL_CALL_END": {
      const owner = getSessionState(expectedSessionId)?.messages.find((row) =>
        row.toolCalls?.some((c) => c.id === message.toolCallId && !c.state),
      )
      if (!owner) break
      upsert(owner.id, (row) => ({
        toolCalls: row.toolCalls?.map((c) => {
          if (c.id !== message.toolCallId) return c
          if (message.type === "TOOL_CALL_END")
            return { ...c, state: "recorded" }
          return {
            ...c,
            function: {
              ...c.function,
              arguments: (c.function?.arguments ?? "") + message.delta,
            },
          }
        }),
      }))
      break
    }
    case "TOOL_CALL_RESULT":
      if (typeof message.content === "string")
        result(message.toolCallId, message.content, routing?.state)
      break
    case "ACTIVITY_SNAPSHOT":
    case "ACTIVITY_DELTA": {
      const a =
        message.type === "ACTIVITY_SNAPSHOT" ? message : activityUpdate(message)
      if (!a) break
      if (
        a.activityType === "genui-preview" ||
        a.activityType === "genui-snapshot" ||
        a.activityType === "genui-delta"
      ) {
        try {
          updateSession((prev) => project(prev, a, timestamp, turnId))
        } catch {
          return "resync"
        }
        break
      }
      if (a.activityType === "tool_output") {
        result(a.content.toolCallId, a.content.content, a.content.state)
        break
      }
      if (a.activityType === "tool_feedback") {
        upsert(a.messageId, () => ({
          kind: "tool_feedback",
          content: a.content.text,
        }))
        break
      }
      if (a.activityType !== "approval") break
      const payload = a.content
      if (
        message.type === "ACTIVITY_SNAPSHOT" &&
        !payload.notice &&
        (!payload.status || payload.status === "pending")
      ) {
        upsert(a.messageId, () => ({
          kind: "approval",
          content: payload.text ?? "",
          approval: parseApproval(payload),
        }))
        break
      }
      if (payload.notice && !payload.token)
        upsert(a.messageId, () => ({
          kind: "approval_notice",
          content: payload.notice ?? "",
        }))
      const token =
        typeof payload.token === "string" ? payload.token.trim() : ""
      const status = normalizeApprovalStatus(payload.status)
      if (!token || !status) {
        break
      }
      const applyResolution = (
        prev: SplitSessionState,
      ): Partial<SplitSessionState> => {
        let changed = false
        const messages = prev.messages.map((msg) => {
          if (msg.kind !== "approval" || msg.approval?.token !== token) {
            return msg
          }
          if (msg.approval.status === status) {
            return msg
          }
          changed = true
          return {
            ...msg,
            approval: {
              ...msg.approval,
              status,
            },
          }
        })
        return changed ? { messages } : {}
      }
      updateSession(applyResolution)

      break
    }
    case "CUSTOM": {
      const a = message
      switch (a.name) {
        case "picoclaw.message.replace":
          upsert(a.value.messageId, () => ({
            content: a.value.content,
            kind: a.value.role === "reasoning" ? "thought" : "normal",
          }))
          break
        case "picoclaw.mcp_rpc":
          window.dispatchEvent(
            new CustomEvent("pico-mcp-response", {
              detail: { ...a.value, sessionId: expectedSessionId },
            }),
          )
          break
        case "picoclaw.media": {
          const p = a.value
          const attachments = parseAttachments(p.attachments)
          upsert(p.messageId, (row) => ({
            content: p.content ?? row.content,
            ...(attachments ? { attachments } : {}),
            ...(p.modelName ? { modelName: p.modelName.trim() } : {}),
          }))
          break
        }
        case "picoclaw.model_failover": {
          const p = a.value
          upsert(p.messageId, () => ({
            kind: "model_failover",
            content: p.summary,
            failover: parseModelFailover(p.failover),
          }))
          break
        }
        case "picoclaw.message.retract": {
          const id = a.value.messageId
          if (!id) break
          recordHistoryDeletion(expectedSessionId, id)
          updateSession((prev) => ({
            messages: prev.messages.filter((row) => row.id !== id),
          }))
          break
        }
        case "picoclaw.context_usage": {
          const contextUsage = parseContextUsage(a.value)
          if (contextUsage) updateSession({ contextUsage })
          break
        }
        case "picoclaw.steering_injected": {
          const p = a.value
          const ids = p.message_ids ?? []
          const positions = new Map(ids.map((id, index) => [id, index]))
          updateSession((prev) => ({
            messages: prev.messages.map((row) => {
              const pos = positions.get(row.id)
              if (
                pos === undefined ||
                row.role !== "user" ||
                row.delivery === "cancelled"
              )
                return row
              return {
                ...row,
                turnId: p.turn_id ?? turnId,
                steered: pos >= (p.initial_count ?? 0),
                delivery: awaitingAck(row)
                  ? ("accepted" as const)
                  : row.delivery,
              }
            }),
          }))
          break
        }
        case "picoclaw.session_compaction": {
          const payload = a.value
          const phase =
            typeof payload.phase === "string"
              ? payload.phase.trim().toLowerCase()
              : ""
          if (phase === "running") {
            updateSession({ isCompacting: true })
            break
          }
          if (phase === "completed") {
            const markerId =
              payload.id || `compaction-${Date.now()}-${++compactionMarkerSeq}`
            updateSession((prev) => {
              if (
                prev.compactionMarkers.some((marker) => marker.id === markerId)
              ) {
                return { isCompacting: false }
              }
              return {
                isCompacting: false,
                compactionMarkers: [
                  ...prev.compactionMarkers,
                  {
                    id: markerId,
                    afterMessageId: prev.messages.at(-1)?.id,
                  },
                ],
              }
            })
            break
          }
          if (phase === "idle") {
            updateSession({ isCompacting: false })
            break
          }
          break
        }
      }
      break
    }
    case "RUN_STARTED":
      if (!turnId) break
      setSessionRunning(
        expectedSessionId,
        true,
        parseStartedAt(routing?.startedAt, message.timestamp),
      )
      updateSession((prev) => ({
        activeTurnId: turnId,
        isTyping: true,
        messages: prev.messages.map((row) =>
          row.id === turnId && awaitingAck(row)
            ? { ...row, delivery: "accepted", control: undefined }
            : row,
        ),
      }))
      break

    case "RUN_ERROR":
    case "RUN_FINISHED": {
      if (message.type === "RUN_ERROR" && message.message)
        toast.error(message.message)
      if (
        message.type === "RUN_FINISHED" &&
        message.outcome &&
        message.outcome.type !== "cancelled" &&
        message.outcome.type !== "success"
      )
        break
      const status =
        message.type === "RUN_ERROR"
          ? "failed"
          : message.outcome?.type === "cancelled"
            ? "stopped"
            : "completed"
      if (!turnId) break
      const receipt: TurnReceipt = {
        turn_id: turnId,
        turn_status: status,
        elapsed_ms: routing?.elapsedMs,
        cancelled_input_ids: routing?.cancelledInputIds ?? [],
      }
      if (current && status === "completed")
        markSessionUnread(expectedSessionId)
      if (current) setSessionRunning(expectedSessionId, false)
      updateSession((prev) => ({
        messages: reconcileDelivery(prev.messages, [receipt]),
        ...(current
          ? { activeTurnId: undefined, isTyping: false, isCompacting: false }
          : {}),
      }))
      break
    }

    case "interaction.done": {
      const id = message.payload.request_id
      if (id)
        updateSession((prev) => ({
          messages: prev.messages.map((row) =>
            row.interactionId === id
              ? { ...row, interactionId: undefined }
              : row,
          ),
        }))
      break
    }
    case "input.rejected": {
      const payload = message.payload
      const requestId =
        typeof payload.request_id === "string" ? payload.request_id : ""
      const errorMessage =
        typeof payload.message === "string" ? payload.message : ""

      if (requestId) {
        window.dispatchEvent(
          new CustomEvent("pico-mcp-failure", {
            detail: { sessionId: expectedSessionId, requestId },
          }),
        )
      }
      const rejection = rejectedInputCodes.has(String(payload.code))
      const prev = getSessionState(expectedSessionId)
      if (!prev) break
      const messages = prev.messages.map((row) =>
        requestId && row.interactionId === requestId
          ? { ...row, interactionId: undefined }
          : row,
      )
      const index = messages.findIndex((row) => row.id === requestId)
      const row = messages[index]
      if (row && requestId) {
        if (row.role !== "user" && row.delivery !== "stored")
          messages.splice(index, 1)
        else if (awaitingAck(row) && row.id !== active) {
          messages[index] = rejection
            ? { ...row, delivery: "cancelled", control: undefined }
            : { ...row, delivery: "unconfirmed" }
        }
      }
      const endsCurrent =
        current &&
        (!requestId ||
          (active
            ? requestId === active &&
              !rejection &&
              payload.code !== "receipt_unavailable"
            : !messages.some(waitingForTurn)))
      if (endsCurrent) setSessionRunning(expectedSessionId, false)
      console.error("Pico error:", payload)
      if (errorMessage) {
        toast.error(errorMessage)
      }
      updateSession({
        messages,
        ...(endsCurrent
          ? { activeTurnId: undefined, isTyping: false, isCompacting: false }
          : {}),
      })
      break
    }

    // Lifecycle delimiters have no standalone chat row.
    default:
      break
  }
}
