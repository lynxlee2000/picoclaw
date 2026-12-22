import { fireEvent, render, screen } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import type { ChatMessage } from "@/store/chat"

import { ChatMessageList } from "./copilot-transcript"

vi.mock("react-i18next", async (importOriginal) => ({
  ...(await importOriginal<typeof import("react-i18next")>()),
  useTranslation: () => ({ t: (key: string) => key }),
}))

function Transcript({
  onOpenFile = vi.fn(),
  onFork = vi.fn(),
  ...row
}: Partial<ChatMessage> & {
  onOpenFile?: (path: string) => void
  onFork?: () => void
}) {
  return (
    <ChatMessageList
      sessionId="test"
      messages={[
        { role: "assistant", timestamp: 1, id: "m", content: "", ...row },
      ]}
      isTyping={false}
      isCompacting={false}
      compactionMarkers={[]}
      defaultModelName=""
      historyStart={0}
      onOpenFile={onOpenFile}
      onFork={onFork}
      onRespondApproval={() => true}
    />
  )
}

describe("CopilotKit transcript", () => {
  it("uses the v2 assistant view for Markdown", () => {
    render(<Transcript content="**Hello**" />)
    expect(
      screen
        .getByTestId("copilot-assistant-message")
        .querySelector("strong,[data-streamdown=strong]"),
    ).toBeTruthy()
  })
  it("renders reasoning and tool results through CopilotKit", () => {
    const { rerender } = render(
      <Transcript kind="thought" content="Full reasoning details" />,
    )
    fireEvent.click(screen.getByText("chat.reasoningLabel"))
    expect(screen.getByText("Full reasoning details")).toBeInTheDocument()
    rerender(
      <Transcript
        kind="tool_calls"
        toolCalls={[
          {
            id: "c",
            function: { name: "exec", arguments: '{"command":"ls"}' },
            output: "file.txt",
          },
        ]}
      />,
    )
    expect(screen.getByTestId("copilot-tool-render")).toHaveAttribute(
      "data-result",
      "file.txt",
    )
    expect(screen.getByTestId("copilot-tool-render-name")).toHaveTextContent(
      "exec",
    )
  })
  it("does not turn ordinary slash prose, markdown links, or HTML image attributes into file preview buttons", () => {
    const onOpenFile = vi.fn()
    render(
      <Transcript
        content={
          'Answer yes/no and/or input/output over TCP/IP in CI/CD on 2026/12/15. See [README.md](https://example.com) and src/store/chat.ts.\n\n<img src="foo/bar.png" alt="chart">'
        }
        onOpenFile={onOpenFile}
      />,
    )

    // External markdown link remains an anchor, not a nested preview button.
    const readmeLink = screen.getByRole("link", { name: "README.md" })
    expect(readmeLink).toHaveAttribute("href", "https://example.com/")

    // Genuine path becomes a preview button.
    const fileBtn = screen.getByRole("link", { name: "src/store/chat.ts" })
    fireEvent.click(fileBtn)
    expect(onOpenFile).toHaveBeenCalledWith("src/store/chat.ts")

    // Slash prose must NOT become buttons.
    for (const prose of [
      "yes/no",
      "and/or",
      "input/output",
      "TCP/IP",
      "CI/CD",
      "2026/12/15",
    ]) {
      expect(
        screen.queryByRole("link", { name: prose }),
      ).not.toBeInTheDocument()
    }
  })

  it("shows why a model call failed and which fallback answered", () => {
    render(
      <Transcript
        content=""
        kind="model_failover"
        failover={{
          failures: [
            {
              provider: "opencode-go",
              model: "deepseek-v4.1-flash",
              display_name: "deepseek-v4-1-flash-opencode-go",
              reason: "auth",
              status: 401,
              message: "Invalid credential",
            },
          ],
          fallback_provider: "openrouter",
          fallback_model: "nvidia/nemotron-3-ultra-550b-a55b:free",
          fallback_display_name: "nvidia-nemotron-3-ultra-550b-free",
        }}
      />,
    )

    expect(screen.getByText("chat.modelFailover.title")).toBeInTheDocument()
    expect(
      screen.getByText("deepseek-v4-1-flash-opencode-go"),
    ).toBeInTheDocument()
    expect(
      screen.getByText("chat.modelFailover.reasons.auth"),
    ).toBeInTheDocument()
    expect(screen.getByText(/Invalid credential/)).toBeInTheDocument()
    expect(screen.getByText(/\(401\)/)).toBeInTheDocument()
    expect(
      screen.getByText(/chat.modelFailover.fallbackTo/),
    ).toBeInTheDocument()
  })
})

