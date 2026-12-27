import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'

const WIDGET_SOURCE = readFileSync(
  new URL('../../../public/weknora-widget.js', import.meta.url),
  'utf8',
)

interface PostedMessage {
  data: any
  targetOrigin: string
}

interface FakeElement {
  tagName: string
  type: string
  src: string
  textContent: string
  style: Record<string, string>
  attrs: Record<string, string>
  children: FakeElement[]
  parentNode: FakeElement | null
  contentWindow?: { postMessage: (data: any, targetOrigin: string) => void }
  setAttribute: (name: string, value: string) => void
  getAttribute: (name: string) => string | null
  appendChild: (child: FakeElement) => FakeElement
  removeChild: (child: FakeElement) => FakeElement
  addEventListener: (event: string, fn: (...args: any[]) => void) => void
  dispatch: (event: string, payload?: any) => void
}

function createFakeElement(tag: string, posted: PostedMessage[]): FakeElement {
  const listeners = new Map<string, Array<(...args: any[]) => void>>()
  const el: FakeElement = {
    tagName: tag.toUpperCase(),
    type: '',
    src: '',
    textContent: '',
    style: { cssText: '', display: '', opacity: '' },
    attrs: {},
    children: [],
    parentNode: null,
    setAttribute(name: string, value: string) {
      this.attrs[name] = String(value)
    },
    getAttribute(name: string) {
      return Object.prototype.hasOwnProperty.call(this.attrs, name) ? this.attrs[name] : null
    },
    appendChild(child: FakeElement) {
      child.parentNode = this
      this.children.push(child)
      return child
    },
    removeChild(child: FakeElement) {
      const idx = this.children.indexOf(child)
      if (idx >= 0) this.children.splice(idx, 1)
      child.parentNode = null
      return child
    },
    addEventListener(event: string, fn: (...args: any[]) => void) {
      if (!listeners.has(event)) listeners.set(event, [])
      listeners.get(event)!.push(fn)
    },
    dispatch(event: string, payload?: any) {
      for (const fn of (listeners.get(event) || []).slice()) {
        fn(payload || { type: event })
      }
    },
  }
  if (tag.toLowerCase() === 'iframe') {
    el.contentWindow = {
      postMessage(data: any, targetOrigin: string) {
        // Structured clone mirrors browser postMessage and normalizes VM realm prototypes.
        posted.push({ data: JSON.parse(JSON.stringify(data)), targetOrigin })
      },
    }
  }
  return el
}

function createWidgetHarness(fetchImpl?: (url: string, init?: any) => Promise<any>) {
  const posted: PostedMessage[] = []
  const createdElements: FakeElement[] = []
  const windowListeners = new Map<string, Array<(e: any) => void>>()
  const body = createFakeElement('body', posted)
  const warnings: string[] = []
  const errors: string[] = []

  const fakeWindow: any = {
    location: { origin: 'https://host.example', href: 'https://host.example/app' },
    URL,
    console: {
      warn: (...args: any[]) => warnings.push(args.join(' ')),
      error: (...args: any[]) => errors.push(args.join(' ')),
      log: () => {},
    },
    setTimeout,
    clearTimeout,
    fetch: fetchImpl || (async () => ({ ok: false, status: 500, json: async () => ({}) })),
    addEventListener(event: string, fn: (e: any) => void) {
      if (!windowListeners.has(event)) windowListeners.set(event, [])
      windowListeners.get(event)!.push(fn)
    },
    removeEventListener(event: string, fn: (e: any) => void) {
      const list = windowListeners.get(event)
      if (!list) return
      const idx = list.indexOf(fn)
      if (idx >= 0) list.splice(idx, 1)
    },
  }
  fakeWindow.window = fakeWindow
  fakeWindow.document = {
    currentScript: null,
    body,
    createElement(tag: string) {
      const el = createFakeElement(tag, posted)
      createdElements.push(el)
      return el
    },
  }

  runInNewContext(WIDGET_SOURCE, fakeWindow)

  const getIframe = () => {
    const iframes = createdElements.filter((el) => el.tagName === 'IFRAME')
    return iframes[iframes.length - 1]
  }

  const sendFromIframe = (
    data: Record<string, unknown>,
    opts: { origin?: string; iframe?: FakeElement } = {},
  ) => {
    const frame = opts.iframe || getIframe()
    const event = {
      source: frame?.contentWindow,
      origin: opts.origin ?? 'https://embed.example',
      data: { source: 'weknora-embed', channel_id: 'ch-1', ...data },
    }
    for (const fn of (windowListeners.get('message') || []).slice()) {
      fn(event)
    }
  }

  return {
    WeKnora: fakeWindow.WeKnora as any,
    posted,
    body,
    warnings,
    errors,
    windowListeners,
    getIframe,
    sendFromIframe,
  }
}

