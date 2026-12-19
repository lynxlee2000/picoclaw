(() => {
  const styleEl = document.getElementById('__pico_stream_style')
  const rootEl = document.getElementById('__pico_stream_root')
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

  function renderFragment(markup) {
    const template = document.createElement('template')
    template.innerHTML = markup
    for (const el of template.content.querySelectorAll('*')) {
      if (/^(script|iframe|frame|frameset|object|embed|base|link|meta|template|foreignObject|animate.*|set|use)$/i.test(el.localName)) {
        el.remove()
        continue
      }
      for (const attr of Array.from(el.attributes)) {
        const value = attr.value.replace(/[\u0000-\u0020]+/g, '')
        if (/^(on|srcdoc$|nonce$)/i.test(attr.localName) || /^(java|vb)script:/i.test(value)) {
          el.removeAttributeNode(attr)
        }
      }
    }
    rootEl.replaceChildren(template.content)
  }

  async function applyPatch(patch) {
    if (!patch || !rootEl) return
    const kind = patch.kind || 'html'
    const src = patch.source || ''
    if (kind === 'html') {
      if (styleEl) styleEl.textContent = extractStyles(src)
      const html = extractBody(src)
      if (html.trim() !== '') {
        renderFragment(html)
      }
      window.__picoMeasure?.()
      return
    }
    if (kind === 'svg') {
      const svg = extractSVG(src)
      if (svg !== '') {
        renderFragment(svg)
        window.__picoMeasure?.()
      }
      return
    }
    if (kind === 'mermaid') {
      if (!window.mermaid || !src.trim()) return
      try {
        mermaid.initialize({startOnLoad: false, htmlLabels: false, securityLevel: 'strict', theme: picoclaw.theme.dark ? 'dark' : 'default'})
        const seq = ++mermaidSeq
        const id = 'stream_' + seq
        const {svg} = await mermaid.render(id, src)
        if (seq !== mermaidSeq) return
        renderFragment(svg)
        window.__picoMeasure?.()
      } catch (_) {
        // Keep the last complete diagram while the source is incomplete.
      }
    }
  }

  let pending, timer
  let last = -Infinity
  function flush() {
    timer = undefined
    last = performance.now()
    applyPatch(pending)
    pending = undefined
  }
  window.mygo?.on('canvas-stream', patch => {
    pending = patch
    if (timer !== undefined) return
    const delay = 140 - (performance.now() - last)
    if (delay <= 0) flush()
    else timer = setTimeout(flush, delay)
  })
  const initial = document.getElementById('__pico_stream_init')
  if (initial && initial.textContent) {
    try { applyPatch(JSON.parse(initial.textContent)) } catch (_) {}
  }
})()
