import { getDefaultStore } from "jotai"
import { toast } from "sonner"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { type SessionDetail, getSessionHistory } from "@/api/sessions"
import {
  emptyHistory,
  getChatState,
  getSplitSessionStates,
  sessionRunningAtom,
  sessionStartedAtAtom,
  splitConversationsAtom,
  splitSessionStatesAtom,
  updateChatStore,
} from "@/store/chat"
import { gatewayAtom } from "@/store/gateway"

import {
  connectChat,
  hydrateActiveSession,
  initializeChatStore,
  loadOlderChatHistory,
  newChatSession,
  newSplitChatSession,
  sendChatMessage,
  switchChatSession,
  teardownChatStore,
} from "./controller"
import { clearStoredSessionId, writeStoredSessionId } from "./state"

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

  open() {
    this.readyState = MockSocket.OPEN
    this.onopen?.()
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
      index,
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
      data: JSON.stringify({ type: "typing.start", session_id: "session-b" }),
    })
    socketB.onmessage?.({
      data: JSON.stringify({
        type: "session.compaction",
        session_id: "session-b",
        payload: { phase: "running" },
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
          type: "typing.start",
          session_id: id,
          payload: { started_at: 1700000000000 },
        }),
      })
    }
    activity.onmessage?.({
      data: JSON.stringify({
        type: "session.activity",
        session_id: "invisible",
        payload: { event: "typing.start" },
      }),
    })
    activity.triggerClose()
    expect(store.get(sessionRunningAtom)).toEqual({
      "session-a": true,
      "session-b": true,
    })
    expect(store.get(sessionStartedAtAtom)).toEqual({
      "session-a": 1700000000000,
      "session-b": 1700000000000,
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
        type: "message.create",
        session_id: "session-b",
        payload: { message_id: "live", content: "new answer", final: true },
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
      data: JSON.stringify({ type: "typing.start", session_id: "session-a" }),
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
        type: "message.create",
        session_id: "session-a",
        payload: { message_id: "stale", content: "late" },
      }),
    })
    expect(getChatState().messages.map((m) => m.id)).toEqual(["session-a"])
    expect(sessionSockets("session-a")).toHaveLength(2)
    expect(old.closeCalls).toBe(1)
  })
})
