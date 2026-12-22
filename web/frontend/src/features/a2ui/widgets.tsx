import {
  listenForSandboxProxyReady,
  resolveSandboxUrl,
  sendSandboxResourceReady,
} from "@a2ui/sandbox"
import {
  flexRender,
  getCoreRowModel,
  getFilteredRowModel,
  getPaginationRowModel,
  getSortedRowModel,
  useReactTable,
} from "@tanstack/react-table"
import { diffLines } from "diff"
import { useEffect, useId, useMemo, useRef, useState } from "react"
import { useTranslation } from "react-i18next"

import { MessageCodeBlock } from "@/components/chat/message-code-block"

import { graphicSource } from "./graphic"

type Fields = Record<string, unknown>
const fields = (v: unknown): Fields =>
  v && typeof v === "object" && !Array.isArray(v) ? (v as Fields) : {}
const list = (v: unknown): unknown[] => (Array.isArray(v) ? v : [])
const text = (v: unknown) =>
  v == null ? "" : typeof v === "object" ? JSON.stringify(v) : String(v)
const number = (v: unknown, d: number) =>
  v !== undefined && Number.isFinite(Number(v)) ? Number(v) : d
const height = (p: Fields) => Math.min(900, Math.max(80, number(p.height, 280)))

function IsolatedHtml({
  source,
  title,
  h,
}: {
  source: string
  title: string
  h: number
}) {
  const ref = useRef<HTMLIFrameElement>(null)
  useEffect(() => {
    const frame = ref.current!
    const url = resolveSandboxUrl("html")
    const opts = { frame, sandboxOrigin: url.origin, protocol: "mcp" as const }
    const stop = listenForSandboxProxyReady({
      ...opts,
      onReady: () =>
        sendSandboxResourceReady({
          ...opts,
          resource: {
            html: source.replace(
              /^(\s*<!doctype\s+html[^>]*>)?/i,
              (doctype) =>
                doctype +
                `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; media-src data: blob:; form-action 'none'; base-uri 'none'">`,
            ),
            sandbox: "allow-scripts",
            csp: {},
          },
        }),
    })
    frame.src = url.href
    return stop
  }, [source])
  return (
    <iframe
      referrerPolicy="origin"
      ref={ref}
      title={title}
      className="w-full"
      height={h}
    />
  )
}
function Diagram({ source }: { source: string }) {
  const [svg, set] = useState("")
  const [error, fail] = useState(false)
  const id = useId().replace(/[^a-z0-9]/gi, "")
  useEffect(() => {
    let active = true
    import("mermaid")
      .then(async ({ default: m }) => {
        m.initialize({
          startOnLoad: false,
          securityLevel: "strict",
          maxTextSize: 50000,
          suppressErrorRendering: true,
        })
        const result = await m.render("diagram" + id, source)
        if (active) set(result.svg)
      })
      .catch(() => {
        if (active) fail(true)
      })
    return () => {
      active = false
    }
  }, [id, source])
  return error ? (
    <pre role="alert">{source}</pre>
  ) : svg ? (
    <SvgImage source={svg} />
  ) : null
}
function SvgImage({ source }: { source: string }) {
  return (
    <img
      alt="SVG"
      src={"data:image/svg+xml;charset=utf-8," + encodeURIComponent(source)}
      className="max-w-full"
    />
  )
}
function DataTable({
  p,
  rowAction,
}: {
  p: Fields
  rowAction?: (m: Fields) => React.ReactNode
}) {
  const { t } = useTranslation()
  const data = useMemo(
    () =>
      list(p.rows).map((row) =>
        Array.isArray(row)
          ? Object.fromEntries(
              row.map((v, i) => [
                text(fields(list(p.columns)[i]).key ?? list(p.columns)[i] ?? i),
                v,
              ]),
            )
          : fields(row),
      ),
    [p.rows, p.columns],
  )
  const columns = useMemo(
    () =>
      (list(p.columns).length
        ? list(p.columns)
        : Object.keys(data[0] ?? {})
      ).map((v, i) => {
        const c = fields(v),
          key = text(c.key ?? c.id ?? c.field ?? v)
        return {
          id: key || String(i),
          header: rowAction
            ? () => (
                <div className={c.recommended ? "text-primary" : ""}>
                  {c.recommended ? <span>{text(c.badge ?? "★")} </span> : null}
                  {text(c.label ?? c.title ?? c.name ?? v)}
                  {c.price !== undefined && <div>{text(c.price)}</div>}
                  {c.rating !== undefined && <div>{text(c.rating)}</div>}
                </div>
              )
            : text(c.label ?? c.title ?? c.header ?? key),
          accessorFn: (row: Fields) => row[key],
          cell: ({ getValue }: { getValue: () => unknown }) => text(getValue()),
        }
      }),
    [data, p.columns, rowAction],
  )
  const table = useReactTable({
    initialState: { pagination: { pageSize: 50, pageIndex: 0 } },
    getPaginationRowModel: getPaginationRowModel(),
    data,
    columns,
    getCoreRowModel: getCoreRowModel(),
    getSortedRowModel: getSortedRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    enableSorting: p.sortable !== false,
  })
  return (
    <div className="overflow-auto">
      {p.searchable === true && (
        <input
          type="search"
          aria-label={t("a2ui.search")}
          onChange={(e) => table.setGlobalFilter(e.target.value)}
        />
      )}
      <table className="w-full text-left text-sm">
        <thead>
          {table.getHeaderGroups().map((g) => (
            <tr key={g.id}>
              {g.headers.map((h) => (
                <th className="p-2" key={h.id}>
                  <button
                    type="button"
                    onClick={h.column.getToggleSortingHandler()}
                  >
                    {flexRender(h.column.columnDef.header, h.getContext())}
                    {h.column.getIsSorted() === "asc"
                      ? " ↑"
                      : h.column.getIsSorted()
                        ? " ↓"
                        : ""}
                  </button>
                </th>
              ))}
            </tr>
          ))}
        </thead>
        <tbody>
          {table.getRowModel().rows.map((row) => (
            <tr key={row.id} className="border-t">
              {row.getVisibleCells().map((c) => (
                <td key={c.id} className="p-2">
                  {flexRender(c.column.columnDef.cell, c.getContext())}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
        {rowAction && (
          <tfoot>
            <tr>
              <td />
              {list(p.columns)
                .slice(1)
                .map((entry, i) => (
                  <td key={i} className="p-2">
                    {rowAction(fields(entry))}
                  </td>
                ))}
            </tr>
          </tfoot>
        )}
      </table>
      {table.getPageCount() > 1 && (
        <div className="flex justify-center gap-3 py-2">
          <button
            type="button"
            disabled={!table.getCanPreviousPage()}
            aria-label={t("a2ui.previous")}
            onClick={() => table.previousPage()}
          >
            ←
          </button>
          <span>
            {table.getState().pagination.pageIndex + 1} / {table.getPageCount()}
          </span>
          <button
            type="button"
            disabled={!table.getCanNextPage()}
            aria-label={t("a2ui.next")}
            onClick={() => table.nextPage()}
          >
            →
          </button>
        </div>
      )}
    </div>
  )
}

// The catalog accepts JSON options, never executable formatters, resource
// URLs, outbound links or toolbox commands. The host owns tooltip rendering.
function chartOptions(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(chartOptions)
  if (typeof value === "string" && /^\s*image:\/\//i.test(value))
    return undefined
  if (!value || typeof value !== "object") return value
  return Object.fromEntries(
    Object.entries(value)
      .filter(
        ([key]) =>
          ![
            "__proto__",
            "prototype",
            "constructor",
            "link",
            "sublink",
            "image",
            "icon",
            "toolbox",
            "tooltip",
            "formatter",
            "extraCssText",
            "html",
            "rich",
            "onclick",
            "renderItem",
          ].includes(key),
      )
      .map(([k, v]) => [k, chartOptions(v)]),
  )
}

function Chart({ p, name }: { p: Fields; name: string }) {
  const ref = useRef<HTMLDivElement>(null)
  const [error, fail] = useState(false)
  const [instance, setInstance] = useState<import("echarts").ECharts>()
  useEffect(() => {
    let active = true,
      dispose = () => {}
    import("echarts")
      .then((ec) => {
        if (!active || !ref.current) return
        const node = ref.current
        const chart = ec.init(node, undefined, { renderer: "svg" })
        const observer = new ResizeObserver(() => chart.resize())
        observer.observe(node)
        dispose = () => {
          observer.disconnect()
          chart.dispose()
        }
        setInstance(chart)
      })
      .catch(() => {
        if (active) fail(true)
      })
    return () => {
      active = false
      dispose()
    }
  }, [])
  useEffect(() => {
    if (!instance || instance.isDisposed()) return
    const chart = instance
    try {
      const gauge = name === "Gauge",
        spark = name === "Sparkline"
      const kind = text(p.kind ?? "line")
      const source =
        list(p.series).length && typeof list(p.series)[0] === "object"
          ? list(p.series)
          : [{ data: p.data ?? p.values ?? p.series }]
      const series = source.map((s) => {
        const a = fields(s)
        const original = text(a.type ?? kind)
        const type =
          original === "donut" || original === "doughnut" ? "pie" : original
        const points = list(a.data ?? a.values ?? s)
        const labels = list(p.labels ?? p.categories)
        return {
          type: ["line", "bar", "scatter", "pie", "radar", "gauge"].includes(
            type,
          )
            ? type
            : "line",
          name: text(a.name ?? a.label),
          smooth: !!p.curve,
          stack: p.stacked ? "stack" : undefined,
          areaStyle: kind === "area" ? {} : undefined,
          data:
            type === "pie"
              ? points.map((v, i) => ({
                  name: text(fields(v).name ?? labels[i] ?? i + 1),
                  value: fields(v).value ?? v,
                }))
              : points,
          radius:
            original === "donut" || original === "doughnut"
              ? ["45%", "75%"]
              : undefined,
          showSymbol: !spark,
        }
      })
      if (typeof p.action === "function" || p.selection !== undefined)
        chart.on("click", (event) => {
          if (typeof p.setSelection === "function")
            p.setSelection({
              name: event.name,
              index: event.dataIndex,
              series: event.seriesName,
              value: event.value,
            })
          if (typeof p.action === "function") p.action()
        })
      const option = gauge
        ? {
            series: [
              {
                type: "gauge",
                min: number(p.min, 0),
                max: number(p.max, 100),
                data: [
                  {
                    value: number(p.value ?? p.percent, 0),
                    name: text(p.label),
                  },
                ],
              },
            ],
          }
        : {
            grid: {
              left: 5,
              top: 10,
              right: 12,
              bottom: 6,
              containLabel: true,
            },
            xAxis: {
              type: "category",
              show:
                !spark && !["pie", "donut", "doughnut", "radar"].includes(kind),
              data: list(p.labels ?? p.categories),
            },
            yAxis: {
              type: "value",
              show:
                !spark && !["pie", "donut", "doughnut", "radar"].includes(kind),
            },
            series,
          }
      chart.setOption(
        {
          ...fields(
            chartOptions({ ...option, ...fields(p.option ?? p.options) }),
          ),
          tooltip: { renderMode: "richText", trigger: "item" },
        },
        { notMerge: true },
      )
    } catch {
      fail(true)
    }
    return () => {
      chart.off("click")
    }
  }, [instance, name, p])
  return error ? (
    <div role="alert">{text(p.title ?? name)}</div>
  ) : (
    <div
      ref={ref}
      role="img"
      aria-label={text(p.title ?? name)}
      style={{ width: "100%", height: name === "Sparkline" ? 64 : height(p) }}
    />
  )
}
function mediaImage(url: string) {
  try {
    const prefix = "/pico/media/"
    if (url.startsWith(prefix)) {
      const id = decodeURIComponent(url.slice(prefix.length))
      return (
        id.length > 0 &&
        id !== "." &&
        id !== ".." &&
        !/[/\\:?#%]/.test(id) &&
        !id.includes("\0")
      )
    }
    if (!/^https?:\/\//i.test(url) || /[\\\s]/.test(url)) return false
    const parsed = new URL(url)
    return !parsed.username && !parsed.password && !!parsed.hostname
  } catch {
    return false
  }
}
function Items({
  items,
  name,
  rowAction,
  selectItem,
}: {
  items: unknown[]
  name: string
  rowAction?: (m: Fields) => React.ReactNode
  selectItem?: (m: Fields, i: number) => void
}) {
  return (
    <ul
      className={name === "Breadcrumbs" ? "flex flex-wrap gap-2" : "space-y-1"}
    >
      {items.map((entry, i) => {
        const e = fields(entry),
          src = text(e.image ?? e.url)
        return (
          <li
            key={i}
            className="flex flex-wrap items-center gap-2 rounded border-b p-2"
          >
            {name === "MediaList" && mediaImage(src) && (
              <img
                src={src}
                alt=""
                referrerPolicy="no-referrer"
                className="size-10"
              />
            )}
            {selectItem ? (
              <button
                type="button"
                className="font-bold"
                onClick={() => selectItem(e, i)}
              >
                {text(e.title ?? e.label ?? e.name)}
              </button>
            ) : (
              <strong>
                {text(e.label ?? e.key ?? e.title ?? e.name ?? entry)}
              </strong>
            )}
            {e.badge !== undefined && <small>{text(e.badge)}</small>}
            {e.price !== undefined && <strong>{text(e.price)}</strong>}
            {e.meta !== undefined && <small>{text(e.meta)}</small>}
            {rowAction?.(e)}
            <span>
              {text(e.value ?? e.description ?? e.text ?? e.subtitle)}
            </span>
            {list(e.children).length > 0 && (
              <Items items={list(e.children)} name={name} />
            )}
          </li>
        )
      })}
    </ul>
  )
}
function Control({ p, name }: { p: Fields; name: string }) {
  const id = useId()
  const set = p.setValue
  const value = p.value
  const min = number(p.min, 0),
    max = number(p.max, name === "Rating" ? 5 : 100),
    step = number(p.step, 1)
  const opts = list(p.options ?? p.suggestions)
  const change = (v: unknown) => {
    if (typeof set === "function") set(v)
    if (typeof p.action === "function") p.action()
  }
  const label = text(p.label ?? p.title ?? name)
  const attrs = { "aria-label": label, disabled: !!p.disabled || !!p.readOnly }
  if (name === "Switch")
    return (
      <label>
        <input
          {...attrs}
          type="checkbox"
          role="switch"
          checked={Boolean(value)}
          onChange={(e) => change(e.target.checked)}
        />
        {label}
      </label>
    )
  if (name === "ToggleGroup")
    return (
      <div role="group" aria-label={label}>
        {opts.map((o, i) => {
          const v = fields(o).value ?? o
          const active = p.multiple ? list(value).includes(v) : value === v
          return (
            <button
              type="button"
              disabled={attrs.disabled}
              aria-pressed={active}
              key={i}
              className="aria-pressed:bg-primary aria-pressed:text-primary-foreground rounded border px-3 py-1"
              onClick={() =>
                change(
                  p.multiple
                    ? active
                      ? list(value).filter((x) => x !== v)
                      : [...list(value), v]
                    : v,
                )
              }
            >
              {text(fields(o).label ?? v)}
            </button>
          )
        })}
      </div>
    )
  if (name === "Combobox" && !p.allowCustom)
    return (
      <label>
        {label}
        <select
          {...attrs}
          value={p.multiple ? list(value).map(text) : text(value)}
          multiple={!!p.multiple}
          onChange={(e) =>
            change(
              p.multiple
                ? Array.from(e.target.selectedOptions, (o) => o.value)
                : e.target.value,
            )
          }
        >
          {opts.map((o, i) => (
            <option key={i} value={text(fields(o).value ?? o)}>
              {text(fields(o).label ?? o)}
            </option>
          ))}
        </select>
      </label>
    )
  if (name === "RangeSlider" && Array.isArray(value))
    return (
      <fieldset>
        <legend>{label}</legend>
        {value.map((v, i) => (
          <input
            key={i}
            type="range"
            min={min}
            max={max}
            step={step}
            value={number(v, min)}
            {...attrs}
            onChange={(e) =>
              change(
                value.map((x, j) => (j === i ? e.target.valueAsNumber : x)),
              )
            }
          />
        ))}
      </fieldset>
    )
  const type =
    name === "ColorPicker"
      ? "color"
      : name === "Calendar"
        ? "date"
        : name === "TokenField" || name === "Combobox"
          ? "text"
          : name === "Rating" || name === "RangeSlider"
            ? "range"
            : "number"
  return (
    <label className="flex flex-wrap items-center gap-2">
      {label}
      <input
        {...attrs}
        className="min-w-0 rounded border p-2"
        type={type}
        min={type === "date" ? text(p.minDate) : min}
        max={type === "date" ? text(p.maxDate) : max}
        step={step}
        list={id}
        placeholder={text(p.placeholder)}
        value={Array.isArray(value) ? value.join(", ") : text(value)}
        onChange={(e) =>
          change(
            type === "number" || type === "range"
              ? e.target.valueAsNumber
              : name === "TokenField"
                ? e.target.value.split(",").map((s) => s.trim())
                : e.target.value,
          )
        }
      />
      <datalist id={id}>
        {opts.map((o, i) => (
          <option key={i} value={text(fields(o).value ?? o)} />
        ))}
      </datalist>
    </label>
  )
}

export function BusinessView({
  name,
  props: p,
  buildChild,
  dispatch,
}: {
  name: string
  props: Fields
  dispatch: (action: Fields) => Promise<void>
  buildChild: (id: string) => React.ReactNode
}) {
  const title = text(p.title ?? p.label),
    source = text(p.source)
  const children = list(p.children).map((child) => (
    <div key={text(child)} className="min-w-0">
      {buildChild(text(child))}
    </div>
  ))
  function rowAction(entry: Fields) {
    if (!entry.action && typeof p.action !== "function") return null
    return (
      <button
        type="button"
        className="rounded border px-2 py-1"
        onClick={() => {
          if (entry.action) void dispatch(fields(entry.action))
          else if (typeof p.action === "function") p.action()
        }}
      >
        {text(entry.actionLabel ?? fields(entry.action).label ?? "→")}
      </button>
    )
  }
  function view() {
    switch (name) {
      case "Mermaid":
        return <Diagram source={source} />
      case "SVG":
        return <SvgImage source={source} />
      case "Html":
        return (
          <IsolatedHtml source={source} title={title || name} h={height(p)} />
        )
      case "Chart":
      case "Gauge":
      case "Sparkline":
        return <Chart p={p} name={name} />
      case "Graphic":
        return <SvgImage source={graphicSource(p)} />
      case "Table":
        return <DataTable p={p} />
      case "Comparison": {
        const columns = [
          { key: "feature", label: "" },
          ...list(p.columns).map((v, i) => ({
            ...fields(v),
            label: fields(v).label ?? fields(v).title ?? fields(v).name ?? v,
            key: "c" + i,
          })),
        ]
        const rows = list(p.rows).map((v) =>
          Array.isArray(v) ? v : [fields(v).label, ...list(fields(v).values)],
        )
        return (
          <DataTable
            p={{ ...p, columns, rows, sortable: false }}
            rowAction={rowAction}
          />
        )
      }
      case "Code":
        return p.editable && typeof p.setCode === "function" ? (
          <textarea
            aria-label={title || name}
            className="w-full font-mono"
            style={{ height: height(p) }}
            value={text(p.code)}
            onChange={(e) => {
              if (typeof p.setCode === "function") p.setCode(e.target.value)
            }}
          />
        ) : (
          <MessageCodeBlock code={text(p.code)} language={text(p.language)} />
        )
      case "Diff":
        if (p.editable && typeof p.setAfter === "function")
          return (
            <div
              className={
                p.mode === "split" ? "grid grid-cols-2 gap-2" : "grid gap-2"
              }
            >
              <MessageCodeBlock
                code={text(p.before)}
                language={text(p.language)}
              />
              <textarea
                aria-label={title || name}
                className="w-full font-mono"
                style={{ height: height(p) }}
                value={text(p.after)}
                onChange={(e) => {
                  if (typeof p.setAfter === "function")
                    p.setAfter(e.target.value)
                }}
              />
            </div>
          )
        return p.diff ? (
          <MessageCodeBlock code={text(p.diff)} language="diff" />
        ) : (
          <pre className="overflow-auto">
            {diffLines(text(p.before), text(p.after)).map((v, i) => (
              <span
                key={i}
                className={
                  v.added ? "bg-green-500/20" : v.removed ? "bg-red-500/20" : ""
                }
              >
                {v.value}
              </span>
            ))}
          </pre>
        )
      case "Metric":
        return (
          <div className="text-2xl font-semibold tabular-nums">
            {text(p.value)}
            {text(p.unit)} <small>{text(p.delta)}</small>
          </div>
        )
      case "Meter":
        return (
          <meter
            className="w-full"
            min={number(p.min, 0)}
            max={number(p.max, 100)}
            value={number(p.value ?? p.percent, 0)}
          />
        )
      case "Progress":
        return (
          <progress
            className="w-full"
            max={number(p.max, 100)}
            value={number(p.value ?? p.percent, 0)}
          />
        )
      case "Callout":
      case "Hero":
      case "Badge":
        return (
          <div
            className={
              name === "Badge"
                ? "bg-muted inline-flex rounded-full px-2"
                : "bg-muted rounded-lg border-l-4 p-3"
            }
          >
            {text(p.text)} {text(p.subtitle)}
          </div>
        )
      case "Tree":
      case "Timeline":
      case "Breadcrumbs":
      case "KeyValue":
        return <Items name={name} items={list(p.items)} />
      case "MediaList":
        return (
          <Items
            name={name}
            items={list(p.items)}
            rowAction={rowAction}
            selectItem={
              typeof p.setValue === "function"
                ? (entry, i) => {
                    if (typeof p.setValue === "function")
                      p.setValue(entry[text(p.itemKey)] ?? i)
                  }
                : undefined
            }
          />
        )
      case "Grid":
      case "Split":
        return (
          <div
            className="grid"
            style={{
              gridTemplateColumns:
                "repeat(" +
                Math.max(
                  1,
                  Math.min(12, Math.trunc(number(p.cols ?? p.columns, 2))),
                ) +
                ",minmax(0,1fr))",
              gap: number(p.gap, 8),
            }}
          >
            {children}
          </div>
        )
      case "ScrollRow":
        return (
          <div className="flex gap-2 overflow-x-auto [&>*]:shrink-0">
            {children}
          </div>
        )
      case "Overlay":
        return <div className="grid [&>*]:[grid-area:1/1]">{children}</div>
      case "Accordion":
        return (
          <div>
            {children.map((child, i) => (
              <details key={i}>
                <summary>
                  {text(
                    fields(list(p.items)[i]).label ??
                      list(p.labels)[i] ??
                      i + 1,
                  )}
                </summary>
                {child}
              </details>
            ))}
          </div>
        )
      case "Popover":
      case "Collapsible":
        return (
          <details open={!!p.open}>
            <summary>{text(p.trigger ?? title)}</summary>
            {children}
          </details>
        )
      default:
        return <Control p={p} name={name} />
    }
  }
  return (
    <div className="my-2 min-w-0">
      {title && <div className="mb-1 text-sm font-medium">{title}</div>}
      {view()}
      {typeof p.action === "function" &&
        ![
          "RangeSlider",
          "Combobox",
          "TokenField",
          "Calendar",
          "NumberInput",
          "Rating",
          "ColorPicker",
          "ToggleGroup",
          "Switch",
          "Stepper",
          "Chart",
          "Gauge",
          "Comparison",
          "MediaList",
          "Sparkline",
        ].includes(name) && (
          <button
            type="button"
            className="rounded border px-3 py-1"
            onClick={() => {
              if (typeof p.action === "function") p.action()
            }}
          >
            {title || name}
          </button>
        )}
    </div>
  )
}
