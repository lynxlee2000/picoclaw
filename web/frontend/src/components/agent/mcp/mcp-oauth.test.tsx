import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { fireEvent, render, screen, waitFor } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { MCPOAuthError, type MCPServer, mcpOAuth } from "@/api/mcp"

import { MCPOAuth } from "./mcp-oauth"

vi.mock("@/api/mcp", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/mcp")>()
  return {
    ...actual,
    mcpOAuth: vi.fn(),
  }
})
vi.mock("sonner", () => ({
  toast: {
    error: vi.fn(),
    success: vi.fn(),
    info: vi.fn(),
  },
}))
vi.mock("react-i18next", () => ({
  useTranslation: () => ({
    t: (
      _key: string,
      fallbackOrOptions?: string | { defaultValue?: string; name?: string },
    ) => {
      if (typeof fallbackOrOptions === "string") return fallbackOrOptions
      const template = fallbackOrOptions?.defaultValue ?? _key
      return fallbackOrOptions?.name
        ? template.replace("{{name}}", fallbackOrOptions.name)
        : template
    },
  }),
}))

function renderMCPOAuth(server: Partial<MCPServer> = {}) {
  const client = new QueryClient()
  const result = render(
    <QueryClientProvider client={client}>
      <MCPOAuth
        server={{ name: "test", ...server } as MCPServer}
        disabled={false}
      />
    </QueryClientProvider>,
  )
  return { client, ...result }
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(mcpOAuth).mockResolvedValue({ flow_id: "", status: "cancelled" })
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe("MCPOAuth", () => {
  it("submits a remote redirect only to the active MCP login", async () => {
    const replace = vi.fn()
    vi.spyOn(window, "open").mockReturnValue({
      document: { body: {} },
      location: { replace },
      close: vi.fn(),
    } as unknown as Window)
    const { client } = renderMCPOAuth()
    const invalidate = vi.spyOn(client, "invalidateQueries")
    vi.mocked(mcpOAuth)
      .mockResolvedValueOnce({ flow_id: "flow", status: "pending" })
      .mockResolvedValueOnce({
        flow_id: "flow",
        status: "pending",
        auth_url: "https://example.org/authorize",
      })
      .mockResolvedValueOnce({ flow_id: "flow", status: "success" })

    fireEvent.click(screen.getByText("Sign in with OAuth"))
    const link = await screen.findByRole("link", {}, { timeout: 4000 })
    expect(link).toHaveAttribute("href", "https://example.org/authorize")
    expect(replace).toHaveBeenCalledWith("https://example.org/authorize")
    fireEvent.click(screen.getByText("Enter redirect URL manually"))
    const callback = "http://127.0.0.1:4000/callback?state=test&code=demo"
    fireEvent.change(screen.getByPlaceholderText("Redirect URL"), {
      target: { value: callback },
    })
    fireEvent.click(screen.getByText("Submit"))
    await waitFor(() => expect(invalidate).toHaveBeenCalled())
    expect(mcpOAuth).toHaveBeenLastCalledWith("test", "poll", "flow", callback)
  })

  it("shows a specific error and keeps the callback input when invalid_callback_url is returned", async () => {
    vi.spyOn(window, "open").mockReturnValue(null)
    vi.mocked(mcpOAuth)
      .mockResolvedValueOnce({
        flow_id: "flow-1",
        status: "pending",
        auth_url: "https://example.org/authorize",
      })
      .mockRejectedValueOnce(
        new MCPOAuthError(400, "invalid_callback_url", "invalid_callback_url"),
      )

    renderMCPOAuth()
    fireEvent.click(screen.getByText("Sign in with OAuth"))
    await screen.findByRole("link")

    fireEvent.click(screen.getByText("Enter redirect URL manually"))
    const input = screen.getByPlaceholderText("Redirect URL")
    fireEvent.change(input, { target: { value: "https://wrong.example/cb" } })
    fireEvent.click(screen.getByText("Submit"))

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith(
        "Invalid redirect URL. Paste the full callback URL including state and code.",
      )
    })
    // Input must remain populated so the user can edit and retry.
    expect(input).toHaveValue("https://wrong.example/cb")
  })

  it("shows a specific error when login_in_progress is returned", async () => {
    vi.spyOn(window, "open").mockReturnValue(null)
    vi.mocked(mcpOAuth).mockRejectedValueOnce(
      new MCPOAuthError(409, "login_in_progress", "login_in_progress"),
    )

    renderMCPOAuth()
    fireEvent.click(screen.getByText("Sign in with OAuth"))

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith(
        "Another OAuth sign-in is already in progress for this server.",
      )
    })
  })

  it("cancels an in-flight login flow if the component unmounts before login resolves", async () => {
    vi.spyOn(window, "open").mockReturnValue(null)
    let resolveLogin!: (value: { flow_id: string; status: "pending" }) => void
    vi.mocked(mcpOAuth)
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            resolveLogin = resolve
          }),
      )
      .mockResolvedValueOnce({ flow_id: "late-flow", status: "cancelled" })

    const { unmount } = renderMCPOAuth()
    fireEvent.click(screen.getByText("Sign in with OAuth"))
    unmount()

    resolveLogin({ flow_id: "late-flow", status: "pending" })

    await waitFor(() => {
      expect(mcpOAuth).toHaveBeenCalledWith("test", "cancel", "late-flow")
    })
  })

  it("uses Radix AlertDialog instead of window.confirm to confirm logout", async () => {
    const confirmSpy = vi.spyOn(window, "confirm")
    vi.mocked(mcpOAuth).mockResolvedValueOnce({
      flow_id: "",
      status: "success",
    })

    renderMCPOAuth({ oauth_saved: true })
    fireEvent.click(screen.getByRole("button", { name: "Sign out" }))

    expect(confirmSpy).not.toHaveBeenCalled()
    expect(await screen.findByText("Sign out of test?")).toBeInTheDocument()
    expect(
      screen.getByText("Remove saved credentials for test?"),
    ).toBeInTheDocument()

    const buttons = screen.getAllByRole("button", { name: "Sign out" })
    fireEvent.click(buttons[buttons.length - 1]!)

    await waitFor(() => {
      expect(mcpOAuth).toHaveBeenCalledWith(
        "test",
        "logout",
        undefined,
        undefined,
      )
    })
  })
})