const flushMicrotasks = async () => {
  for (let i = 0; i < 6; i++) {
    await new Promise((resolve) => setImmediate(resolve))
  }
}

test('built-in iframe sandboxes allow artifact downloads without overriding host policies', (t) => {
  const h = createWidgetHarness()
  t.after(() => h.WeKnora.destroy())
  const options = { channel: 'ch-1', token: 'em_static_tok', baseUrl: 'https://embed.example' }

  h.WeKnora.init(options)
  assert.ok(h.getIframe().getAttribute('sandbox')?.split(/\s+/).includes('allow-downloads'))

  const sameOrigin = { ...options, baseUrl: 'https://host.example' }
  h.WeKnora.init(sameOrigin)
  assert.equal(h.getIframe().getAttribute('sandbox'), null)
  h.WeKnora.init({ ...sameOrigin, sandbox: true })
  assert.ok(h.getIframe().getAttribute('sandbox')?.split(/\s+/).includes('allow-downloads'))

  const custom = 'allow-scripts allow-same-origin'
  h.WeKnora.init({ ...options, sandbox: custom })
  assert.equal(h.getIframe().getAttribute('sandbox'), custom)
})

test('weak-network cold start (>2.5s before ready) delivers setLocale, setContext, and openWithQuery in FIFO order without dropping', async (t) => {
  const h = createWidgetHarness()
  t.after(() => h.WeKnora.destroy())
  const readyEvents: any[] = []
  h.WeKnora.on('ready', (e: any) => readyEvents.push(e))

  const widget = h.WeKnora.init({
    channel: 'ch-1',
    token: 'em_static_tok',
    baseUrl: 'https://embed.example',
  })

  // Host configures locale + context and triggers openWithQuery before iframe even starts loading.
  h.WeKnora.setLocale('zh-CN')
  h.WeKnora.setContext({ page: '/billing', userName: '测试用户' })
  h.WeKnora.openWithQuery('首条提问：如何重置密码？')

  assert.equal(widget.isOpen(), true)
  assert.equal(widget.isReady(), false)
  assert.equal(h.getIframe().src, 'https://embed.example/embed/ch-1')
  assert.equal(h.posted.length, 0, 'nothing should be posted before iframe boots')

  // Simulate >2.5s weak-network iframe load delay (exceeding the legacy 2s polling timeout).
  await new Promise((resolve) => setTimeout(resolve, 2600))
  assert.equal(h.warnings.length, 0, 'must not time out or warn after 2s')
  assert.equal(h.posted.length, 0)

  // Iframe finishes booting and requests token.
  h.sendFromIframe({ type: 'bootstrap_request' })
  await flushMicrotasks()

  assert.equal(h.posted.length, 1)
  assert.equal(h.posted[0].targetOrigin, 'https://embed.example')
  assert.deepEqual(h.posted[0].data, {
    source: 'weknora-host',
    type: 'provide_token',
    token: 'em_static_tok',
    channel_id: 'ch-1',
    epoch: 1,
  })

  // Iframe finishes bootstrap and acknowledges ready with matching epoch.
  h.sendFromIframe({ type: 'ready', epoch: 1 })
  assert.equal(widget.isReady(), true)
  assert.equal(readyEvents.length, 1)

  assert.deepEqual(
    h.posted.slice(1).map((m) => [m.data.type, m.data.payload]),
    [
      ['set_locale', { locale: 'zh-CN' }],
      ['set_context', { page: '/billing', userName: '测试用户' }],
      ['open_with_query', { query: '首条提问：如何重置密码？' }],
    ],
  )
})

