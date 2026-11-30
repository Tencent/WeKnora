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

test('WeKnora.refreshToken resets identity immediately, ignores superseded fetches, and waits for iframe ready', async () => {
  const source = readFileSync(new URL('./public/weknora-widget.js', import.meta.url), 'utf8')
  const body = new FakeElement('body')
  const document = {
    body,
    currentScript: null,
    createElement: (tagName) => new FakeElement(tagName),
  }
  const posted = []
  const messageListeners = []
  const window = {
    location: { origin: 'https://host.example', href: 'https://host.example/page' },
    addEventListener(type, fn) { if (type === 'message') messageListeners.push(fn) },
    removeEventListener(type, fn) {
      if (type !== 'message') return
      const idx = messageListeners.indexOf(fn)
      if (idx >= 0) messageListeners.splice(idx, 1)
    },
  }
  const deferreds = []
  let fetchCalls = 0
  const context = vm.createContext({
    window,
    document,
    URL,
    console,
    setTimeout,
    clearTimeout,
    fetch: () => {
      fetchCalls++
      let resolve
      const promise = new Promise((res) => { resolve = res })
      deferreds.push({ call: fetchCalls, resolve })
      return promise
    },
  })
  vm.runInContext(source, context)

  const widget = window.WeKnora.init({
    channel: 'channel-1',
    tokenEndpoint: 'https://host.example/embed-token',
    baseUrl: 'https://weknora.example',
  })
  const iframe = body.children[1].children[0]
  iframe.contentWindow = {
    postMessage(msg, targetOrigin) {
      posted.push({ msg, targetOrigin })
    },
  }
  const emitFromIframe = (data) => {
    for (const fn of messageListeners.slice()) {
      fn({ source: iframe.contentWindow, origin: 'https://weknora.example', data })
    }
  }

  // 1. Initial open starts fetch #1 (User A), still pending.
  widget.open()
  iframe.dispatch('load')
  assert.equal(fetchCalls, 1)

  // 2. While User A's fetch #1 is STILL in-flight, SPA switches to User B and calls refreshToken().
  let refreshResolved = false
  const refreshPromise = window.WeKnora.refreshToken().then((tok) => {
    refreshResolved = true
    return tok
  })
  // Synchronously posts reset_identity BEFORE fetch #2 resolves and marks iframe not ready.
  assert.equal(widget.isReady(), false)
  assert.equal(posted.at(-1)?.msg.type, 'reset_identity')
  assert.equal(posted.at(-1)?.msg.channel_id, 'channel-1')
  assert.equal(fetchCalls, 2)

  // 3. Stale fetch #1 (User A) resolves late -> MUST be ignored by epoch guard!
  deferreds[0].resolve({ ok: true, json: async () => ({ token: 'ems_user_a_stale', expiresIn: 1800 }) })
  await new Promise((resolve) => setTimeout(resolve, 0))
  assert.equal(posted.some((p) => p.msg.token === 'ems_user_a_stale'), false)
  assert.equal(refreshResolved, false)

  // 4. Stale ready event from User A while User B's fetch #2 is still pending -> MUST be ignored!
  emitFromIframe({ source: 'weknora-embed', type: 'ready', channel_id: 'channel-1' })
  assert.equal(widget.isReady(), false)
  assert.equal(refreshResolved, false)

  // 5. Fetch #2 (User B) resolves -> provide_token posted, refreshToken awaits iframe ready.
  deferreds[1].resolve({ ok: true, json: async () => ({ token: 'ems_user_b', expiresIn: 1800 }) })
  await new Promise((resolve) => setTimeout(resolve, 0))
  assert.equal(posted.at(-1)?.msg.type, 'provide_token')
  assert.equal(posted.at(-1)?.msg.token, 'ems_user_b')
  assert.equal(posted.at(-1)?.targetOrigin, 'https://weknora.example')
  assert.equal(refreshResolved, false, 'refreshToken must wait for iframe ready after reset_identity')

  // 6. Iframe finishes User B bootstrap and emits ready -> refreshToken resolves!
  emitFromIframe({ source: 'weknora-embed', type: 'ready', channel_id: 'channel-1' })
  const nextToken = await refreshPromise
  assert.equal(nextToken, 'ems_user_b')
  assert.equal(widget.isReady(), true)

  // 7. Logout (tokenEndpoint returns 401): reset_identity is STILL posted immediately and promise rejects.
  const logoutPromise = window.WeKnora.refreshToken()
  assert.equal(widget.isReady(), false)
  assert.equal(posted.at(-1)?.msg.type, 'reset_identity')
  deferreds[2].resolve({ ok: false, status: 401, json: async () => ({ error: 'unauthorized' }) })
  await assert.rejects(logoutPromise, /HTTP 401/)
  assert.equal(widget.isReady(), false)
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
