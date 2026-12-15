import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import { fixture, flush } from '../test-utils/vueFixture'
import { createEmbedTokenRefresher } from '../utils/embedTokenRefresh'
import type { useEmbedBridge } from './useEmbedBridge'
import type { useEmbedChatSession } from './useEmbedChatSession'

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

function setup(t: TestContext, framed = false, hash = '') {
  const f = fixture(t)
  const values = new Map<string, string>()
  const storage = { getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => { values.set(key, value) }, removeItem: (key: string) => { values.delete(key) } }
  const parent = framed ? {} : f.window
  Object.assign(f.window, {
    localStorage: storage, parent, location: new URL(`https://widget.example/embed/channel${hash}`), URLSearchParams,
  })
  const apiSource = readFileSync(new URL('../api/embed/index.ts', import.meta.url), 'utf8')
  const api = f.evaluate(`const URLSearchParams = window.URLSearchParams\n${apiSource}`, {
    '@/utils/request': {}, '@/utils/embedBaseUrl': {},
  })
  const provideToken = (token: string, channel_id = 'channel', origin = 'https://host.example', source = parent, epoch?: number) => {
    f.window.dispatchEvent(Object.assign(new Event('message'), { source, origin,
      data: { source: 'weknora-host', type: 'provide_token', token, channel_id, ...(typeof epoch === 'number' ? { epoch } : {}) } }))
  }
  const resetIdentity = (channel_id = 'channel', origin = 'https://host.example', source = parent) => {
    f.window.dispatchEvent(Object.assign(new Event('message'), { source, origin,
      data: { source: 'weknora-host', type: 'reset_identity', channel_id } }))
  }
  const setContext = (payload: Record<string, unknown>, origin = 'https://host.example', source = parent) => {
    f.window.dispatchEvent(Object.assign(new Event('message'), { source, origin,
      data: { source: 'weknora-host', type: 'set_context', payload } }))
  }
  const openWithQuery = (query: string, origin = 'https://host.example', source = parent) => {
    f.window.dispatchEvent(Object.assign(new Event('message'), { source, origin,
      data: { source: 'weknora-host', type: 'open_with_query', payload: { query } } }))
  }
  const cancelPendingQueries = (channel_id = 'channel', origin = 'https://host.example', source = parent) => {
    f.window.dispatchEvent(Object.assign(new Event('message'), { source, origin,
      data: { source: 'weknora-host', type: 'cancel_pending_queries', channel_id } }))
  }
  const readyCalls: Array<{ id: string; epoch?: number; visitorSwitched?: boolean }> = []
  const unloadingCalls: string[] = []
  const history = f.evaluate(readFileSync(new URL('../utils/embedSessionHistory.ts', import.meta.url), 'utf8'), {})
  const scope = { channelId: 'channel', agentId: 'agent', visitorId: 'visitor' }
  history.saveEmbedHistory(scope, [
    { id: 'old', sig: 'old-signature', title: 'Previous chat', updatedAt: 1 },
  ])
  let created = 0
  let create: (token?: string) => Promise<any> = async () => ({ data: { id: `new-${++created}`, sig: 'new-signature' } })
  let load: (...args: any[]) => Promise<any> = async () => ({ success: true, data: [] })
  let config: (id: string, token: string) => Promise<any> = async () => ({ success: true, data: { agent_id: 'agent' } })
  let listSessions: (id: string, token: string, limit?: number) => Promise<any> = async () => ({ success: true, data: { sessions: [] } })
  const loads: any[][] = []
  const exchanges: Array<[string, string]> = []
  let elapsed = 0
  const source = readFileSync(new URL('./useEmbedBridge.ts', import.meta.url), 'utf8')
    .replaceAll('import.meta.env.DEV', 'false')
  const exports = f.evaluate(source, {
    vue, 'vue-i18n': { useI18n: () => ({ locale: vue.ref('en-US'), t: (key: string) => key }) },
    'vue-router': { useRoute: () => ({ query: framed ? {} : { token: 'ems_test' } }) },
    '@/utils/embedSessionHistory': history,
    '@/utils/embedTokenRefresh': {
      createEmbedTokenRefresher: (options: Parameters<typeof createEmbedTokenRefresher>[0]) =>
        createEmbedTokenRefresher({ ...options, now: () => Date.now() + elapsed }),
    },
    '@/i18n/embed': { readEmbedLocaleFromUrl: () => '', syncEmbedLocaleFromUrl() {}, applyEmbedLocale() {} },
    '@/api/embed': {
      embedChatSessionStorageKey: (id: string) => `current:${id}`,
      createEmbedSession: (_id: string, tok: string) => create(tok),
      exchangeEmbedSession: async (id: string, token: string) => {
        assert.equal(token, 'em_static', 'must not exchange a session token')
        exchanges.push([id, token])
        const sessionToken = exchanges.length === 1 ? 'ems_exchanged' : `ems_exchanged_${exchanges.length}`
        return { data: { session_token: sessionToken, expires_in: 30 * 60 } }
      },
      getEmbedConfig: (id: string, tok: string) => config(id, tok),
      listEmbedSessions: (id: string, tok: string, limit?: number) => listSessions(id, tok, limit),
      getEmbedMessageList: (...args: any[]) => { loads.push(args); return load(...args) },
      getOrCreateEmbedVisitorId: () => 'visitor', isEmbedSessionToken: api.isEmbedSessionToken,
      onEmbedHostContext: api.onEmbedHostContext,
      onEmbedHostLocale: () => () => {},
      onEmbedHostOpenWithQuery: api.onEmbedHostOpenWithQuery,
      onEmbedHostCancelPendingQueries: api.onEmbedHostCancelPendingQueries,
      onEmbedHostResetIdentity: api.onEmbedHostResetIdentity,
      onEmbedHostToken: api.onEmbedHostToken,
      parseEmbedTokenFromLocation: api.parseEmbedTokenFromLocation,
      postEmbedBootstrapRequest() {},
      postEmbedReady(id: string, epoch?: number, opts?: { visitorSwitched?: boolean }) {
        readyCalls.push({ id, epoch, ...(opts?.visitorSwitched ? { visitorSwitched: true } : {}) })
      },
      postEmbedUnloading(id: string) { unloadingCalls.push(id) },
    },
  })
  let bridge!: ReturnType<typeof useEmbedBridge>
  const channel = vue.ref('channel')
  const mounted = f.mount(vue.defineComponent({ setup() { bridge = exports.useEmbedBridge(channel); return {} } }))
  return { bridge: () => bridge, api, storage, values, loads, readyCalls, unloadingCalls, channel, close: mounted.close, history,
    window: f.window, provideToken, resetIdentity, setContext, openWithQuery, cancelPendingQueries,
    exchanges,
    advanceTime(ms: number) {
      elapsed += ms
      t.mock.timers.tick(ms)
    },
    fixture: f,
    create: (fn: typeof create) => { create = fn },
    load: (fn: typeof load) => { load = fn },
    config: (fn: typeof config) => { config = fn },
    listSessions: (fn: typeof listSessions) => { listSessions = fn } }
}

