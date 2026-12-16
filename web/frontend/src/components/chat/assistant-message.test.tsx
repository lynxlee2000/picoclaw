import { fireEvent, render, screen } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { AssistantMessage } from "./assistant-message"

vi.mock("react-i18next", async (importOriginal) => ({
  ...(await importOriginal<typeof import("react-i18next")>()),
  useTranslation: () => ({ t: (key: string) => key }),
}))

describe("AssistantMessage activity", () => {
  it("expands reasoning details", () => {
    render(<AssistantMessage kind="thought" content="Full reasoning details" />)

    expect(screen.queryByText("Full reasoning details")).not.toBeInTheDocument()
    expect(screen.getByText("chat.reasoningLabel")).toHaveClass("text-[13px]")
    fireEvent.click(screen.getByRole("button", { name: /chat.reasoningLabel/ }))

    expect(screen.getByText("Full reasoning details")).toBeInTheDocument()
  })

  it("expands each tool with full input and output", () => {
    render(
      <AssistantMessage
        content=""
        kind="tool_calls"
        toolCalls={[
          {
            id: "call-1",
            function: { name: "exec", arguments: '{"command":"ls"}' },
            input: '{\n  "command": "ls"\n}',
            output: "file.txt",
          },
          {
            id: "call-2",
            function: { name: "read_file", arguments: '{"path":"a.txt"}' },
            input: '{\n  "path": "a.txt"\n}',
            output: "contents",
          },
        ]}
      />,
    )

    expect(screen.queryByText("chat.toolOutputLabel")).not.toBeInTheDocument()
    expect(screen.getByText("Run command")).toHaveClass("text-[13px]")
    fireEvent.click(screen.getByRole("button", { name: /Run command ls/ }))

    expect(screen.getByText("chat.toolInputLabel")).toBeInTheDocument()
    expect(screen.getByText("chat.toolOutputLabel")).toBeInTheDocument()
    expect(screen.getByText(/"command": "ls"/)).toBeInTheDocument()
    expect(screen.getByText("file.txt")).toBeInTheDocument()
    expect(
      screen.getByRole("button", { name: /Read file a.txt/ }),
    ).toHaveAttribute("aria-expanded", "false")
  })

  it("renders namespaced plugin tools like other tool calls", () => {
    render(
      <AssistantMessage
        content=""
        kind="tool_calls"
        toolCalls={[
          {
            id: "plugin-1",
            function: {
              name: "mem0:add_memory",
              arguments: '{"text":"saved"}',
            },
            input: '{\n  "text": "saved"\n}',
            output: '{"event_id":"saved"}',
          },
        ]}
      />,
    )

    const trigger = screen.getByRole("button", { name: "mem0 add memory" })
    expect(trigger).toHaveAttribute("aria-expanded", "false")
    fireEvent.click(trigger)

    expect(screen.getByText("chat.toolInputLabel")).toBeInTheDocument()
    expect(screen.getByText("chat.toolOutputLabel")).toBeInTheDocument()
    expect(screen.getByText(/"text": "saved"/)).toBeInTheDocument()
    expect(screen.getByText('{"event_id":"saved"}')).toBeInTheDocument()
  })

  it("uses full toolCall.input for tool display when function.arguments is truncated", () => {
    const longContent = "x".repeat(400)
    const fullInput = JSON.stringify({
      content: longContent,
      path: "src/components/chat/chat-page.tsx",
    })
    render(
      <AssistantMessage
        content=""
        kind="tool_calls"
        toolCalls={[
          {
            id: "call-trunc",
            function: {
              name: "write_file",
              arguments: fullInput.slice(0, 300),
            },
            input: fullInput,
            output: "ok",
          },
        ]}
      />,
    )

    expect(
      screen.getByRole("button", {
        name: /Write file src\/components\/chat\/chat-page\.tsx/,
      }),
    ).toBeInTheDocument()
  })

  it("does not turn ordinary slash prose, markdown links, or HTML image attributes into file preview buttons", () => {
    const onOpenFile = vi.fn()
    render(
      <AssistantMessage
        content={
          'Answer yes/no and/or input/output over TCP/IP in CI/CD on 2026/12/15. See [README.md](https://example.com) and <img src="foo/bar.png" alt="chart"> and src/store/chat.ts.'
        }
        onOpenFile={onOpenFile}
      />,
    )

    // External markdown link remains an anchor, not a nested preview button.
    const readmeLink = screen.getByRole("link", { name: "README.md" })
    expect(readmeLink).toHaveAttribute("href", "https://example.com")

    // Genuine path becomes a preview button.
    const fileBtn = screen.getByRole("button", { name: "src/store/chat.ts" })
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
        screen.queryByRole("button", { name: prose }),
      ).not.toBeInTheDocument()
    }
    expect(screen.getByRole("img", { name: "chart" })).toHaveAttribute(
      "src",
      "foo/bar.png",
    )
  })

  it("shows why a model call failed and which fallback answered", () => {
    render(
      <AssistantMessage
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

describe("AssistantMessage actions", () => {
  it("renders turn stats immediately after the fork action", () => {
    render(
      <AssistantMessage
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
      <AssistantMessage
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
    render(<AssistantMessage content="Done" onFork={() => {}} />)

    expect(
      screen.queryByRole("button", { name: "chat.turnStats.open" }),
    ).not.toBeInTheDocument()
  })
})

it("labels skipped tool calls separately from completed calls", () => {
  render(
    <AssistantMessage
      content=""
      kind="tool_calls"
      toolCalls={["done", "skipped", "failed"].map((state, index) => ({
        id: String(index),
        function: { name: "read_file", arguments: '{"path":"demo"}' },
        state,
      }))}
    />,
  )
  expect(
    screen.getByRole("button", { name: "Read file demo chat.toolSkipped" }),
  ).toBeInTheDocument()
  expect(
    screen.getByRole("button", { name: "Read file demo chat.toolFailed" }),
  ).toBeInTheDocument()
  expect(
    screen.getByRole("button", { name: "Read file demo" }),
  ).toBeInTheDocument()
})
