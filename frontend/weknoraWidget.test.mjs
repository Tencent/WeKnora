import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import vm from 'node:vm'

class FakeElement {
  constructor(tagName) {
    this.tagName = tagName
    this.attributes = new Map()
    this.children = []
    this.listeners = new Map()
    this.parentNode = null
    this.style = {}
    this.textContent = ''
    this.type = ''
    this._src = ''
    this.srcAssignments = 0
    this.contentWindow = { postMessage() {} }
  }

  get src() { return this._src }
  set src(value) {
    this._src = value
    this.srcAssignments++
  }

  setAttribute(name, value) { this.attributes.set(name, value) }
  getAttribute(name) { return this.attributes.get(name) ?? null }
  appendChild(child) {
    child.parentNode = this
    this.children.push(child)
    return child
  }
  removeChild(child) {
    this.children = this.children.filter((entry) => entry !== child)
    child.parentNode = null
  }
  addEventListener(type, listener) {
    const listeners = this.listeners.get(type) ?? []
    listeners.push(listener)
    this.listeners.set(type, listeners)
  }
  dispatch(type) {
    for (const listener of this.listeners.get(type) ?? []) listener()
  }
}

test('embed iframe and token endpoint stay idle until the widget opens', async () => {
  const source = readFileSync(new URL('./public/weknora-widget.js', import.meta.url), 'utf8')
  const body = new FakeElement('body')
  const document = {
    body,
    currentScript: null,
    createElement: (tagName) => new FakeElement(tagName),
  }
  let fetchCalls = 0
  const window = {
    location: { origin: 'https://host.example', href: 'https://host.example/page' },
    addEventListener() {},
    removeEventListener() {},
  }
  const context = vm.createContext({
    window,
    document,
    URL,
    console,
    setTimeout,
    clearTimeout,
    fetch: async () => {
      fetchCalls++
      return { ok: true, json: async () => ({ token: 'ems_test', expiresIn: 1800 }) }
    },
  })
  vm.runInContext(source, context)

  const widget = window.WeKnora.init({
    channel: 'channel-1',
    tokenEndpoint: 'https://host.example/embed-token',
    baseUrl: 'https://weknora.example',
  })
  const panel = body.children[1]
  const iframe = panel.children[0]

  assert.equal(iframe.src, '')
  iframe.dispatch('load')
  await Promise.resolve()
  assert.equal(fetchCalls, 0)

  widget.open()
  assert.equal(iframe.src, 'https://weknora.example/embed/channel-1')
  assert.equal(iframe.srcAssignments, 1)
  iframe.dispatch('load')
  await new Promise((resolve) => setTimeout(resolve, 0))
  assert.equal(fetchCalls, 1)
  widget.close()
  widget.open()
  assert.equal(iframe.srcAssignments, 1)
  widget.destroy()
})

// Shared sandbox for host-payload queue tests: records every postMessage the
// widget delivers to the iframe and lets tests dispatch embed → host messages.
function createWidgetHarness({ manualTimers = false } = {}) {
  const source = readFileSync(new URL('./public/weknora-widget.js', import.meta.url), 'utf8')
  const body = new FakeElement('body')
  const document = {
    body,
    currentScript: null,
    createElement: (tagName) => new FakeElement(tagName),
  }
  const windowListeners = new Map()
  const posted = []
  const timerQueue = []
  const window = {
    location: { origin: 'https://host.example', href: 'https://host.example/page' },
    addEventListener(type, listener) {
      const listeners = windowListeners.get(type) ?? []
      listeners.push(listener)
      windowListeners.set(type, listeners)
    },
    removeEventListener() {},
  }
  const context = vm.createContext({
    window,
    document,
    URL,
    console,
    setTimeout: manualTimers ? (fn) => { timerQueue.push(fn); return timerQueue.length } : setTimeout,
    clearTimeout,
    fetch: async () => { throw new Error('static-token mode must not fetch') },
  })
  vm.runInContext(source, context)
  const widget = window.WeKnora.init({
    channel: 'channel-1',
    token: 'em_publish',
    baseUrl: 'https://weknora.example',
  })
  const iframe = body.children[1].children[0]
  iframe.contentWindow = { postMessage: (msg, origin) => posted.push({ msg, origin }) }
  const dispatchEmbedMessage = (data) => {
    for (const listener of windowListeners.get('message') ?? []) {
      listener({ source: iframe.contentWindow, origin: 'https://weknora.example', data })
    }
  }
  return { widget, iframe, posted, dispatchEmbedMessage, timerQueue }
}

test('host payloads queue before ready and flush in order once ready', () => {
  const { widget, iframe, posted, dispatchEmbedMessage } = createWidgetHarness()

  widget.setContext({ userId: 'u_123' })
  widget.setLocale('en-US')
  widget.openWithQuery('如何重置密码？')

  // First open starts the lazy load, but nothing may be posted to the
  // still-booting embed document — it would be dropped silently.
  assert.equal(iframe.src, 'https://weknora.example/embed/channel-1')
  assert.deepEqual(posted, [])

  dispatchEmbedMessage({ source: 'weknora-embed', type: 'ready', channel_id: 'channel-1' })

  assert.deepEqual(posted.map((entry) => entry.msg.type), ['set_context', 'set_locale', 'open_with_query'])
  assert.ok(posted.every((entry) => entry.origin === 'https://weknora.example'))
  assert.equal(posted[0].msg.payload.userId, 'u_123')
  assert.equal(posted[2].msg.payload.query, '如何重置密码？')
  assert.equal(widget.isReady(), true)

  // After ready, payloads are delivered immediately without queueing.
  widget.setContext({ userId: 'u_456' })
  assert.equal(posted.length, 4)
  assert.equal(posted[3].msg.type, 'set_context')
})

test('open_with_query survives embed cold starts beyond the old 2s polling budget', () => {
  const { widget, posted, dispatchEmbedMessage, timerQueue } = createWidgetHarness({ manualTimers: true })

  widget.openWithQuery('如何重置密码？')

  // Let more than the old 20 × 100ms polling budget elapse while the embed
  // page is still downloading/booting; the query must not be dropped.
  for (let i = 0; i < 25; i++) {
    for (const fn of timerQueue.splice(0)) fn()
  }
  assert.deepEqual(posted, [])

  dispatchEmbedMessage({ source: 'weknora-embed', type: 'ready', channel_id: 'channel-1' })

  assert.deepEqual(posted.map((entry) => entry.msg.type), ['open_with_query'])
  assert.equal(posted[0].msg.payload.query, '如何重置密码？')
})
