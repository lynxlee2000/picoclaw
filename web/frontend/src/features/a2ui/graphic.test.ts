import { expect, it } from "vitest"

import { graphicSource } from "./graphic"

const viewBox = "0 0 80 40"
it.each([
  { tag: "script", text: "bad()" },
  { tag: "rect", onclick: "bad()" },
  { tag: "circle", fill: "URL(https://example.org)" },
  { tag: "g", style: "fill:red" },
  { tag: "g", text: "unsafe" },
  { tag: "line", children: [] },
  { tag: "text", x: '>"' },
  { tag: "path", d: "x".repeat(65537) },
  { tag: "tspan", text: "nested" },
])("rejects unsafe or unsupported geometry %#", (shape) => {
  expect(() => graphicSource({ viewBox, elements: [shape] })).toThrow()
})
it.each([
  "0 0 0 2",
  "0 0 1 Infinity",
  "1e7 0 1 1",
  "0 0 1001 1",
  "0 0 1 1001",
  "0,0,10,10",
])("rejects viewport %s", (box) =>
  expect(() => graphicSource({ viewBox: box })).toThrow(),
)
it("enforces the same node and nesting budgets as the native renderer", () => {
  const circle = { tag: "circle", r: 5 }
  const many = (n: number) =>
    graphicSource({ viewBox, elements: Array(n).fill(circle) })
  expect(many(512)).toContain("<circle")
  expect(() => many(513)).toThrow()
  const group = (n: number): unknown =>
    n ? { tag: "g", children: [group(n - 1)] } : circle
  expect(graphicSource({ viewBox, elements: [group(16)] })).toContain("<circle")
  expect(() => graphicSource({ viewBox, elements: [group(17)] })).toThrow()
})
