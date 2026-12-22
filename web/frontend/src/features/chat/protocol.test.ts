import { getDefaultStore } from "jotai"
import { toast } from "sonner"
import { beforeEach, describe, expect, it, vi } from "vitest"

import {
  emptyHistory,
  getChatState,
  getSplitSessionStates,
  sessionRunningAtom,
  splitSessionStatesAtom,
  unreadSessionIdsAtom,
  updateChatStore,
} from "@/store/chat"

import { GatewayAgent } from "./gateway-agent"
import { handlePicoActivityMessage, handleStreamFrame } from "./protocol"

vi.mock("sonner", () => ({ toast: { error: vi.fn() } }))

const SESSION = "session-1"

beforeEach(() => {
  updateChatStore({
    messages: [],
    isTyping: false,
    isCompacting: false,
    compactionMarkers: [],
    contextUsage: undefined,
    activeSessionId: SESSION,
    activeTurnId: undefined,
  })
  getDefaultStore().set(sessionRunningAtom, {})
  getDefaultStore().set(splitSessionStatesAtom, {})
  getDefaultStore().set(unreadSessionIdsAtom, new Set<string>())
  vi.mocked(toast.error).mockClear()
})

describe("handleStreamFrame session filtering", () => {
  it("ignores messages addressed to another session", async () => {
    await deliver(SESSION, {
      type: "RUN_STARTED",
      metadata: { sessionId: "another-session", turnId: "msg-a" },
      runId: "msg-a",
      threadId: SESSION,
    })

    expect(getChatState().isTyping).toBe(false)
  })

  it("accepts messages without a session id", async () => {
    await deliver(SESSION, {
      type: "RUN_STARTED",
      metadata: { turnId: "msg-a" },
      runId: "msg-a",
      threadId: SESSION,
    })

    expect(getChatState().isTyping).toBe(true)
  })
})

describe("text projection of native cards", () => {
  it("updates one history row by ID while the model continues its turn", async () => {
    updateChatStore({
      isTyping: true,
      messages: [
        {
          id: "card:trip",
          historyIndex: 4,
          role: "assistant",
          content: "Old",
          timestamp: 1,
        },
        {
          id: "next",
          historyIndex: 5,
          role: "user",
          content: "Compare",
          timestamp: 2,
        },
      ],
    })
    const card = (type: string, content: string) =>
      handleStreamFrame(
        type === "retract"
          ? {
              type: "CUSTOM",
              name: "picoclaw.message.retract",
              value: { messageId: "card:trip" },
            }
          : {
              type: "CUSTOM",
              name: "picoclaw.message.replace",
              value: { messageId: "card:trip", role: "assistant", content },
            },
        new GatewayAgent({ threadId: SESSION }),
      )
    card("snapshot", "Current")
    expect(getChatState().isTyping).toBe(true)
    card("snapshot", "Selected")
    expect(getChatState().messages).toMatchObject([
      {
        id: "card:trip",
        historyIndex: 4,
        kind: "normal",
        content: "Selected",
        timestamp: 1,
      },
      { id: "next", historyIndex: 5 },
    ])
    card("retract", "")
    expect(getChatState().messages.map((m) => m.id)).toEqual(["next"])
    await deliver(SESSION, {
      type: "RUN_FINISHED",
      metadata: { turnId: "msg-a" },
      runId: "msg-a",
      threadId: SESSION,
      outcome: { type: "success" },
    })
    expect(getChatState().isTyping).toBe(false)
  })
})

