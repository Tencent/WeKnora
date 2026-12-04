import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { ref } from 'vue'
import { ScriptTarget, transpileModule } from 'typescript'
import {
  applyBucketCountProbe, bucketVisible, createEmptyBucket, isChannelBucketKey,
  markBucketLoadFailed, mergeBucketPage, SIDEBAR_BUCKET_PAGE_SIZE,
} from './sessionSidebarBuckets'

// Exercise the production count/list handlers; only replace their API and DOM boundaries.
const source = readFileSync(new URL('./menu.vue', import.meta.url), 'utf8')
const start = source.indexOf('const probeChannelBucketCounts = ')
const end = source.indexOf('const syncActiveBucketFromChat = ', start)
assert(start >= 0 && end > start)
interface ListResponse { total: number; data: Array<{ id: string }> }
function deferred() {
  let resolve!: (response: ListResponse) => void
  let reject!: (error: Error) => void
  const promise = new Promise<ListResponse>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}
function fixture(api?: (page: number, size: number) => Promise<ListResponse>) {
  const buckets = ref({ api: createEmptyBucket({ key: 'api', apiSource: 'api', label: 'API', kind: 'api' }) })
  const calls: number[][] = []
  let fail = true
  const context = {
    sessionBuckets: buckets, bucketRequestToken: 1, activeSessionBucketKey: ref('web'),
    SIDEBAR_BUCKET_PAGE_SIZE, applyBucketCountProbe, isChannelBucketKey,
    markBucketLoadFailed, mergeBucketPage,
    getSessionsList: async (page: number, size: number) => {
      calls.push([page, size])
      if (api) return api(page, size)
      if (fail) throw new Error('synthetic network failure')
      return { total: 2, data: [{ id: `session-${page}` }] }
    },
    mapSessionRow: (row: unknown) => row,
    syncMenuStoreFromBuckets() {}, refreshSessionListScrollability: async () => {},
    ensureBucketFillsViewport: async () => {},
  }
  const code = transpileModule(source.slice(start, end) +
    '\nreturn { probeChannelBucketCounts, loadBucketPage, switchSessionBucket };',
    { compilerOptions: { target: ScriptTarget.ES2022 } }).outputText
  const handlers = new Function(...Object.keys(context), code)(...Object.values(context)) as {
    probeChannelBucketCounts(keys: string[], token: number): Promise<void>
    loadBucketPage(key: string, page?: number, token?: number): Promise<void>
    switchSessionBucket(key: string): Promise<void>
  }
  return { buckets, calls, handlers, succeed: () => { fail = false } }
}

test('failed API count probe keeps its folder discoverable without asserting it is empty', async () => {
  const f = fixture()
  await f.handlers.probeChannelBucketCounts(['api'], 1)
  assert.equal(bucketVisible(f.buckets.value.api), true)
  assert.equal(f.buckets.value.api.countKnown, false)
  assert.equal(f.buckets.value.api.loadFailed, true)
  // A genuinely empty successful response may hide the folder again.
  assert.equal(bucketVisible(applyBucketCountProbe(f.buckets.value.api, 0)), false)
})

test('failed initial API list remains unloaded and switching back retries page one', async () => {
  const f = fixture()
  await f.handlers.switchSessionBucket('api')
  assert.equal(f.buckets.value.api.loaded, false)
  assert.equal(f.buckets.value.api.loadFailed, true)
  await f.handlers.switchSessionBucket('web')
  f.succeed()
  await f.handlers.switchSessionBucket('api')
  assert.deepEqual(f.calls, [[1, 30], [1, 30]])
  assert.equal(f.buckets.value.api.loadFailed, false)
  assert.equal(f.buckets.value.api.loaded, true)
  assert.equal(f.buckets.value.api.countKnown, true)
  assert.equal(bucketVisible(f.buckets.value.api), true)
  assert.deepEqual(f.buckets.value.api.items.map(row => row.id), ['session-1'])
})

