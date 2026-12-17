((theme, token, inline) => {
  const listeners = new Set()
  const post = async (path, body) => {
    const response = await fetch(path, {
      method: 'POST',
      body: JSON.stringify({...body, token})
    })
    if (!response.ok) throw new Error('Canvas request failed: ' + response.status)
  }
  window.mygo?.on('canvas-theme', next => {
    theme = next
    for (const [key, value] of Object.entries(next.vars)) {
      document.documentElement.style.setProperty(key, value)
    }
    for (const callback of listeners) callback(next)
  })
  window.picoclaw = Object.freeze({
    get theme() { return theme },
    onThemeChange(callback) {
      listeners.add(callback)
      return () => listeners.delete(callback)
    },
    sendAction: (name, payload, userMessage) => post('/_pico/action', {name, payload, userMessage}),
    copyText: text => post('/_pico/action', {copy: String(text)})
  })
  if (inline) {
    let lastHeight = 0
    let scheduled = false
    const measure = () => {
      scheduled = false
      const body = document.body
      const root = document.documentElement
      if (!body || !root) return
      const h = Math.ceil(Math.max(body.scrollHeight, body.offsetHeight, root.scrollHeight))
      if (h >= 80 && Math.abs(h - lastHeight) >= 4) {
        lastHeight = h
        post('/_pico/resize', {height: h}).catch(() => {})
      }
    }
    const schedule = () => {
      if (scheduled) return
      scheduled = true
      requestAnimationFrame(measure)
    }
    window.addEventListener('DOMContentLoaded', () => {
      schedule()
      if (typeof ResizeObserver !== 'undefined' && document.body) {
        new ResizeObserver(schedule).observe(document.body)
      }
    })
    window.addEventListener('load', () => {
      schedule()
      setTimeout(measure, 120)
    })
    window.__picoMeasure = schedule
  }
})