describe("handleStreamFrame TEXT_MESSAGE_START", () => {
  it("appends an assistant message with attachments and context usage", async () => {
    await deliver(
      SESSION,
      {
        type: "CUSTOM",
        timestamp: 1_700_000_000,
        metadata: { sessionId: SESSION },
        name: "picoclaw.media",
        value: {
          messageId: "m1",
          content: "hello",
          attachments: [
            {
              type: "image",
              url: "https://example.test/a.png",
              filename: "a.png",
              content_type: "image/png",
            },
            { type: "image", url: "" },
          ],
          modelName: "  gpt-4  ",
        },
      },
      {
        type: "TEXT_MESSAGE_END",
        timestamp: 1_700_000_000,
        metadata: {
          sessionId: SESSION,
          contextUsage: {
            used_tokens: 10,
            total_tokens: 100,
            history_tokens: 5,
            compress_at_tokens: 80,
            summarize_at_tokens: 60,
            used_percent: 10,
          },
        },
        messageId: "m1",
      },
    )

    const state = getChatState()
    expect(state.messages).toEqual([
      {
        id: "m1",
        delivery: "live",
        role: "assistant",
        content: "hello",
        kind: "normal",
        modelName: "gpt-4",
        attachments: [
          {
            type: "image",
            url: "https://example.test/a.png",
            filename: "a.png",
            contentType: "image/png",
          },
        ],
        timestamp: 1_700_000_000_000,
      },
    ])
    expect(state.isTyping).toBe(false)
    expect(state.contextUsage).toEqual({
      used_tokens: 10,
      total_tokens: 100,
      history_tokens: 5,
      compress_at_tokens: 80,
      summarize_at_tokens: 60,
      used_percent: 10,
    })
  })

  it("keeps turn timing metrics from the live usage payload", async () => {
    await deliver(
      SESSION,
      {
        type: "TEXT_MESSAGE_CONTENT",
        metadata: { sessionId: SESSION },
        messageId: "m1",
        delta: "hello",
      },
      {
        type: "TEXT_MESSAGE_END",
        metadata: {
          sessionId: SESSION,
          metrics: {
            input_tokens: 100,
            output_tokens: 50,
            total_tokens: 150,
            duration_ms: 48_300,
            elapsed_ms: 85_000,
            tool_duration_ms: 36_000,
            average_ttft_ms: 2000,
          },
        },
        messageId: "m1",
      },
    )

    expect(getChatState().messages[0].usage).toEqual({
      input_tokens: 100,
      output_tokens: 50,
      total_tokens: 150,
      duration_ms: 48_300,
      elapsed_ms: 85_000,
      tool_duration_ms: 36_000,
      average_ttft_ms: 2000,
    })
  })

  it("records tool calls from the payload", async () => {
    await deliver(
      SESSION,
      {
        type: "TOOL_CALL_START",
        timestamp: 1_700_000_000_000,
        metadata: { sessionId: SESSION },
        toolCallId: "call-1",
        toolCallName: "exec",
        parentMessageId: "m1",
      },
      {
        type: "TOOL_CALL_ARGS",
        timestamp: 1_700_000_000_000,
        metadata: { sessionId: SESSION },
        toolCallId: "call-1",
        delta: "{}",
      },
    )

    expect(getChatState().messages[0]).toMatchObject({
      kind: "tool_calls",
      toolCalls: [
        {
          id: "call-1",
          type: "function",
          function: { name: "exec", arguments: "{}" },
        },
      ],
    })
  })

  it("restarts a partial argument stream on a duplicate tool start", async () => {
    const start = {
      type: "TOOL_CALL_START",
      toolCallId: "a",
      toolCallName: "read_file",
      parentMessageId: "batch",
    }
    const args = (delta: string) => ({
      type: "TOOL_CALL_ARGS",
      toolCallId: "a",
      delta,
    })
    await deliver(
      SESSION,
      start,
      args('{"path":'),
      start,
      args('{"path":'),
      args('"guide.txt"}'),
      {
        type: "TOOL_CALL_END",
        toolCallId: "a",
      },
    )
    const call = () => getChatState().messages[0].toolCalls?.[0]
    expect(call()?.function?.arguments).toBe('{"path":"guide.txt"}')
    await deliver(
      SESSION,
      {
        type: "ACTIVITY_SNAPSHOT",
        messageId: "out",
        activityType: "tool_output",
        content: { toolCallId: "a", state: "run", content: "partial" },
      },
      start,
      args('{"path":"guide.txt"}'),
    )
    expect(call()).toMatchObject({
      function: { arguments: '{"path":"guide.txt"}' },
      output: "partial",
      state: "run",
    })
  })

  it("merges live tool output into the matching call", async () => {
    await deliver(
      SESSION,
      {
        type: "TOOL_CALL_START",
        metadata: { sessionId: SESSION },
        toolCallId: "call-1",
        toolCallName: "exec",
        parentMessageId: "tools-1",
      },
      {
        type: "TOOL_CALL_ARGS",
        metadata: { sessionId: SESSION },
        toolCallId: "call-1",
        delta: "{}",
      },
      {
        type: "TOOL_CALL_START",
        metadata: { sessionId: SESSION },
        toolCallId: "call-2",
        toolCallName: "read_file",
        parentMessageId: "tools-1",
      },
      {
        type: "TOOL_CALL_ARGS",
        metadata: { sessionId: SESSION },
        toolCallId: "call-2",
        delta: "{}",
      },
    )

    await deliver(SESSION, {
      type: "TOOL_CALL_RESULT",
      metadata: { sessionId: SESSION, state: "failed" },
      messageId: "result-1",
      toolCallId: "call-2",
      content: "file result",
    })

    expect(getChatState().messages).toHaveLength(1)
    expect(getChatState().messages[0].toolCalls?.[0].output).toBeUndefined()
    expect(getChatState().messages[0].toolCalls?.[1]).toMatchObject({
      output: "file result",
      state: "failed",
    })
  })

  it("routes a late result to its original batch despite a reused call ID", async () => {
    for (const id of ["old:tools", "new:tools"]) {
      await deliver(
        SESSION,
        {
          type: "TOOL_CALL_START",
          toolCallId: id + "-call",
          toolCallName: "read_file",
          parentMessageId: id,
        },
        { type: "TOOL_CALL_ARGS", toolCallId: id + "-call", delta: "{}" },
      )
    }
    await deliver(SESSION, {
      type: "TOOL_CALL_RESULT",
      metadata: { state: "done" },
      messageId: "result",
      toolCallId: "old:tools-call",
      content: "late",
    })
    const rows = getChatState().messages
    expect(rows[0].toolCalls?.[0].output).toBe("late")
    expect(rows[1].toolCalls?.[0].output).toBeUndefined()
  })

  it("updates the same call for repeated live tool results", async () => {
    await deliver(
      SESSION,
      {
        type: "TOOL_CALL_START",
        metadata: { sessionId: SESSION },
        toolCallId: "call-live",
        toolCallName: "exec",
        parentMessageId: "tools-live",
      },
      {
        type: "TOOL_CALL_ARGS",
        metadata: { sessionId: SESSION },
        toolCallId: "call-live",
        delta: "{}",
      },
    )

    for (const content of ["partial one", "partial two"]) {
      await deliver(SESSION, {
        type: "TOOL_CALL_RESULT",
        metadata: { sessionId: SESSION, state: "run" },
        messageId: `result-live-${content}`,
        toolCallId: "call-live",
        content: content,
      })
    }

    expect(getChatState().messages).toHaveLength(1)
    expect(getChatState().messages[0].toolCalls?.[0].output).toBe("partial two")
  })

  it("keeps typing active for placeholders", async () => {
    updateChatStore({ isTyping: true })

    await deliver(
      SESSION,
      {
        type: "TEXT_MESSAGE_START",
        metadata: { sessionId: SESSION, placeholder: true },
        messageId: "m1",
        role: "assistant",
      },
      {
        type: "TEXT_MESSAGE_CONTENT",
        metadata: { sessionId: SESSION },
        messageId: "m1",
        delta: "",
      },
    )

    expect(getChatState().messages).toHaveLength(1)
    expect(getChatState().isTyping).toBe(true)
  })

  it("keeps typing active for approval outcome notices", async () => {
    updateChatStore({ isTyping: true })

    await deliver(SESSION, {
      type: "ACTIVITY_SNAPSHOT",
      metadata: { sessionId: SESSION },
      activityType: "approval",
      messageId: "notice-1",
      content: { notice: "Approval response received." },
    })

    expect(getChatState().messages[0]).toMatchObject({
      id: "notice-1",
      kind: "approval_notice",
    })
    expect(getChatState().isTyping).toBe(true)
  })

  it("keeps the run active across an intermediate media delivery", async () => {
    await deliver(SESSION, {
      type: "RUN_STARTED",
      threadId: SESSION,
      runId: "media-run",
    })
    await deliver(SESSION, {
      type: "CUSTOM",
      metadata: { sessionId: SESSION },
      name: "picoclaw.media",
      value: { messageId: "m1", content: "Attachment", attachments: [] },
    })
    expect(getChatState().isTyping).toBe(true)
    await deliver(SESSION, {
      type: "RUN_FINISHED",
      threadId: SESSION,
      runId: "media-run",
      outcome: { type: "success" },
    })
    expect(getChatState().isTyping).toBe(false)
  })

  it("normalizes string second timestamps", async () => {
    await deliver(SESSION, {
      type: "TEXT_MESSAGE_CONTENT",
      timestamp: "1700000000",
      metadata: { sessionId: SESSION },
      messageId: "m1",
      delta: "hi",
    })

    expect(getChatState().messages[0].timestamp).toBe(1_700_000_000_000)
  })

  it("ignores invalid context usage", async () => {
    await deliver(
      SESSION,
      {
        type: "TEXT_MESSAGE_CONTENT",
        metadata: { sessionId: SESSION },
        messageId: "m1",
        delta: "hi",
      },
      {
        type: "TEXT_MESSAGE_END",
        metadata: {
          sessionId: SESSION,
          contextUsage: { used_tokens: 10, total_tokens: 0 },
        },
        messageId: "m1",
      },
    )

    expect(getChatState().contextUsage).toBeUndefined()
  })
})