describe("Gateway actions", () => {
  it("renders turn stats immediately after the fork action", () => {
    render(
      <Transcript
        content="Done"
        modelName="gpt-4o"
        onFork={() => {}}
        usage={{ input_tokens: 100, output_tokens: 50, total_tokens: 150 }}
      />,
    )

    const fork = screen.getByRole("button", { name: "chat.forkAtMessage" })
    const stats = screen.getByRole("button", { name: "chat.turnStats.open" })
    expect(
      fork.compareDocumentPosition(stats) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
  })

  it("keeps usage details in turn stats without an inline summary", () => {
    render(
      <Transcript
        content="Done"
        usage={{
          input_tokens: 100,
          output_tokens: 50,
          total_tokens: 150,
          duration_ms: 1000,
        }}
      />,
    )

    expect(
      screen.getByRole("button", { name: "chat.turnStats.open" }),
    ).toBeInTheDocument()
    expect(screen.queryByText("chat.usage.summary")).not.toBeInTheDocument()
  })

  it("does not render turn stats without usage data", () => {
    render(<Transcript content="Done" onFork={() => {}} />)

    expect(
      screen.queryByRole("button", { name: "chat.turnStats.open" }),
    ).not.toBeInTheDocument()
  })
})

it("keeps running output distinct from a completed tool and marks failures", () => {
  const call = {
    id: "cmd",
    function: { name: "exec", arguments: '{"command":"date"}' },
  }
  const { rerender } = render(
    <Transcript
      kind="tool_calls"
      toolCalls={[{ ...call, state: "run", output: "partial" }]}
    />,
  )
  expect(screen.getByRole("log")).toHaveTextContent("partial")
  expect(screen.getByTestId("copilot-tool-render")).toHaveAttribute(
    "data-status",
    "executing",
  )
  rerender(
    <Transcript
      kind="tool_calls"
      toolCalls={[{ ...call, state: "failed", output: "denied" }]}
    />,
  )
  expect(screen.getByTestId("copilot-tool-render")).toHaveAttribute(
    "data-result",
    "denied",
  )
  expect(screen.queryByRole("log")).toBeNull()
  expect(screen.getByTestId("copilot-tool-render-status")).toHaveTextContent(
    /failed/i,
  )
  rerender(
    <Transcript
      kind="tool_calls"
      toolCalls={[{ ...call, state: "skipped" }]}
    />,
  )
  expect(screen.getByText(/chat.toolSkipped/)).toBeInTheDocument()
})

it("keeps media links separate from preview links and skips empty user bubbles", () => {
  const onOpenFile = vi.fn()
  render(
    <Transcript
      role="user"
      onOpenFile={onOpenFile}
      attachments={[
        { type: "image", filename: "remote", url: "/pico/media/123" },
        { type: "image", filename: "local", url: "data:image/png;base64,AA==" },
        { type: "video", filename: "movie", url: "/pico/media/456" },
      ]}
    />,
  )
  expect(screen.queryByTestId("copilot-user-message")).toBeNull()
  const remote = screen.getByRole("link", { name: "remote" })
  fireEvent.click(remote)
  expect(onOpenFile).not.toHaveBeenCalled()
  expect(screen.getByAltText("local").closest("a")).toBeNull()
  expect(
    document.querySelector('video[src="/pico/media/456"]'),
  ).toHaveAttribute("controls")
})

it("keeps file link markup out of the original copied Markdown", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined)
  const previous = Object.getOwnPropertyDescriptor(navigator, "clipboard")
  Object.defineProperty(navigator, "clipboard", {
    value: { writeText },
    configurable: true,
  })
  try {
    const content = "Read `src/store/chat.ts`"
    render(<Transcript content={content} />)
    expect(
      screen.getByRole("link", { name: "src/store/chat.ts" }),
    ).toHaveAttribute("href", expect.stringContaining("/api/files/preview"))
    fireEvent.click(screen.getByRole("button", { name: "chat.copyMessage" }))
    await vi.waitFor(() => expect(writeText).toHaveBeenCalledWith(content))
  } finally {
    if (previous) Object.defineProperty(navigator, "clipboard", previous)
    else Reflect.deleteProperty(navigator, "clipboard")
  }
})

