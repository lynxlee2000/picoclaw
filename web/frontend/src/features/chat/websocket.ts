import type { PicoMessage } from "@/features/chat/protocol"
import type { ConnectionState } from "@/store/chat"

function reconnectDelay(attempt: number) {
  const delay = Math.min(1000 * 2 ** attempt, 5000)
  return Math.round(delay * (0.75 + Math.random() * 0.5))
}

// Only this socket's owner can reconnect it. Closing or replacing the socket
// makes even an already queued browser event from the old socket harmless.
export function createPicoSocket(
  query: string,
  onMessage: (message: PicoMessage) => void,
  onState: (state: ConnectionState) => void,
) {
  let socket: WebSocket | null = null
  let state: ConnectionState = "disconnected"
  let timer: number | undefined
  let attempts = 0

  function setState(next: ConnectionState) {
    if (state === next) return
    state = next
    onState(next)
  }

  function resetRetry() {
    if (timer !== undefined) window.clearTimeout(timer)
    timer = undefined
    attempts = 0
  }

  function detach() {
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
      attempts = 0
      setState("connected")
    }
    ws.onmessage = (event) => {
      if (socket !== ws) return
      let message: PicoMessage
      try {
        message = JSON.parse(event.data)
      } catch {
        console.warn("Non-JSON message from pico:", event.data)
        return
      }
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
      return socket
    },
    connect,
    reconnect() {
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
