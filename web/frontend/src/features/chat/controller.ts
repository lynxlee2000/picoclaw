import type { ContentPart, RunAgentInput } from "@ag-ui/core"
import { getDefaultStore } from "jotai"
import { toast } from "sonner"

import { isExecApprovalReply } from "@/features/chat/approval"
import {
  clearChatInputs,
  disconnectedInput,
  parkChatInputs,
  takeChatInputs,
} from "@/features/chat/delivery"
import {
  cancelHistoryLoads,
  loadSessionMessages,
  mergeHistoryPage,
  recordHistoryToolResult,
  refreshHistoryWindow,
} from "@/features/chat/history"
import {
  handlePicoActivityMessage,
  handleStreamFrame,
} from "@/features/chat/protocol"
import {
  mergeSplitConversations,
  splitGroupKey,
} from "@/features/chat/split-groups"
import {
  clearStoredSessionId,
  generateSessionId,
  readStoredSessionId,
  writeStoredSessionId,
} from "@/features/chat/state"
import { createPicoSocket } from "@/features/chat/websocket"
import i18n from "@/i18n"
import {
  type ChatAttachment,
  type ChatMessage,
  type SessionHistoryPage,
  type SplitLayout,
  type SplitSessionState,
  chatDraftsAtom,
  clearSessionRunning,
  clearSplitSessionStates,
  composerFocusSignalAtom,
  emptyHistory,
  getChatState,
  getSessionState,
  getSplitSessionStates,
  markSessionRead,
  pruneSplitSessionStates,
  removeSplitSessionState,
  sessionState,
  setSessionRunning,
  setSplitSessionState,
  splitConversationsAtom,
  splitLayoutsAtom,
  updateChatStore,
  updateSessionState,
} from "@/store/chat"
import { gatewayAtom } from "@/store/gateway"

import { mcpID } from "../a2ui/protocol"
import type { StreamFrame } from "./agui-protocol"
import { GatewayAgent } from "./gateway-agent"

const store = getDefaultStore()
const gatewayRunning = () => store.get(gatewayAtom).status === "running"
const activeId = () => getChatState().activeSessionId
const groupFor = (id: string) =>
  store.get(splitConversationsAtom).find((group) => group.includes(id))
const cancelled = (error: unknown) =>
  error instanceof DOMException && error.name === "AbortError"

// A socket belongs to the conversation. Focusing another pane moves only
// the displayed state, never the socket, its timers or an in-flight refresh.
type Socket = ReturnType<typeof createPicoSocket>
const sockets = new Map<string, Socket>()
const activity = createPicoSocket(
  "all_sessions=1",
  handlePicoActivityMessage,
  (state) => {
    if (state === "connected" || state === "connecting") return
    clearSessionRunning((id) => sockets.get(id)?.state === "connected")
  },
)

let unsubscribe: (() => void) | undefined
let pendingSwitch: { id: string } | undefined

// A failed navigation must not invalidate the visible chat's pending reads.
interface ActiveReads {
  restore?: Promise<void>
  older?: Promise<boolean>
}
let reads: ActiveReads = {}

async function refreshSession(id: string, owner: Socket) {
  const initial = getSessionState(id)
  if (
    !initial ||
    (!initial.historyLoadError &&
      !initial.historyLoaded &&
      !initial.messages.length &&
      !initial.history.before)
  )
    return
  const socket = owner.current
  try {
    await refreshHistoryWindow(
      id,
      initial,
      () =>
        sockets.get(id) === owner && owner.current === socket
          ? getSessionState(id)
          : undefined,
      (page) => {
        updateSessionState(id, {
          ...page,
          historyLoaded: true,
          historyLoadError: false,
        })
        if (
          socket &&
          owner.current === socket &&
          socket.readyState === WebSocket.OPEN
        ) {
          recoverSends(id, socket)
        }
      },
    )
  } catch (error) {
    console.error("Failed to resync session history:", error)
  }
}