describe("handleStreamFrame TEXT_MESSAGE_END", () => {
  it("updates an existing message and keeps unspecified fields", async () => {
    await deliver(
      SESSION,
      {
        type: "TEXT_MESSAGE_START",
        timestamp: 1_700_000_000_000,
        metadata: { sessionId: SESSION, modelName: "gpt-4" },
        messageId: "m1",
        role: "assistant",
      },
      {
        type: "TEXT_MESSAGE_CONTENT",
        timestamp: 1_700_000_000_000,
        metadata: { sessionId: SESSION },
        messageId: "m1",
        delta: "a",
      },
    )

    await deliver(SESSION, {
      type: "TEXT_MESSAGE_CONTENT",
      metadata: { sessionId: SESSION },
      messageId: "m1",
      delta: " b",
    })

    expect(getChatState().messages).toEqual([
      {
        id: "m1",
        delivery: "streaming",
        role: "assistant",
        content: "a b",
        kind: "normal",
        modelName: "gpt-4",
        timestamp: 1_700_000_000_000,
      },
    ])
  })

  it("appends the message when the id is unknown", async () => {
    await deliver(SESSION, {
      type: "TEXT_MESSAGE_CONTENT",
      timestamp: 1_700_000_000_000,
      metadata: { sessionId: SESSION },
      messageId: "m9",
      delta: "late",
    })

    expect(getChatState().messages).toEqual([
      {
        id: "m9",
        delivery: "streaming",
        role: "assistant",
        content: "late",
        kind: "normal",
        toolCalls: undefined,
        timestamp: 1_700_000_000_000,
      },
    ])
  })

  it("ignores updates without a message id", async () => {
    await deliver(SESSION, {
      type: "TEXT_MESSAGE_CONTENT",
      metadata: { sessionId: SESSION },
      messageId: "",
      delta: "x",
    })

    expect(getChatState().messages).toEqual([])
  })
})

