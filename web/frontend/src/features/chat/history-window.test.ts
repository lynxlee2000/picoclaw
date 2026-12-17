import { describe, expect, it, vi } from "vitest"

import { type SessionDetail, getSessionHistory } from "@/api/sessions"
import { emptyHistory, getChatState, updateChatStore } from "@/store/chat"

import { loadSessionMessages, mergeHistoryPage } from "./history"
import { handleStreamFrame } from "./protocol"

vi.mock("@/api/sessions", () => ({ getSessionHistory: vi.fn() }))
function page(start: number, before: number, ids: string[]): SessionDetail {
  return {
    id: "thread",
    start,
    next_before: before,
    total: start + ids.length,
    summary: "",
    created: "",
    updated: "",
    messages: ids.map((id, i) => ({
      id,
      index: before + i,
      role: "assistant",
      content: id,
    })),
  }
}

describe("record history windows", () => {
  it("rebuilds earlier cached pages after an offline deletion using source cursors", async () => {
    const api = vi.mocked(getSessionHistory)
    api.mockReset()
    const ids = [
      "card:gone",
      ...Array.from({ length: 249 }, (_, i) => "row-" + i),
    ]
    const previous = ids.map((id, historyIndex) => ({
      id,
      historyIndex,
      role: "assistant" as const,
      content: id,
      timestamp: 1,
    }))
    api
      .mockResolvedValueOnce(page(49, 137, ids.slice(50)))
      .mockResolvedValueOnce(page(0, 0, ids.slice(1, 50)))
    const request = loadSessionMessages("thread", { limit: previous.length })
    expect(loadSessionMessages("thread", { limit: previous.length })).toBe(
      request,
    )
    const result = mergeHistoryPage(
      await request,
      { messages: previous, history: { start: 0, before: 0, limit: 250 } },
      previous,
    )
    expect(
      api.mock.calls.map(([id, before, limit]) => [id, before, limit]),
    ).toEqual([
      ["thread", undefined, 200],
      ["thread", 137, 50],
    ])
    expect(result.messages.map((row) => row.id)).toEqual(ids.slice(1))
    expect(result.history.before).toBe(0)
    expect(result.history.limit).toBe(250)
    expect(result.messages[49].historyIndex).toBe(49)
  })

  it("does not resurrect an unseen row deleted as a page loads", async () => {
    const api = vi.mocked(getSessionHistory)
    api.mockReset()
    api.mockResolvedValue(page(0, 0, ["card:old", "reply"]))
    const request = loadSessionMessages("thread", { before: 91 })
    const second = loadSessionMessages("other", { before: 91 })
    deliver("thread", {
      type: "CUSTOM",
      payload: {
        name: "picoclaw.message.retract",
        value: { messageId: "card:old" },
      },
    })
    expect((await request).messages.map((row) => row.id)).toEqual(["reply"])
    expect((await second).messages).toHaveLength(2)
    expect(
      (await loadSessionMessages("thread", { before: 91 })).messages,
    ).toHaveLength(2)
  })
  it("preserves the latest tool output received before the batch is visible", async () => {
    const detail = page(0, 0, ["batch:tools"])
    detail.messages[0].kind = "tool_calls"
    detail.messages[0].tool_calls = [
      { id: "a", function: { name: "read_file" } },
      { id: "b", function: { name: "exec" } },
    ]
    vi.mocked(getSessionHistory).mockResolvedValueOnce(detail)
    const pending = loadSessionMessages("thread")
    for (const [id, output] of [
      ["a", "part"],
      ["b", "result"],
      ["a", "final"],
    ]) {
      deliver("thread", {
        type: "TOOL_CALL_RESULT",
        payload: {
          messageId: "",
          batchId: "batch:tools",
          toolCallId: id,
          state: "done",
          content: output,
        },
      })
    }
    deliver("thread", {
      type: "ACTIVITY_DELTA",
      payload: {
        activityType: "tool_output",
        messageId: "late",
        content: {
          batchId: "batch:tools",
          toolCallId: "a",
          state: "run",
          content: "stale",
        },
      },
    })
    expect(
      (await pending).messages[0].toolCalls?.map((call) => call.output),
    ).toEqual(["final", "result"])
  })

  it("keeps a constant record limit when one record expands into several rows", async () => {
    const api = vi.mocked(getSessionHistory)
    api.mockReset()
    const detail = page(
      12,
      6,
      Array.from({ length: 150 }, (_, i) => "part-" + i),
    )
    detail.messages.forEach((m, i) => {
      m.index = 6 + Math.floor(i / 3)
    })
    api.mockResolvedValue(detail)
    const first = await loadSessionMessages("expanded")
    const second = await loadSessionMessages("expanded", {
      limit: first.history.limit,
    })
    expect(second.messages).toHaveLength(150)
    expect(
      api.mock.calls.map(([id, before, limit]) => [id, before, limit]),
    ).toEqual([
      ["expanded", undefined, 50],
      ["expanded", undefined, 50],
    ])
  })
})

