import { fireEvent, render, screen } from "@testing-library/react"
import { expect, it, vi } from "vitest"

import { NativeCard } from "./NativeCard"
import type { Item } from "./types"

const item: Item = {
  id: "card",
  kind: "card",
  instanceId: "instance",
  revision: 3,
  fallback: "Fallback",
  card: {
    data: {
      qty: 1,
      items: [
        { name: "show", ok: true },
        { name: "hide", ok: false },
      ],
    },
    root: {
      type: "Stack",
      children: [
        {
          type: "Text",
          each: "/items",
          filter: { "@": "@item/ok" },
          props: { text: "{{@item/name}}" },
        },
        {
          type: "Text",
          visible: { "@": "/more" },
          props: { text: "Count {{/qty}}" },
        },
        {
          type: "Button",
          props: { text: "Add" },
          action: {
            type: "batch",
            actions: [
              { type: "inc", path: "/qty" },
              { type: "toggle", path: "/more" },
            ],
          },
        },
        {
          type: "TextField",
          props: { label: "Address", path: "/mail" },
          checks: [{ test: "email", message: "Invalid email" }],
        },
        {
          type: "Button",
          props: { text: "Send" },
          action: {
            type: "submit",
            validate: true,
            event: "confirm",
            payload: { count: { "@": "/qty" } },
          },
        },
        { type: "Button", props: { text: "Reset" }, action: { type: "reset" } },
      ],
    },
  },
}
it("reacts locally, filters, validates then submits bound payloads", () => {
  const fn = vi.fn()
  render(<NativeCard item={item} onAction={fn} />)
  expect(screen.getByText("show")).toBeVisible()
  expect(screen.queryByText("hide")).toBeNull()
  fireEvent.click(screen.getByText("Add"))
  expect(screen.getByText("Count 2")).toBeVisible()
  fireEvent.click(screen.getByText("Send"))
  expect(screen.getByRole("alert")).toHaveTextContent("Invalid email")
  expect(fn).not.toHaveBeenCalled()
  fireEvent.change(screen.getByLabelText("Address"), {
    target: { value: "me@example.org" },
  })
  fireEvent.click(screen.getByText("Send"))
  expect(fn).toHaveBeenCalledWith(
    expect.objectContaining({
      name: "confirm",
      revision: 3,
      payload: { count: 2 },
    }),
  )
  fireEvent.click(screen.getByText("Reset"))
  expect(screen.queryByText("Count 2")).toBeNull()
})
it("renders v2 data components", () => {
  render(
    <NativeCard
      item={{
        ...item,
        card: {
          root: {
            type: "Hero",
            props: { title: "Trip" },
            children: [
              {
                type: "KeyValue",
                props: { items: [{ label: "Total", value: 20 }] },
              },
              { type: "Gauge", props: { value: 42, unit: "%" } },
              {
                type: "Comparison",
                props: {
                  columns: ["A"],
                  rows: [{ label: "Price", values: [5] }],
                },
              },
              { type: "MediaList", props: { items: [{ title: "Hotel" }] } },
            ],
          },
        },
      }}
    />,
  )
  for (const text of ["Trip", "Total", "42%", "Price", "Hotel"])
    expect(screen.getByText(text)).toBeVisible()
})

it("filters SVG paints and validates action and markdown destinations", () => {
  const open = vi.spyOn(window, "open").mockImplementation(() => null)
  const links = [
    "https://user:pass@site.test",
    "https:///path",
    "https://site.test/\nfoo",
    "javascript:alert(1)",
    "tel:123",
    "https://site.test",
  ]
  const paints = [
    "URL(https://bad)",
    "data:x",
    "javascript:x",
    "u\\72l(x)",
    "#abc",
  ]
  const { container } = render(
    <NativeCard
      item={{
        ...item,
        card: {
          root: {
            type: "Stack",
            children: [
              {
                type: "Graphic",
                props: {
                  elements: paints.map((fill) => ({
                    tag: "circle",
                    fill,
                    stroke: fill,
                  })),
                },
              },
              {
                type: "Text",
                props: {
                  markdown: true,
                  text: "[safe](https://site.test) [bad](https://user@site.test) [local](/settings)",
                },
              },
              ...links.map((url, i) => ({
                type: "Button",
                props: { text: "link" + i },
                action: { type: "openUrl" as const, url },
              })),
            ],
          },
        },
      }}
    />,
  )
  for (const attr of ["fill", "stroke"])
    expect(
      [...container.querySelectorAll("circle")].map((el) =>
        el.getAttribute(attr),
      ),
    ).toEqual([null, null, null, null, "#abc"])
  links.forEach((_, i) => fireEvent.click(screen.getByText("link" + i)))
  expect(open).toHaveBeenCalledExactlyOnceWith(
    "https://site.test",
    "_blank",
    "noopener,noreferrer",
  )
  const link = screen.getByRole("link")
  expect(link).toHaveTextContent("safe")
  expect(link).toHaveAttribute("target", "_blank")
  expect(link).toHaveAttribute("rel", "noopener noreferrer")
})

