import { ActionMessageSchema } from "@a2ui/web_core/v1_0"
import { fireEvent, render, screen, waitFor } from "@testing-library/react"
import { expect, inject, it, vi } from "vitest"

import {
  type SurfaceContent,
  basicID,
  customID,
  legacyCustomID,
  mcpID,
} from "./protocol"
import A2uiView from "./surface"

const form: SurfaceContent = {
  revision: "one",
  a2ui_operations: [
    {
      version: "1.0",
      createSurface: { surfaceId: "demo", catalogId: basicID },
    },
    {
      version: "1.0",
      updateComponents: {
        surfaceId: "demo",
        components: [
          {
            id: "root",
            component: "Column",
            children: ["name", "send", "metric", "app"],
          },
          {
            id: "name",
            component: "TextField",
            label: "Name",
            value: { "@path": "/name" },
          },
          {
            id: "send",
            component: "Button",
            child: "caption",
            variant: "primary",
            action: {
              event: {
                name: "submit",
                context: { name: { "@path": "/name" } },
              },
            },
          },
          { id: "caption", component: "Text", text: "Submit" },
          {
            id: "metric",
            component: "Metric",
            "@catalogId": customID,
            title: "Live",
            value: { "@path": "/name" },
          },
          {
            id: "app",
            component: "McpApp",
            "@catalogId": mcpID,
            title: "Counter",
            htmlContent: "<p>demo</p>",
          },
        ],
      },
    },
    {
      version: "1.0",
      updateDataModel: {
        surfaceId: "demo",
        path: "/",
        value: { name: "PicoClaw" },
      },
    },
  ],
}
it("renders a mixed surface, binds input and submits an official action", async () => {
  const submit = vi.fn(() => true)
  const { container, unmount } = render(
    <A2uiView content={form} sessionId="room" submit={submit} />,
  )
  const input = await screen.findByDisplayValue("PicoClaw")
  await waitFor(() =>
    expect(container.querySelector("iframe")?.src).toContain(
      "/a2ui-sandbox/sandbox.html",
    ),
  )
  fireEvent.input(input, { target: { value: "Bob" } })
  await screen.findByText("Bob")
  fireEvent.click(await screen.findByText("Submit"))
  await waitFor(() =>
    expect(submit).toHaveBeenCalledWith(
      "room",
      "one",
      expect.objectContaining({
        action: expect.objectContaining({
          name: "submit",
          sourceComponentId: "send",
          context: { name: "Bob" },
        }),
      }),
    ),
  )
  expect(
    ActionMessageSchema.safeParse(vi.mocked(submit).mock.calls.flat().at(-1))
      .success,
  ).toBe(true)
  unmount()
  expect(container.querySelector("iframe")).toBeNull()
})

function checkpoint(
  components: Record<string, unknown>[],
  dataModel: Record<string, unknown> = {},
  revision = "current",
): SurfaceContent {
  return {
    revision,
    a2ui_operations: [
      {
        version: "1.0",
        createSurface: {
          surfaceId: "test",
          catalogId: basicID,
          components,
          dataModel,
        },
      },
    ],
  } as SurfaceContent
}

