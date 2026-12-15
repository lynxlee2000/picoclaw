import { act, renderHook } from "@testing-library/react"
import { getDefaultStore } from "jotai"
import { beforeEach, describe, expect, it, vi } from "vitest"

import {
  type SessionDetail,
  deleteSession,
  getSessionHistory,
  getSessions,
} from "@/api/sessions"
import { switchChatSession } from "@/features/chat/controller"
import {
  emptyHistory,
  getChatState,
  getSplitSessionStates,
  splitSessionStatesAtom,
  updateChatStore,
} from "@/store/chat"

import { useSessionHistory } from "./use-session-history"

const mockT = (key: string) => key

vi.mock("@/api/sessions", () => ({
  getSessions: vi.fn(),
  getSessionHistory: vi.fn(),
  deleteSession: vi.fn(),
}))
vi.mock("@/i18n", () => ({ default: { t: (key: string) => key } }))
vi.mock("react-i18next", () => ({
  useTranslation: () => ({ t: mockT }),
}))
vi.mock("sonner", () => ({
  toast: { error: vi.fn() },
}))

const mockGetSessions = vi.mocked(getSessions)
const mockDeleteSession = vi.mocked(deleteSession)

function session(id: string) {
  return {
    id,
    title: id,
    preview: id,
    message_count: 1,
    created: "2026-01-01T00:00:00Z",
    updated: "2026-01-01T00:00:00Z",
  }
}

beforeEach(() => {
  mockGetSessions.mockReset()
  mockDeleteSession.mockReset()
  getDefaultStore().set(splitSessionStatesAtom, {})
})

describe("useSessionHistory", () => {
  it("cannot reopen a deleted chat from an older navigation response", async () => {
    updateChatStore({ activeSessionId: "s-1" })
    let finish!: (value: SessionDetail) => void
    vi.mocked(getSessionHistory).mockReturnValueOnce(
      new Promise((resolve) => {
        finish = resolve
      }),
    )
    mockDeleteSession.mockResolvedValueOnce(undefined)
    const { result } = renderHook(() =>
      useSessionHistory({
        activeSessionId: "s-1",
        onDeletedActiveSession: vi.fn(),
      }),
    )
    const opening = switchChatSession("s-2")
    await act(async () => {
      await result.current.handleDeleteSession("s-2")
    })
    finish({
      ...session("s-2"),
      messages: [],
      summary: "",
      total: 0,
      start: 0,
      next_before: 0,
    })
    await opening
    expect(getChatState().activeSessionId).toBe("s-1")
  })

  it("uses live session state instead of a stale closure in handleDeleteSession and prunes split state", async () => {
    const store = getDefaultStore()
    store.set(splitSessionStatesAtom, {
      "s-2": {
        messages: [],
        history: { ...emptyHistory },
        isTyping: false,
        isCompacting: false,
        compactionMarkers: [],
      },
    })

    mockGetSessions.mockResolvedValueOnce([session("s-1"), session("s-2")])
    let resolveDelete!: () => void
    mockDeleteSession.mockReturnValueOnce(
      new Promise<void>((resolve) => {
        resolveDelete = resolve
      }),
    )

    const onDeletedActive = vi.fn()
    const { result } = renderHook(() =>
      useSessionHistory({
        activeSessionId: "s-1",
        onDeletedActiveSession: onDeletedActive,
      }),
    )

    // Grab handleDeleteSession BEFORE sessions are loaded to verify it doesn't
    // depend on a stale `sessions` closure.
    const deleteFnBeforeLoad = result.current.handleDeleteSession

    await act(async () => {
      await result.current.loadSessions(true)
    })
    expect(result.current.sessions.map((s) => s.id)).toEqual(["s-1", "s-2"])
    expect(result.current.handleDeleteSession).toBe(deleteFnBeforeLoad)

    const deletePromise = deleteFnBeforeLoad("s-2")
    resolveDelete()
    let deleted = false
    await act(async () => {
      deleted = await deletePromise
    })

    expect(deleted).toBe(true)
    expect(result.current.sessions.map((s) => s.id)).toEqual(["s-1"])
    expect("s-2" in getSplitSessionStates()).toBe(false)
    expect(onDeletedActive).not.toHaveBeenCalled()

    // Offset should have been decremented from 2 -> 1 since s-2 was loaded.
    mockGetSessions.mockResolvedValueOnce([])
    await act(async () => {
      await result.current.loadSessions(false)
    })
    expect(mockGetSessions).toHaveBeenLastCalledWith(1, 20)
  })

  it("invalidates in-flight list refreshes when a session is deleted so it cannot reappear", async () => {
    mockGetSessions.mockResolvedValueOnce([session("s-1"), session("s-2")])
    const onDeletedActive = vi.fn()
    const { result } = renderHook(() =>
      useSessionHistory({
        activeSessionId: "s-1",
        onDeletedActiveSession: onDeletedActive,
      }),
    )
    await act(async () => {
      await result.current.loadSessions(true)
    })

    // Start a refresh that will resolve stale data containing s-2 AFTER delete completes.
    let resolveStaleLoad!: (items: ReturnType<typeof session>[]) => void
    mockGetSessions.mockReturnValueOnce(
      new Promise((resolve) => {
        resolveStaleLoad = resolve
      }),
    )
    mockDeleteSession.mockResolvedValueOnce(undefined)

    let loadPromise!: Promise<void>
    act(() => {
      loadPromise = result.current.loadSessions(true)
    })

    await act(async () => {
      await result.current.handleDeleteSession("s-2")
    })
    expect(result.current.sessions.map((s) => s.id)).toEqual(["s-1"])
    expect(result.current.isLoadingMore).toBe(false)

    // Now the stale load resolves with s-2 still present — it must be ignored.
    await act(async () => {
      resolveStaleLoad([session("s-1"), session("s-2")])
      await loadPromise
    })
    expect(result.current.sessions.map((s) => s.id)).toEqual(["s-1"])

    // Offset remains 1 (not overwritten back to 2 by the stale load).
    mockGetSessions.mockResolvedValueOnce([])
    await act(async () => {
      await result.current.loadSessions(false)
    })
    expect(mockGetSessions).toHaveBeenLastCalledWith(1, 20)
  })

  it("checks the latest activeSessionId when a delete resolves after switching chats", async () => {
    mockGetSessions.mockResolvedValueOnce([session("s-1"), session("s-2")])
    let resolveDelete!: () => void
    mockDeleteSession.mockReturnValueOnce(
      new Promise<void>((resolve) => {
        resolveDelete = resolve
      }),
    )

    const onDeletedActive = vi.fn()
    const { result, rerender } = renderHook(
      ({ activeSessionId }) =>
        useSessionHistory({
          activeSessionId,
          onDeletedActiveSession: onDeletedActive,
        }),
      { initialProps: { activeSessionId: "s-1" } },
    )
    await act(async () => {
      await result.current.loadSessions(true)
    })

    // Initiate delete of s-1 while s-1 is active, then switch active session to s-2.
    let deletePromise!: Promise<boolean>
    act(() => {
      deletePromise = result.current.handleDeleteSession("s-1")
    })
    rerender({ activeSessionId: "s-2" })

    await act(async () => {
      resolveDelete()
      await deletePromise
    })

    expect(onDeletedActive).not.toHaveBeenCalled()
    expect(result.current.sessions.map((s) => s.id)).toEqual(["s-2"])
  })
})
