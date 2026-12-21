import { atom, getDefaultStore } from "jotai"
import { atomWithStorage } from "jotai/utils"

import type { TurnReceipt } from "@/api/sessions"
import {
  getInitialActiveSessionId,
  writeStoredSessionId,
} from "@/features/chat/state"

export interface ChatAttachment {
  type: "image" | "audio" | "video" | "file"
  url: string
  filename?: string
  contentType?: string
}

export interface ChatToolCallFunction {
  name?: string
  arguments?: string
}

export interface ChatToolCallExtraContent {
  toolFeedbackExplanation?: string
}

export interface ChatToolCall {
  id?: string
  type?: string
  function?: ChatToolCallFunction
  extraContent?: ChatToolCallExtraContent
  input?: string
  output?: string
  state?: string
}

export type AssistantMessageKind =
  | "normal"
  | "thought"
  | "tool_calls"
  | "tool_feedback"
  | "approval"
  | "approval_notice"
  | "model_failover"

export type ChatApprovalStatus = "approved" | "denied" | "expired" | "cancelled"

export interface ChatApproval {
  token: string
  command?: string
  reason?: string
  expiresAt?: number
  status?: ChatApprovalStatus
}

export interface ChatModelFailoverFailure {
  provider?: string
  model?: string
  display_name?: string
  reason?: string
  status?: number
  message?: string
  skipped?: boolean
  duration_ms?: number
}

export interface ChatModelFailover {
  failures: ChatModelFailoverFailure[]
  fallback_provider?: string
  fallback_model?: string
  fallback_display_name?: string
  exhausted?: boolean
}

// Transport acknowledgements only establish acceptance. The journal owns
// completed messages; pending sends and active controls survive a refresh.
export type MessageDelivery =
  | "pending"
  | "unconfirmed"
  | "accepted"
  | "streaming"
  | "live"
  | "stored"
  | "temporary"
  | "cancelled"

export interface ChatMessage {
  genui?: import("@/features/genui/types").Item
  preview?: boolean
  interactionId?: string
  autoExpand?: boolean
  id: string
  turnId?: string
  parentMessageId?: string
  steered?: boolean
  turnElapsedMs?: number
  stream?: boolean
  /** Display position for scroll anchors. Paging uses the journal cursor. */
  historyIndex?: number
  delivery?: MessageDelivery
  role: "user" | "assistant"
  content: string
  timestamp: number | string
  kind?: AssistantMessageKind
  /** Immediate controls do not start a conversation turn. */
  control?: "approval_reply" | "stop"
  modelName?: string
  attachments?: ChatAttachment[]
  toolCalls?: ChatToolCall[]
  usage?: TokenUsage
  approval?: ChatApproval
  failover?: ChatModelFailover
}

export interface TokenUsage {
  input_tokens?: number
  output_tokens?: number
  total_tokens: number
  cache_read_tokens?: number
  cache_creation_tokens?: number
  /** Number of LLM calls aggregated into the turn totals. */
  requests?: number
  /** Prompt size of the last LLM call (the context currently in the window). */
  context_tokens?: number
  /** Provider time of the turn's LLM calls, excluding tool execution. */
  duration_ms?: number
  /** Wall-clock time from the start of the turn to its final response. */
  elapsed_ms?: number
  /** Wall-clock time spent executing tools during the turn. */
  tool_duration_ms?: number
  /** Number of tool calls executed during the turn. */
  tool_calls?: number
  /** Average time to first token across successful streaming model calls. */
  average_ttft_ms?: number
  /** Absolute turn cost in USD when the backend reports it. */
  cost_usd?: number
}

export interface ContextUsage {
  used_tokens: number
  total_tokens: number
  history_tokens?: number
  compress_at_tokens: number
  summarize_at_tokens?: number
  used_percent: number
}

// CompactionMarker records a completed context compaction in the current
// in-memory transcript. afterMessageId anchors the divider after the last
// message that existed when the compaction finished, so later messages appear
// below it. Markers are ephemeral: they are not persisted in session history.
export interface CompactionMarker {
  id: string
  afterMessageId?: string
}

export type ConnectionState =
  "disconnected" | "connecting" | "connected" | "error"

export interface HistoryWindow {
  /** Changes on truncation or replacement, and stays stable on append. */
  epoch?: string
  /** First display row, for search and fork navigation. */
  start: number
  /** Exclusive journal cursor, zero at the beginning. */
  before: number
  /** Capacity in record groups, independent of expanded display rows. */
  limit: number
}