test('a secure widget can rotate its token without replacing the signed chat', async t => {
  const f = setup(t, true)
  f.provideToken('ems_initial')
  await flush()
  const b = f.bridge()
  assert.equal(b.sessionId.value, 'new-1')
  const streams: Array<Record<string, string>> = []
  const { useEmbedChatSession: useChat } = f.fixture.evaluate(
    readFileSync(new URL('./useEmbedChatSession.ts', import.meta.url), 'utf8'), {
      vue, 'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
      '@/api/chat/streame': { useStream: () => ({ error: vue.ref(''), onChunk() {}, stopStream() {},
        startStream: async (request: Record<string, string>) => { streams.push(request) } }) },
      '@/api/embed': { getEmbedMessageList: async () => ({ data: [] }), postEmbedMessageSent() {}, relayEmbedWebhookEvent() {} },
      '@/utils/embedToast': {}, '@/utils/embedFile': {}, '@/utils/embedContext': { buildQueryWithHostContext: (q: string) => q },
      '@/utils/historyPagination': { historyHasMoreAfterAttempt: () => false }, '@/utils/suspendedRun': { resumeSuspendedRunKey: Symbol() },
      '@/composables/useChatStreamHandler': { useChatStreamHandler: () => ({ prepareForNewOutgoingMessage() {} }) },
      '@/composables/useStickyBottomOnResize': { useStickyBottomOnResize() {} },
    })
  let chat!: ReturnType<typeof useEmbedChatSession>
  f.fixture.mount(vue.defineComponent({ setup() {
    chat = useChat({ sessionId: b.sessionId, sessionSig: b.sessionSig, visitorId: b.visitorId, token: b.token,
      channelId: 'channel', agentId: 'agent', kbIds: [] })
    return {}
  } }))
  await chat.sendMsg('first')
  f.provideToken('ems_wrong', 'other')
  f.provideToken('ems_missing', '')
  f.provideToken('ems_origin', 'channel', 'https://another.example')
  f.provideToken('ems_frame', 'channel', 'https://host.example', {})
  f.provideToken('publish_token')
  await flush()
  assert.equal(f.loads.length, 0)
  f.provideToken('ems_rotated')
  await flush()
  await chat.sendMsg('next')
  assert.deepEqual(streams.map(r => [r.query, r.embed_token, r.session_id, r.embed_session_sig, r.embed_visitor_id]), [
    ['first', 'ems_initial', 'new-1', 'new-signature', 'visitor'],
    ['next', 'ems_rotated', 'new-1', 'new-signature', 'visitor'],
  ])
  assert.deepEqual(f.loads, [['channel', 'ems_rotated', 'new-1', 1, undefined, 'new-signature']])
  assert.equal(b.token.value, 'ems_rotated')
  assert.equal(b.sessionId.value, 'new-1')
  assert.equal(b.sessionSig.value, 'new-signature')
  assert.equal(b.visitorId.value, 'visitor')
})

