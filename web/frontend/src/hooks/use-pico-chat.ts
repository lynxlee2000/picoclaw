import dayjs from "dayjs"
import { useAtomValue } from "jotai"

import {
  loadOlderChatHistory,
  newChatSession,
  newSplitChatSession,
  sendChatMessage,
  switchChatSession,
} from "@/features/chat/controller"
import { normalizeUnixTimestamp } from "@/features/chat/state"
import { chatAtom } from "@/store/chat"

function parseTimestamp(dateRaw: number | string | Date) {
  if (typeof dateRaw === "number") {
    return dayjs(normalizeUnixTimestamp(dateRaw))
  }

  if (typeof dateRaw === "string") {
    const trimmed = dateRaw.trim()
    if (/^-?\d+(\.\d+)?$/.test(trimmed)) {
      const numeric = Number(trimmed)
      if (Number.isFinite(numeric)) {
        return dayjs(normalizeUnixTimestamp(numeric))
      }
    }
    return dayjs(trimmed)
  }

  return dayjs(dateRaw)
}

export function formatMessageTime(dateRaw: number | string | Date): string {
  const date = parseTimestamp(dateRaw)
  return date.isValid() ? date.format("MMM D, YYYY, h:mm A") : ""
}

export function usePicoChat() {
  const {
    messages,
    connectionState,
    isTyping,
    isCompacting,
    compactionMarkers,
    activeSessionId,
    hasHydratedActiveSession,
    history,
    contextUsage,
    forkedFrom,
    forkIndex,
  } = useAtomValue(chatAtom)

  return {
    messages,
    connectionState,
    isTyping,
    isCompacting,
    compactionMarkers,
    activeSessionId,
    hasHydratedActiveSession,
    hasMoreHistory: history.before > 0,
    contextUsage,
    historyStart: history.start,
    forkedFrom,
    forkIndex,
    sendMessage: sendChatMessage,
    switchSession: switchChatSession,
    loadOlderHistory: loadOlderChatHistory,
    newChat: newChatSession,
    newSplitChat: newSplitChatSession,
  }
}