test('preserves strict FIFO ordering across multiple openWithQuery calls and merges adjacent setContext calls', async (t) => {
  const h = createWidgetHarness()
  t.after(() => h.WeKnora.destroy())
  h.WeKnora.init({
    channel: 'ch-1',
    token: 'em_tok',
    baseUrl: 'https://embed.example',
  })

  h.WeKnora.setLocale('en-US')
  h.WeKnora.setLocale('ja-JP')
  h.WeKnora.setContext({ step: 1 })
  h.WeKnora.setContext({ plan: 'pro' })
  h.WeKnora.openWithQuery('First question')
  h.WeKnora.setContext({ step: 2 })
  h.WeKnora.openWithQuery('Second question')

  h.sendFromIframe({ type: 'bootstrap_request' })
  await flushMicrotasks()
  h.sendFromIframe({ type: 'ready', epoch: 1 })

  assert.deepEqual(
    h.posted.slice(1).map((m) => [m.data.type, m.data.payload]),
    [
      ['set_locale', { locale: 'ja-JP' }],
      ['set_context', { step: 1, plan: 'pro' }],
      ['open_with_query', { query: 'First question' }],
      ['set_context', { step: 2 }],
      ['open_with_query', { query: 'Second question' }],
    ],
  )

  // Once ready, subsequent calls dispatch immediately in order.
  h.WeKnora.openWithQuery('Third question')
  assert.deepEqual(h.posted.at(-1)?.data, {
    source: 'weknora-host',
    type: 'open_with_query',
    payload: { query: 'Third question' },
  })
})

test('refreshToken drops stale identity queue and rejects obsolete epoch/rotation ready handshakes', async (t) => {
  let tokenCall = 0
  let resolveSecondFetch!: (v: any) => void
  const h = createWidgetHarness(async () => {
    tokenCall++
    if (tokenCall === 1) {
      return { ok: true, status: 200, json: async () => ({ token: 'ems_user_a', expiresIn: 1800 }) }
    }
    return new Promise((resolve) => {
      resolveSecondFetch = resolve
    })
  })
  t.after(() => h.WeKnora.destroy())

  const widget = h.WeKnora.init({
    channel: 'ch-1',
    tokenEndpoint: 'https://host.example/embed-token',
    baseUrl: 'https://embed.example',
  })

  // User A queues locale, context, and a private query before ready.
  h.WeKnora.setLocale('en-US')
  h.WeKnora.setContext({ secretOrder: 'ORDER-A' })
  h.WeKnora.openWithQuery('Show User A order')
  h.sendFromIframe({ type: 'bootstrap_request' })
  await flushMicrotasks()

  // Before User A's iframe finishes ready, host switches account (User A -> User B).
  const refreshPromise = h.WeKnora.refreshToken()
  assert.equal(widget.isReady(), false)

  // Verify reset_identity was sent synchronously with the new epoch.
  assert.deepEqual(h.posted.at(-1)?.data, {
    source: 'weknora-host',
    type: 'reset_identity',
    channel_id: 'ch-1',
    epoch: 2,
  })

  // User B queues a query while User B's token fetch is still in flight.
  h.WeKnora.setContext({ secretOrder: 'ORDER-B' })
  h.WeKnora.openWithQuery('Show User B order')

  // Late ready from User A while User B token is still fetching must be ignored.
  h.sendFromIframe({ type: 'ready', epoch: 1 })
  assert.equal(widget.isReady(), false)

  // User B token resolves and is dispatched with epoch: 2.
  resolveSecondFetch({ ok: true, status: 200, json: async () => ({ token: 'ems_user_b', expiresIn: 1800 }) })
  await flushMicrotasks()
  assert.deepEqual(h.posted.at(-1)?.data, {
    source: 'weknora-host',
    type: 'provide_token',
    token: 'ems_user_b',
    channel_id: 'ch-1',
    epoch: 2,
  })

  // Stale ready from User A arriving AFTER User B's provide_token (both epoch & rotation fields) must be rejected.
  h.sendFromIframe({ type: 'ready', epoch: 1 })
  h.sendFromIframe({ type: 'ready', rotation: 1 })
  assert.equal(widget.isReady(), false)

  // Valid ready for User B (epoch: 2) settles refreshToken and flushes ONLY User B's queue + UI locale.
  h.sendFromIframe({ type: 'ready', epoch: 2 })
  assert.equal(await refreshPromise, 'ems_user_b')
  assert.equal(widget.isReady(), true)

  const postReadyMessages = h.posted
    .filter((m) => m.data.type !== 'provide_token' && m.data.type !== 'reset_identity')
    .map((m) => [m.data.type, m.data.payload])
  assert.deepEqual(postReadyMessages, [
    ['set_locale', { locale: 'en-US' }],
    ['set_context', { secretOrder: 'ORDER-B' }],
    ['open_with_query', { query: 'Show User B order' }],
  ])
})