describe("live message delivery and the journal", () => {
  it("preserves partial output in an active batch until the journal has a result", () => {
    const row = {
      id: "batch",
      turnId: "running",
      role: "assistant" as const,
      kind: "tool_calls" as const,
      content: "",
      timestamp: 1,
    }
    const call = { id: "call", function: { name: "read_file" } }
    const messages = [
      { ...row, toolCalls: [{ ...call, state: "run", output: "partial" }] },
    ]
    const session = { messages, history: emptyHistory, activeTurnId: "running" }
    const page = {
      messages: [{ ...row, toolCalls: [call] }],
      history: emptyHistory,
    }
    const first = mergeHistoryPage(page, session, messages)
    expect(first.messages[0].toolCalls?.[0].output).toBe("partial")
    const saved = {
      ...page,
      messages: [
        { ...row, toolCalls: [{ ...call, state: "done", output: "complete" }] },
      ],
    }
    const next = mergeHistoryPage(saved, session, messages)
    expect(next.messages[0].toolCalls?.[0].output).toBe("complete")
  })

  it("does not move an old live prefix to the bottom on reconnect or revive a cleared chat", async () => {
    const id = "long-live"
    updateChatStore({
      activeSessionId: id,
      messages: [],
      history: emptyHistory,
    })
    const ids = Array.from({ length: 60 }, (_, i) => "reply:msg-" + i)
    for (const message_id of ids) {
      deliver(
        id,
        {
          type: "TEXT_MESSAGE_CONTENT",
          session_id: id,
          payload: { messageId: message_id, delta: message_id, snapshot: true },
        },
        {
          type: "TEXT_MESSAGE_END",
          session_id: id,
          payload: {
            messageId: message_id,
            final: true,
            contextUsage: undefined,
            usage: undefined,
          },
        },
      )
    }
    const prior = getChatState()
    const api = vi.mocked(getSessionHistory)
    api.mockReset()
    api
      .mockResolvedValueOnce(page(10, 10, ids.slice(10)))
      .mockResolvedValueOnce(page(0, 0, ids.slice(0, 10)))
      .mockResolvedValueOnce(page(0, 0, []))
    const latest = mergeHistoryPage(
      await loadSessionMessages(id),
      prior,
      prior.messages,
    )
    expect(latest.messages.map((m) => m.id)).toEqual(ids.slice(10))
    const older = mergeHistoryPage(
      await loadSessionMessages(id, { before: latest.history.before }),
      latest,
      latest.messages,
      "older",
    )
    expect(older.messages.map((m) => m.id)).toEqual(ids)
    const cleared = mergeHistoryPage(
      await loadSessionMessages(id),
      prior,
      prior.messages,
    )
    expect(cleared.messages).toHaveLength(0)
  })

  it("keeps pending sends through transport acknowledgement until history or completion settles them", () => {
    const sessionId = "pending"
    updateChatStore({
      activeSessionId: sessionId,
      messages: [
        {
          id: "msg-a",
          role: "user",
          content: "a",
          timestamp: 1,
          delivery: "pending",
        },
      ],
      history: emptyHistory,
    })
    const empty = { messages: [], history: emptyHistory }
    function refresh() {
      const state = getChatState()
      return mergeHistoryPage(empty, state, state.messages).messages
    }
    expect(refresh()[0].delivery).toBe("pending")
    deliver(sessionId, {
      type: "input.ack",
      payload: { client_msg_id: "msg-a" },
    })
    expect(refresh()[0].delivery).toBe("accepted")
    deliver(sessionId, {
      type: "RUN_FINISHED",
      turn_id: "msg-a",
      payload: {
        runId: "msg-a",
        threadId: sessionId,
        status: "completed",
        cancelledInputIds: undefined,
      },
    })
    expect(refresh()).toHaveLength(0)
  })
})

