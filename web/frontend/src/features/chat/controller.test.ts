import { getDefaultStore } from "jotai"
import { toast } from "sonner"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { type SessionDetail, getSessionHistory } from "@/api/sessions"
import {
  emptyHistory,
  getChatState,
  getSplitSessionStates,
  sessionRunningAtom,
  splitConversationsAtom,
  splitSessionStatesAtom,
  updateChatStore,
} from "@/store/chat"
import { gatewayAtom } from "@/store/gateway"

import { basicID, customID, legacyCustomID, mcpID } from "../a2ui/protocol"
import {
  connectChat,
  hydrateActiveSession,
  initializeChatStore,
  loadOlderChatHistory,
  newChatSession,
  newSplitChatSession,
  resendCancelledMessage,
  sendChatMessage,
  submitInteraction,
  switchChatSession,
  teardownChatStore,
} from "./controller"
import {
  clearStoredSessionId,
  getInitialActiveSessionId,
  readStoredSessionId,
  writeStoredSessionId,
} from "./state"

vi.mock("@/api/sessions", () => ({ getSessionHistory: vi.fn() }))
vi.mock("@/i18n", () => ({ default: { t: (key: string) => key } }))
vi.mock("sonner", () => ({ toast: { error: vi.fn() } }))

const store = getDefaultStore()
const api = vi.mocked(getSessionHistory)

class MockSocket {
  static OPEN = 1
  static CONNECTING = 0
  static CLOSING = 2
  static CLOSED = 3
  static instances: MockSocket[] = []

  url: string
  readyState = MockSocket.CONNECTING
  onopen: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  send = vi.fn()
  closeCalls = 0

  constructor(url: string) {
    this.url = url
    MockSocket.instances.push(this)
  }

  open(activeSurfaceIds?: string[]) {
    this.readyState = MockSocket.OPEN
    this.onopen?.()
    const hello = JSON.parse(this.send.mock.calls[0][0])
    expect(hello.type).toBe("client.hello")
    if (this.url.includes("all_sessions=1")) {
      expect(hello.payload.capabilities.ephemeral_ui).toEqual([
        "session_activity",
      ])
      expect(
        hello.payload.capabilities.a2uiRendererCapabilities,
      ).toBeUndefined()
    } else
      expect(hello.payload.capabilities.a2uiRendererCapabilities).toEqual({
        "1.0": {
          supportedCatalogIds: [basicID, customID, mcpID, legacyCustomID],
        },
      })
    this.send.mockClear()
    this.onmessage?.({
      data: JSON.stringify({
        type: "server.hello",
        payload: { protocol_version: "3.0", activeSurfaceIds },
      }),
    })
  }

  triggerClose() {
    this.readyState = MockSocket.CLOSED
    this.onclose?.()
  }

  triggerError() {
    this.onerror?.()
  }

  close() {
    this.closeCalls += 1
    this.readyState = MockSocket.CLOSED
    this.onclose?.()
  }
}

function sessionSockets(sessionId: string) {
  return MockSocket.instances.filter((ws) =>
    ws.url.includes(`session_id=${encodeURIComponent(sessionId)}`),
  )
}