describe("handleStreamFrame retraction", () => {
  it("removes the matching message", async () => {
    updateChatStore({
      messages: [
        {
          id: "m1",
          role: "assistant",
          content: "a",
          timestamp: 1,
        },
        {
          id: "m2",
          role: "assistant",
          content: "b",
          timestamp: 2,
        },
      ],
    })

    await deliver(SESSION, {
      type: "CUSTOM",
      metadata: { sessionId: SESSION },
      name: "picoclaw.message.retract",
      value: { messageId: "m1" },
    })

    expect(getChatState().messages.map((message) => message.id)).toEqual(["m2"])
  })

  it("ignores deletes without a message id", async () => {
    updateChatStore({
      messages: [{ id: "m1", role: "assistant", content: "a", timestamp: 1 }],
    })

    await deliver(SESSION, {
      type: "CUSTOM",
      metadata: { sessionId: SESSION },
      name: "picoclaw.message.retract",
      value: { messageId: "" },
    })

    expect(getChatState().messages).toHaveLength(1)
  })
})

describe("session compaction activity", () => {
  it("toggles the running state from the phase", async () => {
    await deliver(SESSION, {
      type: "CUSTOM",
      metadata: { sessionId: SESSION },
      name: "picoclaw.session_compaction",
      value: { phase: "running" },
    })
    expect(getChatState().isCompacting).toBe(true)

    await deliver(SESSION, {
      type: "CUSTOM",
      metadata: { sessionId: SESSION },
      name: "picoclaw.session_compaction",
      value: { phase: "idle" },
    })
    expect(getChatState().isCompacting).toBe(false)
    expect(getChatState().compactionMarkers).toEqual([])
  })

  it("adds a completed marker anchored to the last message", async () => {
    updateChatStore({
      messages: [
        { id: "m1", role: "user", content: "hi", timestamp: 1 },
        { id: "m2", role: "assistant", content: "hello", timestamp: 2 },
      ],
    })

    await deliver(SESSION, {
      type: "CUSTOM",
      metadata: { sessionId: SESSION },
      name: "picoclaw.session_compaction",
      value: { id: "compaction-1", phase: "completed" },
    })

    expect(getChatState().isCompacting).toBe(false)
    expect(getChatState().compactionMarkers).toEqual([
      { id: "compaction-1", afterMessageId: "m2" },
    ])
  })

  it("does not duplicate a completed marker with the same event id", async () => {
    const completed = {
      type: "CUSTOM",
      metadata: { sessionId: SESSION },
      name: "picoclaw.session_compaction",
      value: { id: "compaction-1", phase: "completed" },
    }
    await deliver(SESSION, completed, completed)

    expect(getChatState().compactionMarkers).toHaveLength(1)
  })

  it("ignores unknown compaction flags without a phase", async () => {
    await deliver(SESSION, {
      type: "CUSTOM",
      metadata: { sessionId: SESSION },
      name: "picoclaw.session_compaction",
      value: { active: true },
    })
    expect(getChatState().isCompacting).toBe(false)
  })

  it("clears the running state when the turn ends", async () => {
    await deliver(SESSION, {
      type: "CUSTOM",
      metadata: { sessionId: SESSION },
      name: "picoclaw.session_compaction",
      value: { phase: "running" },
    })
    await deliver(SESSION, {
      type: "RUN_FINISHED",
      metadata: { sessionId: SESSION, turnId: "msg-a" },
      runId: "msg-a",
      threadId: SESSION,
      outcome: { type: "success" },
    })

    expect(getChatState().isCompacting).toBe(false)
  })
})

