import { fireEvent, render, screen } from "@testing-library/react"
import { expect, it, vi } from "vitest"

import { CanvasFrame } from "./CanvasFrame"
import { canvasHTML } from "./runtime"
import type { Item } from "./types"

const item: Item = {
  kind: "canvas",
  id: "plot",
  instanceId: "one",
  revision: 1,
  fallback: "Plot",
  canvas: { kind: "svg", interactive: true, source: "<svg/>" },
}
it("injects only declared libraries once and installs an offline bridge", async () => {
  const load = vi.fn(async (name: string) => "/* " + name + " */")
  const html = await canvasHTML(
    {
      kind: "html",
      source: '<script src="/_pico/lib/chart.min.js"></script>',
      libs: ["chart", "chart", "katex"],
    },
    true,
    load,
  )
  expect(load.mock.calls.flat()).toEqual([
    "ui.css",
    "chart.min.js",
    "katex.min.css",
    "katex.min.js",
  ])
  expect(html.match(/chart.min.js/g)).toHaveLength(1)
  expect(html).toContain("connect-src 'none'")
  expect(html).toContain("window.picoclaw")
  expect(html).toContain("--surface-elevated")
  expect(html).toContain("requestExpand")
})
it("only accepts messages from its sandbox and clamps inline height", async () => {
  const onAction = vi.fn(),
    onExpand = vi.fn()
  render(<CanvasFrame item={item} onExpand={onExpand} onAction={onAction} />)
  const frame = await screen.findByTitle<HTMLIFrameElement>("Canvas")
  expect(frame.getAttribute("sandbox")).toBe("allow-scripts")
  function post(type: string, source: Window | null = frame.contentWindow) {
    fireEvent(
      window,
      new MessageEvent("message", {
        source,
        origin: "null",
        data: { pico: true, type, height: 9999, name: "select" },
      }),
    )
  }
  post("action", window)
  expect(onAction).not.toHaveBeenCalled()
  post("action")
  expect(onAction).toHaveBeenCalledWith(
    expect.objectContaining({ instanceId: "one", name: "select" }),
  )
  post("expand")
  expect(onExpand).toHaveBeenCalledOnce()
  post("resize")
  expect(frame.style.height).toBe("640px")
})
it("keeps streaming previews inert", () => {
  render(<CanvasFrame item={item} preview />)
  expect(screen.getByTitle("Preview")).toHaveAttribute("sandbox", "")
})
it("loads offline libraries from the backend asset endpoint and caches them", async () => {
  const fetchSpy = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (input) => {
      const path = String(input)
      return new Response(`/* fetched ${path} */`, { status: 200 })
    })
  try {
    const html = await canvasHTML(
      { kind: "html", source: "", libs: ["chart", "katex", "d3", "lucide"] },
      false,
    )
    for (const name of [
      "ui.css",
      "chart.min.js",
      "katex.min.css",
      "katex.min.js",
      "d3-mini.min.js",
      "lucide-mini.js",
    ]) {
      expect(html.includes(name), name).toBe(true)
    }
  } finally {
    fetchSpy.mockRestore()
  }
})

it("sanitizes raw SVG canvas scripts instead of executing them inline", async () => {
  const html = await canvasHTML(
    { kind: "svg", source: '<svg onload="alert(1)"><script>evil()</script></svg>' },
    true,
    vi.fn(async () => ""),
  )
  expect(html).toContain("__pico_svg_src")
  expect(html).toContain("&lt;script&gt;evil()&lt;/script&gt;")
  expect(html).not.toContain("<script>evil()</script>")
})

it("browses prior source without changing the committed revision", async () => {
  const { StageDrawer } = await import("./StageDrawer")
  const current = {
    ...item,
    revision: 2,
    history: [
      {
        revision: 1,
        canvas: { kind: "svg" as const, source: "<svg>older</svg>" },
      },
    ],
  }
  render(<StageDrawer item={current} onClose={vi.fn()} />)
  fireEvent.click(screen.getByText("Source"))
  fireEvent.click(screen.getByText("Undo"))
  expect(screen.getByText("<svg>older</svg>")).toBeVisible()
  fireEvent.click(screen.getByText("Redo"))
  expect(screen.getByText("<svg/>")).toBeVisible()
  expect(current.revision).toBe(2)
  expect(document.querySelector("iframe")).toBeNull()
})

