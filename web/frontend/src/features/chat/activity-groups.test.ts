import { describe, expect, it } from "vitest"

import type { ChatMessage } from "@/store/chat"

import { type ChatRenderMessage, buildChatRenderItems } from "./activity-groups"

function message(
  id: string,
  kind: ChatMessage["kind"],
  role: ChatMessage["role"] = "assistant",
): ChatRenderMessage {
  return {
    message: { id, role, content: id, timestamp: 0, kind },
    offset: 0,
  }
}

function ids(item: ReturnType<typeof buildChatRenderItems>[number]) {
  return item.type === "activity"
    ? item.items.map(({ message: itemMessage }) => itemMessage.id)
    : [item.item.message.id]
}

describe("buildChatRenderItems", () => {
  it("keeps approval prompts inside the running turn activity", () => {
    const items = buildChatRenderItems([
      message("thought-1", "thought"),
      message("tool-1", "tool_calls"),
      message("approval-1", "approval"),
      message("tool-2", "tool_calls"),
      message("thought-2", "thought"),
    ])

    expect(items).toHaveLength(1)
    expect(items[0].type).toBe("activity")
    expect(ids(items[0])).toEqual([
      "thought-1",
      "tool-1",
      "approval-1",
      "tool-2",
      "thought-2",
    ])
  })

  it("groups model failover notices with the turn activity", () => {
    const items = buildChatRenderItems([
      message("thought-1", "thought"),
      message("failover-1", "model_failover"),
      message("tool-1", "tool_calls"),
    ])

    expect(items).toHaveLength(1)
    expect(items[0].type).toBe("activity")
    expect(ids(items[0])).toEqual(["thought-1", "failover-1", "tool-1"])
  })

  it("does not start an activity card from an approval alone", () => {
    const items = buildChatRenderItems([message("approval-1", "approval")])

    expect(items).toEqual([
      {
        type: "message",
        item: expect.objectContaining({
          message: expect.objectContaining({ id: "approval-1" }),
        }),
      },
    ])
  })

  it("keeps an approval reply and its notice inside the running turn activity", () => {
    const items = buildChatRenderItems([
      message("thought-1", "thought"),
      message("tool-1", "tool_calls"),
      message("approval-1", "approval"),
      {
        message: {
          id: "reply-1",
          role: "user",
          content: "approve 0123456789abcdef0123456789abcdef",
          timestamp: 0,
          control: "approval_reply",
        },
        offset: 0,
      },
      message("notice-1", "approval_notice"),
      message("tool-2", "tool_calls"),
      message("thought-2", "thought"),
    ])

    expect(items).toHaveLength(1)
    expect(items[0].type).toBe("activity")
    expect(ids(items[0])).toEqual([
      "thought-1",
      "tool-1",
      "approval-1",
      "reply-1",
      "notice-1",
      "tool-2",
      "thought-2",
    ])
  })

  it("does not start an activity card from an approval notice alone", () => {
    const items = buildChatRenderItems([message("notice-1", "approval_notice")])

    expect(items).toEqual([
      {
        type: "message",
        item: expect.objectContaining({
          message: expect.objectContaining({ id: "notice-1" }),
        }),
      },
    ])
  })

  it("still splits activity across a regular user message", () => {
    const items = buildChatRenderItems([
      message("thought-1", "thought"),
      message("user-1", undefined, "user"),
      message("thought-2", "thought"),
    ])

    expect(items.map((item) => item.type)).toEqual([
      "activity",
      "message",
      "activity",
    ])
  })

  it("still splits activity across a regular assistant reply", () => {
    const items = buildChatRenderItems([
      message("thought-1", "thought"),
      message("reply-1", "normal"),
      message("thought-2", "thought"),
    ])

    expect(items.map((item) => item.type)).toEqual([
      "activity",
      "message",
      "activity",
    ])
  })
})

describe("turn work and answer boundaries", () => {
  const call = (id: string, parentMessageId: string) => {
    const item = message(id, "tool_calls")
    item.message.parentMessageId = parentMessageId
    return item
  }
  it("groups all narration up to the last call and preserves multi-part answers", () => {
    const rows = buildChatRenderItems([
      message("q", undefined, "user"),
      message("plan", "normal"),
      call("a", "plan"),
      message("checking", "normal"),
      call("b", "checking"),
      call("c", "checking"),
      message("one", "normal"),
      message("two", "normal"),
    ])
    expect(rows.map(ids)).toEqual([
      ["q"],
      ["plan", "a", "checking", "b", "c"],
      ["one"],
      ["two"],
    ])
    expect(rows[1].type).toBe("activity")
  })
  it("keeps narration, reasoning and calls together before any answer arrives", () => {
    const rows = buildChatRenderItems([
      message("thinking", "thought"),
      message("opening", "normal"),
      message("checking", "normal"),
      call("a", "checking"),
    ])
    expect(rows.map(ids)).toEqual([["thinking", "opening", "checking", "a"]])
    expect(rows[0].type).toBe("activity")
  })
  it("folds work on both sides of an injected prompt", () => {
    const follow = message("follow", undefined, "user")
    follow.message.steered = true
    const rows = buildChatRenderItems([
      message("opening", "normal"),
      call("first", "opening"),
      follow,
      message("checking", "normal"),
      call("second", "checking"),
      message("answer", "normal"),
    ])
    expect(rows.map(ids)).toEqual([
      ["opening", "first"],
      ["follow"],
      ["checking", "second"],
      ["answer"],
    ])
    expect(rows.map((row) => row.type)).toEqual([
      "activity",
      "message",
      "activity",
      "message",
    ])
  })
  it("does not acquire an unscoped earlier delivery for the following run", () => {
    const tool = call("tool", "a")
    tool.message.turnId = "new"
    expect(
      buildChatRenderItems([message("command", "normal"), tool]).map(ids),
    ).toEqual([["command"], ["tool"]])
  })
  it("keeps standalone attachments out of the disclosure", () => {
    const file = message("file", "normal")
    file.message.attachments = [{ type: "file", url: "/pico/media/example" }]
    const rows = buildChatRenderItems([
      file,
      message("intro", "normal"),
      call("a", "intro"),
      message("answer", "normal"),
    ])
    expect(rows.map(ids)).toEqual([["file"], ["intro", "a"], ["answer"]])
  })
  it("does not fold the previous answer at a turn boundary without a visible prompt", () => {
    const answer = message("answer", "normal")
    answer.message.turnId = "earlier"
    const tool = call("tool", "current")
    tool.message.turnId = "current"
    expect(buildChatRenderItems([answer, tool]).map(ids)).toEqual([
      ["answer"],
      ["tool"],
    ])
  })
})
