import type { ConnectionState } from "@/store/chat"

import { type StreamFrame, clientHello, protocolVersion } from "./agui-protocol"

function reconnectDelay(attempt: number) {
  const delay = Math.min(1000 * 2 ** attempt, 5000)
  return Math.round(delay * (0.75 + Math.random() * 0.5))
}

// Only this socket's owner can reconnect it. Closing or replacing the socket
// makes even an already queued browser event from the old socket harmless.
export function createPicoSocket(
  query: string,
  onMessage: (message: StreamFrame) => void,
  onState: (state: ConnectionState, activeSurfaceIds?: string[]) => void,
) {
  let socket: WebSocket | null = null
  let state: ConnectionState = "disconnected"
  let timer: number | undefined
  let handshakeTimer: number | undefined
  let attempts = 0
  // A successful hello alone does not mean the snapshot repaired the gap.
  let resyncs = 0
  let connectedAt = 0

  function clearHandshakeTimer() {
    if (handshakeTimer !== undefined) window.clearTimeout(handshakeTimer)
    handshakeTimer = undefined
  }

  function setState(next: ConnectionState, activeSurfaceIds?: string[]) {
    if (state === next) return
    state = next
    onState(next, activeSurfaceIds)
  }

  function resetRetry() {
    if (timer !== undefined) window.clearTimeout(timer)
    timer = undefined
    attempts = 0
  }

  function detach() {
    clearHandshakeTimer()
    const previous = socket
    socket = null
    if (!previous) return
    previous.onopen = null
    previous.onmessage = null
    previous.onclose = null
    previous.onerror = null
    if (previous.readyState < WebSocket.CLOSING) previous.close()
  }

  function retry(reason: "disconnected" | "error") {
    detach()
    timer = window.setTimeout(() => {
      timer = undefined
      connect()
    }, reconnectDelay(attempts++))
    setState(reason)
  }

  function connect() {
    if (
      timer !== undefined ||
      (socket && socket.readyState < WebSocket.CLOSING)
    )
      return
    detach()
    const scheme = window.location.protocol === "https:" ? "wss:" : "ws:"
    let ws: WebSocket
    try {
      ws = new WebSocket(`${scheme}//${window.location.host}/pico/ws?${query}`)
    } catch (error) {
      console.error("Failed to connect to pico:", error)
      retry("error")
      return
    }
    socket = ws
    ws.onopen = () => {
      if (socket !== ws) return
      clearHandshakeTimer()
      handshakeTimer = window.setTimeout(() => {
        if (socket === ws && state !== "connected") retry("error")
      }, 10_000)
      try {
        ws.send(
          JSON.stringify(
            clientHello(new URLSearchParams(query).get("all_sessions") === "1"),
          ),
        )
      } catch {
        retry("error")
      }
    }
    ws.onmessage = (event) => {
      if (socket !== ws) return
      let message: StreamFrame
      try {
        const packet = JSON.parse(event.data)
        message = packet?.type === "session.update" ? packet.event : packet
        if (
          packet?.type === "session.update" &&
          (!/^[A-Z]/.test(message?.type) || message.type.startsWith("RUN_"))
        )
          return
      } catch {
        console.warn("Non-JSON message from pico:", event.data)
        return
      }
      if (!message || typeof message.type !== "string") return
      if (state !== "connected") {
        if (
          message.type !== "server.hello" ||
          message.payload?.protocol_version !== protocolVersion
        ) {
          retry("error")
          return
        }
        clearHandshakeTimer()
        connectedAt = Date.now()
        attempts = 0
        setState("connected", message.payload.activeSurfaceIds)
        return
      }
      if (/^[A-Z]/.test(message.type)) {
        if ("payload" in message) return
      } else if (
        message.type !== "pong" &&
        (!("payload" in message) ||
          !message.payload ||
          typeof message.payload !== "object")
      )
        return
      onMessage(message)
    }
    ws.onclose = () => {
      if (socket === ws) retry("disconnected")
    }
    ws.onerror = () => {
      if (socket === ws) retry("error")
    }
    setState("connecting")
  }

  return {
    get state() {
      return state
    },
    get current() {
      return state === "connected" ? socket : null
    },
    connect,
    forceReconnect() {
      if (!socket || timer !== undefined) return
      if (Date.now() - connectedAt > 30_000) resyncs = 0
      if (resyncs >= 4) {
        detach()
        setState("error")
        return
      }
      attempts = resyncs++
      retry("disconnected")
    },
    reconnect() {
      if (!socket) resyncs = 0
      resetRetry()
      connect()
    },
    close() {
      resetRetry()
      detach()
      setState("disconnected")
    },
  }
}