function detail(
  id: string,
  ids: string[],
  extra: Partial<SessionDetail> = {},
): SessionDetail {
  return {
    id,
    start: 0,
    next_before: 0,
    history_epoch: "e1",
    total: ids.length,
    summary: "",
    created: "",
    updated: "",
    messages: ids.map((msgId, index) => ({
      id: msgId,
      metadata: { index },
      role: "assistant" as const,
      content: msgId,
    })),
    ...extra,
  }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

beforeEach(() => {
  teardownChatStore()
  MockSocket.instances = []
  api.mockReset()
  vi.mocked(toast.error).mockClear()
  clearStoredSessionId()
  vi.stubGlobal("WebSocket", MockSocket)
  store.set(splitConversationsAtom, [])
  store.set(splitSessionStatesAtom, {})
  store.set(gatewayAtom, {
    status: "running",
    canStart: true,
    restartRequired: false,
  })
  updateChatStore({
    activeSessionId: "session-a",
    activeTurnId: undefined,
    messages: [
      {
        id: "a-1",
        role: "assistant",
        content: "A",
        timestamp: 1,
        historyIndex: 0,
      },
    ],
    history: { start: 0, before: 0, limit: 50, epoch: "e1" },
    historyLoaded: true,
    historyLoadError: false,
    hasHydratedActiveSession: true,
    isTyping: false,
    isCompacting: false,
    compactionMarkers: [],
    connectionState: "disconnected",
    forkedFrom: undefined,
    forkIndex: undefined,
  })
})

afterEach(() => {
  teardownChatStore()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe("session switching monotonic sequence guard", () => {
  it("prevents a slower switchChatSession resolution from clobbering a newer active session", async () => {
    initializeChatStore()
    const slowB = deferred<SessionDetail>()
    const fastC = deferred<SessionDetail>()
    api.mockReturnValueOnce(slowB.promise).mockReturnValueOnce(fastC.promise)

    const pB = switchChatSession("session-b")
    const pC = switchChatSession("session-c")

    fastC.resolve(detail("session-c", ["c-1"]))
    await pC
    expect(getChatState().activeSessionId).toBe("session-c")
    expect(getChatState().messages.map((m) => m.id)).toEqual(["c-1"])

    slowB.resolve(detail("session-b", ["b-1"]))
    await pB

    expect(getChatState().activeSessionId).toBe("session-c")
    expect(getChatState().messages.map((m) => m.id)).toEqual(["c-1"])
  })

  it("prevents a slower switchChatSession resolution from clobbering New Chat", async () => {
    initializeChatStore()
    const slowB = deferred<SessionDetail>()
    api.mockReturnValueOnce(slowB.promise)

    const pB = switchChatSession("session-b")
    const createdId = await newChatSession(true)
    expect(createdId).toBeTruthy()
    expect(getChatState().activeSessionId).toBe(createdId)

    slowB.resolve(detail("session-b", ["b-1"]))
    await pB

    expect(getChatState().activeSessionId).toBe(createdId)
    expect(getChatState().messages).toEqual([])
  })

  it("does not toast an error when a superseded switch fails", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {})
    initializeChatStore()
    const slowB = deferred<SessionDetail>()
    const fastC = deferred<SessionDetail>()
    api.mockReturnValueOnce(slowB.promise).mockReturnValueOnce(fastC.promise)

    const pB = switchChatSession("session-b")
    const pC = switchChatSession("session-c")

    fastC.resolve(detail("session-c", ["c-1"]))
    await pC

    slowB.reject(new Error("stale failure"))
    await pB

    expect(toast.error).not.toHaveBeenCalled()
    expect(getChatState().activeSessionId).toBe("session-c")
  })
})

describe("split-pane transport ownership and lifecycle", () => {
  it("preserves healthy existing split sockets and active socket when opening a new split pane", async () => {
    api.mockResolvedValue(detail("session-b", ["b-1"]))
    store.set(splitConversationsAtom, [["session-a", "session-b"]])
    initializeChatStore()

    await vi.waitFor(() => {
      expect(sessionSockets("session-a")).toHaveLength(1)
      expect(sessionSockets("session-b")).toHaveLength(1)
    })

    const socketA = sessionSockets("session-a")[0]
    const socketB = sessionSockets("session-b")[0]
    socketA.open()
    socketB.open()

    const socketCountBefore = MockSocket.instances.length
    const sessionC = await newSplitChatSession("columns")
    expect(sessionC).toBeTruthy()

    // Existing sockets A and B must remain open and untouched.
    expect(socketA.closeCalls).toBe(0)
    expect(socketA.readyState).toBe(MockSocket.OPEN)
    expect(socketB.closeCalls).toBe(0)
    expect(socketB.readyState).toBe(MockSocket.OPEN)

    // Only one new WebSocket is created for the new split pane C.
    expect(MockSocket.instances.length).toBe(socketCountBefore + 1)
    expect(sessionSockets(sessionC!)).toHaveLength(1)
    expect(store.get(splitConversationsAtom)).toEqual([
      ["session-a", "session-b", sessionC],
    ])
  })

  it("does not alias active/split sockets or reconnect the active session twice on online", async () => {
    api.mockResolvedValue(detail("session-b", ["b-1"]))
    store.set(splitConversationsAtom, [["session-a", "session-b"]])
    initializeChatStore()

    await vi.waitFor(() => {
      expect(sessionSockets("session-a")).toHaveLength(1)
      expect(sessionSockets("session-b")).toHaveLength(1)
    })

    const socketA = sessionSockets("session-a")[0]
    const socketB = sessionSockets("session-b")[0]
    socketA.open()
    socketB.open()

    // Switch active from A -> B inside the same split group (promotes B, demotes A).
    await switchChatSession("session-b")
    expect(socketA.closeCalls).toBe(0)
    expect(socketB.closeCalls).toBe(0)
    expect(getChatState().activeSessionId).toBe("session-b")
    expect(getChatState().connectionState).toBe("connected")
    // B is now active, so splitSessionStatesAtom holds only A.
    expect(Object.keys(getSplitSessionStates())).toEqual(["session-a"])

    // Close both sockets and trigger `online` to verify each session reconnects once.
    socketA.triggerClose()
    socketB.triggerClose()
    api.mockClear()
    const beforeOnline = MockSocket.instances.length

    window.dispatchEvent(new Event("online"))

    await vi.waitFor(() => {
      expect(sessionSockets("session-b")).toHaveLength(2)
      expect(sessionSockets("session-a")).toHaveLength(2)
    })
    // Exactly 1 active reconnect (B) + 1 split reconnect (A) (activity socket still open/connecting).
    expect(MockSocket.instances.length - beforeOnline).toBe(2)
    // Each session is resynced exactly once.
    const callsBySession = api.mock.calls.map(([sid]) => sid)
    expect(callsBySession.filter((sid) => sid === "session-b")).toHaveLength(1)
    expect(callsBySession.filter((sid) => sid === "session-a")).toHaveLength(1)
  })

  it("prunes splitSessionStatesAtom on pane close, gateway stop, and teardown, and clears typing on split disconnect", async () => {
    api.mockResolvedValue(detail("session-b", ["b-1"]))
    store.set(splitConversationsAtom, [["session-a", "session-b"]])
    initializeChatStore()

    await vi.waitFor(() => {
      expect(sessionSockets("session-b")).toHaveLength(1)
    })

    const socketB = sessionSockets("session-b")[0]
    socketB.open()
    socketB.onmessage?.({
      data: JSON.stringify({
        type: "RUN_STARTED",
        metadata: { sessionId: "session-b" },
        runId: "msg-live",
        threadId: "session-b",
      }),
    })
    socketB.onmessage?.({
      data: JSON.stringify({
        type: "CUSTOM",
        metadata: { sessionId: "session-b" },
        name: "picoclaw.session_compaction",
        value: { phase: "running" },
      }),
    })
    expect(getSplitSessionStates()["session-b"]?.isTyping).toBe(true)
    expect(getSplitSessionStates()["session-b"]?.isCompacting).toBe(true)

    // Non-active split socket disconnect clears isTyping & isCompacting immediately.
    socketB.triggerClose()
    expect(getSplitSessionStates()["session-b"]?.isTyping).toBe(false)
    expect(getSplitSessionStates()["session-b"]?.isCompacting).toBe(false)

    // Closing the split pane prunes splitSessionStatesAtom.
    store.set(splitConversationsAtom, [])
    expect(getSplitSessionStates()).toEqual({})

    // Re-add split group, then stop gateway -> prunes splitSessionStatesAtom.
    store.set(splitConversationsAtom, [["session-a", "session-b"]])
    await vi.waitFor(() => {
      expect("session-b" in getSplitSessionStates()).toBe(true)
    })
    store.set(gatewayAtom, {
      status: "stopped",
      canStart: true,
      restartRequired: false,
    })
    expect(getSplitSessionStates()).toEqual({})

    // Teardown also prunes splitSessionStatesAtom.
    store.set(splitSessionStatesAtom, {
      "session-z": {
        messages: [],
        history: { ...emptyHistory },
        isTyping: true,
        isCompacting: false,
        compactionMarkers: [],
      },
    })
    teardownChatStore()
    expect(getSplitSessionStates()).toEqual({})
  })

  it("routes approval replies sent for an inactive split pane over that pane's socket", async () => {
    api.mockResolvedValue(detail("session-b", ["b-1"]))
    store.set(splitConversationsAtom, [["session-a", "session-b"]])
    initializeChatStore()

    await vi.waitFor(() => {
      expect(sessionSockets("session-a")).toHaveLength(1)
      expect(sessionSockets("session-b")).toHaveLength(1)
    })

    const socketA = sessionSockets("session-a")[0]
    const socketB = sessionSockets("session-b")[0]
    socketA.open()
    socketB.open()

    const sent = sendChatMessage({
      content: "approve 0123456789abcdef0123456789abcdef",
      sessionId: "session-b",
    })
    expect(sent).toBe(true)
    expect(socketA.send).not.toHaveBeenCalled()
    expect(socketB.send).toHaveBeenCalledOnce()
    expect(getChatState().messages.map((m) => m.id)).toEqual(["a-1"])
    expect(getSplitSessionStates()["session-b"]?.messages.at(-1)).toMatchObject(
      {
        role: "user",
        control: "approval_reply",
        content: "approve 0123456789abcdef0123456789abcdef",
      },
    )
  })
})

describe("emptyHistory recovery and socket.onerror cleanup", () => {
  it("recovers failed split history loads on socket open / online instead of locking on emptyHistory sentinel", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {})
    api
      .mockRejectedValueOnce(new Error("temporary network error"))
      .mockResolvedValueOnce(detail("session-b", ["b-recovered"]))

    store.set(splitConversationsAtom, [["session-a", "session-b"]])
    initializeChatStore()

    await vi.waitFor(() => {
      expect(sessionSockets("session-b")).toHaveLength(1)
    })

    const failedState = getSplitSessionStates()["session-b"]
    expect(failedState?.history).not.toBe(emptyHistory)
    expect(failedState?.historyLoadError).toBe(true)

    sessionSockets("session-b")[0].open()

    await vi.waitFor(() => {
      expect(
        getSplitSessionStates()["session-b"]?.messages.map((m) => m.id),
      ).toEqual(["b-recovered"])
    })
    expect(getSplitSessionStates()["session-b"]?.historyLoadError).toBe(false)
    expect(getSplitSessionStates()["session-b"]?.historyLoaded).toBe(true)
  })

  it("recovers failed active session hydration on reconnect/online", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {})
    writeStoredSessionId("session-a")
    updateChatStore({
      activeSessionId: "session-a",
      messages: [],
      history: emptyHistory,
      historyLoaded: false,
      historyLoadError: false,
      hasHydratedActiveSession: false,
    })

    api
      .mockRejectedValueOnce(new Error("gateway starting"))
      .mockResolvedValueOnce(detail("session-a", ["a-recovered"]))

    await hydrateActiveSession()
    expect(getChatState().history).not.toBe(emptyHistory)
    expect(getChatState().historyLoadError).toBe(true)

    initializeChatStore()
    await vi.waitFor(() => expect(sessionSockets("session-a")).toHaveLength(1))
    sessionSockets("session-a")[0].open()

    await vi.waitFor(() => {
      expect(getChatState().messages.map((m) => m.id)).toEqual(["a-recovered"])
    })
    expect(getChatState().historyLoadError).toBe(false)
    expect(getChatState().historyLoaded).toBe(true)
  })

  it("closes a failed socket and lets an explicit reconnect bypass the retry timer", async () => {
    api.mockResolvedValue(detail("session-a", ["a-1"]))
    initializeChatStore()
    await vi.waitFor(() => expect(sessionSockets("session-a")).toHaveLength(1))
    const first = sessionSockets("session-a")[0]
    first.open()
    updateChatStore({ isTyping: true, isCompacting: true })

    first.triggerError()

    expect(first.closeCalls).toBe(1)
    expect(getChatState().connectionState).toBe("error")
    expect(getChatState().isTyping).toBe(false)
    expect(getChatState().isCompacting).toBe(false)

    await connectChat()
    expect(sessionSockets("session-a")).toHaveLength(2)
  })
})