it("isolates tool calls by iframe, checks allowedTools and correlates replies", async () => {
  const submit = vi.fn(() => "req-1")
  const content = checkpoint(
    [
      { id: "root", component: "Column", children: ["app", "echo"] },
      {
        id: "app",
        component: "McpApp",
        "@catalogId": mcpID,
        title: "Tasks",
        htmlContent: "<p>app</p>",
        allowedTools: ["read"],
        data: { paths: { modelContext: "/context", status: "/status" } },
      },
      { id: "echo", component: "Text", text: { "@path": "/status" } },
    ],
    { status: "waiting" },
  )
  const { container, unmount } = render(
    <A2uiView content={content} sessionId="room" submit={submit} />,
  )
  const frame = (await screen.findByTitle("Tasks")) as HTMLIFrameElement
  await screen.findByText("waiting")
  const target = frame.contentWindow!
  const post = vi.spyOn(target, "postMessage")
  const receive = (
    method: string,
    params: object,
    id?: number,
    source: Window = target,
  ) =>
    window.dispatchEvent(
      new MessageEvent("message", {
        origin: location.origin,
        source,
        data: { jsonrpc: "2.0", method, params, ...(id ? { id } : {}) },
      }),
    )
  receive(
    "ui/initialize",
    {
      appInfo: { name: "Demo", version: "1.0.0" },
      appCapabilities: {},
      protocolVersion: "2026-01-26",
    },
    1,
  )
  await waitFor(() =>
    expect(post.mock.calls.map((c) => c[0])).toContainEqual(
      expect.objectContaining({ id: 1, result: expect.any(Object) }),
    ),
  )
  receive("ui/notifications/initialized", {})
  receive("tools/call", { name: "read", arguments: {} }, 2, window)
  receive("tools/call", { name: "secret", arguments: {} }, 3)
  await waitFor(() =>
    expect(post.mock.calls.map((c) => c[0])).toContainEqual(
      expect.objectContaining({ id: 3, error: expect.any(Object) }),
    ),
  )
  expect(submit).not.toHaveBeenCalled()
  const timers = vi.spyOn(globalThis, "setTimeout")
  receive("tools/call", { name: "read", arguments: { limit: 3 } }, 4)
  await waitFor(() =>
    expect(submit).toHaveBeenCalledWith(
      "room",
      "current",
      expect.objectContaining({
        action: expect.objectContaining({
          sourceComponentId: "app",
          name: "read",
          context: { limit: 3 },
        }),
      }),
    ),
  )
  expect(timers).toHaveBeenCalledWith(expect.any(Function), 360000)
  const reply = { content: [{ type: "text", text: "ok" }] }
  window.dispatchEvent(
    new CustomEvent("pico-mcp-response", {
      detail: {
        requestId: "req-1",
        sessionId: "other",
        response: { result: reply },
      },
    }),
  )
  expect(post.mock.calls.map((c) => c[0])).not.toContainEqual(
    expect.objectContaining({ id: 4 }),
  )
  window.dispatchEvent(
    new CustomEvent("pico-mcp-response", {
      detail: {
        requestId: "req-1",
        sessionId: "room",
        response: { result: reply },
      },
    }),
  )
  await waitFor(() =>
    expect(post.mock.calls.map((c) => c[0])).toContainEqual(
      expect.objectContaining({ id: 4, result: reply }),
    ),
  )
  receive(
    "ui/update-model-context",
    { structuredContent: { status: "ready" } },
    5,
  )
  await screen.findByText("ready")
  expect(submit).toHaveBeenCalledWith(
    "room",
    "current",
    expect.objectContaining({
      action: expect.objectContaining({
        name: "ui/update-model-context",
        context: { structuredContent: { status: "ready" } },
      }),
    }),
  )
  unmount()
  expect(container.querySelector("iframe")).toBeNull()
})

it("mounts a bound table, diff and SVG in a custom grid without activating SVG scripts", async () => {
  const content = checkpoint(
    [
      {
        id: "root",
        component: "Grid",
        "@catalogId": customID,
        children: ["table", "diff", "graphic"],
      },
      {
        id: "table",
        component: "Table",
        "@catalogId": customID,
        rows: { "@path": "/rows" },
        columns: [{ key: "name", label: "Title" }],
      },
      {
        id: "diff",
        component: "Diff",
        "@catalogId": customID,
        before: "before",
        after: "after",
      },
      {
        id: "graphic",
        component: "SVG",
        "@catalogId": customID,
        source: "<svg><script>throw Error()</script></svg>",
      },
    ],
    { rows: [{ name: "Apple" }] },
  )
  const { container } = render(
    <A2uiView content={content} sessionId="test" submit={() => true} />,
  )
  await screen.findByText("Apple")
  expect(screen.getByText("before")).toBeInTheDocument()
  expect(screen.getByText("after")).toBeInTheDocument()
  expect(screen.getByAltText("SVG").getAttribute("src")).toMatch(
    /^data:image\/svg\+xml/,
  )
  expect(container.querySelector("script")).toBeNull()
})

it("replaces a surface and tears down its sandbox when its revision changes", async () => {
  const source = '<script>document.body.textContent="test"</script>'
  const content = checkpoint([
    {
      id: "root",
      component: "Html",
      "@catalogId": customID,
      title: "Temporary",
      source,
    },
  ])
  const { container, rerender } = render(
    <A2uiView content={content} sessionId="room" submit={() => true} />,
  )
  const frame = await screen.findByTitle("Temporary")
  expect(frame).toHaveAttribute("referrerpolicy", "origin")
  expect(container.querySelector("script")).toBeNull()
  const next = checkpoint(
    [{ id: "root", component: "Text", text: "Updated" }],
    {},
    "next",
  )
  rerender(<A2uiView content={next} sessionId="room" submit={() => true} />)
  await screen.findByText("Updated")
  expect(frame).not.toBeInTheDocument()
})

