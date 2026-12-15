import { describe, expect, it } from "vitest"

import { type ChatMessage, emptyHistory } from "@/store/chat"

import { mergeHistoryMessages, mergeHistoryPage } from "./history"

function message(overrides: Partial<ChatMessage> = {}): ChatMessage {
  return {
    id: "message-1",
    role: "assistant",
    content: "hello",
    timestamp: 1_700_000_000_000,
    ...overrides,
  }
}

describe("mergeHistoryMessages", () => {
  it("returns an empty list when both inputs are empty", () => {
    expect(mergeHistoryMessages([], [])).toEqual([])
  })

  it("prepends history messages and keeps current ones", () => {
    const history = [
      message({ id: "hist-1", content: "old", timestamp: 1_600_000_000_000 }),
    ]
    const current = [
      message({ id: "local-1", content: "new", timestamp: 1_700_000_000_000 }),
    ]

    expect(
      mergeHistoryMessages(history, current).map((item) => item.id),
    ).toEqual(["hist-1", "local-1"])
  })

  it("drops history entries whose id already exists locally", () => {
    const history = [message({ id: "same", content: "from history" })]
    const current = [message({ id: "same", content: "from current" })]

    expect(mergeHistoryMessages(history, current)).toEqual(current)
  })

  it("keeps equal answers with different IDs", () => {
    const history = [message({ id: "hist-1" })]
    const current = [message({ id: "local-1" })]

    expect(mergeHistoryMessages(history, current)).toEqual([
      ...history,
      ...current,
    ])
  })

  it("matches uploads by request ID after the data URL becomes a download URL", () => {
    const sent = message({
      id: "msg-1",
      role: "user",
      attachments: [{ type: "file", url: "data:text/plain;base64,QQ==" }],
    })
    const saved = {
      ...sent,
      historyIndex: 0,
      attachments: [
        { type: "file" as const, url: "/v1/workspace/uploads/id/report.txt" },
      ],
    }
    const page = {
      messages: [saved],
      history: { start: 0, before: 0, limit: 50 },
    }
    const result = mergeHistoryPage(
      page,
      { messages: [sent], history: emptyHistory },
      [sent],
    )
    expect(result.messages).toEqual([saved])
  })

  it("keeps equal text sent with distinct request IDs", () => {
    const first = message({ id: "msg-first", role: "user" })
    const second = message({ ...first, id: "msg-second" })
    expect(mergeHistoryMessages([first], [second])).toEqual([first, second])
  })

  it("keeps messages whose attachments differ", () => {
    const history = [
      message({
        id: "hist-1",
        attachments: [{ type: "image", url: "a.png", filename: "a.png" }],
      }),
    ]
    const current = [
      message({
        id: "local-1",
        attachments: [{ type: "image", url: "a.png", filename: "b.png" }],
      }),
    ]

    expect(mergeHistoryMessages(history, current)).toHaveLength(2)
  })

  it("keeps journal order even if client timestamps precede the history", () => {
    const history = [
      message({ id: "seconds", content: "seconds", timestamp: 1_700_000_000 }),
      message({
        id: "iso",
        content: "iso",
        timestamp: "2023-11-14T22:13:21.000Z",
      }),
    ]
    const current = [
      message({
        id: "millis",
        content: "millis",
        timestamp: 1_699_999_999_000,
      }),
    ]

    expect(
      mergeHistoryMessages(history, current).map((item) => item.id),
    ).toEqual(["seconds", "iso", "millis"])
  })

  it("keeps a history row with a missing timestamp", () => {
    const history = [message({ id: "invalid", timestamp: "not-a-date" })]
    const current = [message({ id: "valid", timestamp: 1_700_000_000_000 })]

    expect(
      mergeHistoryMessages(history, current).map((item) => item.id),
    ).toEqual(["invalid", "valid"])
  })
  it("applies a newer card revision in its original position", () => {
    const history = [
      message({ id: "hist-1", content: "question", role: "user" }),
      message({ id: "card:a", content: "old", historyIndex: 2 }),
      message({ id: "hist-3", content: "explanation" }),
    ]
    const current = [
      message({ id: "card:a", content: "updated", timestamp: 1 }),
      message({ id: "card:b", content: "updated", timestamp: 0 }),
    ]
    const rows = mergeHistoryMessages(history, current)
    expect(rows.map(({ id }) => id)).toEqual([
      "hist-1",
      "card:a",
      "hist-3",
      "card:b",
    ])
    expect(rows[1]).toMatchObject({ content: "updated", historyIndex: 2 })
  })
})

