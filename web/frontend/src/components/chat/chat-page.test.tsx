import { act, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { getDefaultStore } from "jotai"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { getSessionHistory } from "@/api/sessions"
import {
  chatDraftsAtom,
  pendingScrollTargetAtom,
  sessionRunningAtom,
  sessionStartedAtAtom,
  sessionTitlesAtom,
  splitConversationsAtom,
  splitSessionStatesAtom,
  updateChatStore,
} from "@/store/chat"
import { gatewayAtom } from "@/store/gateway"

import { ChatPage } from "./chat-page"

const assistantRenderSpy = vi.fn()
const mockSendMessage = vi.fn(() => true)
const mockResend = vi.fn(() => true)
const mockSwitchSession = vi.fn(async () => true)
const mockLoadOlderHistory = vi.fn(async () => false)
const mockNewSplitChat = vi.fn(async () => "new-split")

vi.mock("react-i18next", async (importOriginal) => ({
  ...(await importOriginal<typeof import("react-i18next")>()),
  useTranslation: () => ({ t: (key: string) => key }),
}))

vi.mock("@/api/sessions", () => ({
  forkSession: vi.fn(),
  getSessionHistory: vi.fn(),
}))

vi.mock("@/features/chat/controller", () => ({
  loadOlderChatHistory: (...args: unknown[]) =>
    mockLoadOlderHistory(...(args as [])),
  newChatSession: vi.fn(),
  newSplitChatSession: (...args: unknown[]) =>
    mockNewSplitChat(...(args as [])),
  sendChatMessage: (...args: unknown[]) => mockSendMessage(...(args as [])),
  resendCancelledMessage: (...args: unknown[]) => mockResend(...(args as [])),
  switchChatSession: (...args: unknown[]) => mockSwitchSession(...(args as [])),
}))

vi.mock("@/hooks/use-chat-models", () => ({
  useChatModels: () => ({
    defaultModelName: "gpt-4o",
    hasAvailableModels: true,
    apiKeyModels: [],
    oauthModels: [],
    localModels: [],
    settingDefault: false,
    handleSetDefault: vi.fn(),
  }),
}))

vi.mock("@/hooks/use-gateway", () => ({
  useGateway: () => ({ state: "running" }),
}))

vi.mock("@/hooks/use-session-usage", () => ({
  useSessionUsage: () => ({ summary: undefined, refresh: vi.fn() }),
}))

vi.mock("@/hooks/use-slash-commands", () => ({
  useSlashCommands: () => [],
}))

vi.mock("@/components/page-header", () => ({
  PageHeader: ({ children }: { children?: React.ReactNode }) => (
    <div>{children}</div>
  ),
}))

vi.mock("@/components/chat/file-preview-panel", () => ({
  FilePreviewPanel: ({ activePath }: { activePath: string }) => (
    <div data-testid="file-preview">{activePath}</div>
  ),
}))

vi.mock("@/components/chat/assistant-message", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@/components/chat/assistant-message")>()
  const React = await import("react")
  return {
    ...actual,
    AssistantMessage: React.memo(function SpyAssistantMessage(
      props: React.ComponentProps<typeof actual.AssistantMessage>,
    ) {
      assistantRenderSpy(props)
      return <actual.AssistantMessage {...props} />
    }),
  }
})

const store = getDefaultStore()

beforeEach(() => {
  assistantRenderSpy.mockClear()
  mockSendMessage.mockClear()
  mockResend.mockClear()
  mockSwitchSession.mockClear()
  mockLoadOlderHistory.mockReset()
  mockLoadOlderHistory.mockResolvedValue(false)
  mockNewSplitChat.mockClear()
  vi.mocked(getSessionHistory).mockReset()
  store.set(gatewayAtom, {
    status: "running",
    canStart: true,
    restartRequired: false,
  })
  store.set(splitConversationsAtom, [])
  store.set(chatDraftsAtom, new Map())
  store.set(splitSessionStatesAtom, {})
  store.set(sessionTitlesAtom, {})
  store.set(sessionRunningAtom, {})
  store.set(sessionStartedAtAtom, {})
  store.set(pendingScrollTargetAtom, null)
  updateChatStore({
    activeSessionId: "session-active",
    messages: [],
    connectionState: "connected",
    isTyping: false,
    isCompacting: false,
    compactionMarkers: [],
    hasHydratedActiveSession: true,
    history: { start: 0, before: 0, limit: 50 },
    historyLoaded: true,
    historyLoadError: false,
    forkedFrom: undefined,
    forkIndex: undefined,
    contextUsage: undefined,
  })
})