it("validates a bound form before allowing a standard action", async () => {
  const submit = vi.fn(() => true)
  const content = checkpoint(
    [
      { id: "root", component: "Column", children: ["checkbox", "save"] },
      {
        id: "checkbox",
        component: "CheckBox",
        label: "I agree",
        value: { "@path": "/valid" },
      },
      {
        id: "save",
        component: "Button",
        child: "text",
        "@checks": [{ condition: { "@path": "/valid" }, message: "Required" }],
        action: { event: { name: "send" } },
      },
      { id: "text", component: "Text", text: "Save" },
    ],
    { valid: false },
  )
  render(<A2uiView content={content} sessionId="room" submit={submit} />)
  const button = await screen.findByRole("button", { name: "Save" })
  expect(button).toBeDisabled()
  fireEvent.click(await screen.findByRole("checkbox"))
  await waitFor(() => expect(button).toBeEnabled())
  fireEvent.click(button)
  await waitFor(() => expect(submit).toHaveBeenCalledOnce())
})

it("keeps two processors with identical surface ids isolated by session", async () => {
  const submit = vi.fn(() => true)
  render(
    <>
      <A2uiView content={form} sessionId="left" submit={submit} />
      <A2uiView content={form} sessionId="right" submit={submit} />
    </>,
  )
  const inputs = await screen.findAllByDisplayValue("PicoClaw")
  fireEvent.input(inputs[0], { target: { value: "Left" } })
  expect(inputs[1]).toHaveValue("PicoClaw")
  fireEvent.click((await screen.findAllByText("Submit"))[1])
  await waitFor(() =>
    expect(submit).toHaveBeenCalledWith(
      "right",
      "one",
      expect.objectContaining({
        action: expect.objectContaining({ context: { name: "PicoClaw" } }),
      }),
    ),
  )
})

it.each([customID, legacyCustomID])(
  "browses and exports %s read-only revisions without executing archived HTML or opening MCP transports",
  async (catalogId) => {
    const submit = vi.fn(() => true)
    const old = checkpoint(
      [
        { id: "root", component: "Column", children: ["html", "app", "old"] },
        {
          id: "html",
          component: "Html",
          "@catalogId": catalogId,
          source: "<script>alert(1)</script>",
        },
        {
          id: "app",
          component: "McpApp",
          "@catalogId": mcpID,
          htmlContent: "<script>alert(2)</script>",
          allowedTools: ["read"],
        },
        {
          id: "old",
          component: "Button",
          child: "caption",
          action: { event: { name: "stale" } },
        },
        { id: "caption", component: "Text", text: "Archived button" },
      ],
      {},
      "old",
    )
    const current = checkpoint([
      { id: "root", component: "Text", text: "Latest" },
    ])
    const { container } = render(
      <A2uiView
        content={{ ...current, versions: [old] }}
        sessionId="room"
        submit={submit}
      />,
    )
    await screen.findByText("Latest")
    fireEvent.change(screen.getByRole("combobox"), { target: { value: "old" } })
    const button = await screen.findByRole("button", {
      name: "Archived button",
    })
    expect(button.closest("[inert]")).toBeTruthy()
    fireEvent.click(button)
    await Promise.resolve()
    expect(submit).not.toHaveBeenCalled()
    expect(container.querySelector("iframe,script")).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "a2ui.source" }))
    expect(container.querySelector("pre")).toHaveTextContent(
      "<script>alert(1)</script>",
    )
    expect(container.querySelector("iframe,script")).toBeNull()
    const download = vi
      .spyOn(HTMLAnchorElement.prototype, "click")
      .mockImplementation(() => {})
    const url = vi
      .spyOn(URL, "createObjectURL")
      .mockReturnValue("blob:artifact")
    vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {})
    fireEvent.click(screen.getByRole("button", { name: "a2ui.export" }))
    expect(download.mock.instances[0]).toHaveProperty(
      "download",
      "test-old.a2ui.json",
    )
    expect(url.mock.calls[0][0]).toHaveProperty(
      "type",
      "application/json;charset=utf-8",
    )
    fireEvent.change(screen.getByRole("combobox"), { target: { value: "" } })
    fireEvent.click(screen.getByRole("button", { name: "a2ui.preview" }))
    await screen.findByText("Latest")
    expect(screen.queryByText("Archived button")).toBeNull()
  },
)

