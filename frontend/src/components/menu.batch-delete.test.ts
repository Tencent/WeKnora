import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { computed, nextTick, ref, watch, type ComputedRef } from 'vue'
import { ScriptTarget, transpileModule } from 'typescript'
import {
  bucketHasMore,
  createEmptyBucket,
  removeSessionFromBuckets,
  type SidebarSessionBucket,
} from './sessionSidebarBuckets'

// Execute the sidebar batch state, watcher, and handlers with deferred API responses
// and real bucket reconciliation. Mock only the dialog and API boundaries so targets
// and local effects remain observable.
const source = readFileSync(new URL('./menu.vue', import.meta.url), 'utf8')
const stateStart = source.indexOf('const allSessionIds = '),
  stateEnd = source.indexOf('const canAccessAllTenants = ', stateStart)
const start = source.indexOf('const enterBatchMode = '),
  end = source.indexOf('const handleSessionMenuClick = ', start)
assert(stateStart >= 0 && stateEnd > stateStart)
assert(start >= 0 && end > start)

interface Confirmation {
  body?: string
  onConfirm(): Promise<void>
  onClose?(): void
}

interface FixtureOptions {
  buckets?: Record<string, SidebarSessionBucket>
  activeBucketKey?: string
  selected?: string[]
  chatid?: string
  failRefill?: boolean
}

function fixture(options?: FixtureOptions) {
  const defaultBuckets: Record<string, SidebarSessionBucket> = {
    web: {
      ...createEmptyBucket({ key: 'web', apiSource: '', label: 'Chats', kind: 'web' }),
      items: [
        { id: 'A', title: 'A', created_at: '2026-11-04T00:00:00Z' },
        { id: 'B', title: 'B', created_at: '2026-11-04T00:00:00Z' },
      ],
      total: 2,
    },
  }
  const selected = ref(options?.selected ? [...options.selected] : ['A']),
    deleting = ref(false),
    buckets = ref<Record<string, SidebarSessionBucket>>(options?.buckets ?? defaultBuckets),
    activeBucketKey = ref(options?.activeBucketKey ?? 'web'),
    activeBucket = computed(() => buckets.value[activeBucketKey.value]),
    calls: string[][] = [],
    refillPages: Array<{ key: string; page?: number }> = [],
    fillViewportCalls: string[] = [],
    navigation: string[] = [],
    notices: string[] = [],
    updates: Record<string, unknown>[] = []
  let deleteAllCalls = 0
  let confirm!: Confirmation
  let settle!: (result: { success: boolean }) => void
  let reject!: (error: Error) => void
  let destroyed = 0
  const response = new Promise<{ success: boolean }>((yes, no) => {
    settle = yes
    reject = no
  })
  const context = {
    computed,
    watch,
    batchMode: ref(true),
    batchSelectedIds: selected,
    batchDeleting: deleting,
    activeSessionBucketKey: activeBucketKey,
    activeBucket,
    sessionBuckets: buckets,
    route: { params: { chatid: options?.chatid ?? 'A' } },
    router: { push: (path: string) => navigation.push(path) },
    t: (key: string, params?: Record<string, unknown>) =>
      params ? `${key}:${JSON.stringify(params)}` : key,
    DialogPlugin: {
      confirm: (options: Confirmation) => {
        confirm = options
        return {
          destroy: () => destroyed++,
          update: (options: Record<string, unknown>) => updates.push(options),
        }
      },
    },
    MessagePlugin: {
      success: () => notices.push('success'),
      error: () => notices.push('error'),
    },
    batchDelSessions: (ids: string[]) => {
      calls.push(ids)
      return response
    },
    deleteAllSessions: () => {
      deleteAllCalls++
      return response
    },
    bucketHasMore,
    removeSessionFromBuckets,
    syncMenuStoreFromBuckets() {},
    loadBucketPage: async (key: string, page?: number) => {
      refillPages.push({ key, page })
      if (options?.failRefill) {
        throw new Error('Synthetic refill failure')
      }
    },
    ensureBucketFillsViewport: async (key: string) => {
      fillViewportCalls.push(key)
    },
  }
  const code = transpileModule(
    source.slice(stateStart, stateEnd) +
      '\n' +
      source.slice(start, end) +
      '\nreturn {allSessionIds, isAllBatchSelected, isBatchIndeterminate, batchDisplayCount, handleInlineBatchDelete, toggleBatchSelect, toggleBatchSelectAll, enterBatchMode, exitBatchMode};',
    { compilerOptions: { target: ScriptTarget.ES2022 } },
  ).outputText
  const handlers = new Function(...Object.keys(context), code)(...Object.values(context)) as {
    allSessionIds: ComputedRef<string[]>
    isAllBatchSelected: ComputedRef<boolean>
    isBatchIndeterminate: ComputedRef<boolean>
    batchDisplayCount: ComputedRef<number>
    handleInlineBatchDelete(): void
    toggleBatchSelect(id: string): void
    toggleBatchSelectAll(checked: boolean): void
    enterBatchMode(): void
    exitBatchMode(): void
  }
  return {
    handlers,
    batchMode: context.batchMode,
    route: context.route,
    selected,
    deleting,
    buckets,
    activeBucketKey,
    allSessionIds: handlers.allSessionIds,
    isAllBatchSelected: handlers.isAllBatchSelected,
    isBatchIndeterminate: handlers.isBatchIndeterminate,
    batchDisplayCount: handlers.batchDisplayCount,
    remaining: (key?: string) =>
      (buckets.value[key ?? activeBucketKey.value]?.items ?? []).map((row) => row.id),
    calls,
    refillPages,
    fillViewportCalls,
    deleteAllCalls: () => deleteAllCalls,
    navigation,
    notices,
    updates,
    settle,
    reject,
    confirm: () => confirm,
    destroyed: () => destroyed,
  }
}

