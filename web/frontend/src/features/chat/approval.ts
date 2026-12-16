import type { ChatMessage } from "@/store/chat"

const EXEC_APPROVAL_ACTION = /^\/?(?:approve|deny)$/i
const EXEC_APPROVAL_TOKEN = /^[0-9a-f]{32}$/i

// Only a live approval makes a one-word reply a control. This is a hint
// for the composer. The Gateway classifies the request at admission.
export function isExecApprovalReply(
  content: string,
  messages: readonly ChatMessage[] = [],
): boolean {
  const parts = content.trim().split(/\s+/).filter(Boolean)
  if (parts.length === 0) {
    return false
  }
  if (parts.length === 1) {
    return (
      EXEC_APPROVAL_ACTION.test(parts[0]) &&
      messages.some(
        ({ approval }) =>
          approval &&
          !approval.status &&
          (approval.expiresAt === undefined || approval.expiresAt > Date.now()),
      )
    )
  }

  return (
    EXEC_APPROVAL_ACTION.test(parts[parts.length - 2]) &&
    EXEC_APPROVAL_TOKEN.test(parts[parts.length - 1])
  )
}
