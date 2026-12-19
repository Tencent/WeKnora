import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import type { SearchTenantsParams, SearchTenantsResponse, TenantInfo } from '../api/tenant'
import { fixture, flush } from '../test-utils/vueFixture.ts'

const SEARCH_DEBOUNCE_MS = 300
const PAGE_SIZE = 20

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: Error) => void
  const done = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { done, resolve, reject }
}

type SearchRequest = ReturnType<typeof deferred<SearchTenantsResponse>> & { params: SearchTenantsParams }

function tenant(id: number): TenantInfo {
  return { id, name: `workspace-${id}`, created_at: '', updated_at: '' }
}

// Mount the real component lifecycle and control only the API and store boundaries.
function setup(t: TestContext) {
  const requests: SearchRequest[] = []
  const storeWrites: number[][] = []
  const authStore = {
    setAllTenants(items: TenantInfo[]) {
      storeWrites.push(Array.from(items, item => item.id))
    },
    refreshFromAuthMe: t.mock.fn(async (): Promise<void> => {}),
    setSelectedTenant: t.mock.fn(),
  }
  const error = t.mock.fn()
  const navigate = t.mock.fn()
  const persist = t.mock.fn(async () => undefined)
  const { vm, close } = fixture(t).component(new URL('./TenantSelector.vue', import.meta.url), {
    '@/api/tenant': {
      searchTenants(params: SearchTenantsParams) {
        const request = { params: { ...params }, ...deferred<SearchTenantsResponse>() }
        requests.push(request)
        return request.done
      },
    },
    '@/stores/auth': { useAuthStore: () => authStore },
    '@/composables/useRoleLabel': { useRoleLabel: () => ({ formatRole: (role: string) => role }) },
    '@/components/CreateTenantDialog.vue': { default: {} },
    '@/utils/tenantSwitch': {
      navigateAfterTenantSwitch: navigate,
      persistLastActiveTenantPreference: persist,
      stashTenantSwitchToast() {},
    },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: { error } },
  })

  function input(query: string) {
    vm.searchQuery = query
    vm.handleSearchInput()
  }

  function scrollToBottom() {
    vm.tenantListRef = { scrollTop: 70, scrollHeight: 100, clientHeight: 30 }
    vm.handleScroll()
  }

  function state() {
    return {
      ids: Array.from(vm.tenants, (item: TenantInfo) => item.id),
      total: vm.total,
      page: vm.currentPage,
      loading: vm.loading,
    }
  }

  return { vm, close, requests, storeWrites, authStore, error, navigate, persist, input, scrollToBottom, state }
}

async function succeed(request: SearchRequest, id: number, total = 1) {
  request.resolve({
    success: true,
    data: { items: [tenant(id)], total, page: request.params.page!, page_size: PAGE_SIZE },
  })
  await flush()
}

async function openWithTenants(t: TestContext) {
  const f = setup(t)
  await succeed(f.requests[0], 1, 30)
  f.vm.toggleDropdown()
  return f
}

const staleErrors = {
  'unsuccessful response': (request: SearchRequest) => request.resolve({ success: false, message: 'Stale error' }),
  'rejected request': (request: SearchRequest) => request.reject(new Error('Stale error')),
}

test('a debounced search supersedes an unresolved search', async t => {
  const f = setup(t)
  assert.equal(f.vm.loading, true)
  f.vm.toggleDropdown()
  assert.equal(f.requests.length, 1)
  await succeed(f.requests[0], 1, 30)

  f.input('old')
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
  assert.equal(f.requests.length, 2)
  assert.equal(f.vm.loading, true)

  f.input('201')
  t.mock.timers.tick(100)
  f.input(' 202 ')
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS - 1)
  assert.equal(f.requests.length, 2)
  t.mock.timers.tick(1)
  assert.equal(f.requests.length, 3)
  assert.deepEqual(f.requests[2].params, { keyword: '202', tenant_id: 202, page: 1, page_size: PAGE_SIZE })

  await succeed(f.requests[2], 202, 2)
  await succeed(f.requests[1], 101, 99)
  assert.deepEqual(f.state(), { ids: [202], total: 2, page: 1, loading: false })
  assert.deepEqual(f.storeWrites, [[1], [202]])
})