test('401 logout during refreshToken stays unready and rejects late ready handshakes', async (t) => {
  let calls = 0
  const h = createWidgetHarness(async () => {
    calls++
    if (calls === 1) {
      return { ok: true, status: 200, json: async () => ({ token: 'ems_a', expiresIn: 1800 }) }
    }
    return { ok: false, status: 401, json: async () => ({ error: 'unauthorized' }) }
  })
  t.after(() => h.WeKnora.destroy())

  const widget = h.WeKnora.init({
    channel: 'ch-1',
    tokenEndpoint: 'https://host.example/embed-token',
    baseUrl: 'https://embed.example',
  })
  h.WeKnora.open()
  h.sendFromIframe({ type: 'bootstrap_request' })
  await flushMicrotasks()
  h.sendFromIframe({ type: 'ready', epoch: 1 })
  assert.equal(widget.isReady(), true)

  await assert.rejects(() => h.WeKnora.refreshToken(), /HTTP 401/)
  assert.equal(widget.isReady(), false)

  // Late ready must not revive logged-out state.
  h.sendFromIframe({ type: 'ready', epoch: 1 })
  h.sendFromIframe({ type: 'ready', epoch: 2 })
  assert.equal(widget.isReady(), false)
})

test('closing the widget before ready cancels pending openWithQuery while retaining passive locale/context sync', async (t) => {
  const h = createWidgetHarness()
  t.after(() => h.WeKnora.destroy())
  const widget = h.WeKnora.init({
    channel: 'ch-1',
    token: 'em_tok',
    baseUrl: 'https://embed.example',
  })

  h.WeKnora.setLocale('ko-KR')
  h.WeKnora.setContext({ page: '/docs' })
  h.WeKnora.openWithQuery('Cancelled question')
  h.WeKnora.close()
  assert.equal(widget.isOpen(), false)

  h.sendFromIframe({ type: 'bootstrap_request' })
  await flushMicrotasks()
  h.sendFromIframe({ type: 'ready', epoch: 1 })

  assert.equal(widget.isReady(), true)
  const sent = h.posted
    .filter((m) => m.data.type !== 'provide_token')
    .map((m) => [m.data.type, m.data.payload])
  assert.deepEqual(sent, [
    ['set_locale', { locale: 'ko-KR' }],
    ['set_context', { page: '/docs' }],
  ])

  // Re-opening later must not resurrect the cancelled query.
  h.WeKnora.open()
  assert.equal(h.posted.filter((m) => m.data.type === 'open_with_query').length, 0)
})

