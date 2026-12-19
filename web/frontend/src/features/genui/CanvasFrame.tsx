import {
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
} from "react"

import { canvasHTML, theme } from "./runtime"
import { type ViewProps, eventFor } from "./types"

function clampHeight(value: number, max = 640) {
  return Math.max(120, Math.min(value, max || 640, 640))
}

export function CanvasFrame(props: ViewProps) {
  const { item, preview } = props
  if (!preview && item.canvas?.origin === "mcpapp")
    return <AppFrame key={item.instanceId + ":" + item.revision} {...props} />
  return <ModelFrame {...props} />
}

function ModelFrame({ item, onExpand, onAction, preview }: ViewProps) {
  const doc = item.canvas!,
    frame = useRef<HTMLIFrameElement>(null)
  const docNonce = useRef(
    typeof crypto !== "undefined" && "randomUUID" in crypto
      ? crypto.randomUUID()
      : Math.random().toString(36).slice(2),
  )
  const [src, setSrc] = useState(""),
    [error, setError] = useState(""),
    [height, setHeight] = useState(280)
  const inline = !!onExpand
  const expand = useEffectEvent(() => onExpand?.())
  const dispatch = useEffectEvent(
    (name: string, payload: Record<string, unknown>, message?: string) =>
      onAction ? onAction(eventFor(item, name, payload, message)) : false,
  )
  useEffect(() => {
    let alive = true
    if (!preview)
      canvasHTML(doc, inline, undefined, docNonce.current).then(
        (s) => {
          if (alive) setSrc(s)
        },
        (e) => {
          if (alive) setError(String(e))
        },
      )
    return () => {
      alive = false
    }
  }, [doc, inline, preview])
  useEffect(() => {
    function receive(e: MessageEvent) {
      if (
        !frame.current ||
        e.source !== frame.current.contentWindow ||
        e.origin !== "null" ||
        e.data?.pico !== true ||
        (e.data?.nonce !== undefined && e.data.nonce !== docNonce.current)
      )
        return
      const m = e.data
      switch (m.type) {
        case "resize":
          if (Number.isFinite(m.height))
            setHeight(clampHeight(m.height, doc.maxHeight))
          break
        case "expand":
          expand()
          break
        case "error":
          if (typeof m.message === "string") setError(m.message.slice(0, 1000))
          break
        case "copy":
          if (
            typeof m.text === "string" &&
            m.text.length <= 65536 &&
            navigator.userActivation?.isActive
          )
            void navigator.clipboard
              ?.writeText(m.text)
              .catch(() => setError("Copy unavailable"))
          break
        case "action":
          if (
            doc.interactive &&
            typeof m.name === "string" &&
            m.name.trim() &&
            (!m.payload ||
              (typeof m.payload === "object" && !Array.isArray(m.payload)))
          )
            dispatch(m.name, m.payload, m.userMessage)
      }
    }
    const observer = new MutationObserver(() =>
      frame.current?.contentWindow?.postMessage(
        { type: "pico-theme", theme: theme() },
        "*",
      ),
    )
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["class"],
    })
    window.addEventListener("message", receive)
    return () => {
      observer.disconnect()
      window.removeEventListener("message", receive)
    }
  }, [doc])
  if (preview)
    return (
      <iframe
        className="w-full"
        sandbox=""
        title={item.title || "Preview"}
        srcDoc={
          "<meta http-equiv=\"Content-Security-Policy\" content=\"default-src 'none'; style-src 'unsafe-inline'; img-src data:\">" +
          doc.source
        }
      />
    )
  return (
    <>
      {error && (
        <p role="alert" className="text-destructive">
          {error}
        </p>
      )}
      {src && (
        <iframe
          ref={frame}
          title={item.title || "Canvas"}
          sandbox="allow-scripts"
          referrerPolicy="no-referrer"
          className="w-full border-0"
          style={{
            height: inline ? clampHeight(height, doc.maxHeight) : "75vh",
          }}
          srcDoc={src}
        />
      )}
    </>
  )
}