function sessionSocket(id: string): Socket {
  const existing = sockets.get(id)
  if (existing) return existing
  const agent = new GatewayAgent({ threadId: id })
  let pending: Promise<void> | undefined
  const owner = createPicoSocket(
    "session_id=" + encodeURIComponent(id),
    (message) => {
      const socket = owner.current
      const connected = () =>
        owner.current === socket && sockets.get(id) === owner
      // An HTTP page may finish before an earlier SDK delta drains. Save
      // this result for in-flight reads now, without reordering UI updates.
      if (
        pending &&
        connected() &&
        message.type === "TOOL_CALL_RESULT" &&
        message.toolCallId &&
        typeof message.content === "string" &&
        (!message.metadata?.sessionId || message.metadata.sessionId === id)
      ) {
        recordHistoryToolResult(id, {
          turnId: message.metadata?.turnId,
          toolCallId: message.toolCallId,
          state: message.metadata?.state ?? "done",
          output: message.content,
        })
      }
      const apply = () => {
        if (!connected()) return
        const applied = handleStreamFrame(message, agent, connected)
        if (applied === "resync") {
          owner.forceReconnect()
          return
        }
        return applied
      }
      // AG-UI subscribers are asynchronous. Preserve ordering across control
      // frames, stream deltas and terminal receipts on this pane only.
      const work = pending ? pending.then(apply) : apply()
      if (!work) return
      const tail = work
        .catch((error) => {
          console.error("Failed to apply AG-UI frame", error)
          if (connected()) owner.forceReconnect()
        })
        .finally(() => {
          if (pending === tail) pending = undefined
        })
      pending = tail
    },
    (state, activeSurfaceIds) => {
      if (id === activeId()) updateChatStore({ connectionState: state })
      if (state === "connected") {
        // Keep live processors (and form edits) when a reconnect confirms
        // their ownership. An omitted inventory says nothing about deletion.
        if (Array.isArray(activeSurfaceIds)) {
          const current = new Set(
            activeSurfaceIds.map((surfaceId) => "surface:" + surfaceId),
          )
          updateSessionState(id, (prev) => ({
            messages: prev.messages.filter(
              (row) => !row.a2ui || current.has(row.id),
            ),
          }))
        }
        void refreshSession(id, owner)
      } else if (state !== "connecting") {
        window.dispatchEvent(
          new CustomEvent("pico-mcp-failure", { detail: { sessionId: id } }),
        )
        updateSessionState(id, (prev) => ({
          messages: prev.messages.map(disconnectedInput),
          isTyping: false,
          isCompacting: false,
        }))
        if (activity.state !== "connected") setSessionRunning(id, false)
      }
    },
  )
  sockets.set(id, owner)
  return owner
}

function releaseSession(id: string) {
  sockets.get(id)?.close()
  sockets.delete(id)
  cancelHistoryLoads(id)
}

export function connectChat() {
  const current = getChatState()
  if (!gatewayRunning() || !current.hasHydratedActiveSession) return
  const socket = sessionSocket(current.activeSessionId)
  socket.reconnect()
  if (getChatState().connectionState !== socket.state) {
    updateChatStore({ connectionState: socket.state })
  }
}

export function disconnectChat() {
  releaseSession(activeId())
  updateChatStore({
    connectionState: "disconnected",
    isTyping: false,
    isCompacting: false,
  })
}

function restoredSession(id: string, page?: SessionHistoryPage) {
  const messages = takeChatInputs(id)
  if (!page) {
    return sessionState({
      messages,
      history: { ...emptyHistory },
      historyLoaded: false,
      historyLoadError: true,
    })
  }
  return sessionState({
    ...page,
    ...mergeHistoryPage(page, { messages, history: page.history }, messages),
  })
}

async function openPeer(id: string, owner: Socket) {
  let page: SessionHistoryPage | undefined
  try {
    page = await loadSessionMessages(id)
  } catch (error) {
    if (cancelled(error)) return
    console.error("Failed to load split conversation history:", error)
  }
  if (sockets.get(id) !== owner || getSessionState(id)) return
  setSplitSessionState(id, restoredSession(id, page))
  if (gatewayRunning()) owner.connect()
}

// Only changes to the gateway, the selected conversation or its split group
// affect subscriptions. Incoming messages never rebuild the connection list.
function syncSessions() {
  const active = activeId()
  const peers = new Set(groupFor(active))
  peers.delete(active)
  for (const id of sockets.keys()) {
    if (id !== active && !peers.has(id)) {
      const previous = getSplitSessionStates()[id]
      if (previous) parkChatInputs(id, previous.messages)
      releaseSession(id)
    }
  }
  pruneSplitSessionStates(peers)

  const running = gatewayRunning()
  if (running) {
    activity.connect()
    connectChat()
  } else {
    activity.close()
    for (const socket of sockets.values()) socket.close()
    clearSessionRunning()
  }

  for (const id of peers) {
    const existing = sockets.get(id)
    const socket = existing ?? sessionSocket(id)
    if (!getSplitSessionStates()[id]) {
      if (!existing) void openPeer(id, socket)
    } else if (running) {
      socket.connect()
    }
  }
}