describe("history loads across session changes", () => {
  it("returns false without an earlier page and accepts a later valid request", async () => {
    expect(await loadOlderChatHistory("session-a")).toBe(false)
    updateChatStore({
      history: { start: 1, before: 1, limit: 50, epoch: "e1" },
    })
    api.mockResolvedValueOnce(detail("session-a", ["older"]))
    expect(await loadOlderChatHistory("session-a")).toBe(true)
    expect(api).toHaveBeenCalledOnce()
  })

  it("split promotion preserves the in-flight socket resync", async () => {
    const syncB = deferred<SessionDetail>()
    api
      .mockResolvedValueOnce(detail("session-b", ["b-1"]))
      .mockReturnValue(syncB.promise)
    store.set(splitConversationsAtom, [["session-a", "session-b"]])
    initializeChatStore()
    await vi.waitFor(() => expect(sessionSockets("session-b")).toHaveLength(1))
    const b = sessionSockets("session-b")[0]
    b.open()
    expect(api.mock.calls.map(([id]) => id)).toEqual(["session-b", "session-b"])
    await switchChatSession("session-b")
    expect(getChatState().activeSessionId).toBe("session-b")
    expect(getChatState().connectionState).toBe("connected")
    expect(b.closeCalls).toBe(0)
    syncB.resolve(detail("session-b", ["b-1", "b-offline"]))
    await vi.waitFor(() =>
      expect(getChatState().messages.map((m) => m.id)).toEqual([
        "b-1",
        "b-offline",
      ]),
    )
  })

  it("startup recovers when the requested session switch fails", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {})
    writeStoredSessionId("session-a")
    updateChatStore({
      activeSessionId: "session-a",
      messages: [],
      history: emptyHistory,
      historyLoaded: false,
      hasHydratedActiveSession: false,
    })
    const restore = deferred<SessionDetail>()
    api
      .mockReturnValueOnce(restore.promise)
      .mockRejectedValueOnce(new Error("session-b no longer available"))
    initializeChatStore()
    const pending = hydrateActiveSession()
    await switchChatSession("session-b")
    expect(toast.error).toHaveBeenCalledOnce()
    restore.resolve(detail("session-a", ["a-1"]))
    await pending
    expect(getChatState().activeSessionId).toBe("session-a")
    await vi.waitFor(() => {
      expect({
        hydrated: getChatState().hasHydratedActiveSession,
        sockets: sessionSockets("session-a").length,
        rows: getChatState().messages.map((m) => m.id),
      }).toEqual({ hydrated: true, sockets: 1, rows: ["a-1"] })
    })
  })

  it("switching sessions lets the new session load an older page independently", async () => {
    initializeChatStore()
    const slowA = deferred<SessionDetail>()
    updateChatStore({
      history: { start: 1, before: 1, limit: 50, epoch: "e1" },
    })
    api
      .mockReturnValueOnce(slowA.promise)
      .mockResolvedValueOnce(
        detail("session-b", ["b-2"], { start: 1, next_before: 1, total: 2 }),
      )
      .mockResolvedValueOnce(detail("session-b", ["b-1"], { total: 2 }))
    const old = loadOlderChatHistory("session-a")
    await switchChatSession("session-b")
    const next = await loadOlderChatHistory("session-b")
    slowA.resolve(detail("session-a", ["a-0"]))
    expect(await old).toBe(false)
    expect({
      loaded: next,
      rows: getChatState().messages.map((m) => m.id),
    }).toEqual({ loaded: true, rows: ["b-1", "b-2"] })
  })
})