test('a bare iframe refreshes from its URL publish token only on demand and keeps the signed chat', async t => {
  const f = setup(t, true, '#token=em_static')
  await flush()
  const b = f.bridge()
  assert.equal(b.token.value, 'ems_exchanged')
  assert.equal(await b.getEmbedToken(), 'ems_exchanged')
  assert.deepEqual(f.exchanges, [['channel', 'em_static']])

  f.advanceTime(31 * 60 * 1000)
  await flush()
  assert.equal(f.exchanges.length, 1, 'idle time does not make an exchange request')
  assert.equal(await b.getEmbedToken(), 'ems_exchanged_2')
  assert.equal(await b.getEmbedToken('ems_exchanged'), 'ems_exchanged_2', 'a stale 401 reuses the replacement')
  assert.deepEqual(f.exchanges, [['channel', 'em_static'], ['channel', 'em_static']])
  assert.equal(b.token.value, 'ems_exchanged_2')
  assert.equal(b.sessionId.value, 'new-1')
  assert.equal(b.sessionSig.value, 'new-signature')
})

test('a bare iframe refreshes an expired token before validating a history session', async t => {
  const f = setup(t, true, '#token=em_static')
  await flush()
  const b = f.bridge()
  f.advanceTime(31 * 60 * 1000)

  assert.equal(await b.switchHistorySession('old'), true)
  assert.deepEqual(f.loads, [['channel', 'ems_exchanged_2', 'old', 1, undefined, 'old-signature']])
  assert.equal(b.sessionId.value, 'old')
  assert.equal(b.sessionSig.value, 'old-signature')
})

test('a host-supplied token is used as-is and cannot be renewed by the iframe after a 401', async t => {
  const f = setup(t, true)
  f.provideToken('ems_initial')
  await flush()
  assert.equal(await f.bridge().getEmbedToken(), 'ems_initial')
  await assert.rejects(() => f.bridge().getEmbedToken('ems_initial'), /unavailable/)
  assert.deepEqual(f.exchanges, [], 'secure mode refreshes in the host loader, not here')
})

test('invalid, out-of-order and unmounted rotations cannot replace a working token', async t => {
  const f = setup(t, true)
  f.provideToken('ems_first')
  await flush()
  const slow = deferred<any>()
  f.load(async (_id, token) => {
    if (token === 'ems_slow') return slow.promise
    if (token === 'ems_invalid') throw { response: { status: 401 } }
    return { success: true, data: [] }
  })
  f.provideToken('ems_slow')
  await flush()
  f.provideToken('ems_new')
  await flush()
  slow.resolve({ success: true, data: [] })
  await flush()
  f.provideToken('ems_invalid')
  await flush()
  assert.equal(f.bridge().token.value, 'ems_new')
  const pending = deferred<any>()
  f.load(() => pending.promise)
  f.provideToken('ems_late')
  await flush()
  f.close()
  pending.resolve({ success: true, data: [] })
  await flush()
  assert.equal(f.bridge().token.value, 'ems_new')
})

test('session token handoffs do not switch a publish-token widget into secure mode', async t => {
  const f = setup(t, true)
  f.provideToken('em_static')
  await flush()
  f.provideToken('ems_other')
  await flush()
  assert.equal(f.bridge().token.value, 'ems_exchanged')
  assert.equal(f.loads.length, 0)
})

test('rotation can finish during bootstrap and while switching chats', async t => {
  const f = setup(t, true)
  const initial = deferred<any>()
  f.create(() => initial.promise)
  f.provideToken('ems_first')
  f.provideToken('ems_second')
  await flush()
  assert.equal(f.loads.length, 0, 'the first signed handle must be ready before probing')
  initial.resolve({ data: { id: 'current', sig: 'signature' } })
  await flush()
  assert.equal(f.bridge().token.value, 'ems_second')
  const switching = deferred<any>()
  f.load(async (_id, _token, sid) => sid === 'old' ? switching.promise : { success: true, data: [] })
  const switched = f.bridge().switchHistorySession('old')
  f.provideToken('ems_third')
  await flush()
  switching.resolve({ success: true, data: [] })
  assert.equal(await switched, true)
  assert.equal(f.bridge().sessionId.value, 'old')
  assert.equal(f.bridge().token.value, 'ems_third')
})

test('signed history switches only after validation and survives subsequent new chats', async t => {
  const f = setup(t)
  await flush()
  const b = f.bridge()
  assert.equal(b.sessionId.value, 'new-1')
  assert.equal(b.sessionHistory.value.length, 1, 'empty new sessions must not enter the history')
  b.setSessionHasMessages(true)
  b.rememberCurrentSession('Current title')
  assert.equal(b.sessionHistory.value.length, 2)
  assert.equal(await b.startNewSession(), true)
  assert.equal(await b.switchHistorySession('old'), true)
  assert.equal(b.sessionId.value, 'old')
  assert.equal(b.sessionSig.value, 'old-signature')
  assert.equal(f.loads.at(-1)?.[5], 'old-signature')
  assert.equal(JSON.parse(f.storage.getItem('current:channel')!).id, 'old')
  assert.equal(b.sessionHistory.value.length, 2)
})