describe("merging a fetched page into a running chat", () => {
  it("keeps older pages first and replaces stale captions from before a reconnect", () => {
    const prior = [
      message({ id: "old", historyIndex: 0 }),
      message({ id: "card:a", historyIndex: 1, content: "before disconnect" }),
      message({ id: "card:b", historyIndex: 2, content: "removed" }),
    ]
    const current = { messages: prior, history: emptyHistory }
    const page = {
      messages: [
        prior[0],
        message({ id: "card:a", historyIndex: 1, content: "offline edit" }),
      ],
      history: { start: 0, before: 0, limit: 50 },
    }
    const result = mergeHistoryPage(page, current, prior)
    expect(result.messages.map((m) => m.id)).toEqual(["old", "card:a"])
    expect(result.messages[1].content).toBe("offline edit")
    expect(result.history.start).toBe(0)
    expect(result.history.before).toBe(0)
  })

  it("does not keep a deleted card or lose the adjacent reply after offsets shift", () => {
    const prior = ["card:a", "b", "c", "d", "e", "f"].map((id, historyIndex) =>
      message({ id, historyIndex }),
    )
    const latest = ["d", "e", "f"].map((id, i) =>
      message({ id, historyIndex: i + 2 }),
    )
    const refreshed = mergeHistoryPage(
      { messages: latest, history: { start: 2, before: 5, limit: 50 } },
      { messages: prior, history: emptyHistory },
      prior,
    )
    expect(refreshed.history.before).toBe(5)
    const previous = ["b", "c"].map((id, historyIndex) =>
      message({ id, historyIndex }),
    )
    const all = mergeHistoryPage(
      { messages: previous, history: { start: 0, before: 0, limit: 50 } },
      refreshed,
      refreshed.messages,
      "older",
    )
    expect(all.messages.map(({ id }) => id)).toEqual(["b", "c", "d", "e", "f"])
    expect(all.history.before).toBe(0)
  })

  it("keeps live changes and deletions that happened while history loaded", () => {
    const initial = [
      message({ id: "card:a", historyIndex: 0, content: "initial" }),
      message({ id: "card:b", historyIndex: 1 }),
    ]
    const page = {
      messages: initial,
      history: { start: 0, before: 0, limit: 50 },
    }
    const current = {
      history: emptyHistory,
      messages: [
        { ...initial[0], content: "newer" },
        message({ id: "card:c" }),
      ],
    }
    expect(mergeHistoryPage(page, current, initial).messages).toMatchObject([
      { id: "card:a", content: "newer", historyIndex: 0 },
      { id: "card:c" },
    ])
  })

  it("keeps a repeated question sent during a refresh", () => {
    const existing = message({ id: "saved", role: "user", historyIndex: 0 })
    const sent = message({ id: "live", role: "user" })
    const page = {
      messages: [{ ...existing }],
      history: { start: 0, before: 0, limit: 50 },
    }
    const result = mergeHistoryPage(
      page,
      { messages: [existing, sent], history: emptyHistory },
      [existing],
    )
    expect(result.messages.map((row) => row.id)).toEqual(["saved", "live"])
  })

  it("keeps a missing range fetchable after a long disconnect", () => {
    const old = message({ id: "old", historyIndex: 0 })
    const latest = message({ id: "latest", historyIndex: 2 })
    const first = mergeHistoryPage(
      { messages: [latest], history: { start: 2, before: 7, limit: 50 } },
      { messages: [old], history: emptyHistory },
      [old],
    )
    expect(first.history.start).toBe(2)
    expect(first.history.before).toBe(7)
    expect(first.messages.map((m) => m.id)).toEqual(["latest"])
    const filled = mergeHistoryPage(
      {
        messages: [old, message({ id: "middle", historyIndex: 1 })],
        history: { start: 0, before: 0, limit: 50 },
      },
      first,
      first.messages,
      "older",
    )
    expect(filled.history.start).toBe(0)
    expect(filled.messages.map(({ id }) => id)).toEqual([
      "old",
      "middle",
      "latest",
    ])
  })

  it("does not consume a better ID match for repeated text", () => {
    const prior = [message({ id: "second", role: "user" })]
    const history = [
      message({ id: "first", role: "user" }),
      message({ id: "second", role: "user" }),
    ]
    expect(mergeHistoryMessages(history, prior).map((m) => m.id)).toEqual([
      "first",
      "second",
    ])
  })

  it("attaches a live edit to a newly loaded older page without merging unrelated text", () => {
    const prior = [
      message({ id: "recent", historyIndex: 3 }),
      message({ id: "card:a", content: "edited" }),
      message({ id: "new", role: "user" }),
    ]
    const page = {
      history: { start: 1, before: 1, limit: 50 },
      messages: [
        message({ id: "old", role: "user", historyIndex: 1 }),
        message({ id: "card:a", content: "prior", historyIndex: 2 }),
      ],
    }
    const result = mergeHistoryPage(
      page,
      { messages: prior, history: emptyHistory },
      prior.slice(0, 1),
      "older",
    )
    expect(result.messages.map((m) => m.id)).toEqual([
      "old",
      "card:a",
      "recent",
      "new",
    ])
    expect(result.messages[1]).toMatchObject({
      historyIndex: 2,
      content: "edited",
    })
  })
})