it("keeps an online refresh for both sides when swapping open panes", async () => {
  api.mockImplementation(async (id) => detail(id, [id + "-first"]))
  store.set(splitConversationsAtom, [["session-a", "session-b"]])
  initializeChatStore()
  await vi.waitFor(() => expect(sessionSockets("session-b")).toHaveLength(1))
  sessionSockets("session-a")[0].open()
  sessionSockets("session-b")[0].open()
  await vi.waitFor(() =>
    expect(getChatState().messages[0].id).toBe("session-a-first"),
  )
  const onlineA = deferred<SessionDetail>()
  const onlineB = deferred<SessionDetail>()
  api.mockImplementation((id) =>
    id === "session-a" ? onlineA.promise : onlineB.promise,
  )
  window.dispatchEvent(new Event("online"))
  await switchChatSession("session-b")
  onlineA.resolve(detail("session-a", ["new-a"]))
  onlineB.resolve(detail("session-b", ["new-b"]))
  await vi.waitFor(() =>
    expect([
      getSplitSessionStates()["session-a"]?.messages[0].id,
      getChatState().messages[0].id,
    ]).toEqual(["new-a", "new-b"]),
  )
})

describe("session ownership", () => {
  it("keeps an unsaved split chat selectable across a gateway restart", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {})
    api.mockRejectedValue(
      new Error("404: no journal for an unsent conversation"),
    )
    initializeChatStore()
    const fresh = (await newSplitChatSession())!
    await switchChatSession("session-a")
    store.set(gatewayAtom, (prev) => ({ ...prev, status: "stopped" }))
    store.set(gatewayAtom, (prev) => ({ ...prev, status: "running" }))
    expect(await switchChatSession(fresh)).toBe(true)
    expect(getChatState().activeSessionId).toBe(fresh)
    expect(getChatState().historyLoadError).toBe(false)
    expect(api).not.toHaveBeenCalled()
  })

  it("keeps running state for open panes when the activity connection drops", async () => {
    api.mockImplementation(async (id) => detail(id, [id]))
    store.set(splitConversationsAtom, [["session-a", "session-b"]])
    initializeChatStore()
    await vi.waitFor(() => expect(sessionSockets("session-b")).toHaveLength(1))
    const activity = MockSocket.instances.find((ws) =>
      ws.url.includes("all_sessions=1"),
    )!
    activity.open()
    for (const id of ["session-a", "session-b"]) {
      const socket = sessionSockets(id)[0]
      socket.open()
      socket.onmessage?.({
        data: JSON.stringify({
          type: "RUN_STARTED",
          metadata: { sessionId: id, startedAt: 1700000000000 },
          runId: "msg-live",
          threadId: id,
        }),
      })
    }
    activity.onmessage?.({
      data: JSON.stringify({
        type: "session.activity",
        session_id: "invisible",
        payload: { event: "RUN_STARTED" },
      }),
    })
    activity.triggerClose()
    expect(store.get(sessionRunningAtom)).toEqual({
      "session-a": true,
      "session-b": true,
    })
    sessionSockets("session-b")[0].triggerClose()
    expect(store.get(sessionRunningAtom)).toEqual({ "session-a": true })
  })

  it("never reconnects an abandoned session or a stopped gateway", async () => {
    vi.useFakeTimers()
    try {
      api.mockImplementation(async (id) => detail(id, [id]))
      initializeChatStore()
      const first = sessionSockets("session-a")[0]
      first.open()
      first.triggerClose()
      await switchChatSession("session-b")
      const second = sessionSockets("session-b")[0]
      second.triggerError()
      store.set(gatewayAtom, (prev) => ({ ...prev, status: "stopped" }))
      await vi.advanceTimersByTimeAsync(15000)
      expect(sessionSockets("session-a")).toHaveLength(1)
      expect(sessionSockets("session-b")).toHaveLength(1)
      store.set(gatewayAtom, (prev) => ({ ...prev, status: "running" }))
      expect(sessionSockets("session-b")).toHaveLength(2)
      sessionSockets("session-b")[1].triggerError()
      await vi.advanceTimersByTimeAsync(1600)
      expect(sessionSockets("session-b")).toHaveLength(3)
      teardownChatStore()
      expect(vi.getTimerCount()).toBe(0)
    } finally {
      vi.useRealTimers()
    }
  })

  it("lets the current session cancel an unfinished navigation without reopening it", async () => {
    initializeChatStore()
    const other = deferred<SessionDetail>()
    api.mockReturnValueOnce(other.promise)
    const change = switchChatSession("session-b")
    const signal = api.mock.calls[0][3]
    await switchChatSession("session-a")
    expect(signal?.aborted).toBe(true)
    other.resolve(detail("session-b", ["stale"]))
    expect(await change).toBe(false)
    expect(getChatState().activeSessionId).toBe("session-a")
    expect(sessionSockets("session-a")).toHaveLength(1)
    expect(toast.error).not.toHaveBeenCalled()
  })

  it("does not reuse a previous controller's unfinished snapshot", async () => {
    writeStoredSessionId("session-a")
    updateChatStore({
      messages: [],
      history: emptyHistory,
      hasHydratedActiveSession: false,
    })
    const stale = deferred<SessionDetail>()
    api
      .mockReturnValueOnce(stale.promise)
      .mockResolvedValueOnce(detail("session-a", ["current"]))
    initializeChatStore()
    const first = hydrateActiveSession()
    teardownChatStore()
    initializeChatStore()
    const second = hydrateActiveSession()
    stale.resolve(detail("session-a", ["stale"]))
    await Promise.all([first, second])
    expect(getChatState().messages.map((m) => m.id)).toEqual(["current"])
  })

  it("keeps live messages received while retrying a failed split history", async () => {
    const log = vi.spyOn(console, "error").mockImplementation(() => {})
    const retry = deferred<SessionDetail>()
    api.mockRejectedValue(new Error("not ready"))
    store.set(splitConversationsAtom, [["session-a", "session-b"]])
    initializeChatStore()
    await vi.waitFor(() =>
      expect(getSplitSessionStates()["session-b"]?.historyLoadError).toBe(true),
    )
    const socket = sessionSockets("session-b")[0]
    socket.open()
    await vi.waitFor(() => expect(log).toHaveBeenCalledTimes(2))
    api.mockReturnValueOnce(retry.promise)
    const switching = switchChatSession("session-b")
    socket.onmessage?.({
      data: JSON.stringify({
        type: "TEXT_MESSAGE_CONTENT",
        metadata: { sessionId: "session-b" },
        messageId: "live",
        delta: "new answer",
      }),
    })
    retry.resolve(detail("session-b", ["previous"]))
    await switching
    expect(getChatState().messages.map((m) => m.id)).toEqual([
      "previous",
      "live",
    ])
  })

  it("does not end the running turn when a follow-up fails to send", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {})
    api.mockResolvedValue(detail("session-a", ["a-1"]))
    initializeChatStore()
    await vi.waitFor(() => expect(sessionSockets("session-a")).toHaveLength(1))
    const socket = sessionSockets("session-a")[0]
    socket.open()
    socket.onmessage?.({
      data: JSON.stringify({
        type: "RUN_STARTED",
        metadata: { sessionId: "session-a" },
        runId: "msg-live",
        threadId: "session-a",
      }),
    })
    socket.send.mockImplementation(() => {
      throw new Error("write failed")
    })
    expect(sendChatMessage({ content: "/stop" })).toBe(false)
    expect(getChatState().isTyping).toBe(true)
    expect(getChatState().messages.map((m) => m.id)).toEqual(["a-1"])
  })

  it("ignores late frames from a closed socket after the session is reopened", async () => {
    api.mockImplementation(async (id) => detail(id, [id]))
    initializeChatStore()
    await vi.waitFor(() => expect(sessionSockets("session-a")).toHaveLength(1))
    const old = sessionSockets("session-a")[0]
    old.open()
    const onMessage = old.onmessage
    await switchChatSession("session-b")
    await switchChatSession("session-a")
    onMessage?.({
      data: JSON.stringify({
        type: "TEXT_MESSAGE_CONTENT",
        metadata: { sessionId: "session-a" },
        messageId: "stale",
        delta: "late",
      }),
    })
    expect(getChatState().messages.map((m) => m.id)).toEqual(["session-a"])
    expect(sessionSockets("session-a")).toHaveLength(2)
    expect(old.closeCalls).toBe(1)
  })
})