test('temporary failures preserve the current chat and history, while definitive denial prunes only that entry', async t => {
  const f = setup(t)
  await flush()
  const b = f.bridge()
  f.load(async () => { throw { response: { status: 503 } } })
  assert.equal(await b.switchHistorySession('old'), false)
  assert.equal(b.sessionId.value, 'new-1')
  assert.equal(b.sessionHistory.value.length, 1)
  f.load(async () => { throw Object.defineProperty({ status: 'denied' }, '$httpStatus', { value: 403 }) })
  assert.equal(await b.switchHistorySession('old'), false)
  assert.equal(b.sessionId.value, 'new-1')
  assert.equal(b.sessionHistory.value.length, 0)
})

test('navigation is serialized and late responses cannot activate a session after channel changes or unmount', async t => {
  const f = setup(t)
  await flush()
  const b = f.bridge()
  const pending = deferred<any>()
  f.load(() => pending.promise)
  const switching = b.switchHistorySession('old')
  assert.equal(b.sessionBusy.value, true)
  assert.equal(await b.startNewSession(), false)
  f.channel.value = 'another-channel'
  pending.resolve({ success: true, data: [] })
  assert.equal(await switching, false)
  assert.equal(b.sessionId.value, 'new-1')
  f.channel.value = 'channel'
  const next = deferred<any>()
  f.load(() => next.promise)
  const disposed = b.switchHistorySession('old')
  await flush()
  assert.equal(f.loads.length, 2)
  f.close()
  next.resolve({ success: true, data: [] })
  assert.equal(await disposed, false)
  assert.equal(b.sessionId.value, 'new-1')
})

test('clearing history creates a fresh session, and failure keeps every saved handle', async t => {
  const f = setup(t)
  await flush()
  const b = f.bridge()
  f.create(async () => { throw new Error('network') })
  assert.equal(await b.clearSessionHistory(), false)
  assert.equal(b.sessionId.value, 'new-1')
  assert.equal(b.sessionHistory.value.length, 1)
  f.create(async () => ({ data: { id: 'fresh', sig: 'fresh-signature' } }))
  assert.equal(await b.clearSessionHistory(), true)
  assert.equal(b.sessionId.value, 'fresh')
  assert.equal(b.sessionHistory.value.length, 0)
  assert.equal(f.storage.getItem('current:channel'), null)
  b.setSessionHasMessages(true)
  assert.equal(JSON.parse(f.storage.getItem('current:channel')!).id, 'fresh')
})

test('a legacy current handle is validated and added to history only after messages load', async t => {
  const f = setup(t)
  f.storage.setItem('current:channel', JSON.stringify({ id: 'legacy', sig: 'legacy-signature', agentId: 'agent' }))
  await flush()
  const b = f.bridge()
  assert.equal(b.sessionId.value, 'legacy')
  assert.equal(f.loads[0]?.[5], 'legacy-signature')
  assert.equal(b.sessionHistory.value.length, 1)
  b.setSessionHasMessages(true)
  assert.equal(b.sessionHistory.value.length, 2)
  assert.equal(JSON.parse(f.storage.getItem('current:channel')!).visitorId, 'visitor')
})

for (const failure of [{ $httpStatus: 503 }, { $httpStatus: 429 }, { $httpStatus: 401 }, new Error('timeout')]) {
  test(`bootstrap preserves the signed handle on ${JSON.stringify(failure)} and retries without creating a session`, async t => {
    const f = setup(t)
    const stored = { id: 'legacy', sig: 'legacy-signature', agentId: 'agent', visitorId: 'visitor' }
    f.storage.setItem('current:channel', JSON.stringify(stored))
    f.load(async () => { throw failure })
    await flush()
    const b = f.bridge()
    assert.equal(b.sessionId.value, '')
    assert.ok(b.loadError.value)
    assert.equal(JSON.parse(f.storage.getItem('current:channel')!).id, 'legacy')
    f.create(async () => { assert.fail('temporary failures must never create a replacement') })
    f.load(async () => ({ success: true, data: [] }))
    await b.retryBootstrap()
    assert.equal(b.sessionId.value, 'legacy')
    assert.equal(b.loadError.value, '')
  })
}

test('bootstrap replaces a definitively unavailable signed handle', async t => {
  const f = setup(t)
  f.storage.setItem('current:channel', JSON.stringify({ id: 'gone', sig: 'sig', agentId: 'agent' }))
  f.load(async () => { throw { $httpStatus: 404 } })
  await flush()
  assert.equal(f.bridge().sessionId.value, 'new-1')
  assert.equal(f.bridge().loadError.value, '')
})

