import type { ChatMessage, ChatToolCall } from "@/store/chat"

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
    const metadata =
      toolCall.metadata && typeof toolCall.metadata === "object"
        ? (toolCall.metadata as Record<string, unknown>)
        : null

    const nextToolCall: ChatToolCall = {
      ...(typeof toolCall.id === "string" ? { id: toolCall.id } : {}),
      ...(typeof toolCall.type === "string" ? { type: toolCall.type } : {}),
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

    if (metadata) {
      const toolFeedbackExplanation =
        typeof metadata.explanation === "string"
          ? metadata.explanation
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

export interface ToolResultPayload {
  turnId?: string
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
  const previous = message.toolCalls[callIndex].state
  if (
    state === "run" &&
    previous &&
    previous !== "run" &&
    previous !== "recorded"
  )
    return message
  const toolCalls = [...message.toolCalls]
  toolCalls[callIndex] = { ...toolCalls[callIndex], output, state }
  return { ...message, toolCalls }
}

export function mergeToolResult(
  messages: ChatMessage[],
  result: ToolResultPayload,
): ChatMessage[] {
  let index = messages.length - 1
  for (; index >= 0; index--) {
    const row = messages[index]
    if (result.turnId && row.turnId && row.turnId !== result.turnId) continue
    if (row.toolCalls?.some((c) => c.id === result.toolCallId)) break
  }
  if (index < 0) return messages
  const updated = applyToolResult(messages[index], result)
  if (updated === messages[index]) return messages
  const next = [...messages]
  next[index] = updated
  return next
}