it("keeps a withdrawn draft across session switches and retries the original attachments once", async () => {
  api.mockImplementation(async (id) => detail(id, [id + "-1"]))
  initializeChatStore()
  await vi.waitFor(() => expect(sessionSockets("session-a")).toHaveLength(1))
  const a = sessionSockets("session-a")[0]
  a.open()
  const files = [
    {
      type: "file" as const,
      filename: "note.txt",
      url: "data:text/plain;base64,QQ==",
    },
  ]
  expect(
    sendChatMessage({
      content: "new direction",
      attachments: files,
      stream: false,
    }),
  ).toBe(true)
  const original = JSON.parse(a.send.mock.calls[0][0])
  a.onmessage?.({
    data: JSON.stringify({
      type: "input.ack",
      id: original.runId,
      payload: { client_msg_id: original.runId },
    }),
  })
  a.onmessage?.({
    data: JSON.stringify({
      type: "input.cancelled",
      payload: { cancelled_input_ids: [original.runId] },
    }),
  })
  expect(getChatState().messages.at(-1)?.delivery).toBe("cancelled")
  expect(await switchChatSession("session-b")).toBe(true)
  expect(getChatState().messages.some((m) => m.id === original.runId)).toBe(
    false,
  )
  expect(await switchChatSession("session-a")).toBe(true)
  const reopened = sessionSockets("session-a").at(-1)!
  expect(resendCancelledMessage("session-a", original.runId)).toBe(false)
  expect(getChatState().messages.at(-1)).toMatchObject({
    id: original.runId,
    delivery: "cancelled",
    attachments: files,
  })
  reopened.open()
  expect(resendCancelledMessage("session-a", original.runId)).toBe(true)
  expect(resendCancelledMessage("session-a", original.runId)).toBe(false)
  expect(reopened.send).toHaveBeenCalledOnce()
  const retry = JSON.parse(reopened.send.mock.calls[0][0])
  expect(retry.runId).not.toBe(original.runId)
  expect(retry.messages).toEqual([{ ...original.messages[0], id: retry.runId }])
  expect(retry.forwardedProps).toEqual(original.forwardedProps)
  expect(getChatState().messages.some((m) => m.id === original.runId)).toBe(
    false,
  )
})

