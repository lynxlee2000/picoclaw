(async () => {
  const source = document.querySelector('textarea').value
  const main = document.querySelector('main')
  let scale = 1, x = 0, y = 0, drag
  function draw() { main.style.transform = `translate(${x}px,${y}px) scale(${scale})` }
  function zoom(n) { scale = Math.max(.1, Math.min(16, scale*n)); draw() }
  const [minus, plus, grid, reset] = document.querySelectorAll('button')
  minus.onclick = () => zoom(.8)
  plus.onclick = () => zoom(1.25)
  grid.onclick = () => document.body.classList.toggle('grid')
  reset.onclick = () => { scale = 1; x = y = 0; draw() }
  window.onwheel = e => zoom(e.deltaY > 0 ? .9 : 1.1)
  main.onpointerdown = e => { main.setPointerCapture(e.pointerId); drag = [e.clientX-x,e.clientY-y] }
  main.onpointermove = e => { if (drag) { x=e.clientX-drag[0]; y=e.clientY-drag[1]; draw() } }
  main.onlostpointercapture = () => { drag = null }
  if (!window.mermaid) { main.innerHTML = source; return }
  async function render({dark}) {
    mermaid.initialize({startOnLoad:false,securityLevel:'strict',theme:dark?'dark':'default'})
    try { main.innerHTML = (await mermaid.render('chart',source)).svg }
    catch (err) { main.textContent = String(err) }
  }
  picoclaw.onThemeChange(render)
  await render(picoclaw.theme)
})()