describe("context usage events", () => {
  it("updates the context usage without adding a message", async () => {
    await deliver(SESSION, {
      type: "CUSTOM",
      metadata: { sessionId: SESSION },
      name: "picoclaw.context_usage",
      value: {
        used_tokens: 4000,
        total_tokens: 16000,
        history_tokens: 3000,
        compress_at_tokens: 12000,
        summarize_at_tokens: 9000,
        used_percent: 33,
      },
    })

    expect(getChatState().messages).toEqual([])
    expect(getChatState().contextUsage).toEqual({
      used_tokens: 4000,
      total_tokens: 16000,
      history_tokens: 3000,
      compress_at_tokens: 12000,
      summarize_at_tokens: 9000,
      used_percent: 33,
    })
  })

  it("keeps the previous usage when the payload is invalid", async () => {
    updateChatStore({
      contextUsage: {
        used_tokens: 10,
        total_tokens: 100,
        compress_at_tokens: 80,
        used_percent: 10,
      },
    })

    await deliver(SESSION, {
      type: "CUSTOM",
      metadata: { sessionId: SESSION },
      name: "picoclaw.context_usage",
      value: { used_tokens: 10, total_tokens: 0 },
    })

    expect(getChatState().contextUsage?.total_tokens).toBe(100)
  })
})

