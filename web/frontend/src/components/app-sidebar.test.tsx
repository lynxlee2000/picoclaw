import { render, waitFor } from "@testing-library/react"
import { getDefaultStore } from "jotai"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { getSessions } from "@/api/sessions"
import { SidebarProvider } from "@/components/ui/sidebar"
import { TooltipProvider } from "@/components/ui/tooltip"
import {
  sessionTitlesAtom,
  splitConversationsAtom,
  splitSessionStatesAtom,
  updateChatStore,
} from "@/store/chat"

import { AppSidebar } from "./app-sidebar"

const mockT = (key: string) => key

vi.mock("react-i18next", async (importOriginal) => ({
  ...(await importOriginal<typeof import("react-i18next")>()),
  useTranslation: () => ({
    t: mockT,
    i18n: { resolvedLanguage: "en", language: "en" },
  }),
}))

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children, ...rest }: { children?: React.ReactNode }) => (
    <a {...rest}>{children}</a>
  ),
  useNavigate: () => vi.fn(),
  useRouterState: () => ({ location: { pathname: "/" } }),
}))

vi.mock("@/api/sessions", () => ({
  getSessions: vi.fn(),
  deleteSession: vi.fn(),
}))

vi.mock("@/components/app-sidebar-controls", () => ({
  AppSidebarControls: () => <div />,
}))

vi.mock("@/hooks/use-session-search", () => ({
  useSessionSearch: () => ({
    query: "",
    setQuery: vi.fn(),
    clear: vi.fn(),
    isActive: false,
    isSearching: false,
    error: false,
    results: [],
    truncated: false,
  }),
}))

vi.mock("@/hooks/use-sidebar-channels", () => ({
  useSidebarChannels: () => ({
    channelItems: [],
    hasMoreChannels: false,
    showAllChannels: false,
    toggleShowAllChannels: vi.fn(),
  }),
}))

vi.mock("@/hooks/use-mobile", () => ({
  useIsMobile: () => false,
}))

const store = getDefaultStore()

beforeEach(() => {
  vi.mocked(getSessions).mockReset()
  store.set(sessionTitlesAtom, {})
  store.set(splitConversationsAtom, [])
  store.set(splitSessionStatesAtom, {})
  updateChatStore({
    activeSessionId: "s-1",
    messages: [],
    isTyping: false,
    isCompacting: false,
    compactionMarkers: [],
  })
})

describe("AppSidebar sessionTitlesAtom merge", () => {
  it("merges fetched session titles instead of overwriting split titles outside the top 20", async () => {
    store.set(sessionTitlesAtom, {
      "split-older": "Older Split Conversation",
      "s-1": "Stale Title",
    })
    vi.mocked(getSessions).mockResolvedValueOnce([
      {
        id: "s-1",
        title: "Fresh Title",
        preview: "",
        message_count: 1,
        created: "2026-01-01T00:00:00Z",
        updated: "2026-01-01T00:00:00Z",
      },
      {
        id: "s-2",
        title: "Second Chat",
        preview: "",
        message_count: 1,
        created: "2026-01-01T00:00:00Z",
        updated: "2026-01-01T00:00:00Z",
      },
    ])

    render(
      <TooltipProvider>
        <SidebarProvider defaultOpen>
          <AppSidebar sidebarWidth={260} onSidebarWidthChange={vi.fn()} />
        </SidebarProvider>
      </TooltipProvider>,
    )

    await waitFor(() => {
      expect(store.get(sessionTitlesAtom)).toEqual({
        "split-older": "Older Split Conversation",
        "s-1": "Fresh Title",
        "s-2": "Second Chat",
      })
    })
  })
})
