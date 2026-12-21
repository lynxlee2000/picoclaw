import { type SessionDetail, getSessionHistory } from "@/api/sessions"
import { localInput, reconcileDelivery } from "@/features/chat/delivery"
import {
  type ToolResultPayload,
  applyToolResult,
  parseToolCallsValue,
} from "@/features/chat/tool-calls"
import { parseContextUsage, parseTokenUsage } from "@/features/chat/usage"
import {
  type ChatAttachment,
  type ChatMessage,
  type HistoryWindow,
  type SessionHistoryPage,
  type SplitSessionState,
  emptyHistory,
} from "@/store/chat"

const maxPageSize = 200

interface PendingHistory {
  sessionId: string
  controller: AbortController
  changes: HistoryChanges
  promise?: Promise<SessionHistoryPage>
}

const pendingHistoryLoads = new Map<string, PendingHistory>()

// A cleared or retired conversation must never share an unfinished read with
// a later conversation, even if both use the same ID and page cursor.
export function cancelHistoryLoads(sessionId?: string) {
  for (const [key, load] of pendingHistoryLoads) {
    if (sessionId !== undefined && load.sessionId !== sessionId) continue
    pendingHistoryLoads.delete(key)
    load.controller.abort()
  }
}

function beginHistoryLoad(key: string, sessionId: string): PendingHistory {
  pendingHistoryLoads.get(key)?.controller.abort()
  const load: PendingHistory = {
    sessionId,
    controller: new AbortController(),
    changes: { deleted: new Set(), results: new Map() },
  }
  pendingHistoryLoads.set(key, load)
  return load
}

function finishHistoryLoad(key: string, load: PendingHistory) {
  if (pendingHistoryLoads.get(key) === load) pendingHistoryLoads.delete(key)
}

// Only in-flight windows need to remember events for rows that are not
// visible yet. A deletion supersedes every update to that row. Repeated
// tool snapshots retain just the latest output per call.
type HistoryChanges = {
  deleted: Set<string>
  results: Map<string, ToolResultPayload>
}

export function recordHistoryDeletion(sessionId: string, id: string) {
  for (const load of pendingHistoryLoads.values()) {
    if (load.sessionId === sessionId) load.changes.deleted.add(id)
  }
}

export function recordHistoryToolResult(
  sessionId: string,
  update: ToolResultPayload,
) {
  for (const load of pendingHistoryLoads.values()) {
    if (load.sessionId !== sessionId) continue
    const prior = load.changes.results.get(update.toolCallId)?.state
    if (
      update.state === "run" &&
      prior &&
      prior !== "run" &&
      prior !== "recorded"
    )
      continue
    load.changes.results.set(update.toolCallId, update)
  }
}

function applyHistoryChanges(
  page: SessionHistoryPage,
  { deleted, results }: HistoryChanges,
) {
  if (!deleted.size && !results.size) return page
  const messages: ChatMessage[] = []
  for (const row of page.messages) {
    if (deleted.has(row.id)) continue
    let current = row
    for (const call of row.toolCalls ?? []) {
      const result = call.id && results.get(call.id)
      if (result) current = applyToolResult(current, result)
    }
    messages.push(current)
  }
  return { ...page, messages }
}

function toChatAttachments({
  media,
  attachments,
}: {
  media?: string[]
  attachments?: {
    type?: "image" | "audio" | "video" | "file"
    url: string
    filename?: string
    content_type?: string
  }[]
}): ChatAttachment[] | undefined {
  const normalizedAttachments = attachments
    ?.filter((attachment) => attachment.url)
    .map(
      (attachment) =>
        ({
          type: attachment.type ?? "file",
          url: attachment.url,
          filename: attachment.filename,
          contentType: attachment.content_type,
        }) satisfies ChatAttachment,
    )

  const legacyMediaAttachments = (media ?? []).flatMap<ChatAttachment>(
    (url) => {
      if (url.startsWith("data:image/"))
        return [{ type: "image" as const, url }]
      if (url.startsWith("data:application/pdf;")) {
        return [
          {
            type: "file" as const,
            url,
            filename: "attachment.pdf",
            contentType: "application/pdf",
          },
        ]
      }
      return []
    },
  )

  const merged = [...(normalizedAttachments ?? []), ...legacyMediaAttachments]

  return merged.length > 0 ? merged : undefined
}