test('batch deletion freezes confirmed IDs and reconciles only those conversations', async () => {
  const f = fixture()
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  assert.deepEqual(f.calls, [['A']])
  // A late selection update must never change the acknowledged target set.
  f.selected.value = ['B']
  f.settle({ success: true })
  await pending
  assert.deepEqual(f.remaining(), ['B'])
  assert.deepEqual(f.navigation, ['/platform/creatChat'])
  assert.deepEqual(f.notices, ['success'])
})

test('batch confirmation suppresses duplicate writes and locks selection while pending', async () => {
  const f = fixture()
  f.handlers.handleInlineBatchDelete()
  const first = f.confirm().onConfirm()
  const repeated = f.confirm().onConfirm()
  f.handlers.toggleBatchSelect('B')
  f.handlers.toggleBatchSelectAll(false)
  f.handlers.exitBatchMode()
  f.handlers.enterBatchMode()
  f.handlers.handleInlineBatchDelete()
  assert.equal(f.batchMode.value, true)
  const snapshot = [...f.selected.value]
  f.settle({ success: true })
  await Promise.all([first, repeated])
  assert.deepEqual(f.calls, [['A']])
  assert.deepEqual(snapshot, ['A'])
  assert.equal(f.deleting.value, false)
  assert.equal(f.destroyed(), 1)
  assert.equal(f.updates[0]?.confirmLoading, true)
})

test('batch failures release the guard without claiming success or discarding local targets', async () => {
  const f = fixture()
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.reject(new Error('Synthetic interrupted response'))
  await pending
  assert.deepEqual(f.calls, [['A']])
  assert.deepEqual(f.remaining(), ['A', 'B'])
  assert.deepEqual(f.notices, ['error'])
  assert.equal(f.deleting.value, false)
  assert.equal(f.destroyed(), 1)
})

test('cancelling a batch confirmation never sends a mutation', () => {
  const f = fixture()
  f.handlers.handleInlineBatchDelete()
  f.confirm().onClose?.()
  assert.deepEqual(f.calls, [])
  assert.deepEqual(f.remaining(), ['A', 'B'])
})

test('select-all submits the loaded IDs and stays fixed while transport is pending', async () => {
  const f = fixture()
  f.selected.value = ['A', 'B']
  assert.equal(f.isAllBatchSelected.value, true)
  f.handlers.handleInlineBatchDelete()
  assert.equal(f.confirm().body, 'batchManage.deleteConfirmBody:{"count":2}')
  const pending = f.confirm().onConfirm()
  f.confirm().onClose?.()
  assert.equal(f.destroyed(), 0, 'A pending mutation cannot be dismissed as cancelled')
  f.selected.value = ['B']
  f.settle({ success: true })
  await pending
  await f.confirm().onConfirm()
  assert.deepEqual(f.calls, [['A', 'B']])
  assert.equal(f.deleteAllCalls(), 0)
  assert.deepEqual(f.navigation, ['/platform/creatChat'])
  assert.deepEqual(f.remaining(), [])
  assert.equal(f.batchMode.value, false)
  assert.equal(f.destroyed(), 1)
})

