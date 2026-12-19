import { RE2JS } from "re2js"

import type { Data } from "./types"

export type Scope = { data: Data; item?: unknown; index?: number }
function invalid(): never {
  throw Error("Invalid GenUI expression")
}
function tokens(path: string) {
  if (!path) return []
  if (path.length > 4096 || !path.startsWith("/") || /~(?![01])/.test(path))
    invalid()
  const parts = path.slice(1).split("/")
  if (parts.length > 64) invalid()
  return parts.map((x) => x.replaceAll("~1", "/").replaceAll("~0", "~"))
}
function field(x: unknown, k: string): unknown {
  if (
    !x ||
    typeof x !== "object" ||
    !Object.hasOwn(x, k) ||
    (Array.isArray(x) && !/^(0|[1-9]\d*)$/.test(k))
  )
    return null
  return (x as Data)[k]
}
export function getPointer(root: unknown, path: string): unknown {
  return tokens(path).reduce(field, root)
}
export function setPointer(root: Data, path: string, value: unknown): Data {
  const keys = tokens(path)
  function put(x: unknown, i: number): unknown {
    if (i === keys.length) return value
    const k = keys[i],
      next = put(field(x, k), i + 1)
    if (Array.isArray(x)) {
      if (!/^(0|[1-9]\d*)$/.test(k) || +k >= x.length) invalid()
      const a = x.slice()
      a[+k] = next
      return a
    }
    if (x != null && typeof x !== "object") invalid()
    return { ...(x as Data), [k]: next }
  }
  const result = put(root, 0)
  if (!result || typeof result !== "object" || Array.isArray(result)) invalid()
  if (new TextEncoder().encode(JSON.stringify(result)).length > 256 * 1024)
    invalid()
  return result as Data
}
function read(s: Scope, p: string, run = true) {
  if (p === "@index") return s.index ?? 0
  const item = p === "@item" || p.startsWith("@item/")
  const path = item ? p.slice(5) : p
  if (run) return getPointer(item ? s.item : s.data, path)
  tokens(path)
}
function num(x: unknown) {
  if (
    (typeof x !== "number" &&
      (typeof x !== "string" ||
        !/^[-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/.test(x.trim()))) ||
    !Number.isFinite(Number(x))
  )
    invalid()
  return Number(x)
}
function bool(x: unknown) {
  if (typeof x !== "boolean") invalid()
  return x
}
function equal(a: unknown, b: unknown): boolean {
  if (a === b || (a == null && b == null)) return true
  if (
    !a ||
    !b ||
    typeof a !== "object" ||
    typeof b !== "object" ||
    Array.isArray(a) !== Array.isArray(b)
  )
    return false
  return (
    Object.keys(a).length === Object.keys(b).length &&
    Object.keys(a).every(
      (k) => Object.hasOwn(b, k) && equal(field(a, k), field(b, k)),
    )
  )
}
// Validate even skipped branches. Keep bounds aligned with pkg/genui/expr.
const arity: Record<string, [number, number]> = {
  round: [1, 2],
  floor: [1, 1],
  ceil: [1, 1],
  abs: [1, 1],
  min: [1, 4096],
  max: [1, 4096],
  pow: [2, 2],
  clamp: [3, 3],
  count: [1, 1],
  sum: [1, 2],
  avg: [1, 2],
  filterCount: [3, 3],
  formatNumber: [1, 2],
  formatPercent: [1, 2],
  formatCurrency: [2, 2],
  formatDate: [2, 2],
  required: [1, 1],
  email: [1, 1],
  numeric: [1, 3],
  length: [1, 3],
  regex: [2, 2],
}
function call(
  name: string,
  args: unknown[],
  step: (cost: number) => void,
): unknown {
  const [x, y, z] = args
  switch (name) {
    case "required":
      return (
        x != null && (Array.isArray(x) ? x.length > 0 : String(x).trim() !== "")
      )
    case "email":
      return typeof x === "string" && /^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(x)
    case "regex":
      return (
        typeof y === "string" &&
        y.length <= 512 &&
        typeof x === "string" &&
        RE2JS.compile(y).matcher(x).find()
      )
    case "length":
    case "numeric": {
      let n: number
      if (name === "length") {
        if (!Array.isArray(x) && typeof x !== "string") return false
        n = [...x].length
      } else {
        try {
          n = num(x)
        } catch {
          return false
        }
      }
      return (
        (y === undefined || n >= num(y)) && (z === undefined || n <= num(z))
      )
    }
    case "formatDate": {
      if (typeof x !== "string" || typeof y !== "string") invalid()
      const m = x.match(
        /^(\d{4})-(\d\d)-(\d\d)(?:T(\d\d):(\d\d):(\d\d)(?:\.\d+)?(?:Z|[+-]\d\d:\d\d))?$/,
      )
      if (
        !m ||
        isNaN(Date.parse(x)) ||
        new Date(x.slice(0, 10)).getUTCDate() !== Number(m[3])
      )
        invalid()
      const values: Record<string, string> = {
        YYYY: m[1],
        yyyy: m[1],
        MM: m[2],
        DD: m[3],
        dd: m[3],
        HH: m[4] ?? "00",
        mm: m[5] ?? "00",
        ss: m[6] ?? "00",
      }
      return y.replace(/YYYY|yyyy|MM|DD|dd|HH|mm|ss/g, (k) => values[k])
    }
    case "count":
    case "sum":
    case "avg":
    case "filterCount": {
      if (!Array.isArray(x)) invalid()
      if (name === "count") return x.length
      step(x.length)
      let sum = 0
      for (const row of x) {
        const v = y === undefined ? row : field(row, String(y))
        sum += name === "filterCount" ? Number(equal(v, z)) : num(v)
      }
      return num(name === "avg" && x.length ? sum / x.length : sum)
    }
  }
  const n = num(x)
  switch (name) {
    case "abs":
      return Math.abs(n)
    case "ceil":
      return Math.ceil(n)
    case "floor":
      return Math.floor(n)
    case "min":
      return Math.min(...args.map(num))
    case "max":
      return Math.max(...args.map(num))
    case "pow":
      return num(n ** num(y))
    case "clamp":
      return Math.min(Math.max(n, num(y)), num(z))
    case "formatCurrency":
      return String(y) + " " + n.toFixed(2)
  }
  const d = y === undefined ? 0 : Math.trunc(num(y))
  if (d < 0 || d > 12) invalid()
  switch (name) {
    case "round":
      return (Math.sign(n) * Math.round(Math.abs(n) * 10 ** d)) / 10 ** d
    case "formatNumber":
      return n.toFixed(d)
    case "formatPercent":
      return num(n * 100).toFixed(d) + "%"
    default:
      return invalid()
  }
}
const precedence: Record<string, number> = {
  "||": 2,
  "&&": 3,
  "==": 4,
  "!=": 4,
  "<": 5,
  ">": 5,
  "<=": 5,
  ">=": 5,
  "+": 6,
  "-": 6,
  "*": 7,
  "/": 7,
  "%": 7,
}
function binary(op: string, a: unknown, b: unknown) {
  if (op === "==" || op === "!=") return equal(a, b) === (op === "==")
  if (op === "&&" || op === "||") return bool(b)
  const x = num(a),
    y = num(b)
  switch (op) {
    case "+":
      return num(x + y)
    case "-":
      return num(x - y)
    case "*":
      return num(x * y)
    case "/":
      return num(x / y)
    case "%":
      return num(x % y)
    case ">":
      return x > y
    case "<":
      return x < y
    case ">=":
      return x >= y
    case "<=":
      return x <= y
  }
}
function unescapeSingleQuoted(token: string): string {
  const inner = token.slice(1, -1)
  return inner.replace(/\\(.)/g, (_, ch: string) => {
    switch (ch) {
      case "n":
        return "\n"
      case "r":
        return "\r"
      case "t":
        return "\t"
      case "'":
        return "'"
      case '"':
        return '"'
      case "\\":
        return "\\"
      default:
        return ch
    }
  })
}
const textEncoder = new TextEncoder()
export function evaluate(
  source: string,
  scope: Scope,
  sharedBudget?: { remaining: number },
): unknown {
  let rest = source.trim()
  const state = sharedBudget ?? { remaining: 4096 }
  if (textEncoder.encode(rest).length > 8192) invalid()
  function step(n: number) {
    if ((state.remaining -= n) < 0) invalid()
  }
  function take(t: string) {
    if (!rest.startsWith(t)) return false
    rest = rest.slice(t.length).trimStart()
    return true
  }
  function parse(level = 1, depth = 0, run = true): unknown {
    step(1)
    if (depth > 32) invalid()
    let v: unknown
    if (take("(")) {
      v = parse(1, depth + 1, run)
      if (!take(")")) invalid()
    } else if (take("!")) {
      const a = parse(8, depth + 1, run)
      if (run) v = !bool(a)
    } else if (take("-")) {
      const a = parse(8, depth + 1, run)
      if (run) v = -num(a)
    } else {
      const t = rest.match(
        /^(?:\d+(?:\.\d+)?(?:[eE][+-]?\d+)?|[a-zA-Z_]\w*|(?:@item|@index|\/)[^\s(),?:+*%<>=!&|]*|"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*')/,
      )?.[0]
      if (!t) invalid()
      take(t)
      if (t.startsWith("/") || t.startsWith("@")) {
        v = read(scope, t, run)
      } else if (t.startsWith("'")) v = unescapeSingleQuoted(t)
      else if (/^["0-9]/.test(t) || ["true", "false", "null"].includes(t))
        v = JSON.parse(t)
      else {
        if (!take("(")) invalid()
        const args = []
        do {
          args.push(parse(1, depth + 1, run))
        } while (take(","))
        if (!take(")")) invalid()
        if (
          !Object.hasOwn(arity, t) ||
          args.length < arity[t][0] ||
          args.length > arity[t][1]
        )
          invalid()
        if (run) v = call(t, args, step)
      }
    }
    if (typeof v === "number" && !Number.isFinite(v)) invalid()
    for (;;) {
      const op = rest.match(/^(?:&&|\|\||==|!=|<=|>=|[<>+*/%-])/)?.[0]
      if (!op || precedence[op] < level) break
      take(op)
      const active =
        run && !((op === "&&" && !bool(v)) || (op === "||" && bool(v)))
      const right = parse(precedence[op] + 1, depth + 1, active)
      if (active) v = binary(op, v, right)
    }
    if (level === 1 && take("?")) {
      const yes = run && bool(v),
        a = parse(1, depth + 1, yes)
      if (!take(":")) invalid()
      const b = parse(1, depth + 1, run && !yes)
      v = yes ? a : b
    }
    return v
  }
  const result = parse()
  if (rest) invalid()
  return result
}
export function resolve(x: unknown, s: Scope, depth = 0): unknown {
  if (depth > 64) invalid()
  if (typeof x === "string") {
    const budget = { remaining: 4096 }
    const out = x.replace(/\{\{([\s\S]*?)(\}\}|$)/g, (_, expr, end) => {
      if (!end) invalid()
      return String(evaluate(expr, s, budget) ?? "")
    })
    if (textEncoder.encode(out).length > 65536) invalid()
    return out
  }
  if (Array.isArray(x)) return x.map((v) => resolve(v, s, depth + 1))
  if (x && typeof x === "object") {
    const o = x as Data
    if (typeof o["@"] === "string") {
      if (Object.keys(o).some((k) => k !== "@" && k !== "default")) invalid()
      return read(s, o["@"]) ?? o.default
    }
    if (typeof o.$ === "string") {
      if (Object.keys(o).length !== 1) invalid()
      return evaluate(o.$, s)
    }
    return Object.fromEntries(
      Object.entries(o).map(([k, v]) => [k, resolve(v, s, depth + 1)]),
    )
  }
  return x
}
