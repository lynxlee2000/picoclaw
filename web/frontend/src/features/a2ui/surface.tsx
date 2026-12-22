import { A2uiMcpApp } from "@a2ui/catalog-mcp"
import { renderMarkdown } from "@a2ui/markdown-it"
import { A2uiSurface, MarkdownContext } from "@a2ui/react"
import {
  ActionMessageSchema,
  Catalog,
  MessageProcessor,
  type SurfaceModel,
  basicCatalog,
} from "@a2ui/web_core/v1_0"
import { Component, type ReactNode, useEffect, useState } from "react"
import { useTranslation } from "react-i18next"

import { customCatalog, implement, legacyCatalog } from "./catalog"
import {
  type SurfaceAction,
  type SurfaceContent,
  type SurfaceVersion,
  mcpID,
  surfaceOperation,
} from "./protocol"

type Submit = (
  session: string,
  revision: string,
  event: SurfaceAction,
) => boolean | string
type Props = {
  sessionId: string
  content: SurfaceContent
  submit: Submit
  pending?: boolean
  readOnly?: boolean
}
type CallTool = (
  source: string,
  name: string,
  args: Record<string, unknown>,
) => Promise<unknown>
const callers = new WeakMap<object, CallTool>()

// Keep the SDK's double sandbox, CSP, AppBridge, allowedTools and data.paths.
// Only the transport for an authorized tools/call belongs to the Gateway.
class GatewayApp extends A2uiMcpApp.element {
  declare context: {
    componentModel: { id: string }
    dataContext: { surface: object }
  }
  callTool = (name: string, args: Record<string, unknown>) => {
    const caller = callers.get(this.context.dataContext.surface)
    if (!caller) throw Error("Inactive surface")
    return caller(this.context.componentModel.id, name, args)
  }
}
const apps = new Catalog(
  mcpID,
  "1.0",
  [{ ...A2uiMcpApp, element: GatewayApp, tagName: "picoclaw-mcp-app" }],
  [],
)

// Never create a frame or a bridge for archived markup. The processor still
// validates the original component against its catalog schema.
const archivedApp = implement(A2uiMcpApp, () => <code>MCP App</code>)
const archivedApps = apps.copyWith({ components: [archivedApp] })
const archivedCustom = [customCatalog, legacyCatalog].map((catalog) =>
  catalog.copyWith({
    components: [...catalog.components.values()].map((api) =>
      api.name === "Html" ? implement(api, () => <code>HTML</code>) : api,
    ),
  }),
)
const archivedBasic = basicCatalog.copyWith({
  functions: [...basicCatalog.functions.values()].filter(
    (fn) => fn.name !== "openUrl",
  ),
})

function toolResult(sessionId: string, requestId: string, signal: AbortSignal) {
  return new Promise<unknown>((resolve, reject) => {
    const cancel = () => {
      cleanup()
      reject(Error("MCP request cancelled"))
    }
    const timeout = setTimeout(cancel, 360_000)
    const receive = (event: Event) => {
      const { detail } = event as CustomEvent
      if (
        detail.sessionId !== sessionId ||
        (detail.requestId !== requestId &&
          !(event.type === "pico-mcp-failure" && !detail.requestId))
      )
        return
      cleanup()
      if (event.type === "pico-mcp-failure" || detail.response?.error)
        reject(Error(detail.response?.error?.message ?? "MCP request rejected"))
      else resolve(detail.response?.result ?? detail.response)
    }
    function cleanup() {
      clearTimeout(timeout)
      window.removeEventListener("pico-mcp-response", receive)
      window.removeEventListener("pico-mcp-failure", receive)
      signal.removeEventListener("abort", cancel)
    }
    signal.addEventListener("abort", cancel, { once: true })
    window.addEventListener("pico-mcp-response", receive)
    window.addEventListener("pico-mcp-failure", receive)
  })
}
class SurfaceBoundary extends Component<{
  children: ReactNode
  error: string
}> {
  state = { failed: false }
  static getDerivedStateFromError() {
    return { failed: true }
  }
  render() {
    return this.state.failed ? (
      <div role="alert">{this.props.error}</div>
    ) : (
      this.props.children
    )
  }
}