test('the request uses the IDs acknowledged when the confirmation opened', async () => {
  const f = fixture()
  f.handlers.handleInlineBatchDelete()
  f.selected.value = ['B']
  const pending = f.confirm().onConfirm()
  f.settle({ success: true })
  await pending
  assert.deepEqual(f.calls, [['A']])
  assert.deepEqual(f.remaining(), ['B'])
})

test('an unsuccessful response preserves targets and allows a new explicit attempt', async () => {
  const f = fixture()
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.settle({ success: false })
  await pending
  assert.deepEqual(f.remaining(), ['A', 'B'])
  assert.deepEqual(f.selected.value, ['A'])
  assert.deepEqual(f.notices, ['error'])
  assert.equal(f.deleting.value, false)
  f.handlers.handleInlineBatchDelete()
  await f.confirm().onConfirm()
  assert.deepEqual(f.calls, [['A'], ['A']])
})

test('deleting another conversation preserves the active route', async () => {
  const f = fixture()
  f.route.params.chatid = 'B'
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.settle({ success: true })
  await pending
  assert.deepEqual(f.remaining(), ['B'])
  assert.deepEqual(f.navigation, [])
})

test('an empty selection never opens a confirmation or sends a request', () => {
  const f = fixture()
  f.selected.value = []
  f.handlers.handleInlineBatchDelete()
  assert.equal(f.confirm(), undefined)
  assert.deepEqual(f.calls, [])
})

test('a failed select-all request preserves conversations and releases the lock', async () => {
  const f = fixture()
  f.selected.value = ['A', 'B']
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.reject(new Error('Synthetic select-all failure'))
  await pending
  assert.deepEqual(f.calls, [['A', 'B']])
  assert.equal(f.deleteAllCalls(), 0)
  assert.deepEqual(f.remaining(), ['A', 'B'])
  assert.deepEqual(f.selected.value, ['A', 'B'])
  assert.deepEqual(f.navigation, [])
  assert.deepEqual(f.notices, ['error'])
  assert.equal(f.deleting.value, false)
})

test('selecting all in an API-only bucket submits loaded API IDs and uses loaded count', async () => {
  const f = fixture({
    activeBucketKey: 'api',
    selected: [],
    chatid: 'api-1',
    buckets: {
      api: {
        ...createEmptyBucket({ key: 'api', apiSource: 'api', label: 'API', kind: 'api' }),
        items: [
          { id: 'api-1', title: 'API 1', created_at: '2026-11-04T00:00:00Z' },
          { id: 'api-2', title: 'API 2', created_at: '2026-11-04T00:00:00Z' },
        ],
        total: 5,
      },
    },
  })
  f.handlers.toggleBatchSelectAll(true)
  assert.deepEqual(f.allSessionIds.value, ['api-1', 'api-2'])
  assert.equal(f.batchDisplayCount.value, 2)
  assert.equal(f.isAllBatchSelected.value, true)
  f.handlers.handleInlineBatchDelete()
  assert.equal(f.confirm().body, 'batchManage.deleteConfirmBody:{"count":2}')
  const pending = f.confirm().onConfirm()
  f.settle({ success: true })
  await pending
  assert.deepEqual(f.calls, [['api-1', 'api-2']])
  assert.equal(f.deleteAllCalls(), 0)
  assert.deepEqual(f.remaining('api'), [])
  assert.equal(f.buckets.value.api.loaded, false)
  assert.equal(f.buckets.value.api.page, 0)
  assert.deepEqual(f.navigation, ['/platform/creatChat'])
  await new Promise((resolve) => setImmediate(resolve))
  assert.deepEqual(f.refillPages, [{ key: 'api', page: 1 }])
  assert.deepEqual(f.fillViewportCalls, ['api'])
})

