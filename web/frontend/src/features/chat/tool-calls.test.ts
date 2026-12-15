import { describe, expect, it } from "vitest"

import {
  getToolCallRawInput,
  mergeToolResult,
  parseToolCallsFromContent,
  parseToolCallsValue,
} from "./tool-calls"

describe("parseToolCallsValue", () => {
  it("ignores values that are not arrays", () => {
    expect(parseToolCallsValue(undefined)).toBeUndefined()
    expect(parseToolCallsValue("[]")).toBeUndefined()
    expect(parseToolCallsValue({})).toBeUndefined()
  })

  it("drops entries that carry no usable fields", () => {
    expect(parseToolCallsValue([null, 42, "text", {}])).toBeUndefined()
    expect(parseToolCallsValue([{ function: { name: "" } }])).toBeUndefined()
  })

  it("keeps id, type, function and extra content fields", () => {
    const toolCalls = parseToolCallsValue([
      {
        id: "call-1",
        type: "function",
        function: { name: "exec", arguments: '{"command":"ls"}' },
        extra_content: { tool_feedback_explanation: "listing files" },
      },
    ])

    expect(toolCalls).toEqual([
      {
        id: "call-1",
        type: "function",
        function: { name: "exec", arguments: '{"command":"ls"}' },
        extraContent: { toolFeedbackExplanation: "listing files" },
      },
    ])
  })

  it("keeps full tool input and output", () => {
    expect(
      parseToolCallsValue([
        {
          id: "call-1",
          function: { name: "exec", arguments: '{"command":"ls"}' },
          input: '{\n  "command": "ls"\n}',
          output: "file.txt",
          state: "failed",
        },
      ]),
    ).toEqual([
      {
        id: "call-1",
        function: { name: "exec", arguments: '{"command":"ls"}' },
        input: '{\n  "command": "ls"\n}',
        output: "file.txt",
        state: "failed",
      },
    ])
  })

  it("keeps a function that only carries arguments", () => {
    expect(parseToolCallsValue([{ function: { arguments: "{}" } }])).toEqual([
      { function: { arguments: "{}" } },
    ])
  })

  it("ignores non-string extra content explanations", () => {
    expect(
      parseToolCallsValue([
        { id: "call-1", extra_content: { tool_feedback_explanation: 7 } },
      ]),
    ).toEqual([{ id: "call-1" }])
  })
})

describe("parseToolCallsFromContent", () => {
  it("parses legacy tool feedback blocks with arguments and explanation", () => {
    const content = [
      "🔧 `exec`",
      "Listing the workspace",
      "```json",
      '{"command":"ls"}',
      "```",
    ].join("\n")

    expect(parseToolCallsFromContent(content)).toEqual([
      {
        type: "function",
        function: { name: "exec", arguments: '{"command":"ls"}' },
        extraContent: { toolFeedbackExplanation: "Listing the workspace" },
      },
    ])
  })

  it("keeps the tool name when no code fence is present", () => {
    expect(
      parseToolCallsFromContent("🔧 `web_search`\nSearch the web"),
    ).toEqual([
      {
        type: "function",
        function: { name: "web_search" },
        extraContent: { toolFeedbackExplanation: "Search the web" },
      },
    ])
  })

  it("returns undefined for regular assistant text", () => {
    expect(parseToolCallsFromContent("Just a normal answer")).toBeUndefined()
    expect(parseToolCallsFromContent("")).toBeUndefined()
  })
})

describe("getToolCallRawInput", () => {
  it("prefers full toolCall.input over truncated function.arguments", () => {
    expect(
      getToolCallRawInput({
        function: { name: "read_file", arguments: '{"path":"trunc...' },
        input: '{"path":"src/full/path.ts"}',
      }),
    ).toBe('{"path":"src/full/path.ts"}')
  })

  it("falls back to function.arguments when input is missing or blank", () => {
    expect(
      getToolCallRawInput({
        function: { name: "exec", arguments: ' {"command":"ls"} ' },
        input: "   ",
      }),
    ).toBe('{"command":"ls"}')
  })
})

describe("mergeToolResult", () => {
  it("scans past user approval_reply control messages to merge tool output", () => {
    const updated = mergeToolResult(
      [
        {
          id: "tools-1",
          role: "assistant",
          kind: "tool_calls",
          content: "",
          timestamp: 1,
          toolCalls: [{ id: "call-1", function: { name: "exec" } }],
        },
        {
          id: "apr-1",
          role: "assistant",
          kind: "approval",
          content: "Approve?",
          timestamp: 2,
          approval: { token: "tok" },
        },
        {
          id: "reply-1",
          role: "user",
          control: "approval_reply",
          content: "approve tok",
          timestamp: 3,
        },
      ],
      { toolCallId: "call-1", output: "ok", state: "completed" },
    )

    expect(updated[0].toolCalls?.[0]).toMatchObject({
      output: "ok",
      state: "completed",
    })
  })

  it("stops scanning at an ordinary user turn boundary", () => {
    const initial = [
      {
        id: "tools-1",
        role: "assistant" as const,
        kind: "tool_calls" as const,
        content: "",
        timestamp: 1,
        toolCalls: [{ id: "call-1", function: { name: "exec" } }],
      },
      {
        id: "u-2",
        role: "user" as const,
        content: "next question",
        timestamp: 2,
      },
    ]

    const updated = mergeToolResult(initial, {
      toolCallId: "call-1",
      output: "late",
    })
    expect(updated).toBe(initial)
  })
})