test('a late page response preserves newer results, pagination, cache, and loading', async t => {
  const f = await openWithTenants(t)
  f.scrollToBottom()
  assert.equal(f.requests[1].params.page, 2)

  f.input('new')
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
  await succeed(f.requests[2], 20, 4)

  f.scrollToBottom()
  assert.equal(f.requests[3].params.keyword, 'new')
  assert.equal(f.requests[3].params.page, 2)
  await succeed(f.requests[1], 2, 30)
  assert.deepEqual(f.state(), { ids: [20], total: 4, page: 1, loading: true })
  assert.deepEqual(f.storeWrites, [[1], [20]])

  await succeed(f.requests[3], 21, 4)
  assert.deepEqual(f.state(), { ids: [20, 21], total: 4, page: 2, loading: false })
  assert.deepEqual(f.storeWrites, [[1], [20], [20, 21]])
})

for (const [outcome, settle] of Object.entries(staleErrors)) {
  test(`a stale ${outcome} cannot toast or stop the reset request's loading`, async t => {
    const f = await openWithTenants(t)
    f.input('old')
    t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
    assert.equal(f.vm.loading, true)

    f.vm.clearSearch()
    assert.equal(f.requests.length, 3)
    assert.equal(f.requests[2].params.keyword, undefined)
    settle(f.requests[1])
    await flush()

    assert.deepEqual(f.state(), { ids: [], total: 0, page: 1, loading: true })
    assert.equal(f.error.mock.callCount(), 0)
    assert.deepEqual(f.storeWrites, [[1]])
    await succeed(f.requests[2], 2)
    assert.deepEqual(f.state(), { ids: [2], total: 1, page: 1, loading: false })
  })
}

test('a response arriving during the debounce window is discarded', async t => {
  const f = await openWithTenants(t)
  f.input('old')
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
  f.input('new')
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS - 1)

  await succeed(f.requests[1], 10, 9)
  assert.equal(f.requests.length, 2)
  assert.deepEqual(f.state(), { ids: [], total: 0, page: 1, loading: false })
  assert.deepEqual(f.storeWrites, [[1]])

  t.mock.timers.tick(1)
  assert.equal(f.requests[2].params.keyword, 'new')
  await succeed(f.requests[2], 20)
  assert.deepEqual(f.storeWrites, [[1], [20]])
})

test('scrolling waits for the debounce and retries the same page after a failure', async t => {
  const f = await openWithTenants(t)
  f.input('filtered')
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS - 1)
  f.scrollToBottom()
  assert.equal(f.requests.length, 1)
  assert.equal(f.vm.currentPage, 1)

  t.mock.timers.tick(1)
  assert.equal(f.requests[1].params.page, 1)
  await succeed(f.requests[1], 10, 3)
  f.scrollToBottom()
  assert.equal(f.requests[2].params.page, 2)
  assert.equal(f.vm.currentPage, 1)

  f.requests[2].resolve({ success: false, message: 'Page failed' })
  await flush()
  assert.equal(f.error.mock.callCount(), 1)
  assert.equal(f.error.mock.calls[0].arguments[0], 'Page failed')
  assert.deepEqual(f.state(), { ids: [10], total: 3, page: 1, loading: false })

  f.scrollToBottom()
  assert.equal(f.requests[3].params.page, 2)
  await succeed(f.requests[3], 11, 3)
  assert.deepEqual(f.state(), { ids: [10, 11], total: 3, page: 2, loading: false })
})

test('reopening with cached pages continues to page three without duplicates', async t => {
  const f = await openWithTenants(t)
  f.scrollToBottom()
  assert.equal(f.requests[1].params.page, 2)
  await succeed(f.requests[1], 2, 30)
  assert.deepEqual(f.state(), { ids: [1, 2], total: 30, page: 2, loading: false })

  f.vm.closeDropdown()
  f.vm.toggleDropdown()
  assert.equal(f.requests.length, 2)
  f.scrollToBottom()
  assert.equal(f.requests.length, 3)
  assert.equal(f.requests[2].params.page, 3)

  await succeed(f.requests[2], 3, 30)
  assert.deepEqual(f.state(), { ids: [1, 2, 3], total: 30, page: 3, loading: false })
})

test('reopening after a cancelled page load allows retrying page two', async t => {
  const f = await openWithTenants(t)
  f.scrollToBottom()
  assert.equal(f.requests[1].params.page, 2)

  f.vm.closeDropdown()
  f.vm.toggleDropdown()
  assert.equal(f.requests.length, 2)
  f.scrollToBottom()
  assert.equal(f.requests[2].params.page, 2)

  await succeed(f.requests[1], 2, 30)
  assert.deepEqual(f.state(), { ids: [1], total: 30, page: 1, loading: true })
  await succeed(f.requests[2], 3, 30)
  assert.deepEqual(f.state(), { ids: [1, 3], total: 30, page: 2, loading: false })
  assert.deepEqual(f.storeWrites, [[1], [1, 3]])
})