function validAppOrigin(raw: string): string | null {
  if (!raw || /[\s;'"\\]/.test(raw)) return null
  try {
    const u = new URL(raw)
    if (u.protocol !== "https:" && u.protocol !== "wss:") return null
    if (u.username || u.password || !u.hostname) return null
    if (u.pathname !== "/" && u.pathname !== "") return null
    if (u.search || u.hash) return null
    if (u.port) {
      const n = Number(u.port)
      if (!Number.isInteger(n) || n < 1 || n > 65535) return null
    }
    return u.origin === "null" ? `${u.protocol}//${u.host}` : u.origin
  } catch {
    return null
  }
}

function domains(value: unknown) {
  return Array.isArray(value)
    ? value
        .map((s) => (typeof s === "string" ? validAppOrigin(s.trim()) : null))
        .filter((s): s is string => !!s)
        .join(" ")
    : ""
}
// An app may reuse its own IDs after moving between inline and Stage.
let rpcSequence = 0
function AppFrame({ item, sessionId, onAction, onExpand }: ViewProps) {
  const frame = useRef<HTMLIFrameElement>(null)
  const ready = useRef(false)
  const loads = useRef(0)
  const navigatedAway = useRef(false)
  const pending = useRef(
    new Map<string | number, { wireId: string; requestId?: string }>(),
  )
  const doc = item.canvas!,
    app = doc.mcpApp
  const [height, setHeight] = useState(280)
  const inline = !!onExpand
  const expand = useEffectEvent(() => onExpand?.())
  const dispatch = useEffectEvent(
    (name: string, payload: Record<string, unknown>, message?: string) =>
      onAction ? onAction(eventFor(item, name, payload, message)) : false,
  )
  const resources = domains(app?.allowResources)
  const policy = `default-src 'none'; script-src 'unsafe-inline' ${resources}; style-src 'unsafe-inline'; img-src data: blob: ${resources}; font-src data:; connect-src ${domains(app?.allowConnect) || "'none'"}; base-uri 'none'; form-action 'none'; frame-src 'none'`
  useLayoutEffect(() => {
    const context = () => ({
      theme: theme().dark ? "dark" : "light",
      displayMode: inline ? "inline" : "fullscreen",
      availableDisplayModes: ["inline", "fullscreen"],
    })
    const send = (data: unknown) => {
      if (navigatedAway.current) return
      frame.current?.contentWindow?.postMessage(data, "*")
    }
    const notify = (method: string, params: unknown) =>
      send({ jsonrpc: "2.0", method, params })
    const observer = new MutationObserver(() => {
      if (ready.current)
        notify("ui/notifications/host-context-changed", context())
    })
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["class"],
    })
    function receive(e: MessageEvent) {
      const r = e.data
      if (
        navigatedAway.current ||
        !frame.current ||
        e.source !== frame.current.contentWindow ||
        e.origin !== "null" ||
        r?.jsonrpc !== "2.0"
      )
        return
      const resize =
        r.method === "ui/notifications/size-changed" ||
        r.method === "ui/size-changed"
      const notification = r.id == null
      if (notification ? !resize : !["string", "number"].includes(typeof r.id))
        return
      const reply = (result: unknown) =>
        send({ jsonrpc: "2.0", id: r.id, result })
      const reject = () =>
        !notification &&
        send({
          jsonrpc: "2.0",
          id: r.id,
          error: { code: -32600, message: "Request rejected" },
        })
      try {
        if (
          new TextEncoder().encode(JSON.stringify(r)).length >
          (r.method === "ui/update-model-context" ? 8192 : 65536)
        )
          return reject()
      } catch {
        return reject()
      }
      if (r.method === "ui/initialize") {
        ready.current = true
        reply({
          protocolVersion: "2026-01-26",
          hostInfo: { name: "PicoBot", version: "1.0" },
          hostCapabilities: {
            serverTools: {},
            message: { text: {} },
            updateModelContext: { text: {} },
          },
          hostContext: context(),
        })
        notify("ui/notifications/tool-input", {
          arguments: app?.toolInput || {},
        })
        notify("ui/notifications/tool-result", app?.toolResult || {})
        return
      }
      if (!ready.current || !r.params) return reject()
      switch (r.method) {
        case "ui/notifications/size-changed":
        case "ui/size-changed":
          if (Number.isFinite(r.params.height))
            setHeight(clampHeight(r.params.height, doc.maxHeight))
          if (!notification) reply({})
          return
        case "ui/request-display-mode":
          if (r.params.mode === "fullscreen") expand()
          return reply({ mode: context().displayMode })
        case "tools/call":
        case "ui/message":
        case "ui/update-model-context":
          try {
            if (
              !doc.interactive ||
              pending.current.has(r.id) ||
              pending.current.size >= 16
            )
              return reject()
            const wireId = "rpc-" + ++rpcSequence
            const submitted = dispatch(
              r.method,
              r.method === "tools/call" ? { ...r, id: wireId } : r,
            )
            if (submitted === false) return reject()
            if (r.method !== "tools/call") reply({})
            else
              pending.current.set(r.id, {
                wireId,
                requestId:
                  typeof submitted === "string" ? submitted : undefined,
              })
          } catch {
            reject()
          }
          return
        default:
          reject()
      }
    }
    function response(e: Event) {
      const data = (e as CustomEvent).detail
      if (
        ready.current &&
        data.sessionId === sessionId &&
        data.instanceId === item.instanceId &&
        data.revision === item.revision
      ) {
        for (const [id, request] of pending.current) {
          if (request.wireId !== data.response?.id) continue
          pending.current.delete(id)
          send({ ...data.response, id })
          break
        }
      }
    }
    window.addEventListener("message", receive)
    function failure(e: Event) {
      const { sessionId: owner, requestId } = (e as CustomEvent).detail
      if (owner !== sessionId) return
      for (const [id, request] of pending.current) {
        if (requestId && requestId !== request.requestId) continue
        pending.current.delete(id)
        send({
          jsonrpc: "2.0",
          id,
          error: {
            code: -32000,
            message: requestId ? "Request rejected" : "Disconnected",
          },
        })
      }
    }
    window.addEventListener("pico-mcp-failure", failure)
    window.addEventListener("pico-mcp-response", response)
    return () => {
      observer.disconnect()
      window.removeEventListener("message", receive)
      window.removeEventListener("pico-mcp-failure", failure)
      window.removeEventListener("pico-mcp-response", response)
    }
  }, [item.instanceId, item.revision, app, inline, doc, sessionId])
  return (
    <iframe
      ref={frame}
      title={item.title || "MCP App"}
      sandbox="allow-scripts"
      referrerPolicy="no-referrer"
      className="w-full border-0"
      style={{ height: inline ? clampHeight(height, doc.maxHeight) : "75vh" }}
      onLoad={() => {
        loads.current += 1
        // A second load event on an srcDoc iframe indicates self-navigation;
        // sever the bridge so tool replies never leak via postMessage("*").
        if (loads.current > 1) {
          navigatedAway.current = true
          ready.current = false
          pending.current.clear()
        }
      }}
      srcDoc={
        `<!doctype html><meta http-equiv="Content-Security-Policy" content="${policy}">` +
        doc.source
      }
    />
  )
}
