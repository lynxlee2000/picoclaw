import { getDefaultStore } from "jotai"
import { toast } from "sonner"
import { beforeEach, describe, expect, it, vi } from "vitest"

import {
  emptyHistory,
  getChatState,
  getSplitSessionStates,
  sessionRunningAtom,
  sessionStartedAtAtom,
  splitSessionStatesAtom,
  unreadSessionIdsAtom,
  updateChatStore,
} from "@/store/chat"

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
  getDefaultStore().set(sessionStartedAtAtom, {})
  getDefaultStore().set(splitSessionStatesAtom, {})
  getDefaultStore().set(unreadSessionIdsAtom, new Set<string>())
  vi.mocked(toast.error).mockClear()
})

describe("handleStreamFrame session filtering", () => {
  it("ignores messages addressed to another session", () => {
    deliver(SESSION, {
      type: "RUN_STARTED",
      session_id: "another-session",
      turn_id: "msg-a",
      payload: { runId: "msg-a", threadId: SESSION, startedAt: undefined },
    })

    expect(getChatState().isTyping).toBe(false)
  })

  it("accepts messages without a session id", () => {
    deliver(SESSION, {
      type: "RUN_STARTED",
      turn_id: "msg-a",
      payload: { runId: "msg-a", threadId: SESSION, startedAt: undefined },
    })

    expect(getChatState().isTyping).toBe(true)
  })
})

describe("text projection of native cards", () => {
  it("updates one history row by ID while the model continues its turn", () => {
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
              payload: {
                name: "picoclaw.message.retract",
                value: { messageId: "card:trip" },
              },
            }
          : {
              type: "TEXT_MESSAGE_CONTENT",
              payload: {
                messageId: "card:trip",
                snapshot: true,
                delta: content,
              },
            },
        SESSION,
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
    deliver(SESSION, {
      type: "RUN_FINISHED",
      turn_id: "msg-a",
      payload: {
        runId: "msg-a",
        threadId: SESSION,
        status: "completed",
        cancelledInputIds: undefined,
      },
    })
    expect(getChatState().isTyping).toBe(false)
  })
})

