import { describe, expect, it, vi } from "vitest"

import { type SessionDetail, getSessionHistory } from "@/api/sessions"
import { emptyHistory, getChatState, updateChatStore } from "@/store/chat"

import { GatewayAgent } from "./gateway-agent"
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
      metadata: { index: before + i },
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
    await deliver("thread", {
      type: "CUSTOM",
      name: "picoclaw.message.retract",
      value: { messageId: "card:old" },
    })
    expect((await request).messages.map((row) => row.id)).toEqual(["reply"])
    expect((await second).messages).toHaveLength(2)
    expect(
      (await loadSessionMessages("thread", { before: 91 })).messages,
    ).toHaveLength(2)
  })
  it("preserves the latest tool output received before the batch is visible", async () => {
    const detail = page(0, 0, ["batch:tools"])
    detail.messages[0].id = "batch"
    detail.messages[0].content = ""
    detail.messages[0].toolCalls = [
      {
        id: "a",
        type: "function",
        function: { name: "read_file", arguments: "{}" },
      },
      {
        id: "b",
        type: "function",
        function: { name: "exec", arguments: "{}" },
      },
    ]
    vi.mocked(getSessionHistory).mockResolvedValueOnce(detail)
    const pending = loadSessionMessages("thread")
    for (const [id, output] of [
      ["a", "part"],
      ["b", "result"],
      ["a", "final"],
    ]) {
      handleStreamFrame(
        {
          type: "TOOL_CALL_RESULT",
          metadata: { state: "done" },
          messageId: "",
          toolCallId: id,
          content: output,
        },
        new GatewayAgent({ threadId: "thread" }),
      )
    }
    handleStreamFrame(
      {
        type: "ACTIVITY_SNAPSHOT",
        activityType: "tool_output",
        messageId: "late",
        content: {
          toolCallId: "a",
          state: "run",
          content: "stale",
        },
      },
      new GatewayAgent({ threadId: "thread" }),
    )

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
      m.metadata.index = 6 + Math.floor(i / 3)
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
  it.each(["before", "during"])(
    "keeps text and reasoning once when the history request starts %s replay",
    async (timing) => {
      const id = "stream-overlap"
      const detail = page(0, 0, ["r", "a"])
      detail.messages[0].role = "reasoning"
      const frames = ["REASONING_MESSAGE", "TEXT_MESSAGE"].flatMap(
        (kind, i) => {
          const row = detail.messages[i]
          row.metadata.turnId = "q"
          row.content = row.id.repeat(2)
          const messageId = row.id
          return [
            { type: kind + "_START", messageId, role: row.role },
            { type: kind + "_CONTENT", messageId, delta: row.id },
            { type: kind + "_CONTENT", messageId, delta: row.id },
            { type: kind + "_END", messageId },
          ]
        },
      )
      vi.mocked(getSessionHistory).mockResolvedValueOnce(detail)
      const stored = await loadSessionMessages(id)
      for (let i = 0; i <= frames.length; i++) {
        updateChatStore({
          activeSessionId: id,
          activeTurnId: "q",
          messages: [],
          history: emptyHistory,
        })
        await deliver(id, ...frames.slice(0, i))
        const current = getChatState()
        const baseline = timing === "before" ? [] : current.messages
        updateChatStore(mergeHistoryPage(stored, current, baseline))
        await deliver(id, ...frames.slice(i))
        expect(
          getChatState().messages.map((m) => m.content),
          "history after frame " + i,
        ).toEqual(["rr", "aa"])
      }
      updateChatStore({ activeTurnId: undefined })
    },
  )

  it("does not append replayed arguments to a journaled call awaiting its result", async () => {
    const id = "batch-overlap"
    const detail = page(0, 0, ["batch"])
    const args = '{"path":"guide.txt"}'
    detail.messages[0].content = ""
    detail.messages[0].toolCalls = [
      {
        id: "a",
        type: "function",
        function: { name: "read_file", arguments: args },
      },
    ]
    vi.mocked(getSessionHistory).mockResolvedValueOnce(detail)
    const { messages } = await loadSessionMessages(id)
    updateChatStore({ activeSessionId: id, messages })
    const start = {
      type: "TOOL_CALL_START",
      toolCallId: "a",
      toolCallName: "read_file",
      parentMessageId: "batch",
    }
    const delta = { type: "TOOL_CALL_ARGS", toolCallId: "a", delta: args }
    const call = () => getChatState().messages[0].toolCalls?.[0]
    await deliver(id, start, delta)
    expect(call()?.function?.arguments).toBe(args)
    expect(call()?.state).toBe("recorded")
    await deliver(
      id,
      {
        type: "TOOL_CALL_RESULT",
        messageId: "result",
        toolCallId: "a",
        content: "hello",
      },
      start,
      delta,
    )
    expect(call()).toMatchObject({
      state: "done",
      output: "hello",
      function: { arguments: args },
    })
  })

  it("keeps a journaled result if the socket stops midway through the arguments", async () => {
    const row = {
      id: "batch:tools",
      turnId: "q",
      role: "assistant" as const,
      kind: "tool_calls" as const,
      content: "",
      timestamp: 1,
    }
    const call = {
      id: "a",
      function: { name: "read_file", arguments: '{"path":"file"}' },
      output: "ok",
      state: "done",
    }
    const journal = {
      messages: [{ ...row, toolCalls: [call] }],
      turns: [{ turn_id: "q", turn_status: "completed" as const }],
      history: emptyHistory,
    }
    const live = {
      messages: [
        {
          ...row,
          toolCalls: [
            { id: "a", function: { name: "read_file", arguments: '{"path":' } },
          ],
        },
      ],
      activeTurnId: "q",
      history: emptyHistory,
    }
    const merged = mergeHistoryPage(journal, live, [])
    expect(merged.activeTurnId).toBeUndefined()
    expect(merged.messages[0].toolCalls).toEqual([call])
  })

  it("preserves partial output in an active batch until the journal has a result", async () => {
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
      await deliver(
        id,
        {
          type: "TEXT_MESSAGE_CONTENT",
          metadata: { sessionId: id },
          messageId: message_id,
          delta: message_id,
        },
        {
          type: "TEXT_MESSAGE_END",
          metadata: { sessionId: id },
          messageId: message_id,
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

  it("keeps pending sends through transport acknowledgement until history or completion settles them", async () => {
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
    await deliver(sessionId, {
      type: "input.ack",
      payload: { client_msg_id: "msg-a" },
    })
    expect(refresh()[0].delivery).toBe("accepted")
    await deliver(sessionId, {
      type: "RUN_FINISHED",
      metadata: { turnId: "msg-a" },
      runId: "msg-a",
      threadId: sessionId,
      outcome: { type: "success" },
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
  detail.messages[0].metadata.turnId = "turn"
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
async function deliver(session: string, ...frames: unknown[]) {
  const agent = new GatewayAgent({ threadId: session })
  for (const f of frames)
    await handleStreamFrame(JSON.parse(JSON.stringify(f)), agent)
}

it("keeps repeated tool IDs separate when reopening multiple turns", async () => {
  const detail = page(0, 0, ["a", "result-a", "b", "result-b"])
  for (const i of [0, 2]) {
    const call = detail.messages[i]
    const result = detail.messages[i + 1]
    call.metadata.turnId = result.metadata.turnId = call.id
    call.content = ""
    call.toolCalls = [
      {
        id: "call_0",
        type: "function",
        function: { name: "exec", arguments: "{}" },
      },
    ]
    result.role = "tool"
    result.toolCallId = "call_0"
  }
  vi.mocked(getSessionHistory).mockResolvedValueOnce(detail)
  const { messages } = await loadSessionMessages("thread")
  expect(messages.map((m) => m.toolCalls?.[0].output)).toEqual([
    "result-a",
    "result-b",
  ])
})