describe("input receipts across sockets and panes", () => {
  const files = [
    {
      type: "file" as const,
      filename: "draft.txt",
      contentType: "text/plain",
      url: "data:text/plain;base64,QQ==",
    },
  ]

  async function openSession() {
    api.mockImplementation(async (id) => detail(id, ["previous"]))
    initializeChatStore()
    await vi.waitFor(() => expect(sessionSockets("session-a")).toHaveLength(1))
    const socket = sessionSockets("session-a")[0]
    socket.open()
    await vi.waitFor(() =>
      expect(getChatState().messages[0].id).toBe("previous"),
    )
    return socket
  }

  it("persists an initial session only after its first successful send", async () => {
    const socket = await openSession()
    clearStoredSessionId()
    expect(sendChatMessage({ content: " " })).toBe(false)
    expect(readStoredSessionId()).toBe("")
    const error = vi.spyOn(console, "error").mockImplementation(() => {})
    socket.send.mockImplementationOnce(() => {
      throw Error("offline")
    })
    expect(sendChatMessage({ content: "failed" })).toBe(false)
    expect(readStoredSessionId()).toBe("")
    error.mockRestore()
    expect(sendChatMessage({ content: "remember me" })).toBe(true)
    expect(getInitialActiveSessionId()).toBe("session-a")
  })

  function frame(
    socket: MockSocket,
    type: string,
    payload: { turn_id?: string; [key: string]: unknown },
  ) {
    const data =
      type === "RUN_STARTED"
        ? { type, runId: payload.turn_id, threadId: "session-a" }
        : type === "TEXT_MESSAGE_END"
          ? {
              type,
              messageId: payload.messageId,
              metadata: { turnId: payload.turn_id },
            }
          : { type, payload }
    socket.onmessage?.({ data: JSON.stringify(data) })
  }

  function withdraw(socket: MockSocket) {
    expect(
      sendChatMessage({
        content: "my draft",
        attachments: files,
        stream: false,
      }),
    ).toBe(true)
    const { runId: id } = JSON.parse(socket.send.mock.calls[0][0])
    frame(socket, "input.ack", { client_msg_id: id })
    frame(socket, "input.cancelled", { cancelled_input_ids: [id] })
    return id
  }

  it.each(["approve", "deny"])(
    "accepts withdrawal of ordinary text %s with no pending approval",
    async (content) => {
      const socket = await openSession()
      expect(sendChatMessage({ content })).toBe(true)
      const { runId: id } = JSON.parse(socket.send.mock.calls[0][0])
      expect(getChatState().messages.at(-1)?.control).toBeUndefined()
      frame(socket, "input.ack", { client_msg_id: id })
      frame(socket, "input.cancelled", { cancelled_input_ids: [id] })
      expect(getChatState().messages.at(-1)?.delivery).toBe("cancelled")
      expect(getChatState().isTyping).toBe(false)
      expect(store.get(sessionRunningAtom)["session-a"]).not.toBe(true)
    },
  )

  it("keeps one retry with attachments after rejection and failed split-pane loading", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {})
    const socket = await openSession()
    const old = withdraw(socket)
    expect(resendCancelledMessage("session-a", old)).toBe(true)
    const retry = JSON.parse(socket.send.mock.calls[1][0])
    frame(socket, "input.rejected", {
      request_id: retry.runId,
      code: "delivery_failed",
      message: "rejected",
    })
    frame(socket, "input.ack", { client_msg_id: retry.runId })
    const draft = {
      id: retry.runId,
      content: "my draft",
      attachments: files,
      stream: false,
      delivery: "cancelled",
    }
    const checkDraft = () =>
      expect(
        getChatState().messages.filter((row) => row.role === "user"),
      ).toMatchObject([draft])
    checkDraft()
    await switchChatSession("session-b")
    api.mockRejectedValueOnce(new Error("history unavailable"))
    store.set(splitConversationsAtom, [["session-a", "session-b"]])
    await vi.waitFor(() =>
      expect(getSplitSessionStates()["session-a"]?.historyLoadError).toBe(true),
    )
    expect(await switchChatSession("session-a")).toBe(true)
    checkDraft()
    store.set(splitConversationsAtom, [])
    await switchChatSession("session-c")
    await switchChatSession("session-a")
    checkDraft()
    const reopened = sessionSockets("session-a").at(-1)!
    reopened.open()
    expect(resendCancelledMessage("session-a", retry.runId)).toBe(true)
    const next = JSON.parse(reopened.send.mock.calls[0][0])
    expect(next.runId).not.toBe(retry.runId)
    expect(next.messages).toEqual([{ ...retry.messages[0], id: next.runId }])
    expect(next.forwardedProps).toEqual(retry.forwardedProps)
  })

  it.each(["missing", "stored", "withdrawn", "running"])(
    "reconciles an interrupted retry with %s history before replaying anything",
    async (outcome) => {
      const socket = await openSession()
      expect(resendCancelledMessage("session-a", withdraw(socket))).toBe(true)
      const retry = JSON.parse(socket.send.mock.calls[1][0])
      socket.triggerClose()
      expect(getChatState().messages.at(-1)?.delivery).toBe("unconfirmed")
      const read = deferred<SessionDetail>()
      api.mockReturnValueOnce(read.promise)
      connectChat()
      const current = sessionSockets("session-a").at(-1)!
      current.open()
      expect(current.send).not.toHaveBeenCalled()
      const history = getChatState().history
      const result = detail("session-a", ["previous"])
      if (outcome === "stored") {
        result.messages.push({
          id: retry.runId,
          metadata: { index: 1 },
          role: "user",
          content: "my draft",
        })
        result.total++
      } else if (outcome === "withdrawn") {
        result.turns = [
          {
            turn_id: "old",
            turn_status: "stopped",
            cancelled_input_ids: [retry.runId],
          },
        ]
      } else if (outcome === "running") {
        frame(current, "RUN_STARTED", { turn_id: retry.runId })
      }
      expect(sendChatMessage({ content: "sent on new socket" })).toBe(true)
      read.resolve(result)
      await vi.waitFor(() => expect(getChatState().history).not.toBe(history))
      expect(current.send).toHaveBeenCalledTimes(outcome === "missing" ? 2 : 1)
      if (outcome === "missing") {
        expect(JSON.parse(current.send.mock.calls[1][0])).toEqual(retry)
        frame(current, "input.ack", {
          client_msg_id: retry.runId,
          deduplicated: true,
        })
      }
      const rows = getChatState().messages.filter(
        (row) => row.id === retry.runId,
      )
      expect(rows).toHaveLength(1)
      expect(rows[0].delivery).toBe(
        outcome === "stored"
          ? "stored"
          : outcome === "withdrawn"
            ? "cancelled"
            : "accepted",
      )
    },
  )

  it.each(["ack", "reply", "reply-before-ack"])(
    "retires an immediate command on its %s without changing another turn",
    async (order) => {
      const socket = await openSession()
      frame(socket, "RUN_STARTED", { turn_id: "other" })
      expect(sendChatMessage({ content: "/stop" })).toBe(true)
      const { runId: id } = JSON.parse(socket.send.mock.calls[0][0])
      const ack = () =>
        frame(socket, "input.ack", {
          client_msg_id: id,
          ...(order === "ack" ? { control: "stop" } : {}),
        })
      if (order !== "reply-before-ack") ack()
      if (order !== "ack")
        frame(socket, "TEXT_MESSAGE_END", {
          messageId: "reply:" + id,
          turn_id: id,
          content: "Stopped.",
        })
      if (order === "reply-before-ack") ack()
      expect(getChatState().activeTurnId).toBe("other")
      expect(getChatState().isTyping).toBe(true)
      await switchChatSession("session-b")
      await switchChatSession("session-a")
      expect(getChatState().messages.some((row) => row.id === id)).toBe(false)
    },
  )

  it("retires confirmed controls without a turn and ignores late input rejections during execution", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {})
    const socket = await openSession()
    expect(sendChatMessage({ content: "approve" })).toBe(true)
    const controlId = JSON.parse(socket.send.mock.calls[0][0]).runId
    frame(socket, "input.ack", {
      client_msg_id: controlId,
      control: "approval_reply",
    })
    expect(getChatState().isTyping).toBe(false)
    expect(getChatState().messages.at(-1)).toMatchObject({
      delivery: "live",
      control: "approval_reply",
    })
    expect(sendChatMessage({ content: "keep working" })).toBe(true)
    const id = JSON.parse(socket.send.mock.calls[1][0]).runId
    frame(socket, "RUN_STARTED", { turn_id: id })
    frame(socket, "input.rejected", { request_id: id, code: "delivery_failed" })
    expect(getChatState().activeTurnId).toBe(id)
    expect(getChatState().isTyping).toBe(true)
    expect(getChatState().messages.at(-1)?.delivery).toBe("accepted")
  })

  it("never automatically replays approval decisions, commands or expired requests", async () => {
    const socket = await openSession()
    for (const content of [
      "/stop",
      "deny",
      "approve 0123456789abcdef0123456789abcdef",
      "expired",
    ]) {
      expect(sendChatMessage({ content })).toBe(true)
    }
    updateChatStore((state) => ({
      messages: state.messages.map((m) =>
        m.content === "expired" ? { ...m, timestamp: 1 } : m,
      ),
    }))
    socket.triggerClose()
    connectChat()
    const current = sessionSockets("session-a").at(-1)!
    const history = getChatState().history
    current.open()
    await vi.waitFor(() => expect(getChatState().history).not.toBe(history))
    expect(current.send).not.toHaveBeenCalled()
    expect(
      getChatState().messages.filter((m) => m.delivery === "unconfirmed"),
    ).toHaveLength(4)
  })
})

