((theme, token, maxHeight) => {
  const inline = maxHeight > 0
  const nativeFetch = window.fetch.bind(window)
  const { stringify, parse } = JSON
  const listeners = new Set()
  const post = async (path, body) => {
    const response = await nativeFetch(path, {
      method: 'POST',
      body: stringify({...body, token})
    })
    if (!response.ok) throw new Error('Canvas request failed: ' + response.status)
  }
  let reported = false
  const report = reason => {
    if (reported) return
    reported = true
    const message = String(reason?.message || reason || 'Runtime error').slice(0, 1000)
    post('/_pico/error', {message}).catch(() => {})
  }
  window.addEventListener('error', event => report(event.error || event.message))
  window.addEventListener('unhandledrejection', event => report(event.reason))
  window.mygo?.on('canvas-theme', next => {
    theme = next
    document.documentElement.style.colorScheme = next.dark ? "dark" : "light"
    for (const [key, value] of Object.entries(next.vars)) {
      document.documentElement.style.setProperty(key, value)
    }
    for (const callback of listeners) callback(next)
  })
  window.picoclaw = Object.freeze({
    get displayMode() { return inline ? 'inline' : theme.fullscreen ? 'fullscreen' : 'stage' },
    requestExpand: () => post('/_pico/expand', {}),
    saveState(obj) { try { sessionStorage.setItem('pico:'+location.host, stringify(obj)) } catch {} },
    loadState() { try { return parse(sessionStorage.getItem('pico:'+location.host)) } catch { return null } },
    reportError: report,
    get theme() { return theme },
    onThemeChange(callback) {
      listeners.add(callback)
      return () => listeners.delete(callback)
    },
    sendAction: (name, payload, userMessage) => post('/_pico/action', {name, payload, userMessage}),
    copyText: text => {
      if (navigator.userActivation && !navigator.userActivation.isActive) {
        return Promise.reject(new Error('Clipboard write requires user activation'))
      }
      return post('/_pico/action', {copy: String(text)})
    }
  })
  if (inline) {
    let lastHeight = 0
    let scheduled = false
    const measure = () => {
      scheduled = false
      const body = document.body
      const root = document.documentElement
      if (!body || !root) return
      // The auto-sized root box includes collapsed body margins. Its scrollHeight has a viewport floor.
      const rect = root.getBoundingClientRect()
      let height = rect.height
      for (const child of body.children) {
        if (getComputedStyle(child).position === 'absolute') {
          height = Math.max(height, child.getBoundingClientRect().bottom - rect.top)
        }
      }
      const h = Math.max(120, Math.min(maxHeight, Math.round(height)))
      if (Math.abs(h - lastHeight) >= 2) {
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
      if (typeof ResizeObserver !== 'undefined') {
        const observer = new ResizeObserver(schedule)
        observer.observe(document.documentElement)
        observer.observe(document.body)
      }
      new MutationObserver(schedule).observe(document.body, {
        childList: true, subtree: true, attributes: true, characterData: true
      })
    })
    window.addEventListener('load', schedule)
    window.addEventListener('toggle', schedule, true)
    window.addEventListener('transitionend', schedule, true)
    window.__picoMeasure = schedule
  }
})
