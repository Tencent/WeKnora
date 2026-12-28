import assert from 'node:assert/strict'
import { after, before, test, type TestContext } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createServer, type ViteDevServer } from 'vite'
import { createPinia } from 'pinia'

let server: ViteDevServer
let useBrowserConnectionStore: typeof import('./browserConnection').useBrowserConnectionStore

before(async () => {
  ;(globalThis as any).__browserConnectionTestRequest = () => {
    throw new Error('Unexpected network request')
  }
  server = await createServer({
    configFile: false,
    plugins: [{
      name: 'browser-connection-store-test',
      enforce: 'pre',
      resolveId(id) { if (id.endsWith('/utils/request')) return '\0offline-request' },
      load(id) {
        if (id === '\0offline-request') {
          return 'const request = (...args) => globalThis.__browserConnectionTestRequest(...args); export { request as get, request as post, request as put, request as del };'
        }
      },
    }],
    optimizeDeps: { noDiscovery: true, entries: [] },
    resolve: { alias: { '@': fileURLToPath(new URL('../', import.meta.url)) } },
    server: { middlewareMode: true, hmr: false },
    appType: 'custom',
  })
  ;({ useBrowserConnectionStore } = await server.ssrLoadModule('/src/stores/browserConnection.ts'))
})
after(async () => { await server?.close() })

test('composer keeps the browser source available until account status loads', () => {
  const store = useBrowserConnectionStore(createPinia())
  assert.equal(store.loaded, false)
  assert.equal(store.online, false)
  assert.equal(store.knownOffline, false)
})

test('an offline or unpaired extension cannot stay selected as a live source', () => {
  const store = useBrowserConnectionStore(createPinia())
  store.apply({
    enabled: true,
    connected: false,
    extension_available: true,
    device: { id: 'chrome', label: 'Chrome', last_seen_at: '' },
  })
  assert.equal(store.loaded, true)
  assert.equal(store.online, false)
  assert.equal(store.knownOffline, true)

  store.apply({ enabled: true, connected: false, extension_available: true })
  assert.equal(store.knownOffline, true)

  store.apply({ enabled: false, connected: false, extension_available: false })
  assert.equal(store.knownOffline, true)

  store.apply({
    enabled: true,
    connected: true,
    extension_available: true,
    device: { id: 'chrome', label: 'Chrome', last_seen_at: '' },
  })
  assert.equal(store.online, true)
  assert.equal(store.knownOffline, false)
})

// A controllable page for one watched store: the timers it asks for are
// recorded instead of run, so a test can count the polls that are waiting,
// and its visibilitychange listener is fired by hand.
function watchedStore(t: TestContext, isHidden: () => boolean) {
  const timers = new Map<number, { ms: number; run: () => void }>()
  const listeners = new Set<() => void>()
  const real = {
    setTimeout: globalThis.setTimeout, clearTimeout: globalThis.clearTimeout, document: (globalThis as any).document,
  }
  ;(globalThis as any).document = {
    get hidden() { return isHidden() },
    addEventListener(type: string, listener: () => void) {
      if (type === 'visibilitychange') listeners.add(listener)
    },
    removeEventListener(type: string, listener: () => void) {
      if (type === 'visibilitychange') listeners.delete(listener)
    },
  }
  let nextId = 0
  globalThis.setTimeout = ((run: () => void, ms?: number) => {
    const id = ++nextId
    timers.set(id, { ms: ms ?? 0, run })
    return id
  }) as unknown as typeof setTimeout
  globalThis.clearTimeout = ((id?: number) => {
    if (id !== undefined) timers.delete(id)
  }) as unknown as typeof clearTimeout
  const store = useBrowserConnectionStore(createPinia())
  store.watchStatus()
  t.after(() => {
    store.unwatchStatus()
    globalThis.setTimeout = real.setTimeout
    globalThis.clearTimeout = real.clearTimeout
    ;(globalThis as any).document = real.document
  })
  const settle = async () => {
    for (let i = 0; i < 6; i++) await new Promise(resolve => setImmediate(resolve))
  }
  // Only the store's own polls: other code may ask for timers of its own
  // while the page is swapped in.
  const polls = () => [...timers].filter(([, timer]) => timer.ms === 3000 || timer.ms === 5000)
  return {
    store, settle, polls,
    pendingDelays: () => polls().map(([, timer]) => timer.ms),
    visibility: () => { for (const listener of listeners) listener() },
    // Runs the waiting polls the way the event loop would.
    async fire() {
      for (const [id, timer] of polls()) { timers.delete(id); timer.run() }
      await settle()
    },
  }
}

