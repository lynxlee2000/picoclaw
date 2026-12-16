import { toast } from "sonner"

import type { TurnReceipt } from "@/api/sessions"
import {
  normalizeApprovalStatus,
  parseAssistantMessageCreateState,
  parseAssistantMessageUpdateState,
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

export interface PicoMessage {
  type: string
  id?: string
  session_id?: string
  timestamp?: number | string
  payload?: Record<string, unknown>
}

let compactionMarkerSeq = 0

function parseAttachments(
  payload: Record<string, unknown>,
): ChatAttachment[] | undefined {
  const raw = payload.attachments
  if (!Array.isArray(raw)) {
    return undefined
  }

  const attachments: ChatAttachment[] = []
  for (const item of raw) {
    if (!item || typeof item !== "object") {
      continue
    }

    const attachment = item as Record<string, unknown>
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

function parseModelName(payload: Record<string, unknown>): string | undefined {
  if (typeof payload.model_name !== "string") {
    return undefined
  }
  const modelName = payload.model_name.trim()
  return modelName || undefined
}

function parseStartedAt(
  payload: Record<string, unknown>,
  timestamp?: number | string,
): number | undefined {
  const raw = payload.started_at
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

function parseToolResultPayload(
  payload: Record<string, unknown>,
): ToolResultPayload | undefined {
  if (payload.kind !== "tool_result") {
    return undefined
  }
  const toolCallId =
    typeof payload.tool_call_id === "string" ? payload.tool_call_id.trim() : ""
  const batchId =
    typeof payload.tool_batch_id === "string" ? payload.tool_batch_id : ""
  if (!toolCallId || !batchId) return undefined
  return {
    toolCallId,
    batchId,
    state:
      typeof payload.state === "string"
        ? payload.state
        : payload.final === false
          ? "run"
          : "done",
    output: typeof payload.content === "string" ? payload.content : "",
  }
}

export function handlePicoActivityMessage(message: PicoMessage) {
  if (message.type !== "session.activity") {
    return
  }

  const sessionId = message.session_id
  if (!sessionId) {
    return
  }

  const event =
    typeof message.payload?.event === "string" ? message.payload.event : ""
  const isFinal = message.payload?.final === true
  const startedAt = parseStartedAt(message.payload ?? {}, message.timestamp)

  // The observer socket carries no turn IDs and can lag the pane socket.
  // Only the pane can end or replace its own identified execution.
  const pane = getSessionState(sessionId)
  const ownsClock = pane?.activeTurnId && pane.isTyping
  switch (event) {
    case "session.cleared":
    case "session.title":
      invalidateSessionTitles()
      break
    case "typing.start":
      if (!ownsClock) setSessionRunning(sessionId, true, startedAt)
      break
    case "typing.stop":
    case "error":
      if (!ownsClock) setSessionRunning(sessionId, false)
      break
    case "message.create":
    case "message.update":
      if (!ownsClock) setSessionRunning(sessionId, !isFinal)
      if (isFinal) {
        markSessionUnread(sessionId)
      }
      break
    case "media.create":
      if (isFinal) {
        if (!ownsClock) setSessionRunning(sessionId, false)
        markSessionUnread(sessionId)
      }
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

function cancelledInputIds(payload: Record<string, unknown>): string[] {
  const ids = payload.cancelled_input_ids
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
])

export function handlePicoMessage(
  message: PicoMessage,
  expectedSessionId: string,
) {
  if (message.session_id && message.session_id !== expectedSessionId) {
    return
  }

  const payload = message.payload || {}
  const turnId = typeof payload.turn_id === "string" ? payload.turn_id : ""
  const active = getSessionState(expectedSessionId)?.activeTurnId
  const current = !turnId || !active || turnId === active
  const isFinal = payload.final === true && current
  const updateSession = (patch: SessionPatch) =>
    updateSessionState(expectedSessionId, patch)
  const withReceipt = (messages: ChatMessage[]) =>
    payload.final === true && turnId ? confirmInput(messages, turnId) : messages

  switch (message.type) {
    case "session.cleared": {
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
    case "approval.resolved": {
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
    case "message.cancelled": {
      const ids = cancelledInputIds(payload)
      if (!ids.length) break
      const prev = getSessionState(expectedSessionId)
      if (!prev) break
      const messages = reconcileDelivery(prev.messages, [], ids)
      // A pre-start withdrawal has no typing.stop. Do not leave the
      // optimistic indicator running or stop a different execution.
      const idle =
        !active &&
        messages.some((row, i) => row !== prev.messages[i]) &&
        !messages.some(waitingForTurn)
      if (idle) setSessionRunning(expectedSessionId, false)
      updateSession({ messages, ...(idle ? { isTyping: false } : {}) })
      break
    }
    case "message.ack": {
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
    case "message.create":
    case "media.create": {
      if (isFinal) {
        markSessionUnread(expectedSessionId)
        setSessionRunning(expectedSessionId, false)
      }
      const messageId = (payload.message_id as string) || `pico-${Date.now()}`
      const toolResult = parseToolResultPayload(payload)
      if (payload.kind === "tool_result") {
        if (!toolResult) break
        recordHistoryToolResult(expectedSessionId, toolResult)
        updateSession((prev) => ({
          messages: mergeToolResult(prev.messages, toolResult),
        }))
        break
      }
      const { content, kind, toolCalls, approval, failover } =
        parseAssistantMessageCreateState(payload)
      const attachments = parseAttachments(payload)
      const contextUsage = parseContextUsage(payload.context_usage)
      const usage = parseTokenUsage(payload)
      const isPlaceholder = payload.placeholder === true
      const modelName = parseModelName(payload)
      const timestamp =
        message.timestamp !== undefined &&
        Number.isFinite(Number(message.timestamp))
          ? normalizeUnixTimestamp(Number(message.timestamp))
          : Date.now()

      updateSession((prev) => ({
        messages: (() => {
          const incoming: ChatMessage = {
            id: messageId,
            ...(turnId ? { turnId } : {}),
            role: "assistant",
            delivery: deliveryFor(kind),
            content,
            kind,
            ...(modelName ? { modelName } : {}),
            ...(toolCalls ? { toolCalls } : {}),
            ...(approval ? { approval } : {}),
            ...(failover ? { failover } : {}),
            ...(usage ? { usage } : {}),
            ...(attachments ? { attachments } : {}),
            timestamp,
          }
          const messages = withReceipt(prev.messages)
          const index = messages.findIndex((item) => item.id === messageId)
          if (index < 0) return [...messages, incoming]
          return messages.map((item, i) =>
            i === index
              ? { ...item, ...incoming, timestamp: item.timestamp }
              : item,
          )
        })(),
        // Presentation frames can render as ordinary text mid-turn.
        // Only a final reply, media delivery or typing.stop ends typing.
        isTyping:
          isFinal ||
          (current && !isPlaceholder && message.type === "media.create")
            ? false
            : prev.isTyping,
        ...(isFinal ? { isCompacting: false } : {}),
        ...(contextUsage ? { contextUsage } : {}),
      }))
      break
    }

    case "message.update": {
      if (isFinal) {
        markSessionUnread(expectedSessionId)
        setSessionRunning(expectedSessionId, false)
      }
      const messageId = payload.message_id as string
      const attachments = parseAttachments(payload)
      const contextUsage = parseContextUsage(payload.context_usage)
      const usage = parseTokenUsage(payload)
      const modelName = parseModelName(payload)
      const timestamp =
        message.timestamp !== undefined &&
        Number.isFinite(Number(message.timestamp))
          ? normalizeUnixTimestamp(Number(message.timestamp))
          : Date.now()
      if (!messageId) {
        break
      }

      updateSession((prev) => ({
        messages: (() => {
          let found = false
          const messages = withReceipt(prev.messages).map((msg) => {
            if (msg.id !== messageId) {
              return msg
            }
            found = true
            const { content, kind, toolCalls } =
              parseAssistantMessageUpdateState(payload, msg)
            return {
              ...msg,
              id: messageId,
              ...(turnId ? { turnId } : {}),
              delivery: deliveryFor(kind),
              content,
              kind,
              toolCalls,
              ...(modelName ? { modelName } : {}),
              ...(attachments ? { attachments } : {}),
              ...(usage ? { usage } : {}),
            }
          })
          if (found) {
            return messages
          }

          const { content, kind, toolCalls } =
            parseAssistantMessageUpdateState(payload)

          return [
            ...messages,
            {
              id: messageId,
              ...(turnId ? { turnId } : {}),
              role: "assistant" as const,
              delivery: deliveryFor(kind),
              content,
              kind,
              toolCalls,
              ...(modelName ? { modelName } : {}),
              ...(attachments ? { attachments } : {}),
              ...(usage ? { usage } : {}),
              timestamp,
            },
          ]
        })(),
        ...(isFinal ? { isTyping: false, isCompacting: false } : {}),
        ...(contextUsage ? { contextUsage } : {}),
      }))
      break
    }

    case "message.delete": {
      const messageId = payload.message_id as string
      if (!messageId) {
        break
      }

      recordHistoryDeletion(expectedSessionId, messageId)
      updateSession((prev) => ({
        messages: prev.messages.filter((msg) => msg.id !== messageId),
      }))
      break
    }

    case "context.usage": {
      const contextUsage = parseContextUsage(payload.context_usage)
      if (contextUsage) {
        updateSession({ contextUsage })
      }
      break
    }

    case "typing.start":
      if (!turnId) break
      setSessionRunning(
        expectedSessionId,
        true,
        parseStartedAt(payload, message.timestamp),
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

    case "typing.stop": {
      const status = payload.turn_status
      if (
        !turnId ||
        (status !== "completed" && status !== "failed" && status !== "stopped")
      )
        break
      const receipt: TurnReceipt = {
        turn_id: turnId,
        turn_status: status,
        elapsed_ms:
          typeof payload.elapsed_ms === "number"
            ? payload.elapsed_ms
            : undefined,
        cancelled_input_ids: cancelledInputIds(payload),
      }
      if (current) setSessionRunning(expectedSessionId, false)
      updateSession((prev) => ({
        messages: reconcileDelivery(prev.messages, [receipt]),
        ...(current
          ? { activeTurnId: undefined, isTyping: false, isCompacting: false }
          : {}),
      }))
      break
    }

    case "session.compaction": {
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
          typeof message.id === "string" && message.id
            ? message.id
            : `compaction-${Date.now()}-${++compactionMarkerSeq}`
        updateSession((prev) => {
          if (prev.compactionMarkers.some((marker) => marker.id === markerId)) {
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

    case "error": {
      const requestId =
        typeof payload.request_id === "string" ? payload.request_id : ""
      const errorMessage =
        typeof payload.message === "string" ? payload.message : ""

      const rejection = rejectedInputCodes.has(String(payload.code))
      const prev = getSessionState(expectedSessionId)
      if (!prev) break
      const messages = prev.messages.slice()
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

    case "pong":
      break

    default:
      console.log("Unknown pico message type:", message.type)
  }
}
