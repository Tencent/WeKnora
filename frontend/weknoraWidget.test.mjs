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
    this._textContent = ''
    this._innerHTML = ''
    this.type = ''
    this._src = ''
    this.srcAssignments = 0
    this.contentWindow = { postMessage() {} }
  }

  get textContent() { return this._textContent }
  set textContent(value) {
    this._textContent = String(value)
    this._innerHTML = ''
    this.children = []
  }
  get innerHTML() { return this._innerHTML }
  set innerHTML(value) {
    this._innerHTML = String(value)
    this._textContent = ''
    this.children = []
  }
  get firstElementChild() { return this.children[0] || null }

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

function createSandbox(fetchImpl) {
  const source = readFileSync(new URL('./public/weknora-widget.js', import.meta.url), 'utf8')
  const body = new FakeElement('body')
  const document = {
    body,
    currentScript: null,
    createElement: (tagName) => new FakeElement(tagName),
  }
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
    fetch: fetchImpl || (async () => ({ ok: true, json: async () => ({ token: 'ems_test', expiresIn: 1800 }) })),
  })
  vm.runInContext(source, context)
  return { window, body }
}

test('custom launcher icon is rendered while closed and restored after closing', () => {
  const svg = '<svg viewBox="0 0 24 24"><path d="M4 4h16v16H4z" fill="none" stroke="currentColor"/></svg>'

  const svgHost = createSandbox()
  const svgWidget = svgHost.window.WeKnora.init({
    channel: 'channel-1',
    token: 'em_test',
    baseUrl: 'https://weknora.example',
    icon: svg,
  })
  const svgLauncher = svgHost.body.children[0]
  assert.equal(svgLauncher.textContent, '')
  assert.equal(svgLauncher.children.length, 1, 'custom SVG must be rendered inside the launcher')
  assert.equal(svgLauncher.children[0].innerHTML, svg)
  svgWidget.open()
  assert.equal(svgLauncher.textContent, '✕')
  assert.equal(svgLauncher.children.length, 0, 'open state must keep the SDK close glyph')
  svgWidget.close()
  assert.equal(svgLauncher.children[0].innerHTML, svg, 'closing must restore the custom icon')
  svgWidget.destroy()

  const urlHost = createSandbox()
  const urlWidget = urlHost.window.WeKnora.init({
    channel: 'channel-1',
    token: 'em_test',
    baseUrl: 'https://weknora.example',
    icon: 'https://cdn.example/brand-chat.svg',
  })
  const urlLauncher = urlHost.body.children[0]
  assert.equal(urlLauncher.children[0].children[0].src, 'https://cdn.example/brand-chat.svg')
  urlWidget.destroy()

  const defaultHost = createSandbox()
  const defaultWidget = defaultHost.window.WeKnora.init({
    channel: 'channel-1',
    token: 'em_test',
    baseUrl: 'https://weknora.example',
  })
  assert.equal(defaultHost.body.children[0].textContent, '💬', 'missing icon must keep the legacy emoji')
  defaultWidget.destroy()
})

test('token endpoint failures are surfaced to host pages as error events', async () => {
  const host = createSandbox(async () => ({ ok: false, status: 503, json: async () => ({}) }))
  const errors = []
  host.window.WeKnora.on('error', (payload) => errors.push(payload))
  const widget = host.window.WeKnora.init({
    channel: 'channel-1',
    tokenEndpoint: 'https://host.example/embed-token',
    baseUrl: 'https://weknora.example',
  })
  const iframe = host.body.children[1].children[0]
  widget.open()
  iframe.dispatch('load')
  await new Promise((resolve) => setTimeout(resolve, 0))

  assert.equal(errors.length, 1)
  assert.equal(errors[0].type, 'token')
  assert.equal(errors[0].channelId, 'channel-1')
  assert.match(errors[0].message, /HTTP 503/)
  widget.destroy()
})
