import { expect, it } from "vitest"

import { sessionState } from "@/store/chat"

import { applyDelta, project } from "./projection"
import type { Delta, Preview, Snapshot } from "./types"

const identity = { id: "plot", instanceId: "one" }
const initial: Snapshot = {
  epoch: "e",
  sequence: 1,
  items: [
    {
      ...identity,
      revision: 1,
      kind: "canvas",
      fallback: "Plot",
      canvas: { kind: "html", source: "<p>1</p>" },
    },
  ],
}
const delta: Delta = {
  epoch: "e",
  sequence: 2,
  ops: [
    {
      ...identity,
      kind: "patch_canvas",
      edits: [{ old_text: "1", new_text: "$&" }],
    },
  ],
}
it("retains previous revisions and applies text edits literally", () => {
  const next = applyDelta(initial, delta)
  expect(next.items[0].canvas?.source).toBe("<p>$&</p>")
  expect(next.items[0].history).toEqual([
    { revision: 1, canvas: initial.items[0].canvas },
  ])
  expect(initial.items[0].canvas?.source).toBe("<p>1</p>")
  expect(applyDelta(next, delta)).toBe(next)
  expect(() => applyDelta(initial, { ...delta, sequence: 3 })).toThrow()
  expect(() =>
    applyDelta(initial, {
      ...delta,
      ops: [{ ...delta.ops[0], instanceId: "other" }],
    }),
  ).toThrow()
})
it("rejects an ambiguous batch atomically", () => {
  const before = JSON.stringify(initial)
  expect(() =>
    applyDelta(initial, {
      ...delta,
      ops: [
        {
          ...delta.ops[0],
          edits: [
            { old_text: "1", new_text: "2" },
            { old_text: "p", new_text: "a" },
          ],
        },
      ],
    }),
  ).toThrow()
  expect(JSON.stringify(initial)).toBe(before)
})
it("reconciles preview updates and removes cleared rows", () => {
  const content: Preview = {
    previewId: "P",
    revision: 2,
    kind: "canvas",
    state: "streaming",
    canvasKind: "svg",
    canvasChunk: "<svg/>",
  }
  const prev = sessionState(
    project(sessionState(), { activityType: "genui-preview", content }, 100),
  )
  expect(prev.messages[0].genui?.canvas?.source).toBe("<svg/>")
  expect(
    project(
      prev,
      { activityType: "genui-preview", content: { ...content, revision: 1 } },
      110,
    ),
  ).toEqual({})
  expect(
    project(
      prev,
      {
        activityType: "genui-preview",
        content: { ...content, state: "clear" },
      },
      120,
    ).messages,
  ).toEqual([])
})

it("attaches snapshot items only inside the history window and restores older anchors", async () => {
  const { mergeHistoryPage } = await import("../chat/history")
  const prev = sessionState({
    history: { start: 75, before: 75, limit: 50 },
    messages: [
      {
        role: "assistant",
        id: "recent",
        timestamp: 1,
        content: "recent",
        historyIndex: 75,
      },
    ],
  })
  const state = {
    ...prev,
    ...project(prev, { activityType: "genui-snapshot", content: initial }, 100),
  }
  expect(state.messages).toEqual(prev.messages)
  const live = project(
    state,
    {
      activityType: "genui-delta",
      content: {
        epoch: "e",
        sequence: 2,
        ops: [
          {
            kind: "upsert_canvas",
            id: "two",
            instanceId: "two",
            canvas: initial.items[0].canvas,
          },
        ],
      },
    },
    101,
  )
  expect(live.messages?.map((m) => m.id)).toEqual(["recent", "genui:two"])
  const page = {
    messages: [{ ...prev.messages[0], id: "genui:one", historyIndex: 50 }],
    history: { start: 50, before: 50, limit: 25 },
  }
  const older = mergeHistoryPage(page, state, prev.messages, "older")
  expect(older.messages[0].genui).toBe(initial.items[0])
  const restored = { ...state, ...older }
  expect(mergeHistoryPage(prev, restored, restored.messages).messages).toEqual(
    prev.messages,
  )
})
it("only requests stage expansion for the initial live insertion", async () => {
  const { mergeHistoryMessages } = await import("../chat/history")
  const first = project(
    sessionState(),
    {
      activityType: "genui-delta",
      content: {
        epoch: "e",
        sequence: 1,
        ops: [
          {
            ...identity,
            kind: "upsert_canvas",
            canvas: { kind: "html", source: "", placement: "stage" },
          },
        ],
      },
    },
    100,
  ).messages!
  expect(first[0].autoExpand).toBe(true)
  expect(
    mergeHistoryMessages([{ ...first[0], historyIndex: 0 }], first)[0]
      .autoExpand,
  ).toBe(false)
})
