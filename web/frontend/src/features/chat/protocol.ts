import { toast } from "sonner"

import type { TurnReceipt } from "@/api/sessions"
import {
  applyText,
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
import type {
  Attachment,
  StreamFrame,
  ToolCallResultPayload,
  ToolOutputActivityContent,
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
  const isFinal = message.payload?.final === true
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
    case "RUN_ERROR":
      if (!ownsClock) setSessionRunning(sessionId, false)
      break
    case "TEXT_MESSAGE_END":
      if (!ownsClock && isFinal) setSessionRunning(sessionId, false)
      if (isFinal) {
        markSessionUnread(sessionId)
      }
      break
    case "picoclaw.media":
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
  if (message.session_id && message.session_id !== expectedSessionId) {
    return
  }

  const turnId =
    message.turn_id ||
    (message.type === "RUN_STARTED" ||
    message.type === "RUN_FINISHED" ||
    message.type === "RUN_ERROR"
      ? message.payload?.runId
      : "") ||
    ""
  const active = getSessionState(expectedSessionId)?.activeTurnId
  const current = !turnId || !active || turnId === active
  const timestamp = message.timestamp
    ? normalizeUnixTimestamp(Number(message.timestamp))
    : Date.now()
  const updateSession = (patch: SessionPatch) =>
    updateSessionState(expectedSessionId, patch)
  function upsert(
    id: string | undefined,
    patch: (row: ChatMessage) => Partial<ChatMessage>,
    final = false,
  ) {
    if (!id) return
    if (final && current) {
      markSessionUnread(expectedSessionId)
      setSessionRunning(expectedSessionId, false)
    }
    updateSession((prev) => {
      const messages = (
        final && turnId ? confirmInput(prev.messages, turnId) : prev.messages
      ).slice()
      const index = messages.findIndex((row) => row.id === id)
      const row: ChatMessage = messages[index] ?? {
        id,
        timestamp,
        role: "assistant",
        content: "",
        kind: "normal",
      }
      const next = { ...row, ...patch(row), ...(turnId ? { turnId } : {}) }
      next.delivery = deliveryFor(next.kind)
      if (index < 0) messages.push(next)
      else messages[index] = next
      return {
        messages,
        ...(final && current ? { isTyping: false, isCompacting: false } : {}),
      }
    })
  }
  function result(p: ToolCallResultPayload | ToolOutputActivityContent) {
    if (!p.batchId || !p.toolCallId) return
    const value: ToolResultPayload = {
      batchId: p.batchId,
      toolCallId: p.toolCallId,
      state: p.state || "done",
      output: p.content,
    }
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
    case "TEXT_MESSAGE_START": {
      const p = message.payload
      upsert(p.messageId, () => ({
        kind: "normal",
        role: p.role === "user" ? "user" : "assistant",
        ...(p.modelName ? { modelName: p.modelName.trim() } : {}),
        toolCalls: undefined,
      }))
      break
    }
    case "TEXT_MESSAGE_CONTENT":
    case "REASONING_MESSAGE_CONTENT": {
      const p = message.payload
      if (typeof p.delta !== "string") break
      if (
        message.type === "REASONING_MESSAGE_CONTENT" &&
        p.snapshot &&
        !p.delta.trim()
      ) {
        if (!p.messageId) break
        recordHistoryDeletion(expectedSessionId, p.messageId)
        updateSession((prev) => ({
          messages: prev.messages.filter((row) => row.id !== p.messageId),
        }))
        break
      }
      upsert(p.messageId, (row) => ({
        content: applyText(row.content, p),
        kind:
          message.type === "REASONING_MESSAGE_CONTENT"
            ? "thought"
            : (row.kind ?? "normal"),
      }))
      break
    }
    case "REASONING_MESSAGE_START": {
      const p = message.payload
      upsert(p.messageId, () => ({
        kind: "thought",
        modelName: p.modelName?.trim(),
      }))
      break
    }
    case "TEXT_MESSAGE_END": {
      const p = message.payload
      const usage = parseTokenUsage({ usage: p.usage })
      const contextUsage = parseContextUsage(p.contextUsage)
      if (contextUsage) updateSession({ contextUsage })
      upsert(
        p.messageId,
        () => ({
          ...(usage ? { usage } : {}),
          ...(p.modelName ? { modelName: p.modelName.trim() } : {}),
        }),
        p.final,
      )
      break
    }
    case "TOOL_CALL_START": {
      const p = message.payload
      const callKey =
        p.toolCallId || (p.position !== undefined ? `item:${p.position}` : "")
      upsert(p.batchId || p.parentMessageId, (row) => {
        const toolCalls = [...(row.toolCalls ?? [])]
        const i = callKey ? toolCalls.findIndex((c) => c.id === callKey) : -1
        const call = {
          ...toolCalls[i],
          id: callKey,
          type: "function",
          function: { name: p.toolCallName },
          ...(p.explanation
            ? { extraContent: { toolFeedbackExplanation: p.explanation } }
            : {}),
        }
        if (i < 0) toolCalls.splice(p.position ?? toolCalls.length, 0, call)
        else toolCalls[i] = call
        return { kind: "tool_calls", toolCalls }
      })
      break
    }
    case "TOOL_CALL_ARGS": {
      const p = message.payload
      const callKey =
        p.toolCallId || (p.position !== undefined ? `item:${p.position}` : "")
      upsert(p.batchId, (row) => ({
        toolCalls: row.toolCalls?.map((c, idx) =>
          (callKey && c.id === callKey) ||
          (!callKey && p.position !== undefined && idx === p.position)
            ? {
                ...c,
                function: {
                  ...c.function,
                  arguments: (c.function?.arguments ?? "") + p.delta,
                },
              }
            : c,
        ),
      }))
      break
    }
    case "TOOL_CALL_RESULT":
      result(message.payload)
      break
    case "ACTIVITY_SNAPSHOT":
    case "ACTIVITY_DELTA": {
      const a = message.payload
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
        result(a.content)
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
      if (message.type === "ACTIVITY_SNAPSHOT") {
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
      const a = message.payload
      switch (a.name) {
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
          upsert(
            p.messageId,
            (row) => ({
              content: p.content ?? row.content,
              ...(attachments ? { attachments } : {}),
              ...(p.modelName ? { modelName: p.modelName.trim() } : {}),
            }),
            p.final,
          )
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
              payload.id ||
              message.id ||
              `compaction-${Date.now()}-${++compactionMarkerSeq}`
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
        parseStartedAt(message.payload.startedAt, message.timestamp),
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
      const payload = message.payload
      if (message.type === "RUN_ERROR" && message.payload.message)
        toast.error(message.payload.message)
      const status =
        message.type === "RUN_ERROR" ? "failed" : message.payload.status
      if (
        !turnId ||
        (status !== "completed" && status !== "failed" && status !== "stopped")
      )
        break
      const receipt: TurnReceipt = {
        turn_id: turnId,
        turn_status: status,
        elapsed_ms:
          typeof payload.elapsedMs === "number" ? payload.elapsedMs : undefined,
        cancelled_input_ids:
          message.type === "RUN_FINISHED"
            ? message.payload.cancelledInputIds
            : [],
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
