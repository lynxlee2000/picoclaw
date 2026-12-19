import { expect, it } from "vitest"

import { getChatState, updateChatStore } from "@/store/chat"

import cases from "../../../../../testdata/protocol-fixtures/scenarios.json"
import type { StreamFrame } from "./agui-protocol"
import { handleStreamFrame } from "./protocol"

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
    for (const frame of scenario.frames as StreamFrame[]) {
      handleStreamFrame(frame, "room")
      if (scenario.name === "tool" && frame.type === "ACTIVITY_DELTA")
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
        expect(rows[0].genui).toMatchObject({instanceId:"instance",revision:1,card:{root:{type:"Text",props:{text:"Travel"}}}})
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
          { id: "item:0", function: { name: "read_file", arguments: '{"path":"a.md"}' } },
          { id: "item:1", function: { name: "read_file", arguments: '{"path":"b.md"}' } },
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
      expect(getChatState().messages.map((m) => m.content)).toEqual([
        scenario.fallback,
      ])
    })
