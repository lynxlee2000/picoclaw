((app, token, theme, inline) => {
  const nativeFetch = window.fetch.bind(window)
  const { stringify } = JSON
  const MAX_PENDING = 16
  const pageId = Math.random().toString(36).slice(2, 10)
  let seq = 0
  const pending = new Map()
  const frameEl = () => document.getElementById('__pico_app')
  const targetWindow = () => frameEl()?.contentWindow || null
  const post = message => {
    const win = targetWindow()
    if (win) win.postMessage(message, '*')
  }
  const notify = (method, params) => post({jsonrpc:'2.0', method, params})
  const context = () => ({
    theme: theme.dark ? 'dark' : 'light',
    displayMode: inline ? 'inline' : 'fullscreen',
    availableDisplayModes: ['inline','fullscreen']
  })
  const failAllPending = reason => {
    for (const [, appId] of pending) {
      post({jsonrpc:'2.0', id:appId, error:{code:-32000, message:reason}})
    }
    pending.clear()
  }
  let ready = false
  window.mygo?.on('canvas-theme', next => {
    theme = next
    if (ready) notify('ui/notifications/host-context-changed', context())
  })
  window.mygo?.on('mcp-response', msg => {
    if (!msg || typeof msg !== 'object') return
    const wireId = msg.id
    if (!pending.has(wireId)) return
    const appId = pending.get(wireId)
    pending.delete(wireId)
    post({...msg, id: appId})
  })
  window.addEventListener('pagehide', () => failAllPending('Page closed'))
  window.addEventListener('message', async e => {
    const win = targetWindow()
    if (!win || e.source !== win) return
    const r = e.data
    if (r?.jsonrpc !== '2.0' || !r.method) return
    const notification = r.id == null
    if (notification && r.method !== 'ui/size-changed' && r.method !== 'ui/notifications/size-changed') return
    const reply = result => post({jsonrpc:'2.0', id:r.id, result})
    if (r.method === 'ui/initialize') {
      ready = true
      reply({protocolVersion:'2026-01-26',hostInfo:{name:'PicoBot',version:'1.0'},
        hostCapabilities:{serverTools:{},message:{text:{}},updateModelContext:{text:{}}},hostContext:context()})
      notify('ui/notifications/tool-input',{arguments:app.toolInput || {}})
      notify('ui/notifications/tool-result',app.toolResult || {})
      return
    }
    if (!ready) {
      if (!notification) post({jsonrpc:'2.0',id:r.id,error:{code:-32600,message:'Not initialized'}})
      return
    }
    let wireReq = r
    let wireId = null
    if (!notification && r.method === 'tools/call') {
      if (pending.size >= MAX_PENDING) {
        post({jsonrpc:'2.0',id:r.id,error:{code:-32000,message:'Too many pending requests'}})
        return
      }
      wireId = 'pico-' + pageId + '-' + (++seq)
      pending.set(wireId, r.id)
      wireReq = {...r, id: wireId}
    }
    try {
      const response = await nativeFetch('/_pico/mcp-rpc',{method:'POST',headers:{'X-Pico-Token':token},body:stringify(wireReq)})
      if (!response.ok) throw Error()
      if (!notification && r.method !== 'tools/call') reply(r.method === 'ui/request-display-mode' ? {mode:context().displayMode} : {})
    } catch {
      if (wireId !== null) pending.delete(wireId)
      if (!notification) post({jsonrpc:'2.0',id:r.id,error:{code:-32600,message:'Request rejected'}})
    }
  })
})