export const emptyHistory: HistoryWindow = { start: 0, before: 0, limit: 50 }

export interface SessionHistoryPage {
  messages: ChatMessage[]
  turns?: TurnReceipt[]
  history: HistoryWindow
  contextUsage?: ContextUsage
  forkedFrom?: string
  forkIndex?: number
}

export interface SplitSessionState extends SessionHistoryPage {
  genui?: import("@/features/genui/types").Snapshot
  activeTurnId?: string
  isTyping: boolean
  isCompacting: boolean
  compactionMarkers: CompactionMarker[]
  historyLoaded?: boolean
  historyLoadError?: boolean
}

export interface ChatStoreState extends SplitSessionState {
  connectionState: ConnectionState
  activeSessionId: string
  hasHydratedActiveSession: boolean
}

export const splitConversationsAtom = atomWithStorage<string[][]>(
  "picoclaw:split-conversations",
  [],
  undefined,
  { getOnInit: true },
)
export type SplitLayout = "columns" | "rows" | "grid" | "bsp" | "main-stack"
export interface SplitLayoutSizes {
  columns: number[]
  rows: number[]
}
export const splitLayoutsAtom = atomWithStorage<Record<string, SplitLayout>>(
  "picoclaw:split-layouts",
  {},
  undefined,
  { getOnInit: true },
)
export const splitLayoutSizesAtom = atomWithStorage<
  Record<string, SplitLayoutSizes>
>("picoclaw:split-layout-sizes", {}, undefined, { getOnInit: true })
export const splitSessionStatesAtom = atom<Record<string, SplitSessionState>>(
  {},
)
export const sessionTitleRevisionAtom = atom(0)
export const sessionTitlesAtom = atom<Record<string, string>>({})
export const unreadSessionIdsAtom = atom<Set<string>>(new Set<string>())
export const sessionRunningAtom = atom<Record<string, boolean>>({})
// Start time (epoch milliseconds) of the current turn for each running session.
export const sessionStartedAtAtom = atom<Record<string, number>>({})

export interface ComposerInsertion {
  text: string
}

// Set by the command palette to drop a slash command into the composer. The
// chat page consumes the request and clears it once the input is updated.
export const composerInsertionAtom = atom<ComposerInsertion | null>(null)

interface ChatDraft {
  input: string
  attachments: ChatAttachment[]
}

export const chatDraftsAtom = atom(new Map<string, ChatDraft>())
export const emptyDraft: ChatDraft = { input: "", attachments: [] }

// File reads can finish in a different pane. Capture the session ID at the
// start of the action and apply the result to that session's latest draft.
export function updateChatDraft(
  id: string,
  change?: (draft: ChatDraft) => ChatDraft,
) {
  store.set(chatDraftsAtom, (drafts) => {
    const next = change?.(drafts.get(id) ?? emptyDraft)
    const updated = new Map(drafts)
    if (next && (next.input || next.attachments.length)) updated.set(id, next)
    else updated.delete(id)
    return updated
  })
}

// Bumped whenever the chat composer should take focus, e.g. after starting a
// new conversation.
export const composerFocusSignalAtom = atom(0)

export interface PendingScrollTarget {
  sessionId: string
  messageIndex: number
}

// Set when a conversation search result is opened so the chat view can load
// back to that message and scroll it into view.
export const pendingScrollTargetAtom = atom<PendingScrollTarget | null>(null)

type ChatStorePatch = Partial<ChatStoreState>

// Only conversation data moves between panes. Connection and hydration
// state belong to the currently selected view.
export function sessionState(
  page?: Partial<SplitSessionState>,
): SplitSessionState {
  return {
    messages: page?.messages ?? [],
    history: page?.history ?? emptyHistory,
    contextUsage: page?.contextUsage,
    forkedFrom: page?.forkedFrom,
    forkIndex: page?.forkIndex,
    historyLoaded: page?.historyLoaded ?? Boolean(page),
    historyLoadError: page?.historyLoadError ?? false,
    genui: page?.genui,
    activeTurnId: page?.activeTurnId,
    isTyping: page?.isTyping ?? false,
    isCompacting: page?.isCompacting ?? false,
    compactionMarkers: page?.compactionMarkers ?? [],
  }
}

