import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'
import type { AuditLog, ListAuditLogParams, ListAuditLogResponse } from '@/api/system'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

const componentFile = new URL('./SystemAuditLog.vue', import.meta.url)
const { descriptor } = parse(readFileSync(componentFile, 'utf8'), { filename: componentFile.pathname })
const script = compileScript(descriptor, { id: 'system-audit-log-race' }).content
  .replace('__expose();', '')
  .replace('return __returned__', '__expose(__returned__); return __returned__')

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

function page(ids: number[], nextCursor: number): ListAuditLogResponse {
  return {
    success: true,
    data: ids.map(id => ({
      id,
      tenant_id: 0,
      actor_user_id: '',
      actor_role: 'system_admin',
      action: 'system.setting_changed',
      scope_type: '',
      scope_id: '',
      target_type: '',
      target_id: '',
      target_user_id: '',
      request_path: '',
      request_method: '',
      outcome: 'success',
      details: null,
      created_at: '2026-11-30T00:00:00Z',
    })),
    next_cursor: nextCursor,
  }
}

function mountAuditLog(t: TestContext, nextTick: () => Promise<void> = vue.nextTick) {
  const requests: Array<ReturnType<typeof deferred<ListAuditLogResponse>> & { params: ListAuditLogParams }> = []
  const observer = { constructed: 0, disconnected: 0 }
  const observers: MockIntersectionObserver[] = []
  class MockIntersectionObserver {
    readonly observed: Element[] = []

    constructor(
      readonly callback: (entries: Pick<IntersectionObserverEntry, 'isIntersecting'>[]) => void,
      readonly options: IntersectionObserverInit,
    ) {
      observer.constructed += 1
      observers.push(this)
    }

    observe(target: Element) {
      this.observed.push(target)
    }

    disconnect() {
      observer.disconnected += 1
    }
  }

  const originalObserver = Object.getOwnPropertyDescriptor(globalThis, 'IntersectionObserver')
  Object.defineProperty(globalThis, 'IntersectionObserver', {
    configurable: true,
    value: MockIntersectionObserver,
  })
  t.after(() => {
    if (originalObserver) Object.defineProperty(globalThis, 'IntersectionObserver', originalObserver)
    else Reflect.deleteProperty(globalThis, 'IntersectionObserver')
  })

  const f = fixture(t)
  // The fixture evaluates the SFC in a separate realm, so forward the observer mock explicitly.
  const component = f.evaluate(`Object.assign(globalThis, require('test:globals'))\n${script}`, {
    'test:globals': { IntersectionObserver: globalThis.IntersectionObserver },
    vue: { ...vue, nextTick },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, locale: vue.ref('en-US') }) },
    '@/api/system': {
      listSystemAuditLog(params: ListAuditLogParams) {
        const request = { ...deferred<ListAuditLogResponse>(), params: { ...params } }
        requests.push(request)
        return request.promise
      },
    },
    '@/components/settings/SettingDrawer.vue': { default: {} },
    '@/i18n/auditActionRegistry': { AUDIT_ACTION_I18N_ROOTS: { systemGlobal: 'audit' } },
    '@/i18n/auditActionLabel': { auditActionLabel: () => '' },
    '@/stores/auth': { useAuthStore: () => ({ user: null }) },
  }).default
  const { vm, close } = f.mount(component)
  function setScrollElements() {
    // The fixture renders no template. Keep the refs populated across unmount to exercise the guards.
    const root = vue.markRaw({})
    const sentinel = vue.markRaw({})
    vm.auditScrollRoot = root
    vm.auditLoadSentinelEl = sentinel
    return { root, sentinel }
  }
  return { vm, close, requests, observer, observers, setScrollElements }
}

function auditState(vm: {
  auditEntries: AuditLog[]
  auditCursor: number
  auditHasMore: boolean
  auditError: string
  auditLoading: boolean
}) {
  return {
    ids: Array.from(vm.auditEntries, row => row.id),
    cursor: vm.auditCursor,
    hasMore: vm.auditHasMore,
    error: vm.auditError,
    loading: vm.auditLoading,
  }
}

test('loads the first page and stops cursor pagination on a zero cursor or empty page', async t => {
  const { vm, requests } = mountAuditLog(t)
  assert.deepEqual(requests[0].params, { after_id: undefined, limit: 50 })
  requests[0].resolve(page([12, 11], 11))
  await flush()
  assert.deepEqual(auditState(vm), { ids: [12, 11], cursor: 11, hasMore: true, error: '', loading: false })

  const pagination = vm.loadAuditLog(false)
  assert.deepEqual(requests[1].params, { after_id: 11, limit: 50 })
  await vm.loadAuditLog(false)
  assert.equal(requests.length, 2, 'pagination is already in flight')
  requests[1].resolve(page([10], 0))
  await pagination
  assert.deepEqual(auditState(vm), { ids: [12, 11, 10], cursor: 0, hasMore: false, error: '', loading: false })
  await vm.loadAuditLog(false)
  assert.equal(requests.length, 2)

  vm.reloadAuditLog()
  requests[2].resolve(page([20], 20))
  await flush()
  assert.deepEqual(requests[2].params, { after_id: undefined, limit: 50 })
  const emptyPage = vm.loadAuditLog(false)
  assert.deepEqual(requests[3].params, { after_id: 20, limit: 50 })
  requests[3].resolve(page([], 19))
  await emptyPage
  assert.deepEqual(auditState(vm), { ids: [20], cursor: 19, hasMore: false, error: '', loading: false })
  await vm.loadAuditLog(false)
  assert.equal(requests.length, 4)
})