it("replaces A2UI surfaces, submits current revisions only", async () => {
  api.mockResolvedValue(detail("session-a", []))
  initializeChatStore()
  await vi.waitFor(() => expect(sessionSockets("session-a")).toHaveLength(1))
  const socket = sessionSockets("session-a")[0]
  socket.open()
  const deliver = (revision: string, remove = false) =>
    socket.onmessage?.({
      data: JSON.stringify({
        type: "ACTIVITY_SNAPSHOT",
        messageId: "surface:demo",
        activityType: "a2ui-surface",
        replace: true,
        content: {
          revision,
          a2ui_operations: remove
            ? [{ version: "1.0", deleteSurface: { surfaceId: "demo" } }]
            : [
                {
                  version: "1.0",
                  createSurface: {
                    surfaceId: "demo",
                    catalogId: basicID,
                    components: [
                      {
                        id: "root",
                        component: "Button",
                        child: "txt",
                        action: { event: { name: "send" } },
                      },
                      { id: "txt", component: "Text", text: "Send" },
                    ],
                    dataModel: { a: revision === "first" ? 1 : 42 },
                  },
                },
              ],
        },
      }),
    })
  deliver("first")
  const event = {
    version: "1.0" as const,
    action: {
      name: "send",
      context: {},
      surfaceId: "demo",
      sourceComponentId: "root",
      timestamp: new Date().toISOString(),
    },
  }
  expect(submitInteraction("session-a", "first", event)).toBe(true)
  expect(submitInteraction("session-a", "first", event)).toBe(false)
  const request_id = JSON.parse(socket.send.mock.calls.at(-1)![0]).id
  socket.onmessage?.({
    data: JSON.stringify({ type: "interaction.done", payload: { request_id } }),
  })
  expect(getChatState().messages.at(-1)?.interactionId).toBeUndefined()
  expect(JSON.parse(socket.send.mock.calls.at(-1)![0])).toMatchObject({
    type: "interaction.submit",
    payload: { kind: "a2ui", revision: "first", event },
  })
  deliver("second")
  expect(
    getChatState().messages.at(-1)?.a2ui?.a2ui_operations[0],
  ).toMatchObject({ createSurface: { dataModel: { a: 42 } } })
  expect(submitInteraction("session-a", "first", event)).toBe(false)
  deliver("deleted", true)
  expect(getChatState().messages.some((m) => m.a2ui)).toBe(false)
})