function SurfacePreview({
  sessionId,
  content,
  submit,
  pending,
  readOnly,
}: Props) {
  const [surface, setSurface] = useState<SurfaceModel>()
  const [error, setError] = useState<Error>()
  const [rejected, setRejected] = useState(false)
  const { t } = useTranslation()
  useEffect(() => {
    const abort = new AbortController()
    const send = (event: SurfaceAction) => {
      if (readOnly || abort.signal.aborted) return false
      const sent = submit(
        sessionId,
        content.revision,
        ActionMessageSchema.parse(event),
      )
      setRejected(!sent)
      return sent
    }
    const processor = new MessageProcessor<
      import("@a2ui/web_core").ComponentApi
    >(
      readOnly
        ? [archivedBasic, ...archivedCustom, archivedApps]
        : [basicCatalog, customCatalog, legacyCatalog, apps],
      undefined,
      {
        version: "1.0",
        unifiedOutbound: true,
        outboundListener: (message) => {
          if ("action" in message) {
            const event = ActionMessageSchema.parse(message)
            if (
              event.action.catalogId === mcpID &&
              event.action.name === "a2ui.mcpAppMessage"
            )
              event.action.name = "ui/message"
            send(event)
          }
        },
      },
    )
    try {
      const first = content.a2ui_operations[0]
      if (
        !first ||
        !("createSurface" in first) ||
        surfaceOperation(
          "surface:" + first.createSurface.surfaceId,
          content,
        ) !== "replace"
      )
        throw Error("Invalid surface checkpoint")
      processor.processMessages(content.a2ui_operations)
      const current = processor.model.surfacesMap.values().next().value
      if (!current || processor.model.surfacesMap.size !== 1)
        throw Error("Expected a single A2UI surface")
      if (readOnly) {
        setSurface(current)
        return () => {
          abort.abort()
          processor.dispose()
        }
      }
      for (const [
        sourceComponentId,
        component,
      ] of current.componentsModel.getAll()) {
        if (component.catalog?.id !== mcpID) continue
        const data = component.properties.data as
          { paths?: Record<string, string> } | undefined
        const path = data?.paths?.modelContext
        if (!path) continue
        const sub = current.dataModel.subscribe(path, (value) => {
          if (value === undefined) return
          const context = Array.isArray(value)
            ? { content: value }
            : value &&
                typeof value === "object" &&
                "structuredContent" in value &&
                "content" in value
              ? {
                  content: value.content,
                  structuredContent: value.structuredContent,
                }
              : { structuredContent: value }
          send({
            version: "1.0",
            action: {
              surfaceId: current.id,
              sourceComponentId,
              catalogId: mcpID,
              name: "ui/update-model-context",
              context,
              timestamp: new Date().toISOString(),
            },
          })
        })
        abort.signal.addEventListener("abort", () => sub.unsubscribe(), {
          once: true,
        })
      }
      callers.set(current, async (sourceComponentId, name, context) => {
        const id = send({
          version: "1.0",
          action: {
            surfaceId: current.id,
            sourceComponentId,
            catalogId: mcpID,
            name,
            context,
            timestamp: new Date().toISOString(),
          },
        })
        if (typeof id !== "string") throw Error("Tool request denied")
        return toolResult(sessionId, id, abort.signal)
      })
      setSurface(current)
    } catch (err) {
      setError(err instanceof Error ? err : Error("Invalid A2UI message"))
    }
    return () => {
      abort.abort()
      processor.dispose()
    }
  }, [sessionId, content, submit, readOnly])
  if (error) throw error
  return (
    <div inert={readOnly || pending} aria-busy={!readOnly && pending}>
      {rejected && (
        <p role="alert" className="text-destructive text-sm">
          {t("a2ui.retry")}
        </p>
      )}
      {surface && (
        <MarkdownContext.Provider value={renderMarkdown}>
          <A2uiSurface
            surface={
              surface as unknown as React.ComponentProps<
                typeof A2uiSurface
              >["surface"]
            }
          />
        </MarkdownContext.Provider>
      )}
    </div>
  )
}

function exportVersion(version: SurfaceVersion) {
  const first = version.a2ui_operations[0]
  const id =
    first && "createSurface" in first
      ? first.createSurface.surfaceId
      : "surface"
  const filename = (id + "-" + version.revision)
    .replace(/[^a-zA-Z0-9_-]+/g, "_")
    .slice(0, 128)
  const link = document.createElement("a")
  link.download = filename + ".a2ui.json"
  link.href = URL.createObjectURL(
    new Blob([JSON.stringify(version.a2ui_operations, null, 2)], {
      type: "application/json;charset=utf-8",
    }),
  )
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}

export default function A2uiView(props: Props) {
  const { t } = useTranslation()
  const [expanded, setExpanded] = useState(false)
  const [source, setSource] = useState(false)
  const [selection, select] = useState<string>()
  const versions = props.content.versions?.slice(0, 4) ?? []
  const archived = versions.find((v) => v.revision === selection)
  const current = archived ?? props.content
  return (
    <section
      className={
        expanded
          ? "bg-background fixed inset-4 z-50 overflow-auto rounded-xl border p-5 shadow-xl"
          : "my-2 min-w-0 overflow-auto rounded-xl border p-3"
      }
    >
      <div className="text-muted-foreground mb-2 flex flex-wrap items-center justify-end gap-3 text-xs">
        {versions.length > 0 && (
          <select
            className="bg-background mr-auto rounded border p-1"
            aria-label={t("a2ui.history")}
            value={archived?.revision ?? ""}
            onChange={(event) => select(event.target.value || undefined)}
          >
            <option value="">{t("a2ui.current")}</option>
            {versions.map((v, i) => (
              <option key={v.revision} value={v.revision}>
                {t("a2ui.version", { number: i + 1 })}
              </option>
            ))}
          </select>
        )}
        {archived && <span>{t("a2ui.readOnly")}</span>}
        <button type="button" onClick={() => setSource(!source)}>
          {t(source ? "a2ui.preview" : "a2ui.source")}
        </button>
        <button type="button" onClick={() => exportVersion(current)}>
          {t("a2ui.export")}
        </button>
        <button
          type="button"
          aria-label={t(expanded ? "a2ui.collapse" : "a2ui.expand")}
          onClick={() => setExpanded(!expanded)}
          className="hover:bg-muted rounded px-2"
        >
          {expanded ? "↙" : "↗"}
        </button>
      </div>
      {source && (
        <pre className="overflow-auto text-xs whitespace-pre-wrap">
          {JSON.stringify(current.a2ui_operations, null, 2)}
        </pre>
      )}
      <div hidden={source}>
        <SurfaceBoundary
          key={(archived ? "archive:" : "active:") + current.revision}
          error={t("a2ui.error")}
        >
          <SurfacePreview {...props} content={current} readOnly={!!archived} />
        </SurfaceBoundary>
      </div>
    </section>
  )
}