function reconnectNow() {
  if (!gatewayRunning()) return
  activity.reconnect()
  for (const [id, socket] of sockets) {
    if (!getSessionState(id)) continue
    socket.reconnect()
    // Sleep or a network change can leave a socket looking open while it
    // missed frames. A subsequent open will supersede this snapshot.
    void refreshSession(id, socket)
  }
}

export function hydrateActiveSession(): Promise<void> {
  const state = getChatState()
  if (state.hasHydratedActiveSession) return Promise.resolve()
  const id = state.activeSessionId
  if (id !== readStoredSessionId()) {
    updateChatStore({ hasHydratedActiveSession: true })
    return Promise.resolve()
  }

  const active = reads
  if (active.restore) return active.restore
  active.restore = loadSessionMessages(id)
    .then((page) => {
      const current = getChatState()
      if (reads !== active || current.activeSessionId !== id) return
      updateChatStore({
        ...mergeHistoryPage(page, current, state.messages),
        hasHydratedActiveSession: true,
        historyLoaded: true,
        historyLoadError: false,
        ...(current.contextUsage ? { contextUsage: current.contextUsage } : {}),
      })
    })
    .catch((error) => {
      if (cancelled(error) || reads !== active || activeId() !== id) return
      console.error("Failed to restore last session history:", error)
      if (
        !getChatState().messages.length &&
        error instanceof Error &&
        /\b404\b/.test(error.message)
      ) {
        clearStoredSessionId()
      }
      updateChatStore({
        hasHydratedActiveSession: true,
        history: { ...getChatState().history },
        historyLoaded: false,
        historyLoadError: true,
      })
    })
    .finally(() => {
      active.restore = undefined
      if (reads === active && unsubscribe) connectChat()
    })
  return active.restore
}

async function readOlderPage(
  id: string,
  active: ActiveReads,
): Promise<boolean> {
  while (reads === active) {
    const state = getChatState()
    const { before, epoch } = state.history
    if (state.activeSessionId !== id || !before) return false
    const page = await loadSessionMessages(id, { before, epoch })
    const current = getChatState()
    if (
      reads !== active ||
      current.activeSessionId !== id ||
      current.history.epoch !== epoch
    )
      return false
    // A refresh may have moved the boundary while we were fetching.
    if (current.history.before !== before) continue
    updateChatStore(mergeHistoryPage(page, current, state.messages, "older"))
    return true
  }
  return false
}

export function loadOlderChatHistory(id: string): Promise<boolean> {
  if (id !== activeId()) return Promise.resolve(false)
  const active = reads
  active.older ??= readOlderPage(id, active)
    .catch((error) => {
      if (!cancelled(error))
        console.error("Failed to load older session messages:", error)
      return false
    })
    .finally(() => {
      active.older = undefined
    })
  return active.older
}

interface SendChatMessageInput {
  content: string
  attachments?: ChatAttachment[]
  stream?: boolean
  sessionId?: string
}

// One encoder for initial sends and reconnects. A transport retry must use
// the original id, attachments and streaming preference.
function writeInput(socket: WebSocket, threadId: string, row: ChatMessage) {
  try {
    const parts: ContentPart[] = []
    if (row.content) parts.push({ type: "text", text: row.content })
    for (const file of row.attachments ?? []) {
      const separator = file.url.indexOf(";base64,")
      if (!file.url.startsWith("data:") || separator < 6)
        throw Error("Expected an inline file")
      const mimeType = file.url.slice(5, separator)
      parts.push({
        type: file.type === "file" ? "document" : file.type,
        source: {
          type: "data",
          mimeType,
          value: file.url.slice(separator + 8),
        },
        metadata: { filename: file.filename ?? "" },
      })
    }
    const input: RunAgentInput = {
      threadId,
      runId: row.id,
      protocolVersion: "1.0",
      messages: [
        {
          id: row.id,
          role: "user",
          content: row.attachments?.length ? parts : row.content,
        },
      ],
      tools: [],
      context: [],
      forwardedProps: { stream: row.stream ?? true },
    }
    socket.send(JSON.stringify(input))
    return true
  } catch (error) {
    console.error("Failed to send pico message:", error)
    return false
  }
}