it("isolates app handshake, callbacks and tool replies by source and revision", () => {
  const onAction = vi.fn()
  const appItem: Item = {
    ...item,
    canvas: {
      kind: "html",
      origin: "mcpapp",
      interactive: true,
      source: "<main/>",
      mcpApp: {
        toolInput: { x: 1 },
        toolResult: { content: [] },
        allowConnect: ["*", "https://good.test", "unsafe-eval"],
      },
    },
  }
  render(<CanvasFrame item={appItem} onAction={onAction} />)
  const frame = screen.getByTitle<HTMLIFrameElement>("MCP App")
  expect(frame.getAttribute("sandbox")).toBe("allow-scripts")
  expect(frame.srcdoc).toContain("connect-src https://good.test;")
  expect(frame.srcdoc).not.toContain("unsafe-eval")
  const post = vi
    .spyOn(frame.contentWindow!, "postMessage")
    .mockImplementation(() => {})
  const send = (method: string, source = frame.contentWindow) =>
    fireEvent(
      window,
      new MessageEvent("message", {
        origin: "null",
        source,
        data: { jsonrpc: "2.0", id: 1, method, params: { name: "read" } },
      }),
    )
  send("ui/initialize", window)
  expect(post).not.toHaveBeenCalled()
  send("ui/initialize")
  expect(post).toHaveBeenCalledTimes(3)
  expect(post).toHaveBeenCalledWith(
    expect.objectContaining({
      method: "ui/notifications/tool-input",
      params: { arguments: { x: 1 } },
    }),
    "*",
  )
  send("tools/call")
  expect(onAction).toHaveBeenCalledWith(
    expect.objectContaining({
      name: "tools/call",
      revision: 1,
      instanceId: "one",
    }),
  )
  for (const revision of [2, 1])
    fireEvent(
      window,
      new CustomEvent("pico-mcp-response", {
        detail: {
          instanceId: "one",
          revision,
          response: {
            jsonrpc: "2.0",
            id: onAction.mock.calls[0][0].payload.id,
            result: {},
          },
        },
      }),
    )
  expect(post).toHaveBeenCalledTimes(4)
  expect(post.mock.calls.at(-1)?.[0]).toMatchObject({ id: 1, result: {} })
})

it("retries an offline asset after a transient fetch failure", async () => {
  const fetchSpy = vi
    .spyOn(globalThis, "fetch")
    .mockRejectedValueOnce(Error("temporary"))
    .mockResolvedValueOnce(new Response("/* mermaid */", { status: 200 }))
  try {
    const doc = { kind: "svg" as const, source: "", libs: ["mermaid"] }
    await expect(canvasHTML(doc, true)).rejects.toThrow("temporary")
    expect(await canvasHTML(doc, true)).toContain("mermaid")
    expect(fetchSpy).toHaveBeenCalledTimes(2)
  } finally {
    fetchSpy.mockRestore()
  }
})
it("keeps one staged app and settles calls individually or on disconnect", async () => {
  const { GenUIView } = await import("./StageDrawer")
  const app: Item = {
    ...item,
    canvas: {
      kind: "html",
      interactive: true,
      origin: "mcpapp",
      maxHeight: 200,
      source: "<main/>",
    },
  }
  const action = vi.fn().mockReturnValueOnce("req1").mockReturnValueOnce("req2")
  const view = render(<GenUIView item={app} sessionId="s" onAction={action} />)
  const frame = screen.getByTitle<HTMLIFrameElement>("MCP App")
  const post = vi
    .spyOn(frame.contentWindow!, "postMessage")
    .mockImplementation(() => {})
  const send = (method: string, id?: number, height?: number) =>
    fireEvent(
      window,
      new MessageEvent("message", {
        source: frame.contentWindow,
        origin: "null",
        data: { jsonrpc: "2.0", method, id, params: { height } },
      }),
    )
  send("ui/initialize", 0)
  expect(post.mock.calls[0][0]).toMatchObject({
    result: { hostInfo: { name: "PicoBot" }, protocolVersion: "2026-01-26" },
  })
  send("ui/notifications/size-changed", undefined, 1)
  expect(frame.style.height).toBe("120px")
  expect(post).toHaveBeenCalledTimes(3)
  send("ui/size-changed", 3, 900)
  expect(frame.style.height).toBe("200px")
  const observe = vi.spyOn(MutationObserver.prototype, "observe")
  view.rerender(
    <GenUIView item={app} sessionId="s" onAction={(e) => action(e)} />,
  )
  expect(observe).not.toHaveBeenCalled()
  observe.mockRestore()
  send("tools/call", 1)
  send("tools/call", 2)
  post.mockClear()
  const fail = (sessionId: string, requestId?: string) =>
    fireEvent(
      window,
      new CustomEvent("pico-mcp-failure", { detail: { sessionId, requestId } }),
    )
  fail("other")
  expect(post).not.toHaveBeenCalled()
  fail("s", "req1")
  expect(post).toHaveBeenCalledOnce()
  fail("s")
  fail("s")
  expect(post.mock.calls.map((c) => c[0])).toEqual(
    [1, 2].map((id) =>
      expect.objectContaining({ id, error: expect.any(Object) }),
    ),
  )
  fireEvent.click(screen.getByText(/Expand/))
  expect(document.querySelectorAll("iframe")).toHaveLength(1)
  expect(frame.isConnected).toBe(false)
  expect(screen.getByText("Viewing in Stage")).toBeInTheDocument()
  const staged = screen.getByTitle<HTMLIFrameElement>("MCP App")
  const reply = vi
    .spyOn(staged.contentWindow!, "postMessage")
    .mockImplementation(() => {})
  for (const method of ["ui/initialize", "tools/call"])
    fireEvent(
      window,
      new MessageEvent("message", {
        source: staged.contentWindow,
        origin: "null",
        data: { jsonrpc: "2.0", id: 1, method, params: {} },
      }),
    )
  reply.mockClear()
  for (const call of [0, 2]) {
    fireEvent(
      window,
      new CustomEvent("pico-mcp-response", {
        detail: {
          sessionId: "s",
          instanceId: app.instanceId,
          revision: 1,
          response: { id: action.mock.calls[call][0].payload.id, result: call },
        },
      }),
    )
  }
  expect(reply.mock.calls).toEqual([[{ id: 1, result: 2 }, "*"]])
})