describe("handleStreamFrame TEXT_MESSAGE_START", () => {
  it("appends an assistant message with attachments and context usage", () => {
    deliver(
      SESSION,
      {
        type: "CUSTOM",
        session_id: SESSION,
        timestamp: 1_700_000_000,
        payload: {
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
            final: false,
          },
        },
      },
      {
        type: "TEXT_MESSAGE_END",
        session_id: SESSION,
        timestamp: 1_700_000_000,
        payload: {
          messageId: "m1",
          final: undefined,
          contextUsage: {
            used_tokens: 10,
            total_tokens: 100,
            history_tokens: 5,
            compress_at_tokens: 80,
            summarize_at_tokens: 60,
            used_percent: 10,
          },
          usage: undefined,
        },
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

  it("keeps turn timing metrics from the live usage payload", () => {
    deliver(
      SESSION,
      {
        type: "TEXT_MESSAGE_CONTENT",
        session_id: SESSION,
        payload: { messageId: "m1", delta: "hello", snapshot: true },
      },
      {
        type: "TEXT_MESSAGE_END",
        session_id: SESSION,
        payload: {
          messageId: "m1",
          final: undefined,
          contextUsage: undefined,
          usage: {
            input_tokens: 100,
            output_tokens: 50,
            total_tokens: 150,
            duration_ms: 48_300,
            elapsed_ms: 85_000,
            tool_duration_ms: 36_000,
            average_ttft_ms: 2000,
          },
        },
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

  it("records tool calls from the payload", () => {
    deliver(
      SESSION,
      {
        type: "TOOL_CALL_START",
        session_id: SESSION,
        timestamp: 1_700_000_000_000,
        payload: { batchId: "m1", toolCallId: "call-1", toolCallName: "exec" },
      },
      {
        type: "TOOL_CALL_ARGS",
        session_id: SESSION,
        timestamp: 1_700_000_000_000,
        payload: { batchId: "m1", toolCallId: "call-1", delta: "{}" },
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

  it("merges live tool output into the matching call", () => {
    deliver(
      SESSION,
      {
        type: "TOOL_CALL_START",
        session_id: SESSION,
        payload: {
          batchId: "tools-1",
          toolCallId: "call-1",
          toolCallName: "exec",
        },
      },
      {
        type: "TOOL_CALL_ARGS",
        session_id: SESSION,
        payload: { batchId: "tools-1", toolCallId: "call-1", delta: "{}" },
      },
      {
        type: "TOOL_CALL_START",
        session_id: SESSION,
        payload: {
          batchId: "tools-1",
          toolCallId: "call-2",
          toolCallName: "read_file",
        },
      },
      {
        type: "TOOL_CALL_ARGS",
        session_id: SESSION,
        payload: { batchId: "tools-1", toolCallId: "call-2", delta: "{}" },
      },
    )

    deliver(SESSION, {
      type: "TOOL_CALL_RESULT",
      session_id: SESSION,
      payload: {
        messageId: "result-1",
        batchId: "tools-1",
        toolCallId: "call-2",
        state: "failed",
        content: "file result",
      },
    })

    expect(getChatState().messages).toHaveLength(1)
    expect(getChatState().messages[0].toolCalls?.[0].output).toBeUndefined()
    expect(getChatState().messages[0].toolCalls?.[1]).toMatchObject({
      output: "file result",
      state: "failed",
    })
  })

  it("routes a late result to its original batch despite a reused call ID", () => {
    for (const id of ["old:tools", "new:tools"]) {
      deliver(
        SESSION,
        {
          type: "TOOL_CALL_START",
          payload: {
            batchId: id,
            toolCallId: "call",
            toolCallName: "read_file",
          },
        },
        {
          type: "TOOL_CALL_ARGS",
          payload: { batchId: id, toolCallId: "call", delta: "{}" },
        },
      )
    }
    deliver(SESSION, {
      type: "TOOL_CALL_RESULT",
      payload: {
        messageId: "result",
        batchId: "old:tools",
        toolCallId: "call",
        state: "done",
        content: "late",
      },
    })
    const rows = getChatState().messages
    expect(rows[0].toolCalls?.[0].output).toBe("late")
    expect(rows[1].toolCalls?.[0].output).toBeUndefined()
  })

  it("updates the same call for repeated live tool results", () => {
    deliver(
      SESSION,
      {
        type: "TOOL_CALL_START",
        session_id: SESSION,
        payload: {
          batchId: "tools-live",
          toolCallId: "call-live",
          toolCallName: "exec",
        },
      },
      {
        type: "TOOL_CALL_ARGS",
        session_id: SESSION,
        payload: {
          batchId: "tools-live",
          toolCallId: "call-live",
          delta: "{}",
        },
      },
    )

    for (const content of ["partial one", "partial two"]) {
      deliver(SESSION, {
        type: "TOOL_CALL_RESULT",
        session_id: SESSION,
        payload: {
          messageId: `result-live-${content}`,
          batchId: "tools-live",
          toolCallId: "call-live",
          state: "run",
          content: content,
        },
      })
    }

    expect(getChatState().messages).toHaveLength(1)
    expect(getChatState().messages[0].toolCalls?.[0].output).toBe("partial two")
  })

  it("keeps typing active for placeholders", () => {
    updateChatStore({ isTyping: true })

    deliver(
      SESSION,
      {
        type: "TEXT_MESSAGE_START",
        session_id: SESSION,
        payload: {
          messageId: "m1",
          role: "assistant",
          modelName: undefined,
          placeholder: true,
        },
      },
      {
        type: "TEXT_MESSAGE_CONTENT",
        session_id: SESSION,
        payload: { messageId: "m1", delta: "", snapshot: true },
      },
    )

    expect(getChatState().messages).toHaveLength(1)
    expect(getChatState().isTyping).toBe(true)
  })

  it("keeps typing active for approval outcome notices", () => {
    updateChatStore({ isTyping: true })

    deliver(SESSION, {
      type: "ACTIVITY_DELTA",
      session_id: SESSION,
      payload: {
        activityType: "approval",
        messageId: "notice-1",
        content: { notice: "Approval response received." },
      },
    })

    expect(getChatState().messages[0]).toMatchObject({
      id: "notice-1",
      kind: "approval_notice",
    })
    expect(getChatState().isTyping).toBe(true)
  })

  it("stops typing for picoclaw.media", () => {
    updateChatStore({ isTyping: true })

    deliver(SESSION, {
      type: "CUSTOM",
      session_id: SESSION,
      payload: {
        name: "picoclaw.media",
        value: {
          messageId: "m1",
          content: "",
          attachments: [],
          modelName: undefined,
          final: true,
        },
      },
    })

    expect(getChatState().isTyping).toBe(false)
  })

  it("normalizes string second timestamps", () => {
    deliver(SESSION, {
      type: "TEXT_MESSAGE_CONTENT",
      session_id: SESSION,
      timestamp: "1700000000",
      payload: { messageId: "m1", delta: "hi", snapshot: true },
    })

    expect(getChatState().messages[0].timestamp).toBe(1_700_000_000_000)
  })

  it("ignores invalid context usage", () => {
    deliver(
      SESSION,
      {
        type: "TEXT_MESSAGE_CONTENT",
        session_id: SESSION,
        payload: { messageId: "m1", delta: "hi", snapshot: true },
      },
      {
        type: "TEXT_MESSAGE_END",
        session_id: SESSION,
        payload: {
          messageId: "m1",
          final: undefined,
          contextUsage: { used_tokens: 10, total_tokens: 0 },
          usage: undefined,
        },
      },
    )

    expect(getChatState().contextUsage).toBeUndefined()
  })
})

describe("handleStreamFrame TEXT_MESSAGE_END", () => {
  it("updates an existing message and keeps unspecified fields", () => {
    deliver(
      SESSION,
      {
        type: "TEXT_MESSAGE_START",
        session_id: SESSION,
        timestamp: 1_700_000_000_000,
        payload: {
          messageId: "m1",
          role: "assistant",
          modelName: "gpt-4",
          placeholder: undefined,
        },
      },
      {
        type: "TEXT_MESSAGE_CONTENT",
        session_id: SESSION,
        timestamp: 1_700_000_000_000,
        payload: { messageId: "m1", delta: "a", snapshot: true },
      },
    )

    deliver(SESSION, {
      type: "REASONING_MESSAGE_CONTENT",
      session_id: SESSION,
      payload: { messageId: "m1", delta: "b", snapshot: true },
    })

    expect(getChatState().messages).toEqual([
      {
        id: "m1",
        delivery: "live",
        role: "assistant",
        content: "b",
        kind: "thought",
        modelName: "gpt-4",
        timestamp: 1_700_000_000_000,
      },
    ])
  })

  it("appends the message when the id is unknown", () => {
    deliver(SESSION, {
      type: "TEXT_MESSAGE_CONTENT",
      session_id: SESSION,
      timestamp: 1_700_000_000_000,
      payload: { messageId: "m9", delta: "late", snapshot: true },
    })

    expect(getChatState().messages).toEqual([
      {
        id: "m9",
        delivery: "live",
        role: "assistant",
        content: "late",
        kind: "normal",
        toolCalls: undefined,
        timestamp: 1_700_000_000_000,
      },
    ])
  })

  it("ignores updates without a message id", () => {
    deliver(SESSION, {
      type: "TEXT_MESSAGE_CONTENT",
      session_id: SESSION,
      payload: { messageId: "", delta: "x", snapshot: true },
    })

    expect(getChatState().messages).toEqual([])
  })
})

describe("handleStreamFrame retraction", () => {
  it("removes the matching message", () => {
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

    deliver(SESSION, {
      type: "CUSTOM",
      session_id: SESSION,
      payload: { name: "picoclaw.message.retract", value: { messageId: "m1" } },
    })

    expect(getChatState().messages.map((message) => message.id)).toEqual(["m2"])
  })

  it("ignores deletes without a message id", () => {
    updateChatStore({
      messages: [{ id: "m1", role: "assistant", content: "a", timestamp: 1 }],
    })

    deliver(SESSION, {
      type: "CUSTOM",
      session_id: SESSION,
      payload: { name: "picoclaw.message.retract", value: { messageId: "" } },
    })

    expect(getChatState().messages).toHaveLength(1)
  })
})

describe("session compaction activity", () => {
  it("toggles the running state from the phase", () => {
    deliver(SESSION, {
      type: "CUSTOM",
      session_id: SESSION,
      payload: {
        name: "picoclaw.session_compaction",
        value: { phase: "running" },
      },
    })
    expect(getChatState().isCompacting).toBe(true)

    deliver(SESSION, {
      type: "CUSTOM",
      session_id: SESSION,
      payload: {
        name: "picoclaw.session_compaction",
        value: { phase: "idle" },
      },
    })
    expect(getChatState().isCompacting).toBe(false)
    expect(getChatState().compactionMarkers).toEqual([])
  })

  it("adds a completed marker anchored to the last message", () => {
    updateChatStore({
      messages: [
        { id: "m1", role: "user", content: "hi", timestamp: 1 },
        { id: "m2", role: "assistant", content: "hello", timestamp: 2 },
      ],
    })

    deliver(SESSION, {
      type: "CUSTOM",
      session_id: SESSION,
      id: "compaction-1",
      payload: {
        name: "picoclaw.session_compaction",
        value: { phase: "completed" },
      },
    })

    expect(getChatState().isCompacting).toBe(false)
    expect(getChatState().compactionMarkers).toEqual([
      { id: "compaction-1", afterMessageId: "m2" },
    ])
  })

  it("does not duplicate a completed marker with the same event id", () => {
    const completed = {
      type: "CUSTOM",
      id: "compaction-1",
      session_id: SESSION,
      payload: { phase: "completed" },
    }
    deliver(SESSION, {
      ...completed,
      type: "CUSTOM",
      payload: {
        name: "picoclaw.session_compaction",
        value: completed.payload,
      },
    })
    deliver(SESSION, {
      ...completed,
      type: "CUSTOM",
      payload: {
        name: "picoclaw.session_compaction",
        value: completed.payload,
      },
    })

    expect(getChatState().compactionMarkers).toHaveLength(1)
  })

  it("ignores unknown compaction flags without a phase", () => {
    deliver(SESSION, {
      type: "CUSTOM",
      session_id: SESSION,
      payload: { name: "picoclaw.session_compaction", value: { active: true } },
    })
    expect(getChatState().isCompacting).toBe(false)
  })

  it("clears the running state when the turn ends", () => {
    deliver(SESSION, {
      type: "CUSTOM",
      session_id: SESSION,
      payload: {
        name: "picoclaw.session_compaction",
        value: { phase: "running" },
      },
    })
    deliver(SESSION, {
      type: "RUN_FINISHED",
      session_id: SESSION,
      turn_id: "msg-a",
      payload: {
        runId: "msg-a",
        threadId: SESSION,
        status: "completed",
        cancelledInputIds: undefined,
      },
    })

    expect(getChatState().isCompacting).toBe(false)
  })
})

describe("context usage events", () => {
  it("updates the context usage without adding a message", () => {
    deliver(SESSION, {
      type: "CUSTOM",
      session_id: SESSION,
      payload: {
        name: "picoclaw.context_usage",
        value: {
          used_tokens: 4000,
          total_tokens: 16000,
          history_tokens: 3000,
          compress_at_tokens: 12000,
          summarize_at_tokens: 9000,
          used_percent: 33,
        },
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

  it("keeps the previous usage when the payload is invalid", () => {
    updateChatStore({
      contextUsage: {
        used_tokens: 10,
        total_tokens: 100,
        compress_at_tokens: 80,
        used_percent: 10,
      },
    })

    deliver(SESSION, {
      type: "CUSTOM",
      session_id: SESSION,
      payload: {
        name: "picoclaw.context_usage",
        value: { used_tokens: 10, total_tokens: 0 },
      },
    })

    expect(getChatState().contextUsage?.total_tokens).toBe(100)
  })
})

describe("handleStreamFrame typing and error events", () => {
  it("toggles the typing flag", () => {
    deliver(SESSION, {
      type: "RUN_STARTED",
      session_id: SESSION,
      turn_id: "msg-a",
      payload: { runId: "msg-a", threadId: SESSION, startedAt: undefined },
    })
    expect(getChatState().isTyping).toBe(true)

    deliver(SESSION, {
      type: "RUN_FINISHED",
      session_id: SESSION,
      turn_id: "msg-a",
      payload: {
        runId: "msg-a",
        threadId: SESSION,
        status: "completed",
        cancelledInputIds: undefined,
      },
    })
    expect(getChatState().isTyping).toBe(false)
  })

  it("restores the server start time and clears it when typing stops", () => {
    const startedAt = 1_700_000_000_000

    deliver(SESSION, {
      type: "RUN_STARTED",
      session_id: SESSION,
      turn_id: "msg-a",
      timestamp: startedAt,
      payload: { runId: "msg-a", threadId: SESSION, startedAt: startedAt },
    })

    expect(getDefaultStore().get(sessionStartedAtAtom)).toEqual({
      [SESSION]: startedAt,
    })

    deliver(SESSION, {
      type: "RUN_FINISHED",
      session_id: SESSION,
      turn_id: "msg-a",
      payload: {
        runId: "msg-a",
        threadId: SESSION,
        status: "completed",
        cancelledInputIds: undefined,
      },
    })

    expect(getDefaultStore().get(sessionStartedAtAtom)).toEqual({})
  })

  it("removes the failed request, stops typing and reports the error", () => {
    updateChatStore({
      isTyping: true,
      messages: [
        { id: "m1", role: "assistant", content: "a", timestamp: 1 },
        { id: "m2", role: "assistant", content: "b", timestamp: 2 },
      ],
    })

    deliver(SESSION, {
      type: "input.rejected",
      session_id: SESSION,
      payload: { request_id: "m1", message: "boom" },
    })

    expect(getChatState().messages.map((message) => message.id)).toEqual(["m2"])
    expect(getChatState().isTyping).toBe(false)
    expect(toast.error).toHaveBeenCalledWith("boom")
  })

  it("does not toast when the error has no message", () => {
    deliver(SESSION, {
      type: "input.rejected",
      session_id: SESSION,
      payload: { request_id: "m1" },
    })

    expect(toast.error).not.toHaveBeenCalled()
  })
})

describe("approval results, duplicate-ID merge, session.cleared, and activity stream", () => {
  it("updates matching approval status on active and split sessions without creating orphans", () => {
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

    deliver(SESSION, {
      type: "ACTIVITY_DELTA",
      session_id: SESSION,
      payload: {
        activityType: "approval",
        content: { token: "tok-1", status: "approved" },
      },
    })
    expect(getChatState().messages[0].approval?.status).toBe("approved")
    expect(SESSION in getSplitSessionStates()).toBe(false)

    deliver("split-1", {
      type: "ACTIVITY_DELTA",
      session_id: "split-1",
      payload: {
        activityType: "approval",
        content: { token: "tok-2", status: "denied" },
      },
    })
    expect(
      getSplitSessionStates()["split-1"]?.messages[0].approval?.status,
    ).toBe("denied")
  })

  it("does not create orphan splitSessionStatesAtom entries on session.cleared for non-split sessions", () => {
    updateChatStore({
      messages: [{ id: "m1", role: "user", content: "hi", timestamp: 1 }],
    })

    deliver(SESSION, {
      type: "session.cleared",
      session_id: SESSION,
      payload: {},
    })

    expect(getChatState().messages).toEqual([])
    expect(getSplitSessionStates()).toEqual({})
  })

  it("preserves existing attachments on duplicate-ID TEXT_MESSAGE_START without attachments", () => {
    deliver(SESSION, {
      type: "CUSTOM",
      session_id: SESSION,
      payload: {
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
          final: false,
        },
      },
    })

    deliver(SESSION, {
      type: "TEXT_MESSAGE_CONTENT",
      session_id: SESSION,
      payload: { messageId: "m-att", delta: "updated", snapshot: true },
    })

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

  it("does not flip a non-typing session into running state on non-final picoclaw.media activity", () => {
    handlePicoActivityMessage({
      type: "session.activity",
      session_id: "other-session",
      payload: { event: "picoclaw.media", final: false },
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
      payload: { event: "picoclaw.media", final: true },
    })
    expect(getDefaultStore().get(sessionRunningAtom)).toEqual({})
    expect(
      getDefaultStore().get(unreadSessionIdsAtom).has("other-session"),
    ).toBe(true)
  })
})

describe("input cancellation receipts", () => {
  it("keeps the pane's clock when a late observer notification has no turn ID", () => {
    const startedAt = 1_700_000_000_000
    deliver(SESSION, {
      type: "RUN_STARTED",
      turn_id: "current",
      payload: { runId: "current", threadId: SESSION, startedAt: startedAt },
    })
    for (const event of ["RUN_FINISHED", "TEXT_MESSAGE_END", "RUN_STARTED"]) {
      handlePicoActivityMessage({
        type: "session.activity",
        session_id: SESSION,
        payload: {
          event,
          final: event === "TEXT_MESSAGE_END",
          started_at: startedAt - 5000,
        },
      })
      expect(getDefaultStore().get(sessionStartedAtAtom)[SESSION]).toBe(
        startedAt,
      )
    }
    deliver(SESSION, {
      type: "RUN_FINISHED",
      turn_id: "current",
      payload: {
        runId: "current",
        threadId: SESSION,
        status: "completed",
        cancelledInputIds: undefined,
      },
    })
    expect(getDefaultStore().get(sessionStartedAtAtom)[SESSION]).toBeUndefined()
  })

  it.each(["input.cancelled", "RUN_FINISHED"])(
    "returns only the named input on %s",
    (type) => {
      updateChatStore({
        messages: ["first", "second"].map((id) => ({
          id,
          role: "user",
          content: id,
          timestamp: 1,
          delivery: "pending",
        })),
      })
      deliver(SESSION, {
        type: "input.ack",
        id: "first",
        payload: { client_msg_id: "first" },
      })
      const payload = {
        turn_id: "old",
        turn_status: "failed",
        cancelled_input_ids: ["first"],
      }
      deliver(SESSION, {
        type: "RUN_STARTED",
        turn_id: "next",
        payload: { runId: "next", threadId: SESSION, startedAt: undefined },
      })
      handleStreamFrame(
        type === "input.cancelled"
          ? { type, payload }
          : {
              type: "RUN_FINISHED",
              turn_id: "old",
              payload: {
                threadId: SESSION,
                runId: "old",
                status: "failed",
                cancelledInputIds: payload.cancelled_input_ids,
              },
            },
        SESSION,
      )
      deliver(SESSION, {
        type: "input.ack",
        id: "first",
        payload: { client_msg_id: "first" },
      })
      handleStreamFrame(
        type === "input.cancelled"
          ? { type, payload }
          : {
              type: "RUN_FINISHED",
              turn_id: "old",
              payload: {
                threadId: SESSION,
                runId: "old",
                status: "failed",
                cancelledInputIds: payload.cancelled_input_ids,
              },
            },
        SESSION,
      )
      deliver(
        SESSION,
        {
          type: "TEXT_MESSAGE_CONTENT",
          turn_id: "old",
          payload: { messageId: "old-answer", delta: "late", snapshot: true },
        },
        {
          type: "TEXT_MESSAGE_END",
          turn_id: "old",
          payload: {
            messageId: "old-answer",
            final: true,
            contextUsage: undefined,
            usage: undefined,
          },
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

  it("settles the optimistic indicator for a withdrawal before RUN_STARTED", () => {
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
    deliver(SESSION, {
      type: "input.cancelled",
      payload: { cancelled_input_ids: ["pending"] },
    })
    expect(getChatState().isTyping).toBe(false)
    expect(getChatState().messages[0].delivery).toBe("cancelled")
  })

  it("ignores incomplete turn events and results without a batch", () => {
    deliver(SESSION, {
      type: "RUN_STARTED",
      turn_id: "valid",
      payload: { runId: "valid", threadId: SESSION, startedAt: undefined },
    })
    deliver(SESSION, {
      type: "RUN_FINISHED",
      payload: {
        runId: "",
        threadId: SESSION,
        status: "stopped",
        cancelledInputIds: undefined,
      },
    })
    deliver(SESSION, {
      type: "RUN_FINISHED",
      turn_id: "valid",
      payload: {
        runId: "valid",
        threadId: SESSION,
        status: undefined,
        cancelledInputIds: undefined,
      },
    })
    deliver(SESSION, {
      type: "TOOL_CALL_RESULT",
      payload: {
        messageId: "",
        batchId: undefined,
        toolCallId: "call",
        state: "done",
        content: "orphan",
      },
    })
    expect(getChatState().messages).toEqual([])
    expect(getChatState().isTyping).toBe(true)
  })
})

// Exercise the JSON boundary, including intentionally incomplete server events.
function deliver(session: string, ...frames: unknown[]) {
  for (const f of frames)
    handleStreamFrame(JSON.parse(JSON.stringify(f)), session)
}