// Reconcile the journal first. Only recover interrupted writes within the
// Gateway receipt window. Never replay a command or an approval decision.
const receiptWindowMs = 5 * 60 * 1000
function recoverSends(id: string, socket: WebSocket) {
  const session = getSessionState(id)
  if (!session) return
  const sent = new Set<string>()
  for (const row of session.messages) {
    if (
      row.delivery !== "unconfirmed" ||
      row.role !== "user" ||
      row.id === session.activeTurnId ||
      row.control ||
      /^[!/]/.test(row.content) ||
      /^(approve|deny)$/i.test(row.content)
    )
      continue
    const age = Date.now() - Number(row.timestamp)
    if (!(age >= 0 && age < receiptWindowMs)) continue
    if (!writeInput(socket, id, row)) break
    sent.add(row.id)
  }
  if (!sent.size) return
  updateSessionState(id, (state) => ({
    messages: state.messages.map((row) =>
      sent.has(row.id) && row.delivery === "unconfirmed"
        ? { ...row, delivery: "pending" }
        : row,
    ),
    isTyping: true,
  }))
  if (!session.activeTurnId) setSessionRunning(id, true)
}

export function sendChatMessage(input: SendChatMessageInput) {
  return sendInput(input)
}

export function resendCancelledMessage(sessionId: string, id: string) {
  const row = getSessionState(sessionId)?.messages.find(
    (m) => m.id === id && m.role === "user" && m.delivery === "cancelled",
  )
  if (!row) return false
  const sent = sendInput(
    {
      sessionId,
      content: row.content,
      attachments: row.attachments,
      stream: row.stream,
    },
    id,
  )
  if (!sent) toast.error(i18n.t("chat.resendFailed"))
  return sent
}

function sendInput(
  {
    content,
    attachments = [],
    stream = true,
    sessionId = activeId(),
  }: SendChatMessageInput,
  retryId?: string,
) {
  const socket = sockets.get(sessionId)?.current
  const session = getSessionState(sessionId)
  if (!socket || socket.readyState !== WebSocket.OPEN || !session) return false

  const text = content.trim()
  const files = attachments
    .filter((file) => file.url)
    .map((file) => ({ ...file }))
  if (!text && !files.length) return false
  const row: ChatMessage = {
    id: `msg-${generateSessionId()}`,
    role: "user",
    delivery: "pending",
    ...(!stream ? { stream } : {}),
    content: text,
    ...(isExecApprovalReply(text, session.messages)
      ? { control: "approval_reply" }
      : {}),
    attachments: files.length ? files : undefined,
    timestamp: Date.now(),
  }
  if (!writeInput(socket, sessionId, row)) return false
  // A freshly generated pane has never switched sessions. Remember it on
  // first send, but never replace the active pane for a background approval.
  if (sessionId === activeId() && !readStoredSessionId())
    writeStoredSessionId(sessionId)

  // Sending is synchronous. Publish the optimistic row only once the socket
  // accepted the frame, so a failed /stop cannot end a different turn.
  updateSessionState(sessionId, (prev) => ({
    messages: [
      ...(retryId
        ? prev.messages.filter((m) => m.id !== retryId)
        : prev.messages),
      row,
    ],
    isTyping: true,
    isCompacting: false,
  }))
  if (!session.activeTurnId) setSessionRunning(sessionId, true)
  return true
}

function activate(id: string, next: SplitSessionState) {
  const previous = getChatState()
  if (!groupFor(id)?.includes(previous.activeSessionId)) {
    parkChatInputs(previous.activeSessionId, previous.messages)
    cancelHistoryLoads(previous.activeSessionId)
  } else if (previous.hasHydratedActiveSession) {
    setSplitSessionState(previous.activeSessionId, sessionState(previous))
  }
  removeSplitSessionState(id)
  reads = {}
  markSessionRead(id)
  updateChatStore({
    ...sessionState(next),
    activeSessionId: id,
    hasHydratedActiveSession: true,
    connectionState: sockets.get(id)?.state ?? "disconnected",
  })
  syncSessions()
}

function cancelSwitch(next?: string) {
  if (
    pendingSwitch &&
    pendingSwitch.id !== next &&
    !sockets.has(pendingSwitch.id)
  ) {
    cancelHistoryLoads(pendingSwitch.id)
  }
  pendingSwitch = undefined
}

export async function switchChatSession(id: string): Promise<boolean> {
  cancelSwitch(id)
  if (id === activeId()) return true
  const request = { id }
  pendingSwitch = request
  try {
    const cached = getSplitSessionStates()[id]
    if (cached && !cached.historyLoadError) {
      activate(id, cached)
      return true
    }

    const page = await loadSessionMessages(id)
    if (pendingSwitch !== request) return false
    const peer = getSplitSessionStates()[id]
    if (!peer) {
      activate(id, restoredSession(id, page))
    } else if (peer.historyLoaded && !peer.historyLoadError) {
      activate(id, peer)
    } else {
      // An already subscribed pane can receive edits while its HTTP read
      // retries. The most recent live rows must travel with the pane.
      activate(id, {
        ...peer,
        ...mergeHistoryPage(page, peer, cached?.messages ?? []),
        historyLoaded: true,
        historyLoadError: false,
      })
    }
    return true
  } catch (error) {
    if (pendingSwitch === request && !cancelled(error)) {
      console.error("Failed to load session history:", error)
      toast.error(i18n.t("chat.historyOpenFailed"))
    }
    return false
  } finally {
    if (pendingSwitch === request) pendingSwitch = undefined
  }
}