test('iframe reload (second bootstrap_request) bumps handshake epoch, restores sticky locale/context, and queues queries until ready', async (t) => {
  const h = createWidgetHarness()
  t.after(() => h.WeKnora.destroy())
  const widget = h.WeKnora.init({
    channel: 'ch-1',
    token: 'em_tok',
    baseUrl: 'https://embed.example',
  })

  h.WeKnora.setLocale('en-US')
  h.WeKnora.setContext({ tenant: 'acme' })
  h.WeKnora.open()
  h.sendFromIframe({ type: 'bootstrap_request' })
  await flushMicrotasks()
  h.sendFromIframe({ type: 'ready', epoch: 1 })
  assert.equal(widget.isReady(), true)

  h.posted.length = 0

  // Iframe document reloads and emits a fresh bootstrap_request.
  h.sendFromIframe({ type: 'bootstrap_request' })
  assert.equal(widget.isReady(), false)

  // Host sends a query while reloaded iframe is still bootstrapping.
  h.WeKnora.openWithQuery('After reload question')
  await flushMicrotasks()

  assert.deepEqual(h.posted[0].data, {
    source: 'weknora-host',
    type: 'provide_token',
    token: 'em_tok',
    channel_id: 'ch-1',
    epoch: 2,
  })

  // Stale ready from epoch 1 is ignored.
  h.sendFromIframe({ type: 'ready', epoch: 1 })
  assert.equal(widget.isReady(), false)

  // Ready with epoch 2 restores sticky locale & context before flushing the new query.
  h.sendFromIframe({ type: 'ready', epoch: 2 })
  assert.equal(widget.isReady(), true)
  assert.deepEqual(
    h.posted.slice(1).map((m) => [m.data.type, m.data.payload]),
    [
      ['set_locale', { locale: 'en-US' }],
      ['set_context', { tenant: 'acme' }],
      ['open_with_query', { query: 'After reload question' }],
    ],
  )
})

test('destroy clears active widget instance, DOM nodes, listeners, and allows clean re-init', async (t) => {
  const h = createWidgetHarness()
  t.after(() => h.WeKnora.destroy())
  const first = h.WeKnora.init({
    channel: 'ch-1',
    token: 'em_first',
    baseUrl: 'https://embed.example',
  })
  const firstIframe = h.getIframe()
  h.WeKnora.openWithQuery('Queued before destroy')
  assert.equal(h.body.children.length, 2)

  h.WeKnora.destroy()
  assert.equal(h.body.children.length, 0)
  assert.equal(first.isReady(), false)
  assert.equal((h.windowListeners.get('message') || []).length, 0)

  // Calling API methods after destroy must be a no-op (previously leaked via `instance === api` bug).
  h.WeKnora.openWithQuery('After destroy')
  h.sendFromIframe({ type: 'bootstrap_request' }, { iframe: firstIframe })
  h.sendFromIframe({ type: 'ready', epoch: 1 }, { iframe: firstIframe })
  await flushMicrotasks()
  assert.equal(h.posted.length, 0)

  // Re-initializing creates a fresh working widget.
  const second = h.WeKnora.init({
    channel: 'ch-1',
    token: 'em_second',
    baseUrl: 'https://embed.example',
  })
  assert.notEqual(second, first)
  h.WeKnora.openWithQuery('Fresh instance query')
  h.sendFromIframe({ type: 'bootstrap_request' })
  await flushMicrotasks()
  h.sendFromIframe({ type: 'ready', epoch: 1 })
  assert.equal(second.isReady(), true)
  assert.deepEqual(
    h.posted.map((m) => [m.data.type, m.data.token || m.data.payload]),
    [
      ['provide_token', 'em_second'],
      ['open_with_query', { query: 'Fresh instance query' }],
    ],
  )
})

test('rejects spoofed origin, foreign event.source, and mismatched channel_id on bootstrap_request and ready', async (t) => {
  const h = createWidgetHarness()
  t.after(() => h.WeKnora.destroy())
  const widget = h.WeKnora.init({
    channel: 'ch-1',
    token: 'em_secret',
    baseUrl: 'https://embed.example',
  })
  h.WeKnora.openWithQuery('Protected question')

  const foreignIframe = createFakeElement('iframe', [])
  // Untrusted origins, foreign iframe source, and wrong channel_id must not receive tokens or trigger ready.
  h.sendFromIframe({ type: 'bootstrap_request' }, { origin: 'https://evil.example' })
  h.sendFromIframe({ type: 'bootstrap_request' }, { origin: 'null' })
  h.sendFromIframe({ type: 'bootstrap_request' }, { iframe: foreignIframe })
  h.sendFromIframe({ type: 'bootstrap_request', channel_id: 'ch-other' })
  await flushMicrotasks()
  assert.equal(h.posted.length, 0)
  assert.equal(widget.isReady(), false)

  // Legitimate bootstrap_request receives token.
  h.sendFromIframe({ type: 'bootstrap_request' })
  await flushMicrotasks()
  assert.equal(h.posted.length, 1)

  // Spoofed ready must not flush queued queries.
  h.sendFromIframe({ type: 'ready', epoch: 1 }, { origin: 'https://evil.example' })
  h.sendFromIframe({ type: 'ready', epoch: 1 }, { origin: 'null' })
  h.sendFromIframe({ type: 'ready', epoch: 1 }, { iframe: foreignIframe })
  h.sendFromIframe({ type: 'ready', epoch: 1, channel_id: 'ch-other' })
  assert.equal(widget.isReady(), false)
  assert.equal(h.posted.length, 1)

  // Legitimate ready flushes queue.
  h.sendFromIframe({ type: 'ready', epoch: 1 })
  assert.equal(widget.isReady(), true)
  assert.equal(h.posted.length, 2)
  assert.deepEqual(h.posted[1].data.payload, { query: 'Protected question' })
})

