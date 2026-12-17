(() => {
  const styleEl = document.getElementById('__pico_stream_style')
  const rootEl = document.getElementById('__pico_stream_root')
  let lastGoodMermaid = ''
  let mermaidSeq = 0

  function extractStyles(src) {
    const out = []
    const re = /<style\b[^>]*>([\s\S]*?)(?:<\/style>|$)/gi
    let m
    while ((m = re.exec(src)) !== null) {
      out.push(m[1])
    }
    return out.join('\n')
  }

  function extractBody(src) {
    let s = src
      .replace(/<!doctype[^>]*>/gi, '')
      .replace(/<script\b[^>]*>[\s\S]*?(?:<\/script>|$)/gi, '')
      .replace(/<style\b[^>]*>[\s\S]*?(?:<\/style>|$)/gi, '')
    const bodyMatch = s.match(/<body\b[^>]*>([\s\S]*?)(?:<\/body>|$)/i)
    if (bodyMatch) {
      return bodyMatch[1]
    }
    // Strip unfinished <head>...</head> or head-only tags before <body> starts.
    s = s.replace(/<head\b[^>]*>[\s\S]*?(?:<\/head>|$)/gi, '')
      .replace(/<\/?(?:html|head|meta|title|link)\b[^>]*>/gi, '')
    // Trim a partial unclosed opening tag at the very end so raw "<div cl" doesn't flash.
    const lastLt = s.lastIndexOf('<')
    const lastGt = s.lastIndexOf('>')
    if (lastLt > lastGt) {
      s = s.slice(0, lastLt)
    }
    return s
  }

  function extractSVG(src) {
    const start = src.search(/<svg\b/i)
    if (start < 0) return ''
    let s = src.slice(start).replace(/<script\b[^>]*>[\s\S]*?(?:<\/script>|$)/gi, '')
    const lastLt = s.lastIndexOf('<')
    const lastGt = s.lastIndexOf('>')
    if (lastLt > lastGt) {
      s = s.slice(0, lastLt)
    }
    if (!/<\/svg\s*>/i.test(s)) {
      s += '</svg>'
    }
    return s
  }

  async function applyPatch(patch) {
    if (!patch || !rootEl) return
    const kind = patch.kind || 'html'
    const src = patch.source || ''
    if (kind === 'html') {
      if (styleEl) styleEl.textContent = extractStyles(src)
      const html = extractBody(src)
      if (html.trim() !== '') {
        rootEl.innerHTML = html
      }
      window.__picoMeasure?.()
      return
    }
    if (kind === 'svg') {
      const svg = extractSVG(src)
      if (svg !== '') {
        rootEl.innerHTML = svg
        window.__picoMeasure?.()
      }
      return
    }
    if (kind === 'mermaid') {
      if (!window.mermaid || !src.trim()) return
      try {
        mermaid.initialize({startOnLoad: false, securityLevel: 'strict', theme: picoclaw.theme.dark ? 'dark' : 'default'})
        const id = 'stream_' + (++mermaidSeq)
        const {svg} = await mermaid.render(id, src)
        lastGoodMermaid = svg
        rootEl.innerHTML = svg
        window.__picoMeasure?.()
      } catch (_) {
        if (lastGoodMermaid) {
          rootEl.innerHTML = lastGoodMermaid
        }
      }
    }
  }

  window.mygo?.on('canvas-stream', applyPatch)
  const initial = document.getElementById('__pico_stream_init')
  if (initial && initial.textContent) {
    try { applyPatch(JSON.parse(initial.textContent)) } catch (_) {}
  }
})()