test('refresh supersedes pending pagination and drops its late success', async t => {
  const { vm, requests } = mountAuditLog(t)
  requests[0].resolve(page([30], 30))
  await flush()

  const pagination = vm.loadAuditLog(false)
  assert.equal(vm.auditLoading, true)
  vm.reloadAuditLog()
  assert.equal(requests.length, 3, 'in-flight pagination must allow a refresh')
  assert.deepEqual(requests[2].params, { after_id: undefined, limit: 50 })
  assert.deepEqual(auditState(vm), { ids: [30], cursor: 30, hasMore: true, error: '', loading: true })

  requests[2].resolve(page([40], 0))
  await flush()
  const refreshed = { ids: [40], cursor: 0, hasMore: false, error: '', loading: false }
  assert.deepEqual(auditState(vm), refreshed)
  requests[1].resolve(page([29], 29))
  await pagination
  assert.deepEqual(auditState(vm), refreshed)
})

test('ignores a stale pagination failure while the refresh is pending', async t => {
  const { vm, requests } = mountAuditLog(t)
  requests[0].resolve(page([30], 30))
  await flush()

  const pagination = vm.loadAuditLog(false)
  vm.reloadAuditLog()
  assert.equal(requests.length, 3)
  requests[1].resolve({ success: false, message: 'stale API failure' })
  await pagination
  assert.deepEqual(auditState(vm), { ids: [30], cursor: 30, hasMore: true, error: '', loading: true })

  requests[2].resolve(page([40], 0))
  await flush()
  assert.deepEqual(auditState(vm), { ids: [40], cursor: 0, hasMore: false, error: '', loading: false })
})

test('consecutive refreshes keep the latest result and loading state through out-of-order settlements', async t => {
  const { vm, requests } = mountAuditLog(t)
  requests[0].resolve(page([30], 0))
  await flush()

  vm.reloadAuditLog()
  vm.reloadAuditLog()
  vm.reloadAuditLog()
  assert.equal(requests.length, 4)
  assert.deepEqual(requests.slice(1).map(request => request.params), [
    { after_id: undefined, limit: 50 },
    { after_id: undefined, limit: 50 },
    { after_id: undefined, limit: 50 },
  ])

  requests[2].reject(new Error('stale network failure'))
  await flush()
  assert.deepEqual(auditState(vm), { ids: [30], cursor: 0, hasMore: false, error: '', loading: true })
  requests[3].resolve(page([40], 40))
  await flush()
  const refreshed = { ids: [40], cursor: 40, hasMore: true, error: '', loading: false }
  assert.deepEqual(auditState(vm), refreshed)
  requests[1].resolve(page([31], 0))
  await flush()
  assert.deepEqual(auditState(vm), refreshed)
})

test('shows forbidden, generic, and API errors and recovers on retry', async t => {
  const { vm, requests } = mountAuditLog(t)
  requests[0].resolve(page([30], 30))
  await flush()

  vm.reloadAuditLog()
  requests[1].reject(Object.assign(new Error('forbidden from API'), { status: 403 }))
  await flush()
  assert.deepEqual(auditState(vm), {
    ids: [30], cursor: 30, hasMore: true, error: 'system.globalSettings.audit.forbidden', loading: false,
  })

  vm.reloadAuditLog()
  assert.equal(vm.auditError, '')
  requests[2].reject(new Error())
  await flush()
  assert.equal(vm.auditError, 'system.globalSettings.audit.errors.generic')
  assert.equal(vm.auditLoading, false)

  vm.reloadAuditLog()
  requests[3].resolve({ success: false, message: 'API error' })
  await flush()
  assert.equal(vm.auditError, 'API error')
  assert.equal(vm.auditLoading, false)

  vm.reloadAuditLog()
  assert.deepEqual(requests[4].params, { after_id: undefined, limit: 50 })
  assert.equal(vm.auditError, '')
  assert.equal(vm.auditLoading, true)
  requests[4].resolve(page([40], 0))
  await flush()
  assert.deepEqual(auditState(vm), { ids: [40], cursor: 0, hasMore: false, error: '', loading: false })
})

