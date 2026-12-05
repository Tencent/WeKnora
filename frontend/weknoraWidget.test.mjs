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

async function testScheduledRenewal(t, firstFailure, retryResponse) {
  const source = readFileSync(new URL('./public/weknora-widget.js', import.meta.url), 'utf8')
  const body = new FakeElement('body')
  const timers = new Map()
  let nextTimerId = 0
  const posted = []
  let requests = 0
  const authenticated = token => ({ ok: true, json: async () => ({ token, expiresIn: 1800 }) })
  const window = {
    location: { origin: 'https://host.example', href: 'https://host.example/page' },
    addEventListener() {},
    removeEventListener() {},
  }
  const context = vm.createContext({
    window,
    document: { body, currentScript: null, createElement: tag => new FakeElement(tag) },
    URL,
    console: { error() {}, warn() {} },
    setTimeout(fn, delay) {
      timers.set(++nextTimerId, { fn, delay })
      return nextTimerId
    },
    clearTimeout(id) { timers.delete(id) },
    fetch: async () => {
      requests++
      if (requests === 1) return authenticated('ems_initial')
      if (requests === 2) return firstFailure()
      if (requests === 3 && retryResponse) return retryResponse()
      return authenticated('ems_renewed')
    },
  })
  vm.runInContext(source, context)
  const widget = window.WeKnora.init({
    channel: 'channel-1',
    tokenEndpoint: 'https://host.example/embed-token',
    baseUrl: 'https://weknora.example',
  })
  t.after(() => widget.destroy())
  const iframe = body.children[1].children[0]
  iframe.contentWindow.postMessage = (message, origin) => posted.push([message.type, message.token, origin])
  const flush = () => new Promise(resolve => setImmediate(resolve))
  async function runTimer() {
    const entry = timers.entries().next().value
    assert.ok(entry)
    const [id, timer] = entry
    timers.delete(id)
    timer.fn()
    await flush()
  }
  widget.open()
  iframe.dispatch('load')
  await flush()
  assert.deepEqual(posted, [['provide_token', 'ems_initial', 'https://weknora.example']])
  assert.equal(timers.size, 1)
  assert.equal(timers.values().next().value.delay, 1440000)
  await runTimer()
  assert.equal(requests, 2)
  return { timers, runTimer, posted, widget, getRequests: () => requests }
}

for (const [name, fail] of [
  ['HTTP 503', () => ({ ok: false, status: 503 })],
  ['network', () => { throw new TypeError('fetch failed') }],
]) {
  test(`scheduled embed renewal retries once after a transient ${name} failure`, async t => {
    const { timers, runTimer, posted, getRequests } = await testScheduledRenewal(t, fail)
    assert.equal(timers.size, 1)
    assert.equal(timers.values().next().value.delay, 15000)
    await runTimer()
    assert.equal(getRequests(), 3)
    assert.deepEqual(posted.at(-1), ['provide_token', 'ems_renewed', 'https://weknora.example'])
    assert.equal(timers.values().next().value.delay, 1440000)
  })
}

test('scheduled embed renewal does not retry a token endpoint authentication error', async t => {
  const { timers, posted } = await testScheduledRenewal(t, () => ({ ok: false, status: 401 }))
  assert.equal(timers.size, 0)
  assert.equal(posted.length, 1)
})

test('destroying the embed widget clears a scheduled renewal retry', async t => {
  const { timers, widget } = await testScheduledRenewal(t, () => ({ ok: false, status: 503 }))
  assert.equal(timers.size, 1)
  widget.destroy()
  assert.equal(timers.size, 0)
})

test('a failed scheduled retry does not begin an unbounded retry loop', async t => {
  const fail = () => ({ ok: false, status: 503 })
  const { runTimer, timers, posted, getRequests } = await testScheduledRenewal(t, fail, fail)
  await runTimer()
  assert.equal(getRequests(), 3)
  assert.equal(timers.size, 0)
  assert.equal(posted.length, 1)
})
