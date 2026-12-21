import { expect, inject, it, vi } from "vitest"

import { type SessionDetail, getSessionHistory } from "@/api/sessions"
import { type ChatMessage, getChatState, updateChatStore } from "@/store/chat"

import cases from "../../../../../testdata/protocol-fixtures/scenarios.json"
import { buildChatRenderItems } from "./activity-groups"
import type { StreamFrame } from "./agui-protocol"
import { loadSessionMessages } from "./history"
import { handleStreamFrame } from "./protocol"

vi.mock("@/api/sessions", () => ({ getSessionHistory: vi.fn() }))

for (const scenario of cases)
  it("shared stream: " + scenario.name, () => {
    const stop = scenario.name === "stop"
    updateChatStore({
      activeSessionId: "room",
      isTyping: false,
      activeTurnId: undefined,
      contextUsage: undefined,
      compactionMarkers: [],
      messages: stop
        ? ["follow", "withdrawn", "next"].map((id) => ({
            id,
            role: "user",
            content: id,
            timestamp: 1,
            delivery: "pending",
          }))
        : [],
    })
    for (const frame of (scenario.beforeReconnect ?? []) as StreamFrame[])
      handleStreamFrame(frame, "room")
    for (const frame of scenario.frames as StreamFrame[]) {
      handleStreamFrame(frame, "room")
      if (scenario.name === "tool" && frame.type === "ACTIVITY_SNAPSHOT")
        expect(getChatState().messages[0].toolCalls?.[0].output).toBe("live")
    }
    const state = getChatState(),
      rows = state.messages
    if (scenario.answer)
      expect(rows.map((row) => row.content)).toEqual([scenario.answer])
    switch (scenario.name) {
      case "stream":
      case "resume":
        expect(rows[0].usage?.total_tokens).toBe(7)
        break
      case "reasoning":
        expect(rows[0].kind).toBe("thought")
        break
      case "tool":
        expect(rows[0].toolCalls?.[0]).toMatchObject({
          function: { arguments: '{"x":1}' },
          output: "finished",
          state: "done",
        })
        break
      case "approval":
        expect(rows[0].approval?.status).toBe("approved")
        break
      case "surface":
        expect(rows).toHaveLength(1)
        expect(rows[0].genui).toMatchObject({
          instanceId: "instance",
          revision: 1,
          card: { root: { type: "Text", props: { text: "Travel" } } },
        })
        break
      case "stop":
        expect(state.isTyping).toBe(false)
        expect(rows[0].turnId).toBe("q")
        expect(rows.slice(1).map((row) => row.delivery)).toEqual([
          "cancelled",
          "cancelled",
        ])
        break
      case "media":
        expect(rows[0].attachments?.[0].filename).toBe("out.png")
        expect(state.contextUsage?.used_percent).toBe(50)
        expect(state.compactionMarkers).toHaveLength(1)
        break
      case "tool_keyless":
        expect(rows[0].toolCalls).toMatchObject([
          {
            id: "batch-keyless:item:0",
            function: { name: "read_file", arguments: '{"path":"a.md"}' },
          },
          {
            id: "batch-keyless:item:1",
            function: { name: "read_file", arguments: '{"path":"b.md"}' },
          },
        ])
        break
      default:
        throw Error("unknown scenario")
    }
  })

for (const scenario of cases)
  if (scenario.textFrames)
    it("shared fallback: " + scenario.name, () => {
      updateChatStore({ activeSessionId: "room", messages: [] })
      for (const frame of scenario.textFrames as StreamFrame[])
        handleStreamFrame(frame, "room")
      expect(getChatState().messages.at(-1)?.content).toEqual(scenario.fallback)
    })

// test:ag-ui captures these files from a fresh local Gateway. Compare the
// product's actual live and history reducers, in addition to the SDK check.
// A failed run can have a live error notice with no persisted assistant body.
declare module "vitest" {
  interface ProvidedContext {
    gatewayRuns: { file: string; data: string }[]
  }
}

for (const { file, data } of inject("gatewayRuns")) {
  if (file === "error.json") continue
  it("live and reopened work rows: " + file, async () => {
    const trace: {
      input: { threadId: string; messages: ChatMessage[] }
      followUp?: { messages: ChatMessage[] }
      frames: StreamFrame[]
      history: SessionDetail["messages"]
    } = JSON.parse(data)
    const id = trace.input.threadId
    updateChatStore({
      activeSessionId: id,
      activeTurnId: undefined,
      isTyping: false,
      compactionMarkers: [],
      messages: [
        ...trace.input.messages,
        ...(trace.followUp?.messages ?? []),
      ].map((m) => ({
        ...m,
        timestamp: 1,
        delivery: "pending",
      })),
    })
    for (const f of trace.frames) handleStreamFrame(f, id)
    expect(getChatState().isTyping).toBe(false)
    vi.mocked(getSessionHistory).mockResolvedValueOnce({
      id,
      summary: "",
      start: 0,
      next_before: 0,
      total: trace.history.length,
      created: "",
      updated: "",
      messages: trace.history,
    })
    const reopened = await loadSessionMessages(id)
    const display = (rows: ChatMessage[]) =>
      buildChatRenderItems(
        rows.map((message, offset) => ({ message, offset })),
      ).map((item) => {
        const members = item.type === "activity" ? item.items : [item.item]
        return {
          type: item.type,
          entries: members.map(({ message: m }) => ({
            id: m.id,
            kind: m.kind,
            content: m.content,
            parent: m.parentMessageId,
            attachments: m.attachments,
            calls: m.toolCalls?.map(({ id, function: fn, output, state }) => ({
              id,
              fn,
              output,
              state,
            })),
          })),
        }
      })
    const live = display(getChatState().messages)
    expect(live).toEqual(display(reopened.messages))
    if (file === "send-file.json" || file === "loop.json") {
      expect(live.map((item) => item.type)).toEqual([
        "message",
        "activity",
        "message",
      ])
      expect(
        live[1].entries.some((m) => m.content === "Checking file 1."),
      ).toBe(true)
      const [reply] = live[2].entries
      if (file === "send-file.json") {
        expect(reply.content).toBe("")
        expect(reply.attachments?.[0].filename).toBe("guide.txt")
      } else
        expect(reply.content).toMatch(
          /^I stopped because the same tool kept failing/,
        )
    }
  })
}
