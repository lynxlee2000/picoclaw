((theme, displayMode, nonce) => {
  const listeners = new Set()
  const post = (type, body = {}) =>
    parent.postMessage({ pico: true, nonce, type, ...body }, "*")
  function apply(next) {
    theme = next
    document.documentElement.style.colorScheme = theme.dark ? "dark" : "light"
    for (const [key, value] of Object.entries(theme.vars))
      document.documentElement.style.setProperty(key, value)
    for (const fn of listeners) fn(theme)
  }
  apply(theme)
  addEventListener("message", (e) => {
    if (e.source === parent && e.data?.type === "pico-theme")
      apply(e.data.theme)
  })
  let state = null
  let reported = false
  const reportError = (err) => {
    if (reported) return
    reported = true
    post("error", { message: String(err?.message ?? err).slice(0, 1000) })
  }
  window.picoclaw = Object.freeze({
    get theme() {
      return theme
    },
    displayMode,
    onThemeChange(fn) {
      listeners.add(fn)
      return () => listeners.delete(fn)
    },
    async sendAction(name, payload, userMessage) {
      post("action", { name, payload, userMessage })
    },
    async requestExpand() {
      post("expand")
    },
    async copyText(text) {
      if (navigator.userActivation && !navigator.userActivation.isActive)
        throw new Error("Clipboard write requires user activation")
      post("copy", { text: String(text) })
    },
    saveState(value) {
      state = structuredClone(value)
    },
    loadState() {
      return structuredClone(state)
    },
    reportError,
  })
  addEventListener("error", (e) => reportError(e.message))
  addEventListener("unhandledrejection", (e) => reportError(e.reason))
  if (displayMode === "inline") {
    let lastHeight = 0
    let scheduled = false
    const measure = () => {
      scheduled = false
      const body = document.body
      const root = document.documentElement
      if (!body || !root) return
      const h = Math.ceil(
        Math.max(body.scrollHeight, body.offsetHeight, root.scrollHeight),
      )
      if (h >= 80 && Math.abs(h - lastHeight) >= 4) {
        lastHeight = h
        post("resize", { height: h })
      }
    }
    const schedule = () => {
      if (scheduled) return
      scheduled = true
      requestAnimationFrame(measure)
    }
    addEventListener("DOMContentLoaded", () => {
      schedule()
      if (typeof ResizeObserver !== "undefined" && document.body)
        new ResizeObserver(schedule).observe(document.body)
    })
    addEventListener("load", () => {
      schedule()
      setTimeout(measure, 120)
    })
  }
})
