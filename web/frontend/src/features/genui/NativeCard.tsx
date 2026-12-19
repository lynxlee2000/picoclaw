import { type ReactNode, createElement, useMemo, useState } from "react"
import Markdown from "react-markdown"

import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog"

import { CanvasFrame } from "./CanvasFrame"
import { type Scope, getPointer, resolve, setPointer } from "./expr"
import {
  type Action,
  type Data,
  type Node,
  type ViewProps,
  eventFor,
} from "./types"

const str = (x: unknown) => String(x ?? "")
const obj = (x: unknown): Data =>
  x && typeof x === "object" ? (x as Data) : {}
const list = (x: unknown): unknown[] => (Array.isArray(x) ? x : [])
const label = (x: unknown) =>
  str(obj(x).label ?? obj(x).title ?? obj(x).name ?? obj(x).value ?? x)
const url = (x: unknown) => {
  const s = str(x)
  if (/^data:image\/(png|jpeg|webp|gif);base64,/i.test(s)) return s
  return safeLink(s) ? s : undefined
}
function safeLink(raw: string) {
  if (/[\\\p{Cc}]/u.test(raw)) return false
  const authority = /^https?:\/\/([^/?#]+)/i.exec(raw.trim())?.[1]
  if (!authority || authority.includes("@")) return false
  try {
    return !!new URL(raw).hostname
  } catch {
    return false
  }
}

function display(value: unknown, scope: Scope) {
  try {
    return resolve(value, scope)
  } catch {
    return undefined
  }
}

function graphic(nodes: unknown): ReactNode {
  return list(nodes).map((raw, i) => {
    const { tag, children, text, ...attrs } = obj(raw)
    if (
      !/^(path|circle|rect|line|polygon|polyline|g|linearGradient|text)$/.test(
        str(tag),
      )
    )
      return null
    const props = Object.fromEntries(
      Object.entries(attrs)
        .filter(
          ([k, v]) =>
            /^(id|x|y|x1|y1|x2|y2|cx|cy|r|rx|ry|width|height|d|points|fill|stroke|stroke-width|opacity|font-size|text-anchor)$/.test(
              k,
            ) &&
            ((k !== "fill" && k !== "stroke") ||
              /^(?:#[0-9a-f]{3,8}|[a-z]+|(?:rgba?|hsla?)\([\d.,% +/-]+\))$/i.test(
                str(v),
              )),
        )
        .map(([k, v]) => [
          k.replace(/-(.)/g, (_, c) => c.toUpperCase()),
          str(v),
        ]),
    )
    return createElement(
      str(tag),
      { ...props, key: i },
      text ? str(text) : graphic(children),
    )
  })
}
function problem(n: Node, p: Data, s: Scope) {
  if (p.disabled) return ""
  for (const check of n.checks ?? []) {
    const m = obj(check)
    let test = m.condition ?? m.expr ?? m.test ?? m.check ?? m.valid ?? check
    if (typeof test === "string")
      test = {
        $: ["email", "required"].includes(test)
          ? test + "(" + p.path + ")"
          : test,
      }
    if (display(test, s) !== true)
      return str(display(m.message, s)) || "Invalid value"
  }
  return ""
}
function isCardValid(root: Node, data: Data): boolean {
  let budget = 1024
  function walk(n: Node, s: Scope): boolean {
    if (--budget < 0) return true
    if (n.each) {
      const items = list(display({ "@": n.each }, s)).slice(0, budget)
      for (let index = 0; index < items.length; index++) {
        if (
          !walk({ ...n, each: undefined }, { data, item: items[index], index })
        )
          return false
      }
      return true
    }
    if (
      (n.visible != null && !display(n.visible, s)) ||
      (n.filter != null && !display(n.filter, s))
    )
      return true
    const p = Object.fromEntries(
      Object.entries(n.props ?? {}).map(([k, v]) => [k, display(v, s)]),
    )
    if (problem(n, p, s)) return false
    for (const ch of n.children ?? []) {
      if (!walk(ch, s)) return false
    }
    return true
  }
  return walk(root, { data })
}
function Chart({ p }: { p: Data }) {
  const series = list(p.series).length ? list(p.series) : [{ data: p.data }]
  const datasets = series.map((raw) => {
    const m = obj(raw)
    return {
      label: str(m.label ?? m.name),
      data: list(m.data ?? m.values ?? raw).map((v) =>
        Number(obj(v).value ?? v),
      ),
      fill: p.kind === "area",
    }
  })
  const type =
    p.kind === "donut"
      ? "doughnut"
      : ["area", "sparkline"].includes(str(p.kind))
        ? "line"
        : str(p.kind)
  const config = {
    type,
    data: {
      labels: p.labels ?? datasets[0].data.map((_, i) => i + 1),
      datasets,
    },
    options: {
      animation: false,
      plugins: { legend: { display: datasets.length > 1 } },
      scales: p.stacked
        ? { x: { stacked: true }, y: { stacked: true } }
        : undefined,
    },
  }
  const source =
    '<canvas></canvas><script>new Chart(document.querySelector("canvas"),' +
    JSON.stringify(config).replaceAll("<", "\\u003c") +
    ")</script>"
  const item = useMemo<ViewProps["item"]>(
    () => ({
      id: "chart",
      instanceId: "chart",
      kind: "canvas",
      revision: 1,
      fallback: "",
      canvas: { kind: "html", libs: ["chart"], source },
    }),
    [source],
  )
  return <CanvasFrame item={item} onExpand={ignoreExpand} />
}
function ignoreExpand() {}
function Table({
  p,
  compare,
  rowAction,
}: {
  p: Data
  compare: boolean
  rowAction: (m: Data) => ReactNode
}) {
  const [query, search] = useState(""),
    [sort, order] = useState(0)
  const cols = list(p.columns)
  const rows = list(p.rows)
    .map((x) => {
      const m = obj(x),
        cells = list(m.values ?? m.cells ?? x)
      return {
        label: str(m.label ?? m.name),
        values: cols.map((c, i) => cells[i] ?? m[str(obj(c).key ?? c)]),
      }
    })
    .filter((x) =>
      JSON.stringify(x).toLowerCase().includes(query.toLowerCase()),
    )
  if (sort) {
    const i = Math.abs(sort) - 1
    rows.sort(
      (a, b) =>
        Math.sign(sort) *
        str(a.values[i]).localeCompare(str(b.values[i]), undefined, {
          numeric: true,
        }),
    )
  }
  return (
    <div className="overflow-auto">
      {!!p.searchable && (
        <input
          placeholder="Search"
          value={query}
          onChange={(e) => search(e.target.value)}
        />
      )}
      <table className="w-full text-left">
        <thead>
          <tr>
            {compare && <th />}
            {cols.map((c, i) => (
              <th key={i} className="p-2">
                <button
                  disabled={!p.sortable}
                  onClick={() => order(sort === i + 1 ? -sort : i + 1)}
                >
                  {obj(c).recommended ? "★ " : ""}
                  {label(c)} {str(obj(c).price)}
                </button>
                {compare && rowAction(obj(c))}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((r, i) => (
            <tr className="border-t" key={i}>
              {compare && <th>{r.label}</th>}
              {r.values.map((v, j) => (
                <td
                  key={j}
                  className={
                    obj(cols[j]).recommended ? "bg-primary/10 p-2" : "p-2"
                  }
                >
                  {typeof v === "boolean" ? (v ? "✓" : "—") : label(v)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
export function NativeCard({
  item,
  onAction,
  onExpand,
  preview,
  pending,
  cardData,
  onData,
}: ViewProps) {
  const initial = item.card?.data ?? {}
  const [internal, setInternal] = useState(initial),
    [local, setLocal] = useState<Data>({}),
    [checked, check] = useState(false)
  const data = cardData ?? internal,
    setData = onData ?? setInternal
  if (!item.card) return <>{item.fallback}</>
  function build(data: Data) {
    let budget = 1024,
      valid = true
    function render(n: Node, key: string, s: Scope): ReactNode {
      if (--budget < 0) return null
      if (n.each)
        return list(display({ "@": n.each }, s))
          .slice(0, budget)
          .map((item, index) =>
            render({ ...n, each: undefined }, key + "." + index, {
              data,
              item,
              index,
            }),
          )
      if (
        (n.visible != null && !display(n.visible, s)) ||
        (n.filter != null && !display(n.filter, s))
      )
        return null
      const p = Object.fromEntries(
          Object.entries(n.props ?? {}).map(([k, v]) => [k, display(v, s)]),
        ),
        path = str(p.path ?? obj(n.props?.open)["@"]),
        value = path ? display({ "@": path }, s) : local[key]
      const error = problem(n, p, s)
      if (error) valid = false
      function change(v: unknown) {
        if (path) {
          try {
            setData(setPointer(data, path, v))
          } catch {
            check(true)
          }
        } else setLocal({ ...local, [key]: v })
      }
      function act(action?: Action) {
        if (!action || preview) return
        let next = data
        function run(a: Action) {
          const ptr = a.path ?? "",
            v = getPointer(next, ptr),
            scope = { ...s, data: next }
          switch (a.type) {
            case "batch":
              a.actions?.forEach(run)
              break
            case "set":
              next = setPointer(next, ptr, resolve(a.value, scope))
              break
            case "toggle":
              next = setPointer(next, ptr, !v)
              break
            case "inc":
              next = setPointer(
                next,
                ptr,
                Math.min(
                  a.max ?? Infinity,
                  Math.max(a.min ?? -Infinity, (Number(v) || 0) + (a.by || 1)),
                ),
              )
              break
            case "reset":
              next = ptr
                ? setPointer(next, ptr, getPointer(initial, ptr))
                : initial
              if (!ptr) setLocal({})
              check(false)
              break
            case "openStage":
              onExpand?.()
              break
            case "openUrl": {
              const href = str(resolve(a.url, scope))
              if (safeLink(href))
                window.open(href, "_blank", "noopener,noreferrer")
              break
            }
            case "submit":
              if (pending) return
              if (a.validate) {
                check(true)
                if (!isCardValid(item.card!.root, next)) return
              }
              onAction?.(
                eventFor(
                  item,
                  a.event ?? "",
                  obj(resolve(a.payload, scope)),
                  str(resolve(a.userMessage, scope)),
                ),
              )
              break
          }
        }
        try {
          run(action)
          setData(next)
        } catch {
          check(true)
        }
      }
      const children = n.children ?? [],
        child = (c: Node, i: number) => render(c, key + "/" + i, s)
      const disabled = !!p.disabled || !!preview,
        open = !preview && !!(value ?? p.open),
        min = Number(p.min ?? 0),
        max = Number(p.max ?? 100),
        step = Number(p.step ?? 1)
      const control = {
        disabled,
        "aria-invalid": checked && !!error,
        className: "w-full rounded-md border bg-background px-3 py-2",
        placeholder: str(p.placeholder),
        value: str(value),
      }
      const gap = Number(
        ({ none: 0, xs: 4, sm: 8, md: 12, lg: 20 } as Data)[str(p.gap)] ?? 12,
      )
      function rowAction(m: Data) {
        const action = (m.action ?? n.action) as Action | undefined
        if (!action) return null
        return (
          <Button
            disabled={disabled || (pending && action.type === "submit")}
            onClick={() => act(action)}
          >
            {str(m.actionLabel ?? obj(m.action).label ?? "→")}
          </Button>
        )
      }
      function view(): ReactNode {
        switch (n.type) {
          case "Stack":
          case "ScrollRow":
            return (
              <div
                className="flex min-w-0"
                style={{
                  gap,
                  flexDirection:
                    n.type === "ScrollRow" || p.dir === "row"
                      ? "row"
                      : "column",
                  flexWrap: p.wrap ? "wrap" : "nowrap",
                  overflowX: n.type === "ScrollRow" ? "auto" : undefined,
                }}
              >
                {children.map(child)}
              </div>
            )
          case "Grid": {
            const cols = Number(p.cols ?? 2)
            const safeCols = Number.isFinite(cols)
              ? Math.max(1, Math.min(12, Math.trunc(cols)))
              : 2
            return (
              <div
                className="grid"
                style={{
                  gap,
                  gridTemplateColumns:
                    p.minWidth && Number.isFinite(Number(p.minWidth))
                      ? "repeat(auto-fit,minmax(min(100%," +
                        Number(p.minWidth) +
                        "px),1fr))"
                      : "repeat(" + safeCols + ",minmax(0,1fr))",
                }}
              >
                {children.map(child)}
              </div>
            )
          }
          case "Overlay": {
            const left: ReactNode[] = [],
              right: ReactNode[] = [],
              body: ReactNode[] = []
            children.forEach((c, i) => {
              const slot = display(c.props?.slot, s)
              const group = ["topLeft", "top-left", "top"].includes(str(slot))
                ? left
                : ["topRight", "top-right"].includes(str(slot))
                  ? right
                  : body
              group.push(child(c, i))
            })
            return (
              <div
                className="bg-muted relative isolate flex flex-col overflow-hidden rounded-xl"
                style={{ gap }}
              >
                {url(p.background) && (
                  <img
                    className="absolute inset-0 -z-10 size-full object-cover"
                    src={url(p.background)}
                    alt=""
                  />
                )}
                {!!(left.length || right.length) && (
                  <div className="flex justify-between">
                    <div className="flex">{left}</div>
                    <div className="flex">{right}</div>
                  </div>
                )}
                <div className="min-h-4 flex-1" />
                {body}
              </div>
            )
          }
          case "Tabs": {
            const i = Math.max(
              0,
              Math.min(Number(value) || 0, children.length - 1),
            )
            return (
              <>
                <div className="mb-2 flex gap-1">
                  {children.map((_, j) => (
                    <Button
                      key={j}
                      variant={i === j ? "default" : "ghost"}
                      onClick={() => change(j)}
                    >
                      {label(list(p.labels ?? p.tabs)[j] ?? j + 1)}
                    </Button>
                  ))}
                </div>
                {children[i] && child(children[i], i)}
              </>
            )
          }
          case "Collapsible":
            return (
              <>
                <button aria-expanded={open} onClick={() => change(!open)}>
                  {open ? "▾ " : "▸ "}
                  {str(p.title)}
                </button>
                {open && children.map(child)}
              </>
            )
          case "Modal":
            return (
              <Dialog open={open} onOpenChange={change}>
                <DialogTrigger asChild>
                  <Button>{str(p.trigger ?? p.title)}</Button>
                </DialogTrigger>
                <DialogContent>
                  <DialogTitle>{str(p.title)}</DialogTitle>
                  {open && children.map(child)}
                </DialogContent>
              </Dialog>
            )
          case "Divider":
            return (
              <div className="text-muted-foreground border-t text-xs">
                {str(p.text)}
              </div>
            )
          case "Hero":
            return (
              <header className="from-primary/15 to-muted space-y-2 rounded-xl bg-gradient-to-br p-5">
                <small>
                  {str(p.eyebrow)} {str(p.badge)}
                </small>
                <h2 className="text-xl font-semibold">{str(p.title)}</h2>
                <p>{str(p.subtitle)}</p>
                <strong className="text-3xl">{str(p.value)}</strong>
                {children.map(child)}
              </header>
            )
          case "Text":
            return p.markdown ? (
              <Markdown
                components={{
                  img: () => null,
                  a: ({ href, children }) =>
                    href && safeLink(href) ? (
                      <a href={href} target="_blank" rel="noopener noreferrer">
                        {children}
                      </a>
                    ) : (
                      <>{children}</>
                    ),
                }}
              >
                {str(p.text)}
              </Markdown>
            ) : (
              <span
                className={str(
                  (
                    {
                      display: "text-3xl font-bold",
                      title: "text-xl font-semibold",
                      heading: "font-semibold",
                      mono: "font-mono",
                      caption: "text-muted-foreground text-xs",
                    } as Data
                  )[str(p.role)],
                )}
              >
                {str(p.text)}
              </span>
            )
          case "Metric":
            return (
              <>
                <small>{str(p.label)}</small>
                <div className="text-2xl font-semibold tabular-nums">
                  {str(p.value)} {str(p.unit)}
                </div>
                {str(p.delta)}
              </>
            )
          case "Badge":
            return (
              <span className="bg-primary/10 rounded-full px-2 py-1 text-xs font-medium">
                {str(p.text)}
              </span>
            )
          case "Callout":
            return (
              <aside className="border-primary bg-muted rounded-md border-l-4 p-3">
                <strong>{str(p.title)}</strong>
                <p>{str(p.text)}</p>
              </aside>
            )
          case "KeyValue":
            return (
              <dl className="divide-y">
                {list(p.items).map((x, i) => (
                  <div className="flex justify-between gap-2 py-2" key={i}>
                    <dt className="text-muted-foreground">
                      {str(obj(x).label ?? obj(x).key)}
                    </dt>
                    <dd>{str(obj(x).value)}</dd>
                  </div>
                ))}
              </dl>
            )
          case "MediaList":
          case "Timeline":
            return (
              <>
                {list(p.items ?? [p]).map((x, i) => {
                  const m = obj(x)
                  return (
                    <div
                      key={i}
                      className="flex items-center gap-3 border-l px-3 py-2"
                    >
                      {url(m.image) && (
                        <img
                          alt=""
                          className="size-12 rounded-lg object-cover"
                          src={url(m.image)}
                        />
                      )}
                      <div className="flex-1">
                        <b>{label(x)}</b>{" "}
                        {m.badge != null && <small>{str(m.badge)}</small>}
                        <p>{str(m.subtitle ?? m.text ?? m.description)}</p>
                      </div>
                      <small>
                        {str(m.price ?? m.time)} {str(m.meta)}
                      </small>
                      {n.type === "MediaList" && rowAction(m)}
                    </div>
                  )
                })}
                {children.map(child)}
              </>
            )
          case "Image":
            return (
              <figure>
                <img
                  className="max-w-full rounded-lg"
                  alt={str(p.alt)}
                  src={url(p.url)}
                />
                <figcaption>{str(p.caption)}</figcaption>
              </figure>
            )
          case "Graphic":
            return <svg viewBox={str(p.viewBox)}>{graphic(p.elements)}</svg>
          case "Media":
            return (
              <>
                {p.kind === "audio" ? (
                  <audio controls src={url(p.url)} />
                ) : (
                  <video controls poster={url(p.poster)} src={url(p.url)} />
                )}
                {str(p.caption)}
              </>
            )
          case "Gauge":
          case "Meter":
          case "Progress": {
            const ratio = Math.min(
              1,
              Math.max(0, (Number(p.value) - min) / (max - min || 1)),
            )
            return (
              <div>
                {str(p.label)}{" "}
                {p.percent
                  ? Math.round(ratio * 100) + "%"
                  : str(p.value) + str(p.unit)}
                {n.type === "Gauge" ? (
                  <svg viewBox="0 0 100 55" className="max-w-48">
                    <path
                      d="M5 50 A45 45 0 0 1 95 50"
                      strokeWidth="9"
                      fill="none"
                      stroke="currentColor"
                      opacity=".15"
                    />
                    <path
                      d="M5 50 A45 45 0 0 1 95 50"
                      pathLength="1"
                      strokeDasharray={ratio + " 1"}
                      strokeWidth="9"
                      fill="none"
                      stroke="currentColor"
                    />
                  </svg>
                ) : n.type === "Meter" ? (
                  <meter className="w-full" value={ratio} />
                ) : (
                  <progress className="w-full" value={ratio} />
                )}
              </div>
            )
          }
          case "Chart":
            return <Chart p={p} />
          case "Comparison":
          case "Table":
            return (
              <Table
                p={p}
                rowAction={rowAction}
                compare={n.type === "Comparison"}
              />
            )
          case "Code":
            return (
              <pre className="bg-muted overflow-auto rounded-lg p-3">
                <code>{str(p.code)}</code>
              </pre>
            )
          case "Diff":
            return (
              <pre className="overflow-auto">
                {p.diff ? (
                  str(p.diff)
                ) : (
                  <>
                    <del className="block text-red-600">{str(p.before)}</del>
                    <ins className="text-green-600">{str(p.after)}</ins>
                  </>
                )}
              </pre>
            )
          case "Button":
            return (
              <Button
                disabled={
                  disabled ||
                  !!p.loading ||
                  (pending && n.action?.type === "submit")
                }
                variant={
                  p.variant === "danger"
                    ? "destructive"
                    : p.variant === "ghost"
                      ? "ghost"
                      : p.variant === "secondary"
                        ? "secondary"
                        : "default"
                }
                onClick={(e) => {
                  e.stopPropagation()
                  act(n.action)
                }}
              >
                {str(p.text)}
              </Button>
            )
          case "TextField":
            return (
              <label>
                {str(p.label)}
                {p.multiline || p.kind === "multiline" ? (
                  <textarea
                    {...control}
                    onChange={(e) => change(e.target.value)}
                  />
                ) : (
                  <input
                    {...control}
                    type={
                      p.kind === "number"
                        ? "number"
                        : p.kind === "password"
                          ? "password"
                          : "text"
                    }
                    onChange={(e) =>
                      change(
                        p.kind === "number" && e.target.value !== ""
                          ? e.target.valueAsNumber
                          : e.target.value,
                      )
                    }
                  />
                )}
              </label>
            )
          case "DateTime":
            return (
              <label>
                {str(p.label)}
                <input
                  {...control}
                  type={
                    p.kind === "datetime"
                      ? "datetime-local"
                      : p.kind === "time"
                        ? "time"
                        : "date"
                  }
                  onChange={(e) => change(e.target.value)}
                />
              </label>
            )
          case "Choice":
            return (
              <fieldset disabled={disabled}>
                <legend>{str(p.label)}</legend>
                {list(p.options).map((o, i) => {
                  const v = obj(o).value ?? o,
                    selected = p.multiple
                      ? list(value).includes(v)
                      : value === v
                  return (
                    <Button
                      key={i}
                      variant={selected ? "default" : "outline"}
                      aria-pressed={selected}
                      onClick={() =>
                        change(
                          p.multiple
                            ? selected
                              ? list(value).filter((x) => x !== v)
                              : [...list(value), v]
                            : v,
                        )
                      }
                    >
                      {label(o)}
                    </Button>
                  )
                })}
              </fieldset>
            )
          case "Switch":
          case "CheckBox":
            return (
              <label>
                <input
                  type="checkbox"
                  role={n.type === "Switch" ? "switch" : undefined}
                  disabled={disabled}
                  checked={!!value}
                  onChange={(e) => change(e.target.checked)}
                />{" "}
                {str(p.label)}
              </label>
            )
          case "Slider":
          case "Stepper":
            return (
              <label>
                {str(p.label)} {n.type === "Slider" && str(value)}
                <input
                  {...control}
                  type={n.type === "Slider" ? "range" : "number"}
                  min={min}
                  max={max}
                  step={step}
                  onChange={(e) =>
                    change(Math.max(min, Math.min(max, Number(e.target.value))))
                  }
                />
              </label>
            )
          default:
            return item.fallback
        }
      }
      return (
        <div
          key={key}
          style={{ flexGrow: n.weight }}
          className="min-w-0 break-words"
          onClick={
            n.action &&
            !disabled &&
            ![
              "Button",
              "TextField",
              "DateTime",
              "Choice",
              "Switch",
              "CheckBox",
              "Slider",
              "Stepper",
              "Comparison",
              "MediaList",
            ].includes(n.type)
              ? (e) => {
                  if (
                    (e.target as Element).closest(
                      "input,textarea,label,button,a,select,audio,video",
                    )
                  )
                    return
                  e.stopPropagation()
                  act(n.action)
                }
              : undefined
          }
        >
          {view()}
          {checked && error && (
            <small role="alert" className="text-destructive">
              {error}
            </small>
          )}
        </div>
      )
    }
    const tree = render(item.card!.root, "root", { data })
    return { tree, valid }
  }
  let tree: ReactNode
  try {
    tree = build(data).tree
  } catch {
    return <p>{item.fallback}</p>
  }
  return (
    <section
      inert={preview}
      className="bg-card text-card-foreground rounded-2xl border p-4 text-sm shadow-sm"
    >
      {tree}
    </section>
  )
}
