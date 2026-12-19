import type { TurnReceipt } from "@/api/sessions"
import type { ChatMessage } from "@/store/chat"

export function awaitingAck(row: ChatMessage) {
  return (
    row.role === "user" &&
    (row.delivery === "pending" || row.delivery === "unconfirmed")
  )
}

export function localInput(row: ChatMessage) {
  return (
    row.role === "user" &&
    (awaitingAck(row) ||
      row.delivery === "accepted" ||
      row.delivery === "cancelled")
  )
}

export function waitingForTurn(row: ChatMessage) {
  return (
    row.role === "user" &&
    (row.delivery === "pending" || row.delivery === "accepted")
  )
}

export function disconnectedInput(row: ChatMessage): ChatMessage {
  if (row.delivery === "pending" && row.role === "user") {
    return { ...row, delivery: "unconfirmed" }
  }
  if (row.interactionId) {
    return { ...row, interactionId: undefined }
  }
  return row
}

// Final replies can race their ACK. Commands do not have a RUN_FINISHED of
// their own, so a final response also retires the matching optimistic input.
export function confirmInput(messages: ChatMessage[], id: string) {
  return messages.map((row): ChatMessage =>
    row.id === id &&
    row.role === "user" &&
    (awaitingAck(row) || row.delivery === "accepted")
      ? { ...row, delivery: "live" }
      : row,
  )
}

// The socket and history can report the same withdrawal in either order.
// An explicit withdrawal takes precedence over provisional classification.
export function reconcileDelivery(
  messages: ChatMessage[],
  receipts: readonly TurnReceipt[] = [],
  withdrawn: readonly string[] = [],
): ChatMessage[] {
  if (!receipts.length && !withdrawn.length) return messages
  const cancelled = new Set(withdrawn)
  const turns = new Map<string, TurnReceipt>()
  for (const receipt of receipts) {
    turns.set(receipt.turn_id, receipt)
    for (const id of receipt.cancelled_input_ids ?? []) cancelled.add(id)
  }
  return messages.map((row) => {
    if (row.delivery === "cancelled") return row
    // A consumed steer belongs to the running execution. A late withdrawal
    // for its former queue entry cannot make it available to send again.
    if (localInput(row) && !row.steered && cancelled.has(row.id)) {
      return { ...row, delivery: "cancelled", control: undefined }
    }
    const receipt = turns.get(row.turnId ?? row.id)
    if (!receipt) return row
    const delivery =
      awaitingAck(row) ||
      row.delivery === "accepted" ||
      row.delivery === "temporary"
        ? "live"
        : row.delivery
    const elapsed = receipt.elapsed_ms
    if (row.role === "assistant" && elapsed && elapsed > 0) {
      return { ...row, delivery, turnElapsedMs: elapsed }
    }
    return delivery === row.delivery ? row : { ...row, delivery }
  })
}

// Keep local inputs in memory while a pane is closed. The next socket
// reconciles interrupted writes against history before transport recovery.
const localInputs = new Map<string, ChatMessage[]>()

export function parkChatInputs(id: string, messages: readonly ChatMessage[]) {
  const rows = messages.filter(localInput).map(disconnectedInput)
  if (rows.length) localInputs.set(id, rows)
  else localInputs.delete(id)
}

export function takeChatInputs(id: string) {
  const rows = localInputs.get(id) ?? []
  localInputs.delete(id)
  return rows
}

export function clearChatInputs(id?: string) {
  if (id === undefined) localInputs.clear()
  else localInputs.delete(id)
}