for (const deliverEvent of [false, true]) {
  test(`another tab clears history without stale handles being resurrected (storage event: ${deliverEvent})`, async t => {
    const f = setup(t)
    await flush()
    const b = f.bridge()
    b.setSessionHasMessages(true)
    b.rememberCurrentSession('Current')
    const scope = { channelId: 'channel', agentId: 'agent', visitorId: 'visitor' }
    f.history.clearEmbedHistory(scope)
    if (deliverEvent) {
      const event = new Event('storage')
      Object.defineProperty(event, 'key', { value: f.history.embedHistoryRevisionKey(scope) })
      f.window.dispatchEvent(event)
      assert.equal(b.sessionHistory.value.length, 0)
    }
    // Covers a suspended tab whose storage event is still queued, and late title events.
    b.rememberCurrentSession('Late title')
    b.setSessionHasMessages(true)
    assert.equal(b.sessionHistory.value.length, 0)
    assert.equal(b.sessionId.value, 'new-1', 'the open chat stays usable')
    assert.equal(f.history.readEmbedHistory(scope).length, 0)
    await b.startNewSession()
    b.setSessionHasMessages(true)
    assert.deepEqual(Array.from(b.sessionHistory.value, entry => entry.id), ['new-2'])
  })
}

test('storage events refresh only the matching scope and stop after unmount', async t => {
  const f = setup(t)
  await flush()
  const b = f.bridge()
  const scope = { channelId: 'channel', agentId: 'agent', visitorId: 'visitor' }
  f.history.saveEmbedHistory(scope, [{ id: 'other-tab', sig: 'sig', title: 'Other', updatedAt: 2 }])
  const emit = (key: string) => {
    const event = new Event('storage')
    Object.defineProperty(event, 'key', { value: key })
    f.window.dispatchEvent(event)
  }
  emit('unrelated')
  assert.equal(b.sessionHistory.value[0]?.id, 'old')
  emit(f.history.embedHistoryStorageKey(scope))
  assert.equal(b.sessionHistory.value[0]?.id, 'other-tab')
  f.close()
  f.history.saveEmbedHistory(scope, [])
  emit(f.history.embedHistoryStorageKey(scope))
  assert.equal(b.sessionHistory.value[0]?.id, 'other-tab')
})

for (const deliverEvent of [false, true]) {
  test(`a pending switch cannot restore a handle cleared in another tab (storage event: ${deliverEvent})`, async t => {
    const f = setup(t)
    await flush()
    const b = f.bridge()
    const pending = deferred<any>()
    f.load(() => pending.promise)
    const switching = b.switchHistorySession('old')
    await flush()
    assert.equal(f.loads.at(-1)?.[2], 'old')
    const scope = { channelId: 'channel', agentId: 'agent', visitorId: 'visitor' }
    f.history.clearEmbedHistory(scope)
    if (deliverEvent) {
      const event = new Event('storage')
      Object.defineProperty(event, 'key', { value: f.history.embedHistoryRevisionKey(scope) })
      f.window.dispatchEvent(event)
    }
    pending.resolve({ success: true, data: [] })
    assert.equal(await switching, false)
    assert.equal(b.sessionId.value, 'new-1')
    assert.equal(b.sessionHistory.value.length, 0)
    assert.equal(b.sessionBusy.value, false)
  })
}

test('a clear during bootstrap validation prevents restoring the old signed handle', async t => {
  const f = setup(t)
  f.storage.setItem('current:channel', JSON.stringify({ id: 'legacy', sig: 'sig', agentId: 'agent' }))
  const pending = deferred<any>()
  f.load(() => pending.promise)
  await flush()
  assert.equal(f.loads.length, 1)
  f.history.clearEmbedHistory({ channelId: 'channel', agentId: 'agent', visitorId: 'visitor' })
  pending.resolve({ success: true, data: [] })
  await flush()
  assert.equal(f.bridge().sessionId.value, 'new-1')
  assert.equal(f.bridge().sessionHistory.value.length, 0)
})

test('a late denial cannot write a stale history list after another tab clears it', async t => {
  const f = setup(t)
  await flush()
  const b = f.bridge()
  b.setSessionHasMessages(true)
  const pending = deferred<any>()
  f.load(() => pending.promise)
  const switching = b.switchHistorySession('old')
  await flush()
  assert.equal(f.loads.at(-1)?.[2], 'old')
  const scope = { channelId: 'channel', agentId: 'agent', visitorId: 'visitor' }
  f.history.clearEmbedHistory(scope)
  pending.reject({ $httpStatus: 403 })
  assert.equal(await switching, false)
  assert.equal(f.history.readEmbedHistory(scope).length, 0)
  assert.equal(b.sessionHistory.value.length, 0)
})