// One assistant message may have both text and calls. Keep the text in
// its own row so that collapsing work never destroys a delivered answer.
// Tool results are separate messages and are joined only by toolCallId.
function historyRows(detail: SessionDetail): ChatMessage[] {
  const rows: ChatMessage[] = []
  const results = new Map(
    detail.messages
      .filter((m) => m.role === "tool" && m.toolCallId)
      .map((m) => [m.toolCallId, m]),
  )
  for (const m of detail.messages) {
    if (m.role === "tool") continue
    const meta = m.metadata
    const base = {
      turnId: meta.turnId,
      timestamp: meta.createdAt ?? detail.updated,
      delivery: "stored" as const,
      modelName: meta.modelName,
      role: m.role === "user" ? ("user" as const) : ("assistant" as const),
    }
    const attachments = toChatAttachments(meta)
    if (m.content.trim() || attachments?.length || meta.cardId) {
      const usage = parseTokenUsage({ usage: meta.metrics })
      rows.push({
        ...base,
        id: m.id,
        historyIndex: detail.start + rows.length,
        kind:
          m.role === "reasoning"
            ? "thought"
            : m.role === "assistant"
              ? "normal"
              : undefined,
        content: m.content,
        attachments,
        steered: meta.steered,
        ...(usage ? { usage } : {}),
      })
    }
    const calls = parseToolCallsValue(m.toolCalls)
    if (m.role !== "assistant" || !calls?.length) continue
    const toolCalls = calls.map((call) => {
      const result = call.id ? results.get(call.id) : undefined
      // A journaled call has its complete arguments even before the
      // separate tool result is written. Treat it like TOOL_CALL_END.
      return {
        ...call,
        state: result?.metadata.state ?? "recorded",
        ...(result ? { output: result.content } : {}),
      }
    })
    rows.push({
      ...base,
      id: m.id + ":tools",
      parentMessageId: m.id,
      historyIndex: detail.start + rows.length,
      kind: "tool_calls",
      content: "",
      toolCalls,
    })
    let feedback = 0
    for (const call of calls) {
      if (call.function?.name !== "message") continue
      try {
        const text: unknown = JSON.parse(
          call.function.arguments ?? "{}",
        )?.content
        if (typeof text === "string" && text.trim()) {
          rows.push({
            ...base,
            id: m.id + ":feedback:" + feedback++,
            historyIndex: detail.start + rows.length,
            kind: "tool_feedback",
            content: text,
          })
        }
      } catch {
        // A malformed provider argument cannot supply a feedback row.
      }
    }
  }
  return rows
}

function toHistoryPage(
  detail: SessionDetail,
  limit: number,
): SessionHistoryPage {
  const contextUsage = parseContextUsage(detail.context_usage)

  return {
    messages: historyRows(detail),
    ...(detail.turns?.length ? { turns: detail.turns } : {}),
    history: {
      start: detail.start,
      before: detail.next_before,
      epoch: detail.history_epoch,
      limit,
    },
    ...(contextUsage ? { contextUsage } : {}),
    ...(detail.forked_from ? { forkedFrom: detail.forked_from } : {}),
    ...(detail.fork_index !== undefined
      ? { forkIndex: detail.fork_index }
      : {}),
  }
}

function historyRewritten(previous?: string, current?: string) {
  return !!previous && !!current && previous !== current
}