it("keeps entered values on submission failure and permits resubmission", async () => {
  const submit = vi.fn().mockReturnValueOnce(false).mockReturnValueOnce(true)
  render(<A2uiView content={form} sessionId="room" submit={submit} />)
  const input = await screen.findByDisplayValue("PicoClaw")
  fireEvent.input(input, { target: { value: "Saved" } })
  const button = await screen.findByRole("button", { name: "Submit" })
  fireEvent.click(button)
  expect(await screen.findByRole("alert")).toHaveTextContent("a2ui.retry")
  expect(screen.getByDisplayValue("Saved")).toBe(input)
  fireEvent.click(button)
  await waitFor(() => expect(screen.queryByRole("alert")).toBeNull())
  expect(submit).toHaveBeenCalledTimes(2)
})

it("renders restricted Graphic shapes, nested text and viewBox without active SVG content", async () => {
  const content = checkpoint([
    {
      id: "root",
      component: "Graphic",
      "@catalogId": customID,
      viewBox: "0 0 80 50",
      elements: [
        {
          tag: "g",
          children: [
            {
              tag: "rect",
              x: 1,
              width: 20,
              height: 10,
              fill: "#00887a",
            },
            { tag: "text", text: "A&B" },
          ],
        },
      ],
    },
  ])
  render(<A2uiView content={content} sessionId="test" submit={() => true} />)
  const raw = decodeURIComponent(
    (await screen.findByAltText("SVG")).getAttribute("src")!,
  )
  expect(raw).toContain('viewBox="0 0 80 50"')
  expect(raw).toContain("<g><rect")
  expect(raw).toContain("A&amp;B")
  expect(raw).not.toMatch(/https:|script|onclick|bad\(/)
})
it("binds editable code and diff fields to their independent model paths", async () => {
  const content = checkpoint(
    [
      {
        id: "root",
        component: "Column",
        children: ["code", "diff", "status", "result"],
      },
      {
        id: "code",
        component: "Code",
        "@catalogId": customID,
        code: { "@path": "/code" },
        editable: true,
        title: "Code",
      },
      {
        id: "diff",
        component: "Diff",
        "@catalogId": customID,
        before: "before",
        after: { "@path": "/after" },
        editable: true,
        title: "Diff",
      },
      { id: "status", component: "Text", text: { "@path": "/code" } },
      { id: "result", component: "Text", text: { "@path": "/after" } },
    ],
    { code: "x", after: "y" },
  )
  render(<A2uiView content={content} sessionId="test" submit={() => true} />)
  fireEvent.change(await screen.findByLabelText("Code"), {
    target: { value: "new code" },
  })
  fireEvent.change(await screen.findByLabelText("Diff"), {
    target: { value: "new diff" },
  })
  await waitFor(() =>
    expect(document.querySelector('[data-a2ui-id="status"]')).toHaveTextContent(
      "new code",
    ),
  )
  expect(document.querySelector('[data-a2ui-id="result"]')).toHaveTextContent(
    "new diff",
  )
})

it("dispatches column and media row actions with each source component", async () => {
  const submit = vi.fn(() => true)
  const row = (name: string) => ({
    label: name,
    title: name,
    actionLabel: "Select " + name,
    action: { event: { name: "pick", context: { name } } },
  })
  const content = checkpoint([
    { id: "root", component: "Column", children: ["plans", "songs"] },
    {
      id: "plans",
      component: "Comparison",
      "@catalogId": customID,
      columns: [row("Pro")],
      rows: [{ label: "Storage", values: ["1 GB"] }],
    },
    {
      id: "songs",
      component: "MediaList",
      "@catalogId": customID,
      items: [row("Summer")],
    },
  ])
  render(<A2uiView content={content} sessionId="room" submit={submit} />)
  await screen.findByText("1 GB")
  for (const [sourceComponentId, name] of [
    ["plans", "Pro"],
    ["songs", "Summer"],
  ]) {
    fireEvent.click(
      await screen.findByRole("button", { name: "Select " + name }),
    )
    await waitFor(() =>
      expect(submit).toHaveBeenCalledWith(
        "room",
        "current",
        expect.objectContaining({
          action: expect.objectContaining({
            sourceComponentId,
            name: "pick",
            context: { name },
          }),
        }),
      ),
    )
  }
})

it("uses the shared Gateway and MyGo catalog fixture without translating its components", async () => {
  const { default: fixture } =
    await import("../../../../../testdata/protocol-fixtures/catalog.json")
  const { CreateSurfaceMessageSchema } = await import("@a2ui/web_core/v1_0")
  const content = {
    revision: "fixture",
    a2ui_operations: [CreateSurfaceMessageSchema.parse(fixture)],
  }
  const submit = vi.fn(() => true)
  render(<A2uiView content={content} sessionId="room" submit={submit} />)
  const graphic = await screen.findByAltText("SVG")
  expect(decodeURIComponent(graphic.getAttribute("src")!)).toContain(
    '<circle cx="20" cy="20" r="16" fill="#00887a"',
  )
  const code = screen.getByLabelText("Code")
  const after = screen.getByLabelText("Diff")
  expect(code).toHaveValue("hello")
  expect(after).toHaveValue("world")
  fireEvent.change(code, { target: { value: "saved code" } })
  fireEvent.change(after, { target: { value: "saved diff" } })
  await waitFor(() => expect(code).toHaveValue("saved code"))
  expect(after).toHaveValue("saved diff")
  expect(screen.getByText("Seats")).toBeInTheDocument()
  expect(screen.getByText("2")).toBeInTheDocument()
  for (const [label, sourceComponentId, name, context] of [
    ["Choose", "plans", "choose", { plan: "standard" }],
    ["Select", "media", "select", { clip: "sample" }],
  ] as const) {
    fireEvent.click(screen.getByRole("button", { name: label }))
    await waitFor(() =>
      expect(submit).toHaveBeenCalledWith(
        "room",
        "fixture",
        expect.objectContaining({
          action: expect.objectContaining({
            surfaceId: "workbench",
            sourceComponentId,
            name,
            context,
          }),
        }),
      ),
    )
  }
})

it("preserves the HTML doctype and supplies the stricter CSP only to the proxy frame", async () => {
  const content = checkpoint([
    {
      id: "root",
      component: "Html",
      "@catalogId": customID,
      title: "Preview",
      source: "<!DOCTYPE html><html><body>safe</body></html>",
    },
  ])
  render(<A2uiView content={content} sessionId="room" submit={() => true} />)
  const frame = (await screen.findByTitle("Preview")) as HTMLIFrameElement
  const target = frame.contentWindow!
  const post = vi.spyOn(target, "postMessage")
  const data = {
    jsonrpc: "2.0",
    method: "ui/notifications/sandbox-proxy-ready",
    params: {},
  }
  window.dispatchEvent(
    new MessageEvent("message", {
      source: window,
      origin: location.origin,
      data,
    }),
  )
  expect(post).not.toHaveBeenCalled()
  window.dispatchEvent(
    new MessageEvent("message", {
      source: target,
      origin: location.origin,
      data,
    }),
  )
  const sent = post.mock.calls[0][0] as {
    params: { html: string; sandbox: string }
  }
  expect(sent.params.html).toMatch(
    /^<!DOCTYPE html><meta http-equiv="Content-Security-Policy"/,
  )
  expect(sent.params.html).toContain("default-src 'none'")
  expect(sent.params.sandbox).toBe("allow-scripts")
})

// test:ag-ui provides traces from a fresh Go Gateway. The renderer consumes
// the original activity and the independently fetched HTTP history record.
for (const trace of inject("gatewayRuns")) {
  if (trace.file !== "a2ui.json") continue
  it("renders the Gateway checkpoint and its restored revision identically", async () => {
    const run = JSON.parse(trace.data) as {
      input: { threadId: string }
      frames: Array<{ activityType?: string; content: SurfaceContent }>
      history: Array<{ metadata: { a2ui?: SurfaceContent } }>
    }
    const snapshots = run.frames.filter(
      (f) => f.activityType === "a2ui-surface",
    )
    const record = run.history.find((m) => m.metadata.a2ui)?.metadata.a2ui
    expect(snapshots).toHaveLength(2)
    expect(record).toEqual(snapshots[1].content)
    const submit = vi.fn(() => true)
    for (const [content, label] of [
      [snapshots[0].content, "Draft"],
      [snapshots[1].content, "Confirmed"],
      [record!, "Confirmed"],
    ] as const) {
      const view = render(
        <A2uiView
          content={content}
          sessionId={run.input.threadId}
          submit={submit}
        />,
      )
      await waitFor(() => expect(screen.getByText(label)).toBeVisible())
      view.unmount()
    }
    expect(submit).not.toHaveBeenCalled()
  })
}