test('clearing the search cancels a pending debounce and makes one unfiltered request', async t => {
  const f = await openWithTenants(t)
  f.input('filtered')
  f.vm.clearSearch()
  assert.equal(f.vm.searchQuery, '')
  assert.equal(f.vm.searchTimer, null)
  assert.equal(f.requests.length, 2)
  assert.equal(f.requests[1].params.keyword, undefined)
  assert.equal(f.requests[1].params.page, 1)
  await succeed(f.requests[1], 2)

  t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
  assert.equal(f.requests.length, 2)
  assert.deepEqual(f.state(), { ids: [2], total: 1, page: 1, loading: false })
})

test('closing the dropdown cancels a pending debounce before reopening', async t => {
  const f = await openWithTenants(t)
  f.input('filtered')
  f.vm.closeDropdown()
  assert.equal(f.vm.showDropdown, false)
  assert.equal(f.vm.searchQuery, '')
  assert.equal(f.vm.searchTimer, null)
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
  assert.equal(f.requests.length, 1)

  f.vm.toggleDropdown()
  assert.equal(f.requests.length, 2)
  assert.equal(f.requests[1].params.keyword, undefined)
  await succeed(f.requests[1], 2)
})

test('closing clears filtered results and invalidates a filtered request before reopening', async t => {
  const f = await openWithTenants(t)
  f.input('filtered')
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
  await succeed(f.requests[1], 10, 3)
  f.scrollToBottom()
  assert.equal(f.requests[2].params.keyword, 'filtered')

  f.vm.closeDropdown()
  assert.deepEqual(f.state(), { ids: [], total: 0, page: 1, loading: false })
  f.vm.toggleDropdown()
  assert.deepEqual(f.requests[3].params, { keyword: undefined, tenant_id: undefined, page: 1, page_size: PAGE_SIZE })

  await succeed(f.requests[2], 11, 3)
  assert.deepEqual(f.state(), { ids: [], total: 0, page: 1, loading: true })
  assert.deepEqual(f.storeWrites, [[1], [10]])
  await succeed(f.requests[3], 2)
  assert.deepEqual(f.state(), { ids: [2], total: 1, page: 1, loading: false })
})

test('closing after deleting the query discards the previous filtered results', async t => {
  const f = await openWithTenants(t)
  f.input('filtered')
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
  await succeed(f.requests[1], 10, 3)

  f.input('')
  f.vm.closeDropdown()
  assert.deepEqual(f.state(), { ids: [], total: 0, page: 1, loading: false })
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
  assert.equal(f.requests.length, 2)

  f.vm.toggleDropdown()
  assert.equal(f.requests.length, 3)
  assert.equal(f.requests[2].params.keyword, undefined)
  await succeed(f.requests[2], 2)
})

test('unmount cancels a scheduled search', async t => {
  const f = await openWithTenants(t)
  f.input('filtered')
  f.close()
  assert.equal(f.vm.searchTimer, null)
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
  void f.vm.loadTenants(false)
  await flush()
  assert.equal(f.requests.length, 1)
  assert.deepEqual(f.state(), { ids: [1], total: 30, page: 1, loading: false })
  assert.deepEqual(f.storeWrites, [[1]])
})

for (const [outcome, settle] of Object.entries({
  'successful response': (request: SearchRequest) => succeed(request, 99, 99),
  ...staleErrors,
})) {
  test(`unmount ignores a late ${outcome}`, async t => {
    const f = setup(t)
    assert.equal(f.vm.loading, true)
    f.close()
    assert.equal(f.vm.loading, false)

    await settle(f.requests[0])
    await flush()
    assert.deepEqual(f.state(), { ids: [], total: 0, page: 1, loading: false })
    assert.deepEqual(f.storeWrites, [])
    assert.equal(f.error.mock.callCount(), 0)
  })
}

test('unmount during the post-creation refresh prevents tenant switching', async t => {
  const f = setup(t)
  await succeed(f.requests[0], 1)
  const refresh = deferred<void>()
  f.authStore.refreshFromAuthMe.mock.mockImplementation(() => refresh.done)
  const created = { done: f.vm.onTenantCreated(tenant(2)) }
  assert.equal(f.authStore.refreshFromAuthMe.mock.callCount(), 1)

  f.close()
  refresh.resolve()
  await created.done
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
  await flush()
  assert.equal(f.authStore.setSelectedTenant.mock.callCount(), 0)
  assert.equal(f.persist.mock.callCount(), 0)
  assert.equal(f.navigate.mock.callCount(), 0)
})
