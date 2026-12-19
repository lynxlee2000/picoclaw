import { expect, it } from "vitest"

import { evaluate, getPointer, resolve, setPointer } from "./expr"

const scope = {
  data: { qty: 2, items: [{ n: 2, ok: true }, { n: 4 }] },
  item: { name: "Lee" },
  index: 2,
}
it.each([
  ["(/qty * 3 + 2) / 4", 2],
  ["false && 1 / 0", false],
  ["true || 1/0", true],
  ["!false && /qty >= 2 ? 7 : 1/0", 7],
  ["round(1.234,2)", 1.23],
  ["floor(1.8)+ceil(1.1)+abs(-3)", 6],
  ["clamp(pow(2,3),min(2,1),max(3,4))", 4],
  ["5%2", 1],
  ["count(/items)", 2],
  ["avg(/items,'n')", 3],
  ["sum(/items,'n')", 6],
  ["filterCount(/items,'ok',true)", 1],
  ["formatPercent(0.25,1)", "25.0%"],
  ["formatCurrency(2,'USD')", "USD 2.00"],
  ["formatDate('2026-01-02','yyyy/MM/dd')", "2026/01/02"],
  ["required(' ')", false],
  ["email('me@example.org')", true],
  ["length('你好',2,2)", true],
  ["numeric('5',1,6)", true],
  ["regex('abc','^a')", true],
] as const)("evaluates %s", (expr, want) =>
  expect(evaluate(expr, scope)).toBe(want),
)
it.each([
  "1/0",
  "0%0",
  "pow(-1,0.5)",
  "1e999",
  "exec('x')",
  "1;2",
  "regex('x','[')",
  "false ||",
  "formatNumber(1,9000000)",
  "!".repeat(33) + "true",
  "1+".repeat(4096) + "1",
])("rejects unsafe expression %#", (expr) =>
  expect(() => evaluate(expr, scope)).toThrow(),
)
it("resolves scoped bindings and defaults", () => {
  expect(
    resolve("{{ @index }} {{ @item/name }} ×{{formatNumber(/qty,0)}}", scope),
  ).toBe("2 Lee ×2")
  expect(resolve({ "@": "/missing", default: 0 }, scope)).toBe(0)
  expect(resolve({ $: "/qty+1" }, scope)).toBe(3)
})
it("edits immutable pointer paths without traversing prototypes", () => {
  const next = setPointer(scope.data, "/items/0/~0~1", 5)
  expect(getPointer(next, "/items/0/~0~1")).toBe(5)
  expect(getPointer(scope.data, "/items/0/~0~1")).toBeNull()
  expect(getPointer({}, "/__proto__")).toBeNull()
  expect(() => setPointer(next, "/items/03", 1)).toThrow()
  expect(() => setPointer(next, "/~2", 1)).toThrow()
})

it("handles braces in regex templates and rejects unterminated bindings", () => {
  expect(
    resolve("{{ regex(/code, '^[A-Z]{2}$') }}", { data: { code: "US" } }),
  ).toBe("true")
  expect(() => resolve("ok {{ /qty }} {{ missing", scope)).toThrow()
})
it("matches Go pointer, nil and decimal semantics", () => {
  expect(evaluate("@item == null", { data: {} })).toBe(true)
  expect(evaluate("/first-name", { data: { "first-name": "Lee" } })).toBe("Lee")
  for (const expr of [
    "true || /bad~2",
    "false && @item/~",
    "true ? 1 : @index/a",
    "formatDate('2026-02-31','DD')",
    "abs('0x10')",
    "abs('0o10')",
    "abs('0b11')",
  ])
    expect(() => evaluate(expr, scope)).toThrow()
  expect(evaluate("formatDate('2024-02-29','DD')", scope)).toBe("29")
})