test('host-bound visitor restores server history, isolates SPA A->B->A switches, and avoids localStorage', async t => {
  const f = setup(t, true)
  // Pre-seed stale anonymous data in localStorage to prove bound mode ignores and never mutates it.
  f.storage.setItem('current:channel', JSON.stringify({ id: 'anon-stale', sig: 'anon-sig', agentId: 'agent', visitorId: 'visitor' }))

  const tokenVisitor: Record<string, string> = {
    ems_a_1: 'customer-a',
    ems_b_1: 'customer-b',
    ems_a_2: 'customer-a',
  }
  const serverSessions: Record<string, Array<{ id: string; sig: string; title: string; has_messages: boolean; created_at: string; updated_at: string }>> = {
    'customer-a': [
      { id: 'sess-a-empty', sig: 'sig-a-empty', title: '', has_messages: false, created_at: '2026-11-30T03:00:00Z', updated_at: '2026-11-30T03:00:00Z' },
      { id: 'sess-a-1', sig: 'sig-a-1', title: 'Order #A-1001', has_messages: true, created_at: '2026-11-30T01:00:00Z', updated_at: '2026-11-30T02:00:00Z' },
    ],
    'customer-b': [],
  }
  const sessionOwner: Record<string, string> = {
    'sess-a-empty': 'customer-a',
    'sess-a-1': 'customer-a',
  }

  f.config(async (_id, tok) => ({
    success: true,
    data: { agent_id: 'agent', visitor_id: tokenVisitor[tok] || '' },
  }))
  f.listSessions(async (_id, tok) => ({
    success: true,
    data: { sessions: serverSessions[tokenVisitor[tok]] || [] },
  }))
  f.create(async (tok) => {
    const v = tokenVisitor[tok || ''] || 'unknown'
    const id = `sess-${v}-new`
    sessionOwner[id] = v
    return { data: { id, sig: `sig-${id}` } }
  })
  f.load(async (_id, tok, sid) => {
    if (sessionOwner[sid] !== tokenVisitor[tok]) {
      throw { $httpStatus: 403 }
    }
    return { success: true, data: [] }
  })

  // 1. User A signs in: restores most recent session with messages (ignoring empty session & localStorage).
  f.provideToken('ems_a_1')
  await flush()
  const b = f.bridge()
  assert.equal(b.isVisitorBound.value, true)
  assert.equal(b.visitorId.value, 'customer-a')
  assert.equal(b.sessionId.value, 'sess-a-1')
  assert.equal(b.sessionSig.value, 'sig-a-1')
  assert.deepEqual(Array.from(b.sessionHistory.value, e => e.id), ['sess-a-1'])
  // localStorage must stay untouched (no bound visitor handle leaked into shared browser storage).
  assert.equal(JSON.parse(f.storage.getItem('current:channel')!).id, 'anon-stale')

  // Cross-tab localStorage clear must not disturb bound visitor history.
  const clearEvt = new Event('storage')
  Object.defineProperty(clearEvt, 'key', { value: null })
  f.window.dispatchEvent(clearEvt)
  assert.deepEqual(Array.from(b.sessionHistory.value, e => e.id), ['sess-a-1'])

  // 2. Same browser switches in-place to User B (SPA login change): 403 triggers clean re-bootstrap.
  f.provideToken('ems_b_1')
  await flush()
  assert.equal(b.isVisitorBound.value, true)
  assert.equal(b.visitorId.value, 'customer-b')
  assert.equal(b.token.value, 'ems_b_1')
  assert.equal(b.sessionId.value, 'sess-customer-b-new')
  assert.equal(b.sessionHistory.value.length, 0)

  // Remembering User B's message stays in memory only and never writes localStorage.
  b.setSessionHasMessages(true)
  b.rememberCurrentSession('Customer B Chat')
  assert.deepEqual(Array.from(b.sessionHistory.value, e => e.title), ['Customer B Chat'])
  assert.equal(JSON.parse(f.storage.getItem('current:channel')!).id, 'anon-stale')

  // 3. User B logs out and User A logs back in: A's server history recovers automatically.
  f.provideToken('ems_a_2')
  await flush()
  assert.equal(b.visitorId.value, 'customer-a')
  assert.equal(b.token.value, 'ems_a_2')
  assert.equal(b.sessionId.value, 'sess-a-1')
  assert.deepEqual(Array.from(b.sessionHistory.value, e => e.id), ['sess-a-1'])
})

test('out-of-order SPA visitor switch does not get stuck with an empty session', async t => {
  const f = setup(t, true)
  const tokenVisitor: Record<string, string> = {
    ems_a: 'user-a',
    ems_b: 'user-b',
    ems_c: 'user-c',
  }
  const slowBList = deferred<any>()
  f.config(async (_id, tok) => ({ success: true, data: { agent_id: 'agent', visitor_id: tokenVisitor[tok] } }))
  f.listSessions(async (_id, tok) => {
    if (tok === 'ems_b') return slowBList.promise
    if (tok === 'ems_c') {
      return { success: true, data: { sessions: [{ id: 'sess-c', sig: 'sig-c', title: 'C', has_messages: true, created_at: '2026-11-30T01:00:00Z', updated_at: '2026-11-30T01:00:00Z' }] } }
    }
    return { success: true, data: { sessions: [{ id: 'sess-a', sig: 'sig-a', title: 'A', has_messages: true, created_at: '2026-11-30T01:00:00Z', updated_at: '2026-11-30T01:00:00Z' }] } }
  })
  f.load(async (_id, tok, sid) => {
    if ((tok === 'ems_a' && sid === 'sess-a') || (tok === 'ems_c' && sid === 'sess-c')) {
      return { success: true, data: [] }
    }
    throw { $httpStatus: 403 }
  })

  f.provideToken('ems_a')
  await flush()
  assert.equal(f.bridge().sessionId.value, 'sess-a')

  // Switch A -> B pauses mid-flight; C arrives before B finishes.
  f.provideToken('ems_b')
  await flush()
  f.provideToken('ems_c')
  slowBList.resolve({ success: true, data: { sessions: [{ id: 'sess-b', sig: 'sig-b', title: 'B', has_messages: true, created_at: '2026-11-30T01:00:00Z', updated_at: '2026-11-30T01:00:00Z' }] } })
  await flush()

  assert.equal(f.bridge().visitorId.value, 'user-c')
  assert.equal(f.bridge().token.value, 'ems_c')
  assert.equal(f.bridge().sessionId.value, 'sess-c')
})