describe("handleStreamFrame typing and error events", () => {
  it("toggles the typing flag", async () => {
    await deliver(SESSION, {
      type: "RUN_STARTED",
      metadata: { sessionId: SESSION, turnId: "msg-a" },
      runId: "msg-a",
      threadId: SESSION,
    })
    expect(getChatState().isTyping).toBe(true)

    await deliver(SESSION, {
      type: "RUN_FINISHED",
      metadata: { sessionId: SESSION, turnId: "msg-a" },
      runId: "msg-a",
      threadId: SESSION,
      outcome: { type: "success" },
    })
    expect(getChatState().isTyping).toBe(false)
  })

  it("tracks the active session until the run ends", async () => {
    const startedAt = 1_700_000_000_000

    await deliver(SESSION, {
      type: "RUN_STARTED",
      timestamp: startedAt,
      metadata: { sessionId: SESSION, turnId: "msg-a", startedAt: startedAt },
      runId: "msg-a",
      threadId: SESSION,
    })

    expect(getDefaultStore().get(sessionRunningAtom)).toEqual({
      [SESSION]: true,
    })

    await deliver(SESSION, {
      type: "RUN_FINISHED",
      metadata: { sessionId: SESSION, turnId: "msg-a" },
      runId: "msg-a",
      threadId: SESSION,
      outcome: { type: "success" },
    })

    expect(getDefaultStore().get(sessionRunningAtom)).toEqual({})
  })

  it("removes the failed request, stops typing and reports the error", async () => {
    updateChatStore({
      isTyping: true,
      messages: [
        { id: "m1", role: "assistant", content: "a", timestamp: 1 },
        { id: "m2", role: "assistant", content: "b", timestamp: 2 },
      ],
    })

    await deliver(SESSION, {
      type: "input.rejected",
      session_id: SESSION,
      payload: { request_id: "m1", message: "boom" },
    })

    expect(getChatState().messages.map((message) => message.id)).toEqual(["m2"])
    expect(getChatState().isTyping).toBe(false)
    expect(toast.error).toHaveBeenCalledWith("boom")
  })

  it("does not toast when the error has no message", async () => {
    await deliver(SESSION, {
      type: "input.rejected",
      session_id: SESSION,
      payload: { request_id: "m1" },
    })

    expect(toast.error).not.toHaveBeenCalled()
  })
})