test('overlapping A -> B -> C refreshToken calls ignore out-of-order settlement and rejection from B', async (t) => {
  let resolveA!: (v: any) => void
  let rejectB!: (e: any) => void
  let resolveC!: (v: any) => void
  let calls = 0
  const h = createWidgetHarness(() => {
    calls++
    if (calls === 1) return new Promise((r) => { resolveA = r })
    if (calls === 2) return new Promise((_r, rej) => { rejectB = rej })
    return new Promise((r) => { resolveC = r })
  })
  t.after(() => h.WeKnora.destroy())

  const widget = h.WeKnora.init({
    channel: 'ch-1',
    tokenEndpoint: 'https://host.example/embed-token',
    baseUrl: 'https://embed.example',
  })

  // Start A on initial bootstrap_request.
  h.WeKnora.open()
  h.sendFromIframe({ type: 'bootstrap_request' })
  await flushMicrotasks()

  // Switch A -> B, then immediately B -> C before B settles.
  const refreshB = h.WeKnora.refreshToken()
  const refreshC = h.WeKnora.refreshToken()
  h.WeKnora.openWithQuery('Query for User C')

  // A settles late (stale) and B rejects late after C is already active.
  resolveA({ ok: true, status: 200, json: async () => ({ token: 'ems_a', expiresIn: 1800 }) })
  resolveC({ ok: true, status: 200, json: async () => ({ token: 'ems_c', expiresIn: 1800 }) })
  await flushMicrotasks()
  rejectB(new Error('network blip on B'))

  await assert.rejects(() => refreshB, /network blip on B/)

  // Only User C's token (epoch 3) should have been posted to the iframe.
  const provideTokens = h.posted.filter((m) => m.data.type === 'provide_token').map((m) => [m.data.token, m.data.epoch])
  assert.deepEqual(provideTokens, [['ems_c', 3]])

  // Late ready for A or B is ignored; ready for C resolves refreshC and flushes C's query.
  h.sendFromIframe({ type: 'ready', epoch: 1 })
  h.sendFromIframe({ type: 'ready', epoch: 2 })
  assert.equal(widget.isReady(), false)

  h.sendFromIframe({ type: 'ready', epoch: 3 })
  assert.equal(await refreshC, 'ems_c')
  assert.equal(widget.isReady(), true)
  const queries = h.posted.filter((m) => m.data.type === 'open_with_query').map((m) => m.data.payload.query)
  assert.deepEqual(queries, ['Query for User C'])
})

test('pending queue caps at 50 entries while preserving passive set_locale/set_context and handles iframe load event', async (t) => {
  const h = createWidgetHarness()
  t.after(() => h.WeKnora.destroy())
  h.WeKnora.init({
    channel: 'ch-1',
    token: 'em_tok',
    baseUrl: 'https://embed.example',
  })

  h.WeKnora.setLocale('en-US')
  h.WeKnora.setContext({ keepMe: true })
  for (let i = 1; i <= 55; i++) {
    h.WeKnora.openWithQuery(`Q-${i}`)
  }

  // Trigger iframe load event (re-dispatches token if not ready yet) and verify no errors.
  const iframe = h.getIframe()
  iframe.dispatch('load')
  await flushMicrotasks()
  assert.equal(h.posted[0]?.data?.type, 'provide_token')
  const epoch = h.posted[0].data.epoch

  h.sendFromIframe({ type: 'ready', epoch })
  const flushed = h.posted.filter((m) => m.data.type !== 'provide_token')
  assert.equal(flushed.length, 50)
  assert.deepEqual(flushed[0].data, { source: 'weknora-host', type: 'set_locale', payload: { locale: 'en-US' } })
  assert.deepEqual(flushed[1].data, { source: 'weknora-host', type: 'set_context', payload: { keepMe: true } })
  // Oldest queries Q-1..Q-7 were evicted to keep queue <= 50 while preserving newest Q-55.
  assert.equal(flushed[2].data.payload.query, 'Q-8')
  assert.equal(flushed.at(-1)?.data.payload.query, 'Q-55')
})

