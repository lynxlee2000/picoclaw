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
  const load = {
    sessionId,
    controller: new AbortController(),
    changes: new Map(),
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
type HistoryChanges = Map<string, Map<string, ToolResultPayload> | null>

export function recordHistoryDeletion(sessionId: string, id: string) {
  for (const load of pendingHistoryLoads.values()) {
    if (load.sessionId === sessionId) load.changes.set(id, null)
  }
}

export function recordHistoryToolResult(
  sessionId: string,
  update: ToolResultPayload,
) {
  const id = update.batchId
  for (const load of pendingHistoryLoads.values()) {
    if (load.sessionId !== sessionId) continue
    const batch = load.changes.get(id)
    if (batch === null) continue
    // A delayed preview must never replace a completed result while the
    // history page is still loading.
    const prior = batch?.get(update.toolCallId)?.state
    if (
      update.state === "run" &&
      prior &&
      prior !== "run" &&
      prior !== "recorded"
    )
      continue
    if (batch) batch.set(update.toolCallId, update)
    else load.changes.set(id, new Map([[update.toolCallId, update]]))
  }
}

function applyHistoryChanges(
  page: SessionHistoryPage,
  changes: HistoryChanges,
) {
  if (changes.size === 0) return page
  const messages: ChatMessage[] = []
  for (const row of page.messages) {
    const batch = changes.get(row.id)
    if (batch === null) continue
    let current = row
    if (batch)
      for (const result of batch.values())
        current = applyToolResult(current, result)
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

function toHistoryPage(
  detail: SessionDetail,
  limit: number,
): SessionHistoryPage {
  const contextUsage = parseContextUsage(detail.context_usage)

  return {
    messages: detail.messages.map((message, index) => {
      const attachments = toChatAttachments({
        media: message.media,
        attachments: message.attachments,
      })
      const usage = parseTokenUsage({ usage: message.usage })

      return {
        id: message.id,
        ...(message.turn_id ? { turnId: message.turn_id } : {}),
        delivery: "stored" as const,
        historyIndex: detail.start + index,
        role: message.role,
        content: message.content,
        kind:
          message.role === "assistant" ? (message.kind ?? "normal") : undefined,
        modelName: message.model_name,
        toolCalls:
          message.role === "assistant"
            ? parseToolCallsValue(message.tool_calls)
            : undefined,
        attachments,
        ...(usage ? { usage } : {}),
        timestamp: message.created_at ?? detail.updated,
      }
    }),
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
    // A running batch is journaled before its individual tool results.
    // Preserve progress only for calls still missing a terminal result.
    if (
      activeTurnId &&
      live?.turnId === activeTurnId &&
      live.toolCalls &&
      row.toolCalls
    ) {
      const progress = new Map(live.toolCalls.map((call) => [call.id, call]))
      const toolCalls = row.toolCalls.map((call) => {
        if (!call.id || (call.state && call.state !== "recorded")) return call
        const current = progress.get(call.id)
        if (!current?.state) return call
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
    else if (!live || live === prior || live.role === "user") merged.push(row)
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