test('attaches the sentinel and paginates only when it intersects and another page can load', async t => {
  const delayedTick = deferred<void>()
  const nextTick = t.mock.fn(() => vue.nextTick())
  // Both mount and the watcher await a tick after the first load. Pause one to inspect a single attach.
  nextTick.mock.mockImplementationOnce(() => delayedTick.promise)
  const { vm, close, requests, observer, observers, setScrollElements } = mountAuditLog(t, nextTick)
  t.after(() => {
    close()
    delayedTick.resolve()
  })
  const { root, sentinel } = setScrollElements()
  requests[0].resolve(page([30], 30))
  await flush()

  assert.equal(observer.constructed, 1)
  const attached = observers[0]
  assert.equal(attached.observed.length, 1)
  assert.equal(attached.observed[0], sentinel)
  assert.equal(attached.options.root, root)
  assert.equal(attached.options.rootMargin, '100px 0px')

  assert.equal(vm.auditLoading, false)
  assert.equal(vm.auditHasMore, true)
  attached.callback([{ isIntersecting: false }])
  assert.equal(requests.length, 1)

  attached.callback([{ isIntersecting: true }])
  assert.equal(requests.length, 2)
  assert.deepEqual(requests[1].params, { after_id: 30, limit: 50 })
  assert.equal(vm.auditLoading, true)
  attached.callback([{ isIntersecting: true }])
  assert.equal(requests.length, 2)

  delayedTick.resolve()
  requests[1].resolve(page([29], 0))
  await flush()
  assert.equal(vm.auditLoading, false)
  assert.equal(vm.auditHasMore, false)
  const current = observers.at(-1)!
  current.callback([{ isIntersecting: true }])
  assert.equal(requests.length, 2)
})

test('the error watcher disconnects the observer and attaching during an error creates none', async t => {
  const nextTick = t.mock.fn(() => vue.nextTick())
  const { vm, requests, observer, setScrollElements } = mountAuditLog(t, nextTick)
  setScrollElements()
  requests[0].resolve(page([30], 30))
  await flush()
  const { constructed, disconnected } = observer
  assert.ok(constructed > disconnected, 'an observer must be active before the error')
  const tickCalls = nextTick.mock.callCount()

  vm.reloadAuditLog()
  requests[1].resolve({ success: false, message: 'API error' })
  await flush()
  assert.equal(vm.auditError, 'API error')
  assert.equal(nextTick.mock.callCount(), tickCalls + 1)
  assert.equal(observer.constructed, constructed)
  assert.equal(observer.disconnected, disconnected + 1)

  vm.attachAuditInfiniteScroll()
  assert.equal(observer.constructed, constructed)
})

for (const settlement of ['resolve', 'reject'] as const) {
  test(`ignores initial request ${settlement} after unmount`, async t => {
    const { vm, close, requests, observer, setScrollElements } = mountAuditLog(t)
    setScrollElements()
    const pending = auditState(vm)
    assert.equal(pending.loading, true)
    close()

    if (settlement === 'resolve') requests[0].resolve(page([30], 30))
    else requests[0].reject(new Error('late network failure'))
    await flush()
    assert.deepEqual(auditState(vm), pending)
    assert.deepEqual(observer, { constructed: 0, disconnected: 0 })

    await vm.reloadAuditLog()
    await vm.loadAuditLog(false)
    assert.equal(requests.length, 1)
    assert.deepEqual(auditState(vm), pending)
  })
}

test('unmount during the initial mounted and watch nextTick waits creates no observer', async t => {
  const tick = deferred<void>()
  const nextTick = t.mock.fn(() => tick.promise)
  const { close, requests, observer, setScrollElements } = mountAuditLog(t, nextTick)
  setScrollElements()
  requests[0].resolve(page([30], 30))
  await flush()
  assert.equal(nextTick.mock.callCount(), 2)
  assert.deepEqual(observer, { constructed: 0, disconnected: 0 })

  close()
  tick.resolve()
  await flush()
  assert.deepEqual(observer, { constructed: 0, disconnected: 0 })
})

test('unmount disconnects the active observer and a pending watch cannot reattach it', async t => {
  const tick = deferred<void>()
  let pauseNextTick = false
  const nextTick = t.mock.fn(() => pauseNextTick ? tick.promise : vue.nextTick())
  const { vm, close, requests, observer, setScrollElements } = mountAuditLog(t, nextTick)
  requests[0].resolve(page([30], 30))
  await flush()
  setScrollElements()
  vm.attachAuditInfiniteScroll()
  assert.deepEqual(observer, { constructed: 1, disconnected: 0 })

  const tickCalls = nextTick.mock.callCount()
  pauseNextTick = true
  vm.reloadAuditLog()
  requests[1].resolve(page([41, 40], 0))
  await flush()
  assert.equal(nextTick.mock.callCount(), tickCalls + 1)

  close()
  tick.resolve()
  await flush()
  assert.deepEqual(observer, { constructed: 1, disconnected: 1 })
})