// Revalidate the same number of record groups on each reconnect. One
// assistant record can expand to several rows, so counting rendered rows
// would grow the requested window every time the socket opens.
async function readHistoryWindow(
  load: PendingHistory,
  before: number | undefined,
  capacity: number,
  expectedEpoch?: string,
): Promise<SessionHistoryPage> {
  const {
    sessionId,
    controller: { signal },
  } = load
  async function read(cursor: number | undefined, limit: number) {
    const detail = await getSessionHistory(sessionId, cursor, limit, signal)
    signal.throwIfAborted()
    return toHistoryPage(detail, limit)
  }
  const pages: SessionHistoryPage[] = []
  let loaded = 0
  let cursor = before
  do {
    const limit = Math.min(maxPageSize, capacity - loaded)
    const page = await read(cursor, limit)
    if (historyRewritten(expectedEpoch, page.history.epoch)) {
      return read(undefined, Math.min(capacity, maxPageSize))
    }
    expectedEpoch = page.history.epoch
    if (cursor !== undefined && page.history.before >= cursor)
      throw new Error("History cursor did not advance")
    pages.push(page)
    loaded += limit
    cursor = page.history.before
  } while (cursor > 0 && loaded < capacity)
  if (pages.length === 1) return pages[0]
  const oldest = pages[pages.length - 1]
  return {
    ...pages[0],
    turns: pages.flatMap((page) => page.turns ?? []),
    messages: pages.reverse().flatMap((page) => page.messages),
    history: { ...oldest.history, limit: loaded },
  }
}

export function loadSessionMessages(
  sessionId: string,
  {
    before,
    limit = emptyHistory.limit,
    epoch,
  }: Partial<Pick<HistoryWindow, "before" | "limit" | "epoch">> = {},
): Promise<SessionHistoryPage> {
  const key = JSON.stringify([sessionId, before, limit, epoch])
  const pending = pendingHistoryLoads.get(key)
  if (pending?.promise) return pending.promise
  const load = beginHistoryLoad(key, sessionId)
  load.promise = readHistoryWindow(load, before, limit, epoch)
    .then((page) => {
      load.controller.signal.throwIfAborted()
      return applyHistoryChanges(page, load.changes)
    })
    .finally(() => finishHistoryLoad(key, load))
  return load.promise
}

// Each subscription owns one fresh read, independent of any older socket.
// Newer subscriptions supersede unfinished reads for the same conversation.
export async function refreshHistoryWindow(
  sessionId: string,
  initial: SessionHistoryPage,
  current: () => SessionHistoryPage | undefined,
  publish: (next: SessionHistoryPage) => void,
) {
  const key = "refresh:" + sessionId
  const load = beginHistoryLoad(key, sessionId)
  let base = initial
  try {
    for (;;) {
      const page = await readHistoryWindow(load, undefined, base.history.limit)
      if (pendingHistoryLoads.get(key) !== load) return
      const live = current()
      if (!live) return
      if (live.history !== base.history) {
        // A reset owns the window. A previous-page load extends it.
        if (
          live.history.limit <= base.history.limit ||
          live.history.epoch !== base.history.epoch
        )
          return
        if (
          page.history.before !== base.history.before ||
          historyRewritten(base.history.epoch, page.history.epoch)
        ) {
          // Read enough groups to bridge a boundary moved by offline sends.
          base = live
          continue
        }
        const earlier = live.messages.filter(
          (row) =>
            row.historyIndex !== undefined &&
            row.historyIndex < base.history.start,
        )
        page.messages = [...earlier, ...page.messages]
        page.history = { ...live.history }
      }
      publish(
        mergeHistoryPage(
          applyHistoryChanges(page, load.changes),
          live,
          base.messages,
        ),
      )
      return
    }
  } catch (error) {
    if (!load.controller.signal.aborted) throw error
  } finally {
    finishHistoryLoad(key, load)
  }
}

