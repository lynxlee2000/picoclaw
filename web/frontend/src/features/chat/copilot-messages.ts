import type { Message, ToolCall } from "@ag-ui/core"

import type { ChatMessage, ChatToolCall } from "@/store/chat"

import { getToolCallRawInput } from "./tool-calls"

export function journalToolCall(call: ChatToolCall, id: string): ToolCall {
  return {
    id,
    ...(call.extraContent?.toolFeedbackExplanation
      ? { metadata: { explanation: call.extraContent.toolFeedbackExplanation } }
      : {}),
    type: "function",
    function: {
      name: call.function?.name || "tool",
      arguments: call.input || call.function?.arguments || "",
    },
  }
}

// Resolve a basename against the most recent file operation preceding this
// reply. Only parse the tool arguments if a preview link is actually opened.
export function previewPath(path: string, rows: ChatMessage[], id: string) {
  if (path.includes("/") || path.includes("\\")) return path
  for (let i = rows.findIndex((r) => r.id === id) - 1; i >= 0; i--) {
    const calls = rows[i].toolCalls
    if (!calls) continue
    for (let j = calls.length - 1; j >= 0; j--) {
      try {
        const file = JSON.parse(getToolCallRawInput(calls[j]))?.path
        if (
          typeof file === "string" &&
          file.replaceAll("\\", "/").split("/").at(-1) === path
        )
          return file
      } catch {
        /* Streaming arguments can be incomplete. */
      }
    }
  }
  return path
}

// The gateway journal stores results on calls. CopilotKit joins separate
// AG-UI tool messages by toolCallId, including when replaying history.
export function copilotMessages(rows: ChatMessage[]) {
  const messages: Message[] = []
  const executingToolCallIds = new Set<string>()
  for (const row of rows) {
    const { id, content, kind } = row
    if (row.a2ui) {
      messages.push({
        id,
        role: "activity",
        activityType: "a2ui-surface",
        content: row.a2ui,
      })
    } else if (
      row.approval ||
      kind === "model_failover" ||
      kind === "tool_feedback" ||
      kind === "approval_notice"
    ) {
      messages.push({
        id,
        role: "activity",
        activityType: "picoclaw",
        content: { id },
      })
    } else if (row.role === "user") {
      messages.push({ id, role: "user", content })
    } else if (kind === "thought") {
      messages.push({ id, role: "reasoning", content })
    } else if (row.toolCalls?.length) {
      // CopilotKit indexes results across the entire transcript. A provider
      // may reuse the same ID in a later turn.
      const toolCalls: ToolCall[] = []
      messages.push({ id, role: "assistant", content, toolCalls })
      row.toolCalls.forEach((call, i) => {
        if (call.state === "skipped") return
        const tool = journalToolCall(call, JSON.stringify([id, call.id || i]))
        toolCalls.push(tool)
        if (call.state === "run") executingToolCallIds.add(tool.id)
        if (
          call.state !== "run" &&
          (call.output !== undefined ||
            call.state === "failed" ||
            call.state === "done")
        )
          messages.push({
            role: "tool",
            id: JSON.stringify(["result", id, i]),
            toolCallId: tool.id,
            content: call.output ?? "",
            ...(call.state === "failed" ? { error: call.state } : {}),
          })
      })
    } else {
      messages.push({
        id,
        role: "assistant",
        content,
      })
    }
  }
  return { messages, executingToolCallIds }
}