test('reset_identity synchronously clears previous visitor state and hostContext, and handles Unicode visitor_id safely', async t => {
  const f = setup(t, true)
  const tokenVisitor: Record<string, string> = {
    ems_a: '客户A',
    ems_b: 'customer-b',
  }
  f.config(async (_id, tok) => ({
    success: true,
    data: { agent_id: 'agent', visitor_id: tokenVisitor[tok] || '' },
  }))
  f.listSessions(async (_id, tok) => ({
    success: true,
    data: {
      sessions: tok === 'ems_a'
        ? [{ id: 'sess-a', sig: 'sig-a', title: '订单A', has_messages: true, created_at: '2026-11-30T01:00:00Z', updated_at: '2026-11-30T01:00:00Z' }]
        : [{ id: 'sess-b', sig: 'sig-b', title: 'Order B', has_messages: true, created_at: '2026-11-30T02:00:00Z', updated_at: '2026-11-30T02:00:00Z' }],
    },
  }))

  // Header sanitizer drops non-ASCII / control chars so browser fetch() never throws ByteString TypeError.
  assert.equal(f.api.safeEmbedVisitorHeader('客户A'), '')
  assert.equal(f.api.safeEmbedVisitorHeader('bad\nvalue'), '')
  assert.equal(f.api.safeEmbedVisitorHeader('anon-uuid-1234'), 'anon-uuid-1234')

  f.provideToken('ems_a')
  await flush()
  const b = f.bridge()
  f.setContext({ orderId: 'A-secret-order' })
  assert.equal(b.visitorId.value, '客户A')
  assert.equal(b.sessionId.value, 'sess-a')
  assert.deepEqual({ ...b.hostContext.value }, { orderId: 'A-secret-order' })
  assert.equal(f.readyCalls.length, 1)

  // Parent sends reset_identity on logout/account switch: synchronously clears ALL User A state.
  f.resetIdentity('channel')
  assert.equal(b.awaitingToken.value, true)
  assert.equal(b.config.value, null)
  assert.equal(b.sessionId.value, '')
  assert.equal(b.sessionSig.value, '')
  assert.equal(b.token.value, '')
  assert.equal(b.visitorId.value, '')
  assert.equal(b.isVisitorBound.value, false)
  assert.equal(b.sessionHistory.value.length, 0)
  assert.deepEqual({ ...b.hostContext.value }, {})

  // Next user arrives via provide_token: clean bootstrap and ready signal emitted.
  f.provideToken('ems_b')
  await flush()
  assert.equal(b.awaitingToken.value, false)
  assert.equal(b.visitorId.value, 'customer-b')
  assert.equal(b.sessionId.value, 'sess-b')
  assert.deepEqual({ ...b.hostContext.value }, {})
  assert.equal(f.readyCalls.length, 2)
})

test('404 on rotated token triggers visitor switch and clears stale hostContext', async t => {
  const f = setup(t, true)
  const tokenVisitor: Record<string, string> = { ems_a: 'user-a', ems_b: 'user-b' }
  f.config(async (_id, tok) => ({ success: true, data: { agent_id: 'agent', visitor_id: tokenVisitor[tok] } }))
  f.listSessions(async (_id, tok) => ({
    success: true,
    data: {
      sessions: tok === 'ems_a'
        ? [{ id: 'sess-a-deleted', sig: 'sig-a', title: 'A', has_messages: true, created_at: '2026-11-30T01:00:00Z', updated_at: '2026-11-30T01:00:00Z' }]
        : [{ id: 'sess-b', sig: 'sig-b', title: 'B', has_messages: true, created_at: '2026-11-30T02:00:00Z', updated_at: '2026-11-30T02:00:00Z' }],
    },
  }))
  // Simulate User A's session having been deleted before User B rotates token without reset_identity.
  f.load(async (_id, tok, sid) => {
    if (tok === 'ems_b' && sid === 'sess-a-deleted') throw { $httpStatus: 404 }
    return { success: true, data: [] }
  })

  f.provideToken('ems_a')
  await flush()
  const b = f.bridge()
  f.setContext({ tenantNote: 'only-for-a' })
  assert.equal(b.sessionId.value, 'sess-a-deleted')
  assert.deepEqual({ ...b.hostContext.value }, { tenantNote: 'only-for-a' })

  f.provideToken('ems_b')
  await flush()
  assert.equal(b.visitorId.value, 'user-b')
  assert.equal(b.sessionId.value, 'sess-b')
  assert.deepEqual({ ...b.hostContext.value }, {})
  assert.equal(f.readyCalls.at(-1)?.visitorSwitched, true)
})

