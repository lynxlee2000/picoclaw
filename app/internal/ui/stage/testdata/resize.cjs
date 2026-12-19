const assert = require('node:assert/strict')
const events = {}, reports = [], frames = []
let content = 434, viewport = 340
const root = {
  getBoundingClientRect: () => ({top: 0, height: content}),
  get scrollHeight() { return Math.max(content, viewport) }
}
class Observer {
  constructor(callback) { this.callback = callback }
  observe(target) { target[this.constructor.name] = this.callback }
}
const body = {children: []}
require('node:vm').runInNewContext(require('node:fs').readFileSync(0, 'utf8'), {
  document: {body, documentElement: root},
  window: {
    addEventListener(name, callback) { events[name] = callback },
    fetch(path, options) {
      assert.equal(path, '/_pico/resize')
      viewport = JSON.parse(options.body).height
      reports.push(viewport)
      return {ok: true}
    }
  },
  ResizeObserver: class ResizeObserver extends Observer {},
  MutationObserver: class MutationObserver extends Observer {},
  requestAnimationFrame: callback => frames.push(callback)
})

function frame(height, trigger) {
  content = height
  trigger()
  body.ResizeObserver()
  assert.equal(frames.length, 1)
  frames.shift()()
  assert.equal(frames.length, 0)
}
frame(434, events.DOMContentLoaded)
frame(645, body.MutationObserver)
frame(813, events.toggle)
frame(860, events.transitionend)
frame(645, events.toggle)
frame(434, body.MutationObserver)
frame(435, body.ResizeObserver)
frame(32, body.MutationObserver)
assert.deepEqual(reports, [434, 645, 650, 645, 434, 120])
