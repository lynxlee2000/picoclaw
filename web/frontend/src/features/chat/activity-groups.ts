import type { ChatMessage } from "@/store/chat"

export interface ChatRenderMessage {
  message: ChatMessage
  offset: number
  toolName?: string
}

export type ChatRenderItem =
  | { type: "message"; item: ChatRenderMessage }
  | {
      type: "activity"
      items: ChatRenderMessage[]
      label: string
      startIndex: number
    }

const ACTIVITY_KINDS = new Set([
  "thought",
  "tool_calls",
  "tool_feedback",
  "model_failover",
])

function isActivityMessage(message: ChatMessage): boolean {
  return message.role === "assistant" && ACTIVITY_KINDS.has(message.kind ?? "")
}

// Approval prompts and their replies are control messages that interrupt the
// model stream while the user decides. They belong to the same turn activity as
// the surrounding reasoning and tool calls, so they must not split it into
// separate cards.
function continuesActivity(message: ChatMessage): boolean {
  if (isActivityMessage(message)) return true
  if (message.role === "assistant") {
    return message.kind === "approval" || message.kind === "approval_notice"
  }
  return message.control === "approval_reply"
}

function isPlainText(message: ChatMessage) {
  return (
    message.role === "assistant" &&
    (!message.kind || message.kind === "normal") &&
    !message.attachments?.length &&
    !message.genui
  )
}

// Group narration through the last tool in each prompt segment. Only
// later text and independent deliveries (files, cards) belong to the answer.
export function buildChatRenderItems(
  messages: readonly ChatRenderMessage[],
): ChatRenderItem[] {
  const items: ChatRenderItem[] = []
  let start = 0
  while (start < messages.length) {
    let end = start + 1
    const turn = messages[start].message.turnId
    while (end < messages.length) {
      const next = messages[end].message
      if (next.role === "user" && next.control !== "approval_reply") break
      if (next.control !== "approval_reply" && next.turnId !== turn) break
      end++
    }
    let lastTool = -1
    for (let i = end - 1; i >= start; i--) {
      if (messages[i].message.kind === "tool_calls") {
        lastTool = i
        break
      }
    }
    for (let i = start; i < end; i++) {
      const item = messages[i]
      const work =
        isActivityMessage(item.message) ||
        (i < lastTool && isPlainText(item.message))
      const previous = items.at(-1)
      if (
        i > start &&
        previous?.type === "activity" &&
        (work || continuesActivity(item.message))
      ) {
        previous.items.push(item)
      } else if (work) {
        items.push({
          type: "activity",
          items: [item],
          label: "",
          startIndex: i,
        })
      } else {
        items.push({ type: "message", item })
      }
    }
    start = end
  }
  return items
}