// HTTP owns the order. New live revisions keep their content and inherit the
// stored position, even when the attachment URL or the client clock changes.
export function mergeHistoryMessages(
  historyMessages: ChatMessage[],
  currentMessages: ChatMessage[],
  atRequest: readonly ChatMessage[] = [],
  direction: "latest" | "older" = "latest",
  activeTurnId?: string,
): ChatMessage[] {
  const baseline = new Map(atRequest.map((row) => [row.id, row]))
  const remaining = new Map(currentMessages.map((row) => [row.id, row]))
  const merged: ChatMessage[] = []
  for (const row of historyMessages) {
    const live = remaining.get(row.id)
    const prior = baseline.get(row.id)
    if (prior && !live) continue
    remaining.delete(row.id)
    // The journal owns complete arguments and terminal results, even if
    // the run finished while the socket was still streaming arguments.
    if (live?.toolCalls && row.toolCalls) {
      const active = activeTurnId && live.turnId === activeTurnId
      const progress = new Map(live.toolCalls.map((call) => [call.id, call]))
      const toolCalls = row.toolCalls.map((call) => {
        if (!call.id || (call.state && call.state !== "recorded")) return call
        const current = progress.get(call.id)
        if (!current?.state || current.state === "recorded") return call
        if (!active && (current.state === "run" || live === prior)) return call
        return { ...call, output: current.output, state: current.state }
      })
      merged.push({ ...row, toolCalls })
      continue
    }
    if (live?.genui)
      merged.push({
        ...live,
        historyIndex: row.historyIndex,
        autoExpand: false,
      })
    else if (
      !live ||
      live === prior ||
      live.role === "user" ||
      live.delivery === "streaming"
    )
      merged.push(row)
    else
      merged.push(
        row.historyIndex === undefined
          ? live
          : { ...live, historyIndex: row.historyIndex, delivery: "stored" },
      )
  }
  for (const row of remaining.values()) {
    if (
      (row.genui && row.historyIndex === undefined) ||
      direction === "older" ||
      baseline.get(row.id) !== row ||
      localInput(row) ||
      (activeTurnId && row.turnId === activeTurnId) ||
      row.delivery === "temporary"
    ) {
      merged.push(row)
    }
  }
  return merged
}

// An older page extends the loaded window. A refresh replaces its persisted
// rows. In-flight edits and local messages retain identity across both paths.
export function mergeHistoryPage(
  page: SessionHistoryPage,
  previous: Pick<
    SplitSessionState,
    "messages" | "history" | "activeTurnId" | "genui"
  >,
  atRequest: readonly ChatMessage[],
  direction: "latest" | "older" = "latest",
) {
  if (
    direction === "older" &&
    historyRewritten(previous.history.epoch, page.history.epoch)
  )
    direction = "latest"
  const settled = page.turns?.some(
    (turn) => turn.turn_id === previous.activeTurnId,
  )
  const merged = mergeHistoryMessages(
    page.messages.map((row) => {
      const item = previous.genui?.items?.find(
        (i) => row.id === "genui:" + i.instanceId,
      )
      return item ? { ...row, genui: item } : row
    }),
    previous.messages,
    atRequest,
    direction,
    settled ? undefined : previous.activeTurnId,
  )
  return {
    messages: reconcileDelivery(merged, page.turns),
    ...(settled
      ? { activeTurnId: undefined, isTyping: false, isCompacting: false }
      : {}),
    history:
      direction === "older"
        ? {
            ...page.history,
            limit: previous.history.limit + page.history.limit,
          }
        : page.history,
    ...(direction === "latest" && page.contextUsage
      ? { contextUsage: page.contextUsage }
      : {}),
    ...(direction === "latest" && page.forkedFrom !== undefined
      ? { forkedFrom: page.forkedFrom }
      : {}),
    ...(direction === "latest" && page.forkIndex !== undefined
      ? { forkIndex: page.forkIndex }
      : {}),
  }
}