it("recovers calculator fields without submitting on focus or rebuilding the chart", async () => {
  const runtime = await import("./runtime")
  const build = vi.spyOn(runtime, "canvasHTML").mockResolvedValue("<main/>")
  const submit = vi.fn()
  const action = { type: "submit" as const, event: "stale" }
  render(
    <NativeCard
      onAction={submit}
      item={{
        ...item,
        card: {
          data: { n: 2 },
          root: {
            type: "Stack",
            action,
            children: [
              {
                type: "TextField",
                action,
                props: { label: "Divisor", kind: "number", path: "/n" },
              },
              {
                type: "Metric",
                props: { label: "Result", value: { $: "10 / /n" } },
              },
              { type: "Chart", props: { kind: "bar", data: [1, 2] } },
            ],
          },
        },
      }}
    />,
  )
  await screen.findByTitle("Canvas")
  const input = screen.getByLabelText("Divisor")
  fireEvent.click(input)
  expect(submit).not.toHaveBeenCalled()
  fireEvent.change(input, { target: { value: "0" } })
  expect(screen.getByText("Result")).toBeVisible()
  expect(screen.queryByText("Fallback")).toBeNull()
  fireEvent.change(input, { target: { value: "1" } })
  expect(screen.getByText("10")).toBeVisible()
  expect(build).toHaveBeenCalledOnce()
})

it("places overlay slots above normal flow and submits row and column actions", () => {
  const onAction = vi.fn()
  const choice = (event: string) => ({
    actionLabel: event,
    action: { type: "submit", event },
  })
  const { container } = render(
    <NativeCard
      onAction={onAction}
      item={{
        ...item,
        card: {
          root: {
            type: "Overlay",
            props: { background: "https://example.org/bg" },
            children: [
              {
                type: "MediaList",
                props: {
                  items: [{ title: "Hotel", badge: "Best", ...choice("book") }],
                },
              },
              {
                type: "Comparison",
                props: { columns: [{ title: "Plan", ...choice("buy") }] },
              },
              { type: "Text", props: { slot: "topRight", text: "Right" } },
              { type: "Text", props: { slot: "topLeft", text: "Left" } },
            ],
          },
        },
      }}
    />,
  )
  expect(container.querySelector("img")).toHaveClass("absolute")
  expect(container.querySelector("img")?.parentElement).toHaveClass("flex-col")
  expect(container.textContent).toMatch(/LeftRight.*Hotel.*Plan/)
  expect(screen.getByText("Best")).toBeVisible()
  for (const name of ["book", "buy"])
    fireEvent.click(screen.getByRole("button", { name }))
  expect(onAction.mock.calls.map(([event]) => event.name)).toEqual([
    "book",
    "buy",
  ])
})

it("contains child render errors and recovers on a new revision", async () => {
  const { GenUIView } = await import("./StageDrawer")
  vi.spyOn(console, "error").mockImplementation(() => {})
  const broken: Item = {
    ...item,
    card: {
      root: { type: "Table", props: { columns: [{ label: { toString: 0 } }] } },
    },
  }
  const view = render(<GenUIView item={broken} />)
  expect(screen.getByText("Fallback")).toBeVisible()
  view.rerender(<GenUIView item={{ ...item, revision: 4 }} />)
  expect(screen.getByText("show")).toBeVisible()
})