it("restarts at the newest page after a journal rewrite invalidates an older cursor", async () => {
  const api = vi.mocked(getSessionHistory)
  api.mockReset()
  api
    .mockResolvedValueOnce({
      ...page(0, 0, ["wrong-prefix"]),
      history_epoch: "new",
    })
    .mockResolvedValueOnce({ ...page(5, 9, ["current"]), history_epoch: "new" })
  const previous = {
    history: { start: 5, before: 8, epoch: "old", limit: 50 },
    messages: [
      {
        id: "stale",
        role: "assistant" as const,
        content: "text",
        historyIndex: 5,
        timestamp: 1,
      },
    ],
  }
  const result = mergeHistoryPage(
    await loadSessionMessages("rewrite", { before: 8, epoch: "old" }),
    previous,
    previous.messages,
    "older",
  )
  expect(result.messages.map((row) => row.id)).toEqual(["current"])
  expect(result.history).toEqual({
    start: 5,
    before: 9,
    limit: 50,
    epoch: "new",
  })
  expect(
    api.mock.calls.map(([id, before, limit]) => [id, before, limit]),
  ).toEqual([
    ["rewrite", 8, 50],
    ["rewrite", undefined, 50],
  ])
})

it("preserves forkedFrom and forkIndex metadata in loaded and merged history pages", async () => {
  const api = vi.mocked(getSessionHistory)
  api.mockReset()
  api.mockResolvedValueOnce({
    ...page(0, 0, ["m1"]),
    forked_from: "origin-session",
    fork_index: 7,
  })

  const loaded = await loadSessionMessages("forked-session")
  expect(loaded.forkedFrom).toBe("origin-session")
  expect(loaded.forkIndex).toBe(7)

  const merged = mergeHistoryPage(
    loaded,
    { messages: [], history: emptyHistory },
    [],
    "latest",
  )
  expect(merged.forkedFrom).toBe("origin-session")
  expect(merged.forkIndex).toBe(7)
})

it("retains in-flight text on reconnect, then reconciles a terminal record without a body", async () => {
  const sessionId = "stream-refresh"
  const live = {
    activeTurnId: "turn",
    history: emptyHistory,
    messages: [
      {
        id: "reply",
        turnId: "turn",
        role: "assistant" as const,
        content: "partial",
        timestamp: 1,
        delivery: "live" as const,
      },
      {
        id: "queued",
        role: "user" as const,
        content: "another",
        timestamp: 2,
        delivery: "accepted" as const,
      },
    ],
  }
  const empty = { messages: [], history: emptyHistory }
  expect(mergeHistoryPage(empty, live, live.messages).messages).toEqual(
    live.messages,
  )
  const detail = page(0, 0, ["file"])
  detail.messages[0].turn_id = "turn"
  detail.turns = [
    {
      turn_id: "turn",
      turn_status: "stopped",
      elapsed_ms: 7812,
      cancelled_input_ids: ["queued"],
    },
  ]
  vi.mocked(getSessionHistory).mockResolvedValueOnce(detail)
  const restored = mergeHistoryPage(
    await loadSessionMessages(sessionId),
    live,
    live.messages,
  )
  expect(restored.messages).toMatchObject([
    { id: "file", turnElapsedMs: 7812 },
    { id: "queued", delivery: "cancelled" },
  ])
  expect(restored.isTyping).toBe(false)
  expect(
    mergeHistoryPage(empty, restored, restored.messages).messages,
  ).toMatchObject([{ id: "queued", delivery: "cancelled" }])
})

// Exercise the JSON boundary, including intentionally incomplete server events.
function deliver(session: string, ...frames: unknown[]) {
  for (const f of frames)
    handleStreamFrame(JSON.parse(JSON.stringify(f)), session)
}
