import type { ChatMessage, ChatToolCall } from "@/store/chat"

function parseLegacyToolFeedbackContent(
  content: string,
): ChatToolCall[] | undefined {
  const trimmed = content.trim()
  const match =
    /^🔧\s+`([^`\n\r]*?)(?:\.{1,2})?`[^\n\r]*(?:\r?\n([\s\S]*))?$/.exec(trimmed)
  if (!match) {
    return undefined
  }

  const toolName = match[1]?.trim() ?? ""
  const body = match[2]?.trim() ?? ""
  const codeFence = /```(?:json)?\r?\n([\s\S]*?)\r?\n```/m.exec(body)
  const argumentsText = codeFence?.[1]?.trim() ?? ""
  const explanation = body
    .replace(/```(?:json)?\r?\n[\s\S]*?\r?\n```/gm, "")
    .trim()

  return [
    {
      type: "function",
      function: {
        name: toolName,
        ...(argumentsText ? { arguments: argumentsText } : {}),
      },
      ...(explanation
        ? {
            extraContent: {
              toolFeedbackExplanation: explanation,
            },
          }
        : {}),
    },
  ]
}

export function parseToolCallsValue(raw: unknown): ChatToolCall[] | undefined {
  if (!Array.isArray(raw)) {
    return undefined
  }

  const toolCalls: ChatToolCall[] = []
  for (const item of raw) {
    if (!item || typeof item !== "object") {
      continue
    }

    const toolCall = item as Record<string, unknown>
    const rawFunction =
      toolCall.function && typeof toolCall.function === "object"
        ? (toolCall.function as Record<string, unknown>)
        : null
    const rawExtraContent =
      toolCall.extra_content && typeof toolCall.extra_content === "object"
        ? (toolCall.extra_content as Record<string, unknown>)
        : null

    const nextToolCall: ChatToolCall = {
      ...(typeof toolCall.id === "string" ? { id: toolCall.id } : {}),
      ...(typeof toolCall.type === "string" ? { type: toolCall.type } : {}),
      ...(typeof toolCall.input === "string" ? { input: toolCall.input } : {}),
      ...(typeof toolCall.state === "string" ? { state: toolCall.state } : {}),
      ...(typeof toolCall.output === "string"
        ? { output: toolCall.output }
        : {}),
    }

    if (rawFunction) {
      const name =
        typeof rawFunction.name === "string" ? rawFunction.name : undefined
      const argumentsText =
        typeof rawFunction.arguments === "string"
          ? rawFunction.arguments
          : undefined

      if (name || argumentsText) {
        nextToolCall.function = {
          ...(name ? { name } : {}),
          ...(argumentsText ? { arguments: argumentsText } : {}),
        }
      }
    }

    if (rawExtraContent) {
      const toolFeedbackExplanation =
        typeof rawExtraContent.tool_feedback_explanation === "string"
          ? rawExtraContent.tool_feedback_explanation
          : undefined

      if (toolFeedbackExplanation) {
        nextToolCall.extraContent = {
          toolFeedbackExplanation,
        }
      }
    }

    if (
      nextToolCall.id ||
      nextToolCall.type ||
      nextToolCall.function ||
      nextToolCall.extraContent ||
      nextToolCall.input ||
      nextToolCall.output
    ) {
      toolCalls.push(nextToolCall)
    }
  }

  return toolCalls.length > 0 ? toolCalls : undefined
}

export function getToolCallRawInput(toolCall: ChatToolCall): string {
  if (toolCall.input && toolCall.input.trim()) {
    return toolCall.input
  }
  return toolCall.function?.arguments?.trim() ?? ""
}

export function parseToolCallsFromContent(
  content: string,
): ChatToolCall[] | undefined {
  return parseLegacyToolFeedbackContent(content)
}

export interface ToolResultPayload {
  batchId?: string
  state?: string
  toolCallId: string
  output: string
}

export function applyToolResult(
  message: ChatMessage,
  { toolCallId, output, state }: ToolResultPayload,
): ChatMessage {
  if (message.kind !== "tool_calls" || !message.toolCalls) return message
  const callIndex = message.toolCalls.findIndex(
    (call) => call.id === toolCallId,
  )
  if (callIndex < 0) return message
  const toolCalls = [...message.toolCalls]
  toolCalls[callIndex] = { ...toolCalls[callIndex], output, state }
  return { ...message, toolCalls }
}

export function mergeToolResult(
  messages: ChatMessage[],
  result: ToolResultPayload,
): ChatMessage[] {
  for (let index = messages.length - 1; index >= 0; index--) {
    const message = messages[index]
    if (result.batchId && message.id !== result.batchId) continue
    if (
      !result.batchId &&
      message.role === "user" &&
      message.control !== "approval_reply"
    ) {
      break
    }
    const updated = applyToolResult(message, result)
    if (updated === message) continue
    const next = [...messages]
    next[index] = updated
    return next
  }
  return messages
}