it("keeps gateway notices out of the assistant toolbar", () => {
  render(<Transcript kind="tool_feedback" content="Finished writing" />)
  expect(screen.getByRole("status")).toHaveTextContent("Finished writing")
  expect(screen.queryByTestId("copilot-assistant-message")).toBeNull()
})

it("renders the shared Gateway fixture through CopilotKit's activity slot and replaces the same anchor", async () => {
  const warnings = vi.spyOn(console, "warn")
  const { default: cases } =
    await import("../../../../../testdata/protocol-fixtures/scenarios.json")
  const frame = cases
    .find((scenario) => scenario.name === "surface")!
    .frames.find((frame) => frame.type === "ACTIVITY_SNAPSHOT")!
  if (!("content" in frame) || !("messageId" in frame))
    throw Error("Missing Activity in fixture")
  const content =
    frame.content as unknown as import("@/features/a2ui/protocol").SurfaceContent
  const onFork = vi.fn()
  const { container, rerender } = render(
    <Transcript
      onFork={onFork}
      id={frame.messageId}
      a2ui={content}
      content={content.fallback}
    />,
  )
  await screen.findByText("Travel", {}, { timeout: 5000 })
  expect(container.querySelector("a2ui-basic-text")).toBeInTheDocument()
  fireEvent.click(screen.getByRole("button", { name: "chat.forkAtMessage" }))
  expect(onFork).toHaveBeenCalledWith("test", 0, "surface:instance")
  expect(screen.queryByTestId("copilot-assistant-toolbar")).toBeNull()
  const update = {
    ...content,
    revision: "next",
    a2ui_operations: [
      ...content.a2ui_operations,
      {
        version: "1.0" as const,
        updateComponents: {
          surfaceId: "instance",
          components: [{ id: "root", component: "Text", text: "Flight" }],
        },
      },
    ],
  }
  rerender(<Transcript id={frame.messageId} a2ui={update} />)
  await screen.findByText("Flight")
  expect(screen.queryByText("Travel")).toBeNull()
  expect(container.querySelectorAll("[data-journal-id]")).toHaveLength(1)
  expect(warnings).not.toHaveBeenCalledWith("Agent default not found")
})

it("keeps copy, fork, stats and the compact clock in the same toolbar", () => {
  const now = new Date()
  render(
    <Transcript
      timestamp={now.getTime()}
      content="Hello"
      usage={{ total_tokens: 15 }}
    />,
  )
  const bar = screen
    .getByRole("button", { name: "chat.copyMessage" })
    .closest(".chat-actions")
  expect(bar).toContainElement(
    screen.getByRole("button", { name: "chat.forkAtMessage" }),
  )
  expect(bar).toContainElement(
    screen.getByRole("button", { name: "chat.turnStats.open" }),
  )
  const clock = bar?.querySelector(".chat-time")
  expect(clock?.textContent).toMatch(/^\d{2}:\d{2}$/)
  expect(clock?.getAttribute("title")).toContain(String(now.getFullYear()))
})

it("folds work per turn and keeps a repeated tool note once inside the disclosure", () => {
  render(
    <Transcript
      kind="tool_calls"
      toolCalls={["a", "b"].map((id) => ({
        id,
        function: { name: "read_file", arguments: "{}" },
        output: "ok",
        extraContent: { toolFeedbackExplanation: "Read the docs" },
      }))}
    />,
  )
  const summary = screen.getByRole("button", { name: /chat.toolsUsed/ })
  expect(summary).toHaveAttribute("aria-expanded", "false")
  expect(screen.queryByText("Read the docs")).toBeNull()
  fireEvent.click(summary)
  expect(summary).toHaveAttribute("aria-expanded", "true")
  expect(screen.getAllByText("Read the docs")).toHaveLength(1)
  expect(screen.getAllByTestId("copilot-tool-render")).toHaveLength(2)
})
