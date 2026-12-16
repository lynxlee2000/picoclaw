import { useCallback, useEffect, useRef, useState } from "react"
import { useTranslation } from "react-i18next"
import { toast } from "sonner"

import { type SessionSummary, deleteSession, getSessions } from "@/api/sessions"
import { clearChatInputs } from "@/features/chat/delivery"
import { cancelHistoryLoads } from "@/features/chat/history"
import { removeSplitSessionState, updateChatDraft } from "@/store/chat"

const LIMIT = 20

interface UseSessionHistoryOptions {
  activeSessionId: string
  onDeletedActiveSession: () => void
}

export function useSessionHistory({
  activeSessionId,
  onDeletedActiveSession,
}: UseSessionHistoryOptions) {
  const { t } = useTranslation()
  const observerRef = useRef<HTMLDivElement>(null)
  const offsetRef = useRef(0)
  const requestRef = useRef(0)
  const activeSessionIdRef = useRef(activeSessionId)
  const onDeletedActiveSessionRef = useRef(onDeletedActiveSession)
  const [sessions, setSessions] = useState<SessionSummary[]>([])
  const sessionsRef = useRef<SessionSummary[]>([])
  const [hasMore, setHasMore] = useState(true)
  const [isLoadingMore, setIsLoadingMore] = useState(false)
  const [loadError, setLoadError] = useState(false)

  useEffect(() => {
    activeSessionIdRef.current = activeSessionId
    onDeletedActiveSessionRef.current = onDeletedActiveSession
  }, [activeSessionId, onDeletedActiveSession])

  useEffect(() => {
    sessionsRef.current = sessions
  }, [sessions])

  const loadSessions = useCallback(async (reset = true) => {
    const request = ++requestRef.current
    try {
      const currentOffset = reset ? 0 : offsetRef.current
      if (reset) {
        setLoadError(false)
        setHasMore(true)
      }
      setIsLoadingMore(true)

      const data = await getSessions(currentOffset, LIMIT)
      if (request !== requestRef.current) return
      setLoadError(false)

      if (data.length < LIMIT) {
        setHasMore(false)
      }

      if (reset) {
        sessionsRef.current = data
        setSessions(data)
      } else {
        const existingIds = new Set(sessionsRef.current.map((s) => s.id))
        const newItems = data.filter((s) => !existingIds.has(s.id))
        const merged = [...sessionsRef.current, ...newItems]
        sessionsRef.current = merged
        setSessions(merged)
      }

      offsetRef.current = currentOffset + data.length
    } catch (err) {
      if (request !== requestRef.current) return
      console.error("Failed to fetch session history:", err)
      setLoadError(true)
      if (!reset) {
        setHasMore(false)
      }
    } finally {
      if (request === requestRef.current) setIsLoadingMore(false)
    }
  }, [])

  useEffect(() => {
    if (!observerRef.current || !hasMore || isLoadingMore || loadError) return

    const observer = new IntersectionObserver(
      (entries) => {
        if (
          entries[0].isIntersecting &&
          hasMore &&
          !isLoadingMore &&
          !loadError
        ) {
          setIsLoadingMore(true)
          void loadSessions(false)
        }
      },
      { threshold: 0.1 },
    )

    observer.observe(observerRef.current)
    return () => observer.disconnect()
  }, [hasMore, isLoadingMore, loadError, loadSessions])

  const handleDeleteSession = useCallback(
    async (id: string): Promise<boolean> => {
      try {
        await deleteSession(id)
        cancelHistoryLoads(id)
        updateChatDraft(id)
        // Invalidate any in-flight list request so a stale response cannot
        // re-insert the deleted session or overwrite the adjusted offset.
        requestRef.current += 1
        setIsLoadingMore(false)

        const deletedLoadedSession = sessionsRef.current.some(
          (session) => session.id === id,
        )
        const remaining = sessionsRef.current.filter(
          (session) => session.id !== id,
        )
        sessionsRef.current = remaining
        setSessions(remaining)
        if (deletedLoadedSession) {
          offsetRef.current = Math.max(offsetRef.current - 1, 0)
        }
        removeSplitSessionState(id)
        if (id === activeSessionIdRef.current) {
          onDeletedActiveSessionRef.current()
        }
        clearChatInputs(id)
        return true
      } catch (err) {
        console.error("Failed to delete session:", err)
        toast.error(t("chat.deleteSessionFailed"), {
          description: err instanceof Error ? err.message : undefined,
        })
        return false
      }
    },
    [t],
  )

  return {
    sessions,
    hasMore,
    isLoadingMore,
    loadError,
    loadErrorMessage: t("chat.historyLoadFailed"),
    observerRef,
    loadSessions,
    handleDeleteSession,
  }
}