it("forces a new connection on orphan updates without fallback rows and bounds repeated resyncs", async () => {
  api.mockResolvedValue(detail("session-a", []))
  initializeChatStore()
  await vi.waitFor(() => expect(sessionSockets("session-a")).toHaveLength(1))
  vi.useFakeTimers()
  try {
    for (let attempt = 0; attempt < 5; attempt++) {
      const socket = sessionSockets("session-a")[attempt]
      socket.open()
      socket.onmessage?.({
        data: JSON.stringify({
          type: "ACTIVITY_SNAPSHOT",
          activityType: "a2ui-surface",
          content: {
            revision: "gap",
            a2ui_operations: [
              {
                version: "1.0",
                updateDataModel: {
                  surfaceId: "demo",
                  path: "/",
                  value: { text: "Orphan" },
                },
              },
            ],
          },
          messageId: "activity",
        }),
      })
      expect(socket.closeCalls).toBe(1)
      expect(socket.onmessage).toBeNull()
      expect(
        getChatState().messages.some(
          (m) => m.id.startsWith("fallback-") || m.content === "Orphan",
        ),
      ).toBe(false)
      vi.advanceTimersByTime(7000)
    }
    expect(sessionSockets("session-a")).toHaveLength(5)
    expect(getChatState().connectionState).toBe("error")
  } finally {
    vi.useRealTimers()
  }
})

it("allows simultaneous app calls and signals rejection and disconnect", async () => {
  api.mockResolvedValue(detail("session-a", []))
  initializeChatStore()
  await vi.waitFor(() => expect(sessionSockets("session-a")).toHaveLength(1))
  const socket = sessionSockets("session-a")[0]
  socket.open()
  const event = (id: number) => ({
    version: "1.0" as const,
    action: {
      surfaceId: "demo",
      sourceComponentId: "root",
      name: "read",
      catalogId: mcpID,
      context: { id },
      timestamp: new Date().toISOString(),
    },
  })
  socket.onmessage?.({
    data: JSON.stringify({
      type: "ACTIVITY_SNAPSHOT",
      messageId: "surface:demo",
      activityType: "a2ui-surface",
      content: {
        revision: "1",
        a2ui_operations: [
          {
            version: "1.0",
            createSurface: {
              surfaceId: "demo",
              catalogId: basicID,
              components: [
                {
                  id: "root",
                  component: "McpApp",
                  "@catalogId": mcpID,
                  allowedTools: ["read"],
                  htmlContent: "<div>demo</div>",
                },
              ],
            },
          },
        ],
      },
    }),
  })
  const failures: unknown[] = []
  const listener = (e: Event) => failures.push((e as CustomEvent).detail)
  window.addEventListener("pico-mcp-failure", listener)
  try {
    const first = submitInteraction("session-a", "1", event(1))
    const second = submitInteraction("session-a", "1", event(2))
    expect(typeof first).toBe("string")
    expect(typeof second).toBe("string")
    expect(second).not.toBe(first)
    socket.onmessage?.({
      data: JSON.stringify({
        type: "input.rejected",
        payload: { request_id: first, code: "invalid_input" },
      }),
    })
    socket.triggerClose()
    expect(failures).toEqual([
      { sessionId: "session-a", requestId: first },
      { sessionId: "session-a" },
    ])
  } finally {
    window.removeEventListener("pico-mcp-failure", listener)
  }
})

it("orders SDK deltas before terminal receipts and drops disconnected work", async () => {
  api.mockResolvedValue(detail("session-a", []))
  initializeChatStore()
  await vi.waitFor(() => expect(sessionSockets("session-a")).toHaveLength(1))
  const socket = sessionSockets("session-a")[0]
  socket.open()
  const send = (type: string, fields: Record<string, unknown> = {}) =>
    socket.onmessage?.({ data: JSON.stringify({ type, ...fields }) })
  const run = { threadId: "session-a", runId: "stream" }
  send("RUN_STARTED", run)
  send("TEXT_MESSAGE_START", { messageId: "reply", role: "assistant" })
  for (const delta of ["one", "two", "two"])
    send("TEXT_MESSAGE_CONTENT", { messageId: "reply", delta })
  send("TEXT_MESSAGE_END", { messageId: "reply" })
  send("RUN_FINISHED", { ...run, outcome: { type: "success" } })
  await vi.waitFor(() =>
    expect(getChatState().messages.at(-1)).toMatchObject({
      id: "reply",
      content: "onetwotwo",
      delivery: "live",
    }),
  )
  expect(getChatState().isTyping).toBe(false)
  send("TEXT_MESSAGE_START", { messageId: "late", role: "assistant" })
  send("TEXT_MESSAGE_CONTENT", { messageId: "late", delta: "discard" })
  socket.triggerClose()
  await new Promise((resolve) => setTimeout(resolve, 0))
  expect(getChatState().messages.some((row) => row.id === "late")).toBe(false)
})

it("keeps same-revision surfaces across reconnects and honors explicit empty inventories", async () => {
  const content = {
    revision: "same",
    a2ui_operations: [
      {
        version: "1.0" as const,
        createSurface: { surfaceId: "demo", catalogId: basicID },
      },
    ],
  }
  updateChatStore({
    messages: [
      {
        id: "surface:demo",
        timestamp: 1,
        content: "",
        role: "assistant",
        a2ui: content,
      },
    ],
  })
  api.mockReturnValue(new Promise(() => {}))
  initializeChatStore()
  await vi.waitFor(() => expect(sessionSockets("session-a")).toHaveLength(1))
  for (const ids of [undefined, ["demo"], []]) {
    const socket = sessionSockets("session-a").at(-1)!
    socket.open(ids)
    if (ids?.length === 0) {
      expect(getChatState().messages).toHaveLength(0)
      break
    }
    expect(getChatState().messages[0].a2ui).toBe(content)
    socket.onmessage?.({
      data: JSON.stringify({
        type: "ACTIVITY_SNAPSHOT",
        activityType: "a2ui-surface",
        messageId: "surface:demo",
        content,
      }),
    })
    expect(getChatState().messages[0].a2ui).toBe(content)
    socket.triggerClose()
    connectChat()
  }
})