describe("ChatPage architectural invariants", () => {
  it("offers a single manual resend for a cancelled input in its own pane", () => {
    updateChatStore({
      messages: [
        {
          id: "sent",
          role: "user",
          content: "sent",
          timestamp: 1,
          delivery: "stored",
        },
        {
          id: "uncertain",
          role: "user",
          content: "unconfirmed",
          timestamp: 2,
          delivery: "unconfirmed",
        },
        {
          id: "dropped",
          role: "user",
          content: "queued",
          timestamp: 2,
          delivery: "cancelled",
        },
      ],
    })
    render(<ChatPage />)
    expect(screen.getByText("chat.messageCancelled")).toBeInTheDocument()
    expect(screen.getByText("chat.messageUnconfirmed")).toBeInTheDocument()
    expect(mockResend).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole("button", { name: "chat.resendMessage" }))
    expect(mockResend).toHaveBeenCalledExactlyOnceWith(
      "session-active",
      "dropped",
    )
  })

  it("does not re-render AssistantMessage on composer keystrokes and resolves filePathAliases from full toolCall.input", () => {
    const fullInput = JSON.stringify({
      content: "x".repeat(400),
      path: "src/components/chat/chat-page.tsx",
    })
    updateChatStore({
      messages: [
        {
          id: "t-1",
          role: "assistant",
          kind: "tool_calls",
          content: "",
          timestamp: 1,
          toolCalls: [
            {
              id: "call-1",
              function: {
                name: "write_file",
                arguments: fullInput.slice(0, 300),
              },
              input: fullInput,
              output: "ok",
            },
          ],
        },
        {
          id: "m-1",
          role: "assistant",
          kind: "normal",
          content: "Updated chat-page.tsx",
          timestamp: 2,
        },
      ],
    })

    render(<ChatPage />)

    // Never fires a duplicate getSessionHistory fetch just for fork metadata.
    expect(getSessionHistory).not.toHaveBeenCalled()

    // Full toolCall.input populated the file alias so clicking chat-page.tsx opens the full path.
    fireEvent.click(screen.getByRole("button", { name: "chat-page.tsx" }))
    expect(screen.getByTestId("file-preview")).toHaveTextContent(
      "src/components/chat/chat-page.tsx",
    )

    const rendersBeforeTyping = assistantRenderSpy.mock.calls.length
    const textarea = screen.getByRole("textbox")
    fireEvent.change(textarea, { target: { value: "h" } })
    fireEvent.change(textarea, { target: { value: "he" } })
    fireEvent.change(textarea, { target: { value: "hello world" } })

    expect(assistantRenderSpy.mock.calls.length).toBe(rendersBeforeTyping)
  })

  it("reads forkedFrom/forkIndex from loaded chat state and pairs return scroll target with target sessionId", async () => {
    const scrollIntoView = vi.fn()
    Element.prototype.scrollIntoView = scrollIntoView

    updateChatStore({
      activeSessionId: "forked-session",
      forkedFrom: "original-session",
      forkIndex: 4,
      messages: [
        {
          id: "f-1",
          role: "assistant",
          content: "Forked reply",
          timestamp: 1,
        },
      ],
    })

    render(<ChatPage />)
    expect(getSessionHistory).not.toHaveBeenCalled()
    expect(screen.getByText("chat.forkedConversation")).toBeInTheDocument()

    // Click "Back to original" — switchSession is async so activeSessionId is still "forked-session".
    fireEvent.click(screen.getByRole("button", { name: /chat.backToOriginal/ }))
    expect(mockSwitchSession).toHaveBeenCalledWith("original-session")

    // A stale update on the forked session must NOT consume pendingReturnTargetRef.
    act(() => {
      updateChatStore((prev) => ({
        messages: [
          ...prev.messages,
          {
            id: "f-2",
            role: "assistant",
            content: "Stale update",
            timestamp: 2,
          },
        ],
      }))
    })
    expect(scrollIntoView).not.toHaveBeenCalled()

    // Once activeSessionId actually switches to "original-session", return target triggers!
    act(() => {
      updateChatStore({
        activeSessionId: "original-session",
        forkedFrom: undefined,
        forkIndex: undefined,
        history: { start: 0, before: 0, limit: 50 },
        messages: [
          {
            id: "o-4",
            historyIndex: 4,
            role: "assistant",
            content: "Original target",
            timestamp: 3,
          },
        ],
      })
    })
    await waitFor(() => {
      expect(scrollIntoView).toHaveBeenCalledWith({ block: "center" })
    })
  })

  it("clears pendingScrollTarget when loadOlderHistory returns false", async () => {
    mockLoadOlderHistory.mockResolvedValueOnce(false)
    updateChatStore({
      activeSessionId: "session-active",
      history: { start: 20, before: 20, limit: 50 },
      messages: [
        {
          id: "m-20",
          historyIndex: 20,
          role: "assistant",
          content: "recent",
          timestamp: 1,
        },
      ],
    })
    store.set(pendingScrollTargetAtom, {
      sessionId: "session-active",
      messageIndex: 5,
    })

    render(<ChatPage />)

    await waitFor(() => {
      expect(mockLoadOlderHistory).toHaveBeenCalledWith("session-active")
      expect(store.get(pendingScrollTargetAtom)).toBeNull()
    })
  })

  it("uses split session's actual history.start, routes inactive split approval clicks to that pane's sessionId, and skips redundant history fetches", () => {
    store.set(splitConversationsAtom, [["session-active", "session-split"]])
    store.set(splitSessionStatesAtom, {
      "session-split": {
        messages: [
          {
            id: "split-apr",
            role: "assistant",
            kind: "approval",
            content: "Approve command",
            timestamp: 1,
            approval: {
              token: "abcdef0123456789abcdef0123456789",
              command: "docker ps",
            },
          },
        ],
        history: { start: 42, before: 10, limit: 50 },
        historyLoaded: true,
        historyLoadError: false,
        isTyping: false,
        isCompacting: false,
        compactionMarkers: [],
      },
    })

    const { container } = render(<ChatPage />)

    // Split session is already owned by splitSessionStatesAtom -> zero redundant fetches.
    expect(getSessionHistory).not.toHaveBeenCalled()

    // Uses actual history.start (42), not hardcoded 0!
    const splitPane = container.querySelector(
      '[data-session-scroll="session-split"]',
    )
    expect(splitPane?.querySelector('[data-chat-index="42"]')).toBeTruthy()
    expect(splitPane?.querySelector('[data-chat-index="0"]')).toBeNull()

    // Clicking Approve inside the inactive split pane routes to "session-split".
    fireEvent.click(
      screen.getByRole("button", { name: "chat.approval.approve" }),
    )
    expect(mockSendMessage).toHaveBeenCalledWith({
      content: "approve abcdef0123456789abcdef0123456789",
      attachments: [],
      sessionId: "session-split",
    })
  })
})