test('visitor_switched ready clears previous visitor lastContext so subsequent iframe reload never replays it', async (t) => {
  const h = createWidgetHarness()
  t.after(() => h.WeKnora.destroy())
  h.WeKnora.init({
    channel: 'ch-1',
    token: 'em_tok',
    baseUrl: 'https://embed.example',
  })

  h.WeKnora.setLocale('en-US')
  h.WeKnora.setContext({ orderId: 'ORDER-USER-A' })
  h.WeKnora.open()
  h.sendFromIframe({ type: 'bootstrap_request' })
  await flushMicrotasks()
  h.sendFromIframe({ type: 'ready', epoch: 1 })
  h.posted.length = 0

  // Iframe silently switches from User A to User B and reports visitor_switched: true.
  h.sendFromIframe({ type: 'ready', epoch: 1, visitor_switched: true })

  // Iframe subsequently reloads -> only sticky locale is restored, never User A's context.
  h.sendFromIframe({ type: 'bootstrap_request' })
  await flushMicrotasks()
  h.sendFromIframe({ type: 'ready', epoch: 2 })

  const restored = h.posted
    .filter((m) => m.data.type !== 'provide_token')
    .map((m) => [m.data.type, m.data.payload])
  assert.deepEqual(restored, [['set_locale', { locale: 'en-US' }]])
})

test('unloading signal before reload queues openWithQuery called prior to new bootstrap_request, and close() after ready cancels iframe pending queries', async (t) => {
  const h = createWidgetHarness()
  t.after(() => h.WeKnora.destroy())
  const widget = h.WeKnora.init({
    channel: 'ch-1',
    token: 'em_tok',
    baseUrl: 'https://embed.example',
  })

  h.WeKnora.setLocale('zh-CN')
  h.WeKnora.setContext({ page: '/order' })
  h.WeKnora.open()
  h.sendFromIframe({ type: 'bootstrap_request' })
  await flushMicrotasks()
  h.sendFromIframe({ type: 'ready', epoch: 1 })
  h.posted.length = 0

  // Closing an already-ready widget notifies iframe to cancel buffered unsent queries.
  h.WeKnora.close()
  assert.deepEqual(h.posted[0]?.data, {
    source: 'weknora-host',
    type: 'cancel_pending_queries',
    channel_id: 'ch-1',
  })
  h.posted.length = 0

  // Old iframe begins reloading and emits unloading BEFORE new document boots.
  h.sendFromIframe({ type: 'unloading' })
  assert.equal(widget.isReady(), false)

  // Host triggers openWithQuery while new document is still downloading scripts (before bootstrap_request).
  h.WeKnora.openWithQuery('Query during reload window')
  assert.equal(h.posted.length, 0, 'must queue instead of posting into unloading iframe')

  // New document boots, gets token with bumped epoch 2, and emits ready.
  h.sendFromIframe({ type: 'bootstrap_request' })
  await flushMicrotasks()
  const provided = h.posted[0]?.data as Record<string, unknown> | undefined
  assert.equal(provided?.type, 'provide_token')
  assert.equal(provided?.epoch, 2)

  h.sendFromIframe({ type: 'ready', epoch: 2 })
  assert.deepEqual(
    h.posted.slice(1).map((m) => [m.data.type, m.data.payload]),
    [
      ['set_locale', { locale: 'zh-CN' }],
      ['set_context', { page: '/order' }],
      ['open_with_query', { query: 'Query during reload window' }],
    ],
  )
})