test('deleting a subset of a paginated bucket refills from page 1 without hiding surviving items', async () => {
  const f = fixture({
    activeBucketKey: 'api',
    selected: ['api-1'],
    chatid: 'api-2',
    buckets: {
      api: {
        ...createEmptyBucket({ key: 'api', apiSource: 'api', label: 'API', kind: 'api' }),
        loaded: true,
        page: 1,
        items: [
          { id: 'api-1', title: 'API 1', created_at: '2026-11-04T00:00:00Z' },
          { id: 'api-2', title: 'API 2', created_at: '2026-11-04T00:00:00Z' },
        ],
        total: 5,
      },
    },
  })
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.settle({ success: true })
  await pending
  await new Promise((resolve) => setImmediate(resolve))
  assert.deepEqual(f.remaining('api'), ['api-2'])
  assert.equal(f.buckets.value.api.loaded, true)
  assert.deepEqual(f.refillPages, [{ key: 'api', page: 1 }])
  assert.deepEqual(f.fillViewportCalls, ['api'])
  assert.deepEqual(f.notices, ['success'])
})

test('post-delete refill failure does not turn a succeeded delete into an error notice', async () => {
  const f = fixture({
    activeBucketKey: 'api',
    selected: ['api-1', 'api-2'],
    failRefill: true,
    buckets: {
      api: {
        ...createEmptyBucket({ key: 'api', apiSource: 'api', label: 'API', kind: 'api' }),
        loaded: true,
        page: 1,
        items: [
          { id: 'api-1', title: 'API 1', created_at: '2026-11-04T00:00:00Z' },
          { id: 'api-2', title: 'API 2', created_at: '2026-11-04T00:00:00Z' },
        ],
        total: 5,
      },
    },
  })
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.settle({ success: true })
  await pending
  await new Promise((resolve) => setImmediate(resolve))
  assert.deepEqual(f.refillPages, [{ key: 'api', page: 1 }])
  assert.deepEqual(f.fillViewportCalls, [])
  assert.deepEqual(f.notices, ['success'])
  assert.equal(f.deleting.value, false)
})

test('selecting all with web and API buckets only deletes the active bucket', async () => {
  const f = fixture({
    activeBucketKey: 'api',
    selected: [],
    chatid: 'web-1',
    buckets: {
      web: {
        ...createEmptyBucket({ key: 'web', apiSource: '', label: 'Chats', kind: 'web' }),
        items: [
          { id: 'web-1', title: 'Web 1', created_at: '2026-11-04T00:00:00Z' },
          { id: 'web-2', title: 'Web 2', created_at: '2026-11-04T00:00:00Z' },
        ],
        total: 2,
      },
      api: {
        ...createEmptyBucket({ key: 'api', apiSource: 'api', label: 'API', kind: 'api' }),
        items: [
          { id: 'api-1', title: 'API 1', created_at: '2026-11-04T00:00:00Z' },
          { id: 'api-2', title: 'API 2', created_at: '2026-11-04T00:00:00Z' },
        ],
        total: 2,
      },
    },
  })
  f.handlers.toggleBatchSelectAll(true)
  assert.deepEqual(f.allSessionIds.value, ['api-1', 'api-2'])
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.settle({ success: true })
  await pending
  assert.deepEqual(f.calls, [['api-1', 'api-2']])
  assert.equal(f.deleteAllCalls(), 0)
  assert.deepEqual(f.remaining('api'), [])
  assert.deepEqual(f.remaining('web'), ['web-1', 'web-2'])
  assert.deepEqual(f.navigation, [])
})

test('switching active bucket clears selected IDs and handles undefined activeBucket', async () => {
  const f = fixture({
    activeBucketKey: 'web',
    selected: ['web-1'],
    buckets: {
      web: {
        ...createEmptyBucket({ key: 'web', apiSource: '', label: 'Chats', kind: 'web' }),
        items: [{ id: 'web-1', title: 'Web 1', created_at: '2026-11-04T00:00:00Z' }],
        total: 1,
      },
      api: {
        ...createEmptyBucket({ key: 'api', apiSource: 'api', label: 'API', kind: 'api' }),
        items: [{ id: 'api-1', title: 'API 1', created_at: '2026-11-04T00:00:00Z' }],
        total: 1,
      },
    },
  })
  f.activeBucketKey.value = 'api'
  await nextTick()
  assert.deepEqual(f.selected.value, [])
  assert.deepEqual(f.allSessionIds.value, ['api-1'])
  f.activeBucketKey.value = 'missing'
  await nextTick()
  assert.deepEqual(f.allSessionIds.value, [])
  assert.equal(f.isAllBatchSelected.value, false)
  assert.equal(f.isBatchIndeterminate.value, false)
})