describe("approval results, duplicate-ID merge, session.cleared, and activity stream", () => {
  it("updates matching approval status on active and split sessions without creating orphans", async () => {
    updateChatStore({
      messages: [
        {
          id: "apr-1",
          role: "assistant",
          kind: "approval",
          content: "Approve?",
          timestamp: 1,
          approval: { token: "tok-1", command: "docker ps" },
        },
      ],
    })
    getDefaultStore().set(splitSessionStatesAtom, {
      "split-1": {
        messages: [
          {
            id: "apr-2",
            role: "assistant",
            kind: "approval",
            content: "Approve split?",
            timestamp: 2,
            approval: { token: "tok-2", command: "rm -rf /tmp/x" },
          },
        ],
        history: { ...emptyHistory },
        isTyping: false,
        isCompacting: false,
        compactionMarkers: [],
      },
    })

    await deliver(SESSION, {
      type: "ACTIVITY_DELTA",
      metadata: { sessionId: SESSION },
      activityType: "approval",
      messageId: "activity",
      patch: [
        { op: "add", path: "/expiresAt", value: 1790000000000 },
        { op: "add", path: "/extra~1foo~0bar", value: { other: true } },
        { op: "add", path: "/token", value: "tok-1" },
        { op: "add", path: "/status", value: "approved" },
      ],
    })
    expect(getChatState().messages[0].approval?.status).toBe("approved")
    expect(SESSION in getSplitSessionStates()).toBe(false)

    await deliver("split-1", {
      type: "ACTIVITY_DELTA",
      metadata: { sessionId: "split-1" },
      activityType: "approval",
      messageId: "activity",
      patch: [
        { op: "add", path: "/token", value: "tok-2" },
        { op: "add", path: "/status", value: "denied" },
      ],
    })
    expect(
      getSplitSessionStates()["split-1"]?.messages[0].approval?.status,
    ).toBe("denied")
  })

  it("does not create orphan splitSessionStatesAtom entries on session.cleared for non-split sessions", async () => {
    updateChatStore({
      messages: [{ id: "m1", role: "user", content: "hi", timestamp: 1 }],
    })

    await deliver(SESSION, {
      type: "session.cleared",
      session_id: SESSION,
      payload: {},
    })

    expect(getChatState().messages).toEqual([])
    expect(getSplitSessionStates()).toEqual({})
  })

  it("preserves existing attachments on duplicate-ID TEXT_MESSAGE_START without attachments", async () => {
    await deliver(SESSION, {
      type: "CUSTOM",
      metadata: { sessionId: SESSION },
      name: "picoclaw.media",
      value: {
        messageId: "m-att",
        content: "initial",
        attachments: [
          {
            type: "image",
            url: "https://example.test/pic.png",
            filename: "pic.png",
          },
        ],
        modelName: undefined,
      },
    })

    await deliver(
      SESSION,
      { type: "TEXT_MESSAGE_START", messageId: "m-att", role: "assistant" },
      {
        type: "TEXT_MESSAGE_CONTENT",
        metadata: { sessionId: SESSION },
        messageId: "m-att",
        delta: "updated",
      },
    )

    expect(getChatState().messages).toHaveLength(1)
    expect(getChatState().messages[0].content).toBe("updated")
    expect(getChatState().messages[0].attachments).toEqual([
      {
        type: "image",
        url: "https://example.test/pic.png",
        filename: "pic.png",
      },
    ])
  })

  it("marks a background conversation unread only at completion", async () => {
    handlePicoActivityMessage({
      type: "session.activity",
      session_id: "other-session",
      payload: { event: "picoclaw.media" },
    })

    expect(getDefaultStore().get(sessionRunningAtom)).toEqual({})

    handlePicoActivityMessage({
      type: "session.activity",
      session_id: "other-session",
      payload: { event: "RUN_STARTED" },
    })
    expect(getDefaultStore().get(sessionRunningAtom)["other-session"]).toBe(
      true,
    )

    handlePicoActivityMessage({
      type: "session.activity",
      session_id: "other-session",
      payload: { event: "RUN_FINISHED", status: "completed" },
    })
    expect(getDefaultStore().get(sessionRunningAtom)).toEqual({})
    expect(
      getDefaultStore().get(unreadSessionIdsAtom).has("other-session"),
    ).toBe(true)
  })
})

