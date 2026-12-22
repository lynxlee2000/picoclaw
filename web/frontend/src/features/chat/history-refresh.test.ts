import { getDefaultStore } from "jotai"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import { type SessionDetail, getSessionHistory } from "@/api/sessions"
import { getChatState, updateChatStore } from "@/store/chat"
import { gatewayAtom } from "@/store/gateway"

import {
  connectChat,
  disconnectChat,
  loadOlderChatHistory,
  sendChatMessage,
} from "./controller"
import { GatewayAgent } from "./gateway-agent"
import { handleStreamFrame } from "./protocol"

vi.mock("@/api/sessions", () => ({ getSessionHistory: vi.fn() }))
vi.mock("@/i18n", () => ({ default: { t: (key: string) => key } }))
vi.mock("sonner", () => ({ toast: { error: vi.fn() } }))

const id = getChatState().activeSessionId
const api = vi.mocked(getSessionHistory)
const rows = () => getChatState().messages.map((m) => m.id)

class Socket {
  static OPEN = 1
  static CONNECTING = 0
  static CLOSED = 3
  static CLOSING = 2
  static current: Socket
  readyState = Socket.CONNECTING
  onopen?: () => void
  onmessage?: (event: { data: string }) => void
  onclose?: () => void
  send = vi.fn()
  constructor() {
    Socket.current = this
  }
  close() {
    this.readyState = Socket.CLOSED
    this.onclose?.()
  }
}

function page(ids: string[], before = 0): SessionDetail {
  return {
    id,
    start: before,
    next_before: before,
    history_epoch: "e",
    total: before + ids.length,
    summary: "",
    created: "",
    updated: "",
    messages: ids.map((id, i) => ({
      id,
      metadata: { index: before + i },
      role: "assistant",
      content: id,
    })),
  }
}

function holdSnapshot() {
  let resolve!: (value: SessionDetail) => void
  api.mockReturnValueOnce(
    new Promise<SessionDetail>((done) => {
      resolve = done
    }),
  )
  return resolve
}

async function open() {
  await connectChat()
  const ws = Socket.current
  ws.readyState = Socket.OPEN
  ws.onopen?.()
  ws.onmessage?.({
    data: JSON.stringify({
      type: "server.hello",
      payload: { protocol_version: "3.0" },
    }),
  })
  return ws
}

beforeEach(() => {
  api.mockReset()
  vi.stubGlobal("WebSocket", Socket)
  getDefaultStore().set(gatewayAtom, {
    status: "running",
    canStart: true,
    restartRequired: false,
  })
  updateChatStore({
    messages: [
      {
        id: "first",
        role: "assistant",
        content: "first",
        delivery: "stored",
        timestamp: 1,
        historyIndex: 50,
      },
    ],
    history: { start: 50, before: 50, limit: 50, epoch: "e" },
    hasHydratedActiveSession: true,
  })
})

afterEach(() => {
  disconnectChat()
  vi.unstubAllGlobals()
})

it("starts a new snapshot after each socket opens", async () => {
  const release = holdSnapshot()
  api.mockResolvedValueOnce(page(["first", "missed"]))
  const first = await open()
  first.close()
  await open()
  expect(api).toHaveBeenCalledTimes(2)
  release(page(["first"]))
  await vi.waitFor(() => expect(rows()).toEqual(["first", "missed"]))
})

it("joins a previous page that finishes while the connection is refreshing", async () => {
  const release = holdSnapshot()
  api.mockResolvedValueOnce(page(["older"]))
  await open()
  expect(await loadOlderChatHistory(id)).toBe(true)
  release(page(["first", "missed"], 50))
  await vi.waitFor(() => expect(rows()).toEqual(["older", "first", "missed"]))
  expect(getChatState().history.before).toBe(0)
})

it("re-reads the expanded window when the newest records moved its boundary", async () => {
  const release = holdSnapshot()
  api
    .mockResolvedValueOnce(page(["older"]))
    .mockResolvedValueOnce(page(["older", "first", "missed"]))
  await open()
  await loadOlderChatHistory(id)
  release(page(["missed"], 51))
  await vi.waitFor(() => expect(rows()).toEqual(["older", "first", "missed"]))
  expect(api).toHaveBeenLastCalledWith(
    id,
    undefined,
    100,
    expect.any(AbortSignal),
  )
})

it("preserves the loaded conversation when sending a clear fails", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {})
  api.mockResolvedValueOnce(page(["first"], 50))
  const ws = await open()
  ws.send.mockImplementation(() => {
    throw new Error("socket lost")
  })
  expect(sendChatMessage({ content: "/clear" })).toBe(false)
  expect(rows()).toEqual(["first"])
  expect(getChatState().history.before).toBe(50)
})

it("resets only on confirmation and keeps newer sends when a stale page arrives", async () => {
  const release = holdSnapshot()
  await open()
  sendChatMessage({ content: "/clear" })
  const request = rows()[1]
  sendChatMessage({ content: "later" })
  const sent = rows().slice(1)
  expect(rows()[0]).toBe("first")
  handleStreamFrame(
    { type: "session.cleared", payload: { request_id: request } },
    new GatewayAgent({ threadId: id }),
  )
  release(page(["first"]))
  await new Promise<void>((done) => setTimeout(done, 0))
  expect(rows()).toEqual(sent)
  expect(getChatState().history.before).toBe(0)
})

it("keeps an earlier-page request when the reconnect completes first", async () => {
  api.mockResolvedValueOnce(page(["first", "missed"], 50))
  const finishOlder = holdSnapshot()
  await open()
  const older = loadOlderChatHistory(id)
  await vi.waitFor(() => expect(rows()).toContain("missed"))
  finishOlder(page(["older"]))
  expect(await older).toBe(true)
  expect(rows()).toEqual(["older", "first", "missed"])
})