export const chatAtom = atom<ChatStoreState>({
  ...sessionState(),
  activeSessionId: getInitialActiveSessionId(),
  connectionState: "disconnected",
  hasHydratedActiveSession: false,
})

const store = getDefaultStore()

export function invalidateSessionTitles() {
  store.set(sessionTitleRevisionAtom, (revision) => revision + 1)
}

export function markSessionUnread(sessionId: string) {
  if (!sessionId || getChatState().activeSessionId === sessionId) {
    return
  }

  store.set(unreadSessionIdsAtom, (current) => {
    if (current.has(sessionId)) return current
    const next = new Set(current)
    next.add(sessionId)
    return next
  })
}

export function markSessionRead(sessionId: string) {
  store.set(unreadSessionIdsAtom, (current) => {
    if (!current.has(sessionId)) return current
    const next = new Set(current)
    next.delete(sessionId)
    return next
  })
}

export function setSessionRunning(
  sessionId: string,
  isRunning: boolean,
  startedAt?: number,
) {
  if (!sessionId) return

  store.set(sessionRunningAtom, (current) => {
    if (Boolean(current[sessionId]) === isRunning) return current
    const next = { ...current }
    if (isRunning) {
      next[sessionId] = true
    } else {
      delete next[sessionId]
    }
    return next
  })
  store.set(sessionStartedAtAtom, (current) => {
    if (!isRunning) {
      if (!(sessionId in current)) return current
      const next = { ...current }
      delete next[sessionId]
      return next
    }
    const nextStart = startedAt ?? current[sessionId] ?? Date.now()
    if (current[sessionId] === nextStart) return current
    return { ...current, [sessionId]: nextStart }
  })
}

export function clearSessionRunning(keep?: (id: string) => boolean) {
  function retained<T>(current: Record<string, T>) {
    if (!keep) return {}
    return Object.fromEntries(
      Object.entries(current).filter(([id]) => keep(id)),
    )
  }
  store.set(sessionRunningAtom, retained)
  store.set(sessionStartedAtAtom, retained)
}

export function getSplitSessionStates() {
  return store.get(splitSessionStatesAtom)
}

export function getSessionState(
  sessionId: string,
): SplitSessionState | undefined {
  const active = getChatState()
  return active.activeSessionId === sessionId
    ? active
    : getSplitSessionStates()[sessionId]
}

export type SessionPatch =
  | Partial<SplitSessionState>
  | ((prev: SplitSessionState) => Partial<SplitSessionState>)

export function setSplitSessionState(id: string, state: SplitSessionState) {
  store.set(splitSessionStatesAtom, (states) => ({ ...states, [id]: state }))
}

// Late deliveries must not recreate a closed pane.
export function updateSessionState(id: string, patch: SessionPatch) {
  if (getChatState().activeSessionId === id) {
    updateChatStore(patch)
    return
  }
  store.set(splitSessionStatesAtom, (states) => {
    const prev = states[id]
    if (!prev) return states
    const change = typeof patch === "function" ? patch(prev) : patch
    if (Object.keys(change).length === 0) return states
    return { ...states, [id]: { ...prev, ...change } }
  })
}

export function removeSplitSessionState(sessionId: string) {
  store.set(splitSessionStatesAtom, (states) => {
    if (!(sessionId in states)) return states
    const next = { ...states }
    delete next[sessionId]
    return next
  })
}

export function pruneSplitSessionStates(keepSessionIds: ReadonlySet<string>) {
  store.set(splitSessionStatesAtom, (states) => {
    let changed = false
    const next: Record<string, SplitSessionState> = {}
    for (const [id, value] of Object.entries(states)) {
      if (keepSessionIds.has(id)) {
        next[id] = value
      } else {
        changed = true
      }
    }
    return changed ? next : states
  })
}

export function clearSplitSessionStates() {
  store.set(splitSessionStatesAtom, (states) =>
    Object.keys(states).length === 0 ? states : {},
  )
}

export function getChatState() {
  return store.get(chatAtom)
}

export function updateChatStore(
  patch:
    | ChatStorePatch
    | ((prev: ChatStoreState) => ChatStorePatch | ChatStoreState),
) {
  store.set(chatAtom, (prev) => {
    const nextPatch = typeof patch === "function" ? patch(prev) : patch
    const next = { ...prev, ...nextPatch }

    if (next.activeSessionId !== prev.activeSessionId) {
      writeStoredSessionId(next.activeSessionId)
    }

    return next
  })
}