export async function newSplitChatSession(
  layout?: SplitLayout,
): Promise<string | undefined> {
  const current = activeId()
  const group = groupFor(current) ?? [current]
  if (group.length >= 4) return undefined

  cancelSwitch()
  const id = generateSessionId()
  const fresh = sessionState()
  // Give the new pane its empty state before the group subscription runs.
  // A conversation without a first message has no journal to load.
  setSplitSessionState(id, fresh)
  store.set(splitConversationsAtom, (groups) =>
    mergeSplitConversations(groups, id, current),
  )
  if (layout) {
    store.set(splitLayoutsAtom, (layouts) => ({
      ...layouts,
      [splitGroupKey([...group, id])]: layout,
    }))
  }
  activate(id, fresh)
  store.set(composerFocusSignalAtom, (signal) => signal + 1)
  return id
}

export async function newChatSession(force = false) {
  cancelSwitch()
  store.set(composerFocusSignalAtom, (signal) => signal + 1)
  const current = getChatState()
  if (
    !force &&
    !current.messages.length &&
    current.hasHydratedActiveSession &&
    !current.historyLoaded &&
    !current.historyLoadError
  )
    return undefined
  const id = generateSessionId()
  activate(id, sessionState())
  return id
}

export function initializeChatStore() {
  if (unsubscribe) return
  let status = store.get(gatewayAtom).status
  const onGateway = store.sub(gatewayAtom, () => {
    const next = store.get(gatewayAtom).status
    if (next === status) return
    status = next
    if (status === "stopped" || status === "error") {
      // Only a fully persisted pane can be rebuilt from HTTP. A new chat
      // has no journal yet and a pending send may not have reached it.
      for (const [id, peer] of Object.entries(getSplitSessionStates())) {
        if (
          !peer.historyLoaded ||
          peer.messages.some((row) => row.delivery !== "stored")
        )
          continue
        releaseSession(id)
        removeSplitSessionState(id)
      }
    }
    syncSessions()
  })
  const onGroups = store.sub(splitConversationsAtom, syncSessions)
  window.addEventListener("online", reconnectNow)
  unsubscribe = () => {
    onGateway()
    onGroups()
    window.removeEventListener("online", reconnectNow)
  }
  void hydrateActiveSession()
  syncSessions()
}

export function teardownChatStore() {
  unsubscribe?.()
  unsubscribe = undefined
  cancelSwitch()
  reads = {}
  cancelHistoryLoads()
  activity.close()
  for (const socket of sockets.values()) socket.close()
  sockets.clear()
  clearChatInputs()
  store.set(chatDraftsAtom, new Map())
  clearSplitSessionStates()
  clearSessionRunning()
  updateChatStore({
    connectionState: "disconnected",
    isTyping: false,
    isCompacting: false,
  })
}

export function submitInteraction(
  sessionId: string,
  revision: string,
  event: import("../a2ui/protocol").SurfaceAction,
) {
  const socket = sockets.get(sessionId)?.current
  const row = getSessionState(sessionId)?.messages.find(
    (m) => m.id === "surface:" + event.action.surfaceId,
  )
  const isApp = event.action.catalogId === mcpID
  if (
    !row?.a2ui ||
    row.a2ui.revision !== revision ||
    !event.action.name.trim() ||
    (!isApp && row.interactionId) ||
    socket?.readyState !== WebSocket.OPEN
  )
    return false
  const id = "msg-" + generateSessionId()
  try {
    const frame = {
      type: "interaction.submit",
      id,
      payload: {
        kind: "a2ui",
        event,
        revision,
        client_msg_id: id,
        stream: true,
      },
    } satisfies StreamFrame
    const data = JSON.stringify(frame)
    if (new TextEncoder().encode(data).length > 65536 + 4096) return false
    socket.send(data)
    if (isApp) return id
    updateSessionState(sessionId, (prev) => ({
      messages: prev.messages.map((m) =>
        m === row ? { ...m, interactionId: id } : m,
      ),
    }))
    return true
  } catch {
    return false
  }
}
