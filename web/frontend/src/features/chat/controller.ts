import { getDefaultStore } from "jotai"
import { toast } from "sonner"

import { isExecApprovalReply } from "@/features/chat/approval"
import {
  cancelHistoryLoads,
  loadSessionMessages,
  mergeHistoryPage,
  refreshHistoryWindow,
} from "@/features/chat/history"
import {
  handlePicoActivityMessage,
  handlePicoMessage,
} from "@/features/chat/protocol"
import {
  mergeSplitConversations,
  splitGroupKey,
} from "@/features/chat/split-groups"
import {
  clearStoredSessionId,
  generateSessionId,
  readStoredSessionId,
} from "@/features/chat/state"
import { createPicoSocket } from "@/features/chat/websocket"
import i18n from "@/i18n"
import {
  type ChatAttachment,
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
      (page) =>
        updateSessionState(id, {
          ...page,
          historyLoaded: true,
          historyLoadError: false,
        }),
    )
  } catch (error) {
    console.error("Failed to resync session history:", error)
  }
}

function sessionSocket(id: string): Socket {
  const existing = sockets.get(id)
  if (existing) return existing
  const owner = createPicoSocket(
    "session_id=" + encodeURIComponent(id),
    (message) => handlePicoMessage(message, id),
    (state) => {
      if (id === activeId()) updateChatStore({ connectionState: state })
      if (state === "connected") {
        void refreshSession(id, owner)
      } else if (state !== "connecting") {
        updateSessionState(id, { isTyping: false, isCompacting: false })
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

async function openPeer(id: string, owner: Socket) {
  let state: SplitSessionState
  try {
    state = sessionState(await loadSessionMessages(id))
  } catch (error) {
    if (cancelled(error)) return
    console.error("Failed to load split conversation history:", error)
    state = {
      ...sessionState(),
      history: { ...emptyHistory },
      historyLoadError: true,
    }
  }
  if (sockets.get(id) !== owner || getSessionState(id)) return
  setSplitSessionState(id, state)
  if (gatewayRunning()) owner.connect()
}

// Only changes to the gateway, the selected conversation or its split group
// affect subscriptions. Incoming messages never rebuild the connection list.
function syncSessions() {
  const active = activeId()
  const peers = new Set(groupFor(active))
  peers.delete(active)
  for (const id of sockets.keys()) {
    if (id !== active && !peers.has(id)) releaseSession(id)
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

export function sendChatMessage({
  content,
  attachments = [],
  stream = true,
  sessionId = activeId(),
}: SendChatMessageInput) {
  const socket = sockets.get(sessionId)?.current
  if (
    !socket ||
    socket.readyState !== WebSocket.OPEN ||
    !getSessionState(sessionId)
  )
    return false

  const text = content.trim()
  const files = attachments
    .filter((file) => file.url)
    .map((file) => ({ ...file }))
  if (!text && !files.length) return false
  const id = `msg-${generateSessionId()}`
  try {
    socket.send(
      JSON.stringify({
        type: "message.send",
        id,
        payload: {
          client_msg_id: id,
          content: text,
          stream,
          attachments: files.map(({ type, filename, contentType, url }) => ({
            type,
            filename,
            content_type: contentType,
            url,
          })),
        },
      }),
    )
  } catch (error) {
    console.error("Failed to send pico message:", error)
    return false
  }

  // Sending is synchronous. Publish the optimistic row only once the socket
  // accepted the frame, so a failed /stop cannot end a different turn.
  const now = Date.now()
  updateSessionState(sessionId, (prev) => ({
    messages: [
      ...prev.messages,
      {
        id,
        role: "user",
        delivery: "pending",
        content: text,
        ...(isExecApprovalReply(text) ? { control: "approval_reply" } : {}),
        attachments: files.length ? files : undefined,
        timestamp: now,
      },
    ],
    isTyping: true,
    isCompacting: false,
  }))
  setSessionRunning(sessionId, true, now)
  return true
}

function activate(id: string, next: SplitSessionState) {
  const previous = getChatState()
  if (!groupFor(id)?.includes(previous.activeSessionId)) {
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
      activate(id, sessionState(page))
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
  store.set(chatDraftsAtom, new Map())
  clearSplitSessionStates()
  clearSessionRunning()
  updateChatStore({
    connectionState: "disconnected",
    isTyping: false,
    isCompacting: false,
  })
}