test('bridge echoes provide_token epoch on ready, buffers open_with_query with hostContext snapshots before async chat mount, and clears pending queries on reset_identity', async t => {
  const f = setup(t, true)
  f.provideToken('ems_a', 'channel', 'https://host.example', undefined, 3)
  await flush()

  const b = f.bridge()
  assert.deepEqual(f.readyCalls, [{ id: 'channel', epoch: 3 }])

  // Queries arriving immediately after ready (before EmbedChatCore async chunk mounts) are buffered FIFO
  // and each snapshots hostContext at arrival time so later set_context updates cannot overwrite earlier items.
  f.setContext({ step: 1, page: '/cart' })
  f.openWithQuery('First buffered query')
  f.setContext({ step: 2 })
  f.openWithQuery('Second buffered query')
  assert.deepEqual(
    [...b.pendingHostQueries.value].map(item => ({ query: item.query, context: { ...item.context } })),
    [
      { query: 'First buffered query', context: { step: 1, page: '/cart' } },
      { query: 'Second buffered query', context: { step: 2, page: '/cart' } },
    ],
  )
  const first = b.shiftPendingHostQuery()
  assert.deepEqual(first && { query: first.query, context: { ...first.context } }, {
    query: 'First buffered query',
    context: { step: 1, page: '/cart' },
  })
  assert.deepEqual(
    [...b.pendingHostQueries.value].map(item => ({ query: item.query, context: { ...item.context } })),
    [{ query: 'Second buffered query', context: { step: 2, page: '/cart' } }],
  )

  // reset_identity synchronously discards remaining queued queries from the previous user.
  f.resetIdentity('channel')
  assert.deepEqual([...b.pendingHostQueries.value], [])

  // Next user's token carries epoch 4 and echoes it on ready.
  f.provideToken('ems_b', 'channel', 'https://host.example', undefined, 4)
  await flush()
  assert.deepEqual(f.readyCalls, [
    { id: 'channel', epoch: 3 },
    { id: 'channel', epoch: 4 },
  ])

  // cancel_pending_queries from host close() drops buffered queries inside iframe.
  f.openWithQuery('Will be cancelled by close')
  assert.equal(b.pendingHostQueries.value.length, 1)
  f.cancelPendingQueries('channel')
  assert.equal(b.pendingHostQueries.value.length, 0)

  // bfcache-persisted pagehide must NOT emit unloading; real unload (persisted=false) does.
  f.window.dispatchEvent(Object.assign(new Event('pagehide'), { persisted: true }))
  assert.deepEqual(f.unloadingCalls, [])
  f.window.dispatchEvent(Object.assign(new Event('pagehide'), { persisted: false }))
  assert.deepEqual(f.unloadingCalls, ['channel'])
})

test('retryBootstrap after a failed silent visitor switch still emits ready with visitorSwitched: true', async t => {
  const f = setup(t, true)
  let bListAttempts = 0
  f.config(async (_id, tok) => ({
    success: true,
    data: { agent_id: 'agent', visitor_id: tok === 'ems_a' ? 'user-a' : 'user-b' },
  }))
  f.listSessions(async (_id, tok) => {
    if (tok === 'ems_a') {
      return {
        success: true,
        data: { sessions: [{ id: 'sess-a', sig: 'sig-a', title: 'A', has_messages: true, created_at: '2026-11-30T01:00:00Z', updated_at: '2026-11-30T01:00:00Z' }] },
      }
    }
    bListAttempts++
    if (bListAttempts === 1) throw new Error('temporary 503')
    return {
      success: true,
      data: { sessions: [{ id: 'sess-b', sig: 'sig-b', title: 'B', has_messages: true, created_at: '2026-11-30T02:00:00Z', updated_at: '2026-11-30T02:00:00Z' }] },
    }
  })
  f.load(async (_id, tok, sid) => {
    if (tok === 'ems_b' && sid === 'sess-a') throw { $httpStatus: 403 }
    return { success: true, data: [] }
  })

  f.provideToken('ems_a', 'channel', 'https://host.example', undefined, 1)
  await flush()
  const b = f.bridge()
  assert.equal(b.sessionId.value, 'sess-a')

  // Silent token rotation switches visitor A -> B, but B's session list fails transiently.
  f.provideToken('ems_b', 'channel', 'https://host.example', undefined, 1)
  await flush()
  assert.ok(b.loadError.value, 'failed visitor-switch bootstrap surfaces retryable loadError')

  // User clicks Retry -> bootstrap succeeds and STILL reports visitorSwitched: true so host drops A's lastContext.
  await b.retryBootstrap()
  await flush()
  assert.equal(b.sessionId.value, 'sess-b')
  assert.equal(f.readyCalls.at(-1)?.visitorSwitched, true)
})