it("scroll adjusts the viewport only once per older page", async () => {
  let complete!: (value: boolean) => void
  const loading = new Promise<boolean>((resolve) => {
    complete = resolve
  })
  mockLoadOlderHistory.mockReturnValue(loading)
  updateChatStore({
    history: { start: 50, before: 50, limit: 50 },
    messages: [
      {
        id: "row",
        role: "assistant",
        content: "latest",
        timestamp: 1,
        historyIndex: 50,
      },
    ],
  })
  const { container } = render(<ChatPage />)
  const list = container.querySelector<HTMLDivElement>(
    '[data-session-scroll="session-active"]',
  )!
  expect(list).toBeTruthy()
  let height = 1200
  Object.defineProperty(list, "scrollHeight", {
    get: () => height,
    configurable: true,
  })
  Object.defineProperty(list, "clientHeight", {
    value: 400,
    configurable: true,
  })
  list.scrollTop = 12
  fireEvent.scroll(list)
  list.scrollTop = 0
  fireEvent.scroll(list)
  await act(async () => {
    height = 1500
    complete(true)
    await loading
  })
  await act(async () => {
    await new Promise((resolve) => requestAnimationFrame(resolve))
  })
  expect(list.scrollTop).toBe(300)
})

it("keeps unsent text and files with the chat where they were composed", async () => {
  const { container } = render(<ChatPage />)
  fireEvent.change(screen.getByRole("textbox"), {
    target: { value: "draft A" },
  })
  const file = new File(["notes"], "notes-a.txt", { type: "text/plain" })
  fireEvent.change(container.querySelector("input[type=file]")!, {
    target: { files: [file] },
  })
  act(() => updateChatStore({ activeSessionId: "session-b" }))
  expect(screen.getByRole("textbox")).toHaveValue("")
  fireEvent.change(screen.getByRole("textbox"), {
    target: { value: "draft B" },
  })
  act(() => updateChatStore({ activeSessionId: "session-active" }))
  expect(screen.getByRole("textbox")).toHaveValue("draft A")
  expect(await screen.findByText("notes-a.txt")).toBeInTheDocument()
  act(() => updateChatStore({ activeSessionId: "session-b" }))
  expect(screen.getByRole("textbox")).toHaveValue("draft B")
  expect(screen.queryByText("notes-a.txt")).not.toBeInTheDocument()
})

it("preserves the split group if switching away from a closing pane fails", async () => {
  mockSwitchSession.mockResolvedValueOnce(false)
  const group = [["session-active", "session-split"]]
  store.set(splitConversationsAtom, group)
  store.set(splitSessionStatesAtom, {
    "session-split": {
      messages: [],
      history: { start: 0, before: 0, limit: 50 },
      historyLoadError: true,
      isTyping: false,
      isCompacting: false,
      compactionMarkers: [],
    },
  })
  render(<ChatPage />)
  await act(async () => {
    fireEvent.click(
      screen.getAllByRole("button", { name: "chat.removeSplitPane" })[0],
    )
  })
  expect(mockSwitchSession).toHaveBeenCalledWith("session-split")
  expect(store.get(splitConversationsAtom)).toEqual(group)
})