// Polling the browser connection status is a chain of setTimeout calls. It
// must be silent in a background tab and there must never be more than one
// chain, otherwise the request rate grows behind the user's back.
test('a hidden tab stops polling entirely until it is visible again', async t => {
  let hidden = true
  const { store, polls, settle, pendingDelays, visibility, fire } = watchedStore(t, () => hidden)
  await settle()
  assert.equal(polls().length, 0, 'a hidden tab must not schedule any poll')

  hidden = false
  visibility()
  await settle()
  assert.deepEqual(pendingDelays(), [3000])

  store.apply({
    enabled: true, connected: true, extension_available: true,
    device: { id: 'chrome', label: 'Chrome', last_seen_at: '' },
  })
  await fire()
  assert.deepEqual(pendingDelays(), [5000])

  hidden = true
  visibility()
  assert.equal(polls().length, 0, 'leaving the tab drops the poll that was still waiting')
  await settle()
  assert.equal(polls().length, 0)
})

// Every return to the tab used to start one more poll chain next to the one
// already waiting, so the request rate grew with the number of tab switches.
test('coming back to the tab never leaves a second poll chain waiting', async t => {
  let hidden = false
  const { polls, settle, visibility } = watchedStore(t, () => hidden)
  await settle()
  assert.equal(polls().length, 1)

  // Away and back three times, each time quicker than the pending poll's interval.
  for (let round = 0; round < 3; round++) {
    hidden = true
    visibility()
    hidden = false
    visibility()
    await settle()
  }
  assert.equal(polls().length, 1)
})

test('coming back while a poll is still running lets that poll carry on alone', async t => {
  let hidden = false
  let release!: (value: unknown) => void
  const request = (globalThis as any).__browserConnectionTestRequest
  const response = new Promise(resolve => { release = resolve })
  ;(globalThis as any).__browserConnectionTestRequest = () => response
  t.after(() => { (globalThis as any).__browserConnectionTestRequest = request })

  // The first poll is now waiting on its request.
  const { store, polls, settle, visibility } = watchedStore(t, () => hidden)
  hidden = true
  visibility()
  hidden = false
  visibility()
  await settle()
  assert.equal(polls().length, 0, 'nothing is scheduled while a poll is still running')

  release({ data: { enabled: true, connected: true, extension_available: true } })
  await settle()
  assert.equal(polls().length, 1, 'the running poll schedules the next one itself')
  assert.equal(store.online, true)
})

// Leaving the page while a poll is still running and coming straight back
// ends the watch session and starts a new one. The poll of the session that
// ended must not wake up and schedule anything: the new session already runs
// its own chain.
test('re-entering the page while a poll is still running keeps one chain', async t => {
  let hidden = false
  const pending: Array<{ resolve: (value: unknown) => void }> = []
  const request = (globalThis as any).__browserConnectionTestRequest
  ;(globalThis as any).__browserConnectionTestRequest = (_url: unknown, options: { signal?: AbortSignal } = {}) =>
    new Promise((resolve, reject) => {
      pending.push({ resolve })
      options.signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')))
    })
  t.after(() => { (globalThis as any).__browserConnectionTestRequest = request })

  const { store, settle, pendingDelays, visibility } = watchedStore(t, () => hidden)
  await settle()
  assert.equal(pending.length, 1)

  store.unwatchStatus()
  store.watchStatus()
  await settle()
  assert.equal(pending.length, 2)

  pending[0].resolve({ data: { enabled: true, connected: true, extension_available: true } })
  await settle()
  assert.deepEqual(pendingDelays(), [], 'the poll of the session that ended schedules nothing')

  // Away and back while the new session's poll is still running.
  hidden = true
  visibility()
  hidden = false
  visibility()
  await settle()
  assert.equal(pending.length, 2, 'coming back does not start a second poll')

  pending[1].resolve({ data: { enabled: true, connected: true, extension_available: true } })
  await settle()
  assert.deepEqual(pendingDelays(), [5000])
})