describe("input cancellation receipts", () => {
  it("keeps the pane running when a late observer notification has no turn ID", async () => {
    const startedAt = 1_700_000_000_000
    await deliver(SESSION, {
      type: "RUN_STARTED",
      metadata: { turnId: "current", startedAt: startedAt },
      runId: "current",
      threadId: SESSION,
    })
    for (const event of ["RUN_FINISHED", "TEXT_MESSAGE_END", "RUN_STARTED"]) {
      handlePicoActivityMessage({
        type: "session.activity",
        session_id: SESSION,
        payload: {
          event,
          status: event === "RUN_FINISHED" ? "completed" : undefined,
          started_at: startedAt - 5000,
        },
      })
      expect(getDefaultStore().get(sessionRunningAtom)[SESSION]).toBe(true)
    }
    await deliver(SESSION, {
      type: "RUN_FINISHED",
      metadata: { turnId: "current" },
      runId: "current",
      threadId: SESSION,
      outcome: { type: "success" },
    })
    expect(getDefaultStore().get(sessionRunningAtom)[SESSION]).toBeUndefined()
  })

  it.each(["input.cancelled", "RUN_FINISHED"])(
    "returns only the named input on %s",
    async (type) => {
      updateChatStore({
        messages: ["first", "second"].map((id) => ({
          id,
          role: "user",
          content: id,
          timestamp: 1,
          delivery: "pending",
        })),
      })
      await deliver(SESSION, {
        type: "input.ack",
        id: "first",
        payload: { client_msg_id: "first" },
      })
      const payload = {
        turn_id: "old",
        turn_status: "failed",
        cancelled_input_ids: ["first"],
      }
      await deliver(SESSION, {
        type: "RUN_STARTED",
        metadata: { turnId: "next" },
        runId: "next",
        threadId: SESSION,
      })
      handleStreamFrame(
        type === "input.cancelled"
          ? { type, payload }
          : {
              type: "RUN_ERROR",
              metadata: {
                turnId: "old",
                cancelledInputIds: payload.cancelled_input_ids,
              },
              message: "Run failed",
            },
        new GatewayAgent({ threadId: SESSION }),
      )
      await deliver(SESSION, {
        type: "input.ack",
        id: "first",
        payload: { client_msg_id: "first" },
      })
      handleStreamFrame(
        type === "input.cancelled"
          ? { type, payload }
          : {
              type: "RUN_ERROR",
              metadata: {
                turnId: "old",
                cancelledInputIds: payload.cancelled_input_ids,
              },
              message: "Run failed",
            },
        new GatewayAgent({ threadId: SESSION }),
      )
      await deliver(
        SESSION,
        {
          type: "TEXT_MESSAGE_CONTENT",
          metadata: { turnId: "old" },
          messageId: "old-answer",
          delta: "late",
        },
        {
          type: "TEXT_MESSAGE_END",
          metadata: { turnId: "old" },
          messageId: "old-answer",
        },
      )
      const state = getChatState()
      expect(state.messages.slice(0, 2).map((row) => row.delivery)).toEqual([
        "cancelled",
        "pending",
      ])
      expect(state.activeTurnId).toBe("next")
      expect(state.isTyping).toBe(true)
      expect(getDefaultStore().get(sessionRunningAtom)[SESSION]).toBe(true)
    },
  )

  it("settles the optimistic indicator for a withdrawal before RUN_STARTED", async () => {
    updateChatStore({
      messages: [
        {
          id: "pending",
          role: "user",
          content: "held",
          delivery: "pending",
          timestamp: 1,
        },
      ],
      isTyping: true,
    })
    await deliver(SESSION, {
      type: "input.cancelled",
      payload: { cancelled_input_ids: ["pending"] },
    })
    expect(getChatState().isTyping).toBe(false)
    expect(getChatState().messages[0].delivery).toBe("cancelled")
  })

  it("ignores incomplete turn events and results without a batch", async () => {
    await deliver(SESSION, {
      type: "RUN_STARTED",
      metadata: { turnId: "valid" },
      runId: "valid",
      threadId: SESSION,
    })
    await deliver(SESSION, {
      type: "RUN_FINISHED",
      runId: "",
      threadId: SESSION,
      outcome: { type: "cancelled" },
    })
    await deliver(SESSION, {
      type: "RUN_FINISHED",
      metadata: { turnId: "valid" },
      runId: "valid",
      threadId: SESSION,
      outcome: { type: "unknown" },
    })
    await deliver(SESSION, {
      type: "TOOL_CALL_RESULT",
      metadata: { state: "done" },
      messageId: "",
      toolCallId: "call",
      content: "orphan",
    })
    expect(getChatState().messages).toEqual([])
    expect(getChatState().isTyping).toBe(true)
  })
})

// Exercise the JSON boundary, including intentionally incomplete server events.
async function deliver(session: string, ...frames: unknown[]) {
  const agent = new GatewayAgent({ threadId: session })
  for (const f of frames)
    await handleStreamFrame(JSON.parse(JSON.stringify(f)), agent)
}

it("routes reused tool IDs to the open call and keeps results scoped to the turn", async () => {
  for (const turnId of ["one", "two"]) {
    const call = { metadata: { turnId }, toolCallId: "call_0" }
    await deliver(
      SESSION,
      {
        ...call,
        type: "TOOL_CALL_START",
        toolCallName: "exec",
        parentMessageId: turnId,
      },
      { ...call, type: "TOOL_CALL_ARGS" },
      { ...call, type: "TOOL_CALL_ARGS", delta: JSON.stringify({ turnId }) },
      { ...call, type: "TOOL_CALL_END" },
      {
        ...call,
        type: "TOOL_CALL_RESULT",
        messageId: turnId + "-out",
        content: turnId,
      },
    )
  }
  const rows = getChatState().messages
  expect(rows.map((row) => row.toolCalls?.[0])).toMatchObject(
    ["one", "two"].map((turnId) => ({
      function: { arguments: JSON.stringify({ turnId }) },
      state: "done",
      output: turnId,
    })),
  )
})