test('pagination failure retains rows and the retry repeats the failed page', async () => {
  const f = fixture()
  f.buckets.value.api = mergeBucketPage(f.buckets.value.api, [{ id: 'session-1' }], 2, 1)
  await f.handlers.loadBucketPage('api')
  assert.equal(f.buckets.value.api.page, 1)
  assert.deepEqual(f.buckets.value.api.items.map(row => row.id), ['session-1'])
  assert.equal(f.buckets.value.api.loadFailed, true)
  f.succeed()
  await f.handlers.loadBucketPage('api')
  assert.deepEqual(f.calls, [[2, 30], [2, 30]])
  assert.deepEqual(f.buckets.value.api.items.map(row => row.id), ['session-1', 'session-2'])
  assert.equal(f.buckets.value.api.loadFailed, false)
})

test('obsolete count and list failures do not mark the current workspace buckets', async () => {
  const f = fixture()
  await f.handlers.probeChannelBucketCounts(['api'], 0)
  await f.handlers.loadBucketPage('api', 1, 0)
  assert.equal(f.buckets.value.api.loadFailed, false)
})


test('late count failure cannot release the in-flight list guard', async () => {
  const probe = deferred(), list = deferred()
  const f = fixture((_page, size) => size === 1 ? probe.promise : list.promise)
  const probing = f.handlers.probeChannelBucketCounts(['api'], 1)
  const loading = f.handlers.loadBucketPage('api', 1)
  probe.reject(new Error('late probe failure'))
  await probing
  assert.equal(f.buckets.value.api.loading, true)
  assert.equal(f.buckets.value.api.loadFailed, false)
  await f.handlers.loadBucketPage('api', 1)
  assert.equal(f.calls.length, 2)
  list.resolve({ total: 1, data: [{ id: 'loaded' }] })
  await loading
})

test('late count success cannot replace a completed list with the probe snapshot', async () => {
  const probe = deferred(), list = deferred()
  const f = fixture((_page, size) => size === 1 ? probe.promise : list.promise)
  const probing = f.handlers.probeChannelBucketCounts(['api'], 1)
  const loading = f.handlers.loadBucketPage('api', 1)
  list.resolve({ total: 1, data: [{ id: 'loaded' }] })
  await loading
  probe.resolve({ total: 0, data: [] })
  await probing
  assert.equal(f.buckets.value.api.loaded, true)
  assert.equal(f.buckets.value.api.page, 1)
  assert.equal(f.buckets.value.api.total, 1)
  assert.deepEqual(f.buckets.value.api.items.map(row => row.id), ['loaded'])
  assert.equal(bucketVisible(f.buckets.value.api), true)
})

test('late count success preserves the failed list retry state', async () => {
  const probe = deferred(), list = deferred()
  const f = fixture((_page, size) => size === 1 ? probe.promise : list.promise)
  const probing = f.handlers.probeChannelBucketCounts(['api'], 1)
  const loading = f.handlers.loadBucketPage('api', 1)
  list.reject(new Error('list interrupted'))
  await loading
  probe.resolve({ total: 0, data: [] })
  await probing
  assert.equal(f.buckets.value.api.loadFailed, true)
  assert.equal(f.buckets.value.api.loaded, false)
  assert.equal(bucketVisible(f.buckets.value.api), true)
})

test('late count failure cannot mark an already successful list failed', async () => {
  const probe = deferred(), list = deferred()
  const f = fixture((_page, size) => size === 1 ? probe.promise : list.promise)
  const probing = f.handlers.probeChannelBucketCounts(['api'], 1)
  const loading = f.handlers.loadBucketPage('api', 1)
  list.resolve({ total: 1, data: [{ id: 'loaded' }] })
  await loading
  probe.reject(new Error('late probe failure'))
  await probing
  assert.equal(f.buckets.value.api.loadFailed, false)
  assert.equal(f.buckets.value.api.loading, false)
  assert.deepEqual(f.buckets.value.api.items.map(row => row.id), ['loaded'])
})
