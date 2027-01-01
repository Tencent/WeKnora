import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import { fixture, flush } from '../test-utils/vueFixture.ts'
import { createPendingInvitationCounter } from '../stores/pendingInvitationCount.ts'

const invitation = (id: number, status = 'pending') => ({
  id, tenant_id: id, tenant_name: `tenant-${id}`, role: 'viewer', status, expires_at: '2026-12-01T00:00:00Z',
})
const list = (...ids: number[]) => ({ success: true, data: { invitations: ids.map(id => invitation(id)) } })

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}
type Deferred<T> = ReturnType<typeof deferred<T>>

/** Mounts MyInvitationsDialog with scripted API calls; each call is answered by the test via `lists` / `accepts` / `declines`. */
function setup(t: TestContext, options: { refresh?: () => Promise<void>, scriptCounts?: boolean } = {}) {
  const f = fixture(t)
  // Count-endpoint requests: answered by the test when `scriptCounts`, otherwise they fail (null) so the
  // authoritative refresh after accept/decline never changes the badge.
  const counts: Deferred<number | null>[] = []
  // The real ordering helper, wired to the reactive mock exactly like stores/auth.ts does.
  const counter = createPendingInvitationCounter({
    getCount: () => auth.pendingInvitationCount,
    setCount: (count) => { auth.pendingInvitationCount = count },
    fetchCount: () => {
      if (!options.scriptCounts) return Promise.resolve(null)
      const d = deferred<number | null>()
      counts.push(d)
      return d.promise
    },
  })
  const auth: any = vue.reactive({
    user: { id: 'u1' }, pendingInvitationCount: 0,
    setPendingInvitationCount(count: number) { auth.pendingInvitationCount = count },
    fetchPendingInvitationCount: () => counter.refresh(),
    beginPendingInvitationRequest: counter.beginRequest,
    applyPendingInvitationSnapshot: counter.applySnapshot,
    beginPendingInvitationAction: counter.beginAction,
    commitPendingInvitationHandled: counter.commitHandled,
    async refreshFromAuthMe() { refreshes.push(auth.user?.id ?? null); await options.refresh?.() },
  })
  // Like the store: a different signed-in user invalidates every in-flight badge request.
  vue.watch(() => auth.user?.id ?? null, () => counter.invalidate(), { flush: 'sync' })
  const refreshes: (string | null)[] = []
  const lists: Deferred<any>[] = []
  const accepts: { id: number, d: Deferred<any> }[] = []
  const declines: { id: number, d: Deferred<any> }[] = []
  const errors: string[] = []
  const successes: string[] = []
  const component = f.component(new URL('./MyInvitationsDialog.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, locale: vue.ref('en-US') }) },
    'tdesign-vue-next': {
      MessagePlugin: {
        error: (message: string) => { errors.push(message) },
        success: (message: string) => { successes.push(message) },
      },
    },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/api/tenant/invitations': {
      listMyInvitations: () => { const d = deferred<any>(); lists.push(d); return d.promise },
      acceptInvitation: (id: number) => { const d = deferred<any>(); accepts.push({ id, d }); return d.promise },
      declineInvitation: (id: number) => { const d = deferred<any>(); declines.push({ id, d }); return d.promise },
    },
  }, { visible: false })
  // Root props are not reactive after mount; write the instance's shallowReactive props to simulate the parent.
  async function setVisible(visible: boolean) {
    component.vm.$.props.visible = visible
    await flush()
  }
  const ids = () => Array.from(component.vm.invitations, (row: any) => row.id)
  // Mounts a second instance of the same component (same module scope and auth store), like a sidebar rebuild.
  function remount() {
    const next = f.mount(component.vm.$.type, { visible: false })
    return {
      ...next,
      ids: () => Array.from(next.vm.invitations, (row: any) => row.id),
      async setVisible(visible: boolean) { next.vm.$.props.visible = visible; await flush() },
    }
  }
  return { ...component, auth, refreshes, counts, lists, accepts, declines, errors, successes, setVisible, ids, remount }
}

/** Opens the dialog and resolves its first load so rows are on screen. */
async function openWith(s: ReturnType<typeof setup>, ...rowIds: number[]) {
  await s.setVisible(true)
  s.lists.at(-1)!.resolve(list(...rowIds))
  await flush()
  assert.deepEqual(s.ids(), rowIds)
  assert.equal(s.vm.loading, false)
}

const staleOutcomes: [string, (d: Deferred<any>) => void][] = [
  ['success', d => d.resolve(list(8, 9))],
  ['success: false', d => d.resolve({ success: false, message: 'stale-failure' })],
  ['reject', d => d.reject(new Error('stale-reject'))],
]

for (const [name, settle] of staleOutcomes) {
  test(`open, close and reopen: a stale ${name} response cannot overwrite the newer load`, async t => {
    const s = setup(t)
    await s.setVisible(true)
    await s.setVisible(false)
    assert.equal(s.vm.loading, false, 'closing releases loading immediately')
    await s.setVisible(true)
    assert.equal(s.lists.length, 2)
    assert.equal(s.vm.loading, true)

    settle(s.lists[0])
    await flush()
    assert.equal(s.vm.loading, true, 'a stale response must not clear loading of the newer load')
    assert.deepEqual(s.ids(), [])
    assert.equal(s.vm.error, '')
    assert.equal(s.auth.pendingInvitationCount, 0)

    s.lists[1].resolve(list(1, 2))
    await flush()
    assert.deepEqual(s.ids(), [1, 2])
    assert.equal(s.auth.pendingInvitationCount, 2)
    assert.equal(s.vm.loading, false)
    assert.equal(s.vm.error, '')
  })

  test(`concurrent reload() calls: an older ${name} response arriving last is ignored`, async t => {
    const s = setup(t)
    await s.setVisible(true)
    const first = s.vm.reload()
    const second = s.vm.reload()
    assert.equal(s.lists.length, 3)

    s.lists[2].resolve(list(1))
    await second
    assert.deepEqual(s.ids(), [1])
    assert.equal(s.auth.pendingInvitationCount, 1)

    settle(s.lists[1])
    await first
    settle(s.lists[0])
    await flush()
    assert.deepEqual(s.ids(), [1])
    assert.equal(s.vm.error, '')
    assert.equal(s.auth.pendingInvitationCount, 1)
    assert.equal(s.vm.loading, false)
  })
}

test('a failed newer load is not hidden by an older successful response', async t => {
  const s = setup(t)
  await s.setVisible(true)
  const stale = s.vm.reload()
  const newer = s.vm.reload()
  s.lists[2].reject(new Error('newer-failed'))
  await newer
  assert.equal(s.vm.error, 'newer-failed')
  s.lists[1].resolve(list(5))
  await stale
  assert.equal(s.vm.error, 'newer-failed')
  assert.deepEqual(s.ids(), [])
  assert.equal(s.auth.pendingInvitationCount, 0)
})

for (const [name, settle] of [
  ['resolve', (d: Deferred<any>) => d.resolve(list(7))],
  ['failure response', (d: Deferred<any>) => d.resolve({ success: false, message: 'late-failure' })],
  ['reject', (d: Deferred<any>) => d.reject(new Error('late-reject'))],
] as [string, (d: Deferred<any>) => void][]) {
  test(`closing the dialog while loading: a late ${name} does not mutate state`, async t => {
    const s = setup(t)
    await openWith(s, 1, 2)
    s.auth.setPendingInvitationCount(2)
    await s.setVisible(false)
    await s.setVisible(true)
    await s.setVisible(false)
    assert.equal(s.vm.loading, false)

    settle(s.lists.at(-1)!)
    settle(s.lists.at(-2)!)
    await flush()
    assert.deepEqual(s.ids(), [1, 2])
    assert.equal(s.vm.error, '')
    assert.equal(s.vm.loading, false)
    assert.equal(s.auth.pendingInvitationCount, 2)
  })

  test(`unmounting while loading: a late ${name} does not mutate state`, async t => {
    const s = setup(t)
    await openWith(s, 1, 2)
    s.auth.setPendingInvitationCount(2)
    const pending = s.vm.reload()
    s.close()

    settle(s.lists.at(-1)!)
    await pending
    await flush()
    assert.deepEqual(s.ids(), [1, 2])
    assert.equal(s.vm.error, '')
    assert.equal(s.auth.pendingInvitationCount, 2)
    assert.equal(s.vm.loading, true, 'loading is left untouched after unmount')
  })
}

test('a load that settles after the signed-in user changed is discarded', async t => {
  const s = setup(t)
  await s.setVisible(true)
  s.auth.user = { id: 'u2' }
  s.lists[0].resolve(list(1, 2))
  await flush()
  assert.deepEqual(s.ids(), [])
  assert.equal(s.auth.pendingInvitationCount, 0)
  assert.equal(s.vm.loading, false, 'the latest request still releases loading')
})

for (const kind of ['accept', 'decline'] as const) {
  const calls = (s: ReturnType<typeof setup>) => kind === 'accept' ? s.accepts : s.declines
  const act = (s: ReturnType<typeof setup>, id: number) => kind === 'accept'
    ? s.vm.onAccept(invitation(id)) : s.vm.onDecline(invitation(id))

  test(`${kind}: double-clicking the same row sends only one request`, async t => {
    const s = setup(t)
    await openWith(s, 1, 2)
    const first = act(s, 1)
    const second = act(s, 1)
    assert.equal(calls(s).length, 1)
    assert.equal(s.vm.isActing(1), true)
    // The other action on the same row is blocked as well.
    const other = kind === 'accept' ? s.vm.onDecline(invitation(1)) : s.vm.onAccept(invitation(1))
    assert.equal(s.accepts.length + s.declines.length, 1)
    calls(s)[0].d.resolve({ success: true })
    await Promise.all([first, second, other])
    assert.equal(s.vm.isActing(1), false)
    assert.equal(calls(s).length, 1)
    assert.deepEqual(s.ids(), [2])
    assert.equal(s.auth.pendingInvitationCount, 1)
  })

  test(`${kind}: row 2 stays loading when row 1 finishes first`, async t => {
    const s = setup(t)
    await openWith(s, 1, 2)
    const first = act(s, 1)
    const second = act(s, 2)
    assert.equal(calls(s).length, 2)
    assert.equal(s.vm.isActing(1), true)
    assert.equal(s.vm.isActing(2), true)

    calls(s)[0].d.resolve({ success: true })
    await first
    assert.equal(s.vm.isActing(1), false)
    assert.equal(s.vm.isActing(2), true, 'row 1 finishing must not clear row 2')
    assert.deepEqual(s.ids(), [2])

    calls(s)[1].d.resolve({ success: false, message: 'nope' })
    await second
    assert.equal(s.vm.isActing(2), false)
    assert.deepEqual(s.errors, ['nope'])
    assert.deepEqual(s.ids(), [2])
  })

  test(`${kind}: a failed request releases only its own row and can be retried`, async t => {
    const s = setup(t)
    await openWith(s, 1, 2)
    const first = act(s, 1)
    const second = act(s, 2)
    calls(s)[0].d.reject({ status: 404 })
    await first
    assert.equal(s.vm.isActing(1), false)
    assert.equal(s.vm.isActing(2), true)
    assert.deepEqual(s.errors, ['tenantInvitation.errors.notFound'])
    const retry = act(s, 1)
    assert.equal(calls(s).length, 3)
    calls(s)[2].d.resolve({ success: true })
    calls(s)[1].d.resolve({ success: true })
    await Promise.all([retry, second])
    assert.deepEqual(s.ids(), [])
  })

  test(`${kind}: a reload in flight cannot re-add the handled row or revert the badge`, async t => {
    const s = setup(t)
    await openWith(s, 1, 2)
    assert.equal(s.auth.pendingInvitationCount, 2)
    const reload = s.vm.reload()
    assert.equal(s.vm.loading, true)

    const action = act(s, 1)
    calls(s)[0].d.resolve({ success: true })
    await action
    assert.deepEqual(s.ids(), [2])
    assert.equal(s.auth.pendingInvitationCount, 1)
    assert.equal(s.vm.loading, true, 'the in-flight reload is not cancelled by the action and still owns loading')

    s.lists[1].resolve(list(1, 2))
    await reload
    assert.deepEqual(s.ids(), [2])
    assert.equal(s.auth.pendingInvitationCount, 1)
    assert.equal(s.vm.loading, false)

    // A reload started afterwards works normally.
    const next = s.vm.reload()
    s.lists[2].resolve(list(2))
    await next
    assert.deepEqual(s.ids(), [2])
    assert.equal(s.auth.pendingInvitationCount, 1)
  })

  test(`${kind}: completing after unmount keeps the shared badge in sync but skips local UI`, async t => {
    const s = setup(t, { refresh: async () => { throw new Error('refresh failed') } })
    await openWith(s, 1, 2)
    s.auth.setPendingInvitationCount(2)
    const action = act(s, 1)
    s.close()
    calls(s)[0].d.resolve({ success: true })
    await action
    await flush()
    assert.equal(s.auth.pendingInvitationCount, 1)
    assert.deepEqual(s.refreshes, kind === 'accept' ? ['u1'] : [])
    assert.deepEqual(s.ids(), [1, 2], 'local list is not touched after unmount')
    assert.deepEqual(s.successes, [])
    assert.deepEqual(s.errors, [], 'a refresh failure must not surface as an accept failure')
  })

  test(`${kind}: a failure after unmount shows no toast`, async t => {
    const s = setup(t)
    await openWith(s, 1)
    const action = act(s, 1)
    s.close()
    calls(s)[0].d.reject(new Error('boom'))
    await action
    assert.deepEqual(s.errors, [])
    assert.deepEqual(s.successes, [])
  })

  for (const [label, change] of [
    ['switching users', (auth: any) => { auth.user = { id: 'u2' } }],
    ['logging out', (auth: any) => { auth.user = null }],
  ] as [string, (auth: any) => void][]) {
    test(`${kind}: ${label} before the response skips badge, refresh, list and toasts`, async t => {
      const s = setup(t)
      await openWith(s, 1, 2)
      s.auth.setPendingInvitationCount(2)
      const action = act(s, 1)
      change(s.auth)
      calls(s)[0].d.resolve({ success: true })
      await action
      assert.equal(s.auth.pendingInvitationCount, 2)
      assert.deepEqual(s.refreshes, [])
      assert.deepEqual(s.ids(), [1, 2])
      assert.deepEqual(s.successes, [])
      assert.deepEqual(s.errors, [])
      assert.equal(s.vm.isActing(1), false)
    })

    test(`${kind}: ${label} before a failed response shows no toast`, async t => {
      const s = setup(t)
      await openWith(s, 1)
      const action = act(s, 1)
      change(s.auth)
      calls(s)[0].d.resolve({ success: false, message: 'denied' })
      await action
      assert.deepEqual(s.errors, [])
    })
  }
}

test('accept: a refreshFromAuthMe failure after a successful accept shows no error toast', async t => {
  const s = setup(t, { refresh: async () => { throw new Error('refresh failed') } })
  await openWith(s, 1, 2)
  s.auth.setPendingInvitationCount(2)
  const action = s.vm.onAccept(invitation(1))
  s.accepts[0].d.resolve({ success: true })
  await action
  assert.deepEqual(s.errors, [])
  assert.deepEqual(s.successes, ['tenantInvitation.myInbox.acceptSuccess'])
  assert.deepEqual(s.ids(), [2])
  assert.equal(s.auth.pendingInvitationCount, 1)
  assert.deepEqual(s.refreshes, ['u1'])
})

test('accept: the row is removed before the slow auth refresh completes', async t => {
  const refresh = deferred<void>()
  const s = setup(t, { refresh: () => refresh.promise })
  await openWith(s, 1, 2)
  const action = s.vm.onAccept(invitation(1))
  s.accepts[0].d.resolve({ success: true })
  await flush()
  assert.deepEqual(s.ids(), [2])
  assert.equal(s.vm.isActing(1), true, 'the row stays locked until the whole accept finishes')
  refresh.resolve()
  await action
  assert.equal(s.vm.isActing(1), false)
  assert.deepEqual(s.successes, ['tenantInvitation.myInbox.acceptSuccess'])
})

test('decline: success removes the row and shows the success toast', async t => {
  const s = setup(t)
  await openWith(s, 1, 2)
  const action = s.vm.onDecline(invitation(1))
  s.declines[0].d.resolve({ success: true })
  await action
  assert.deepEqual(s.ids(), [2])
  assert.equal(s.auth.pendingInvitationCount, 1)
  assert.deepEqual(s.successes, ['tenantInvitation.myInbox.declineSuccess'])
  assert.deepEqual(s.refreshes, [])
})

for (const kind of ['accept', 'decline'] as const) {
  const calls = (s: ReturnType<typeof setup>) => kind === 'accept' ? s.accepts : s.declines
  const act = (s: ReturnType<typeof setup>, id: number) => kind === 'accept'
    ? s.vm.onAccept(invitation(id)) : s.vm.onDecline(invitation(id))
  /** Opens [1, 2], starts the action on row 1, then closes and reopens so a second GET is in flight. */
  async function actionThenReopen(t: TestContext, options: { scriptCounts?: boolean } = {}) {
    const s = setup(t, options)
    await openWith(s, 1, 2)
    assert.equal(s.auth.pendingInvitationCount, 2)
    const action = act(s, 1)
    await s.setVisible(false)
    await s.setVisible(true)
    assert.equal(s.lists.length, 2)
    assert.equal(s.vm.loading, true)
    return { s, action }
  }

  test(`${kind}: close and reopen, the action settling first does not drop the newer GET`, async t => {
    const { s, action } = await actionThenReopen(t, { scriptCounts: true })
    calls(s)[0].d.resolve({ success: true })
    await action
    assert.deepEqual(s.ids(), [2])
    assert.equal(s.auth.pendingInvitationCount, 1)
    assert.equal(s.vm.loading, true, 'the reopened GET is still running')

    s.lists[1].resolve(list(2, 3))
    await flush()
    assert.deepEqual(s.ids(), [2, 3])
    // The GET was sent before the action succeeded, but the dialog already filters handled rows
    // out of it, so this list snapshot is applied (it cannot re-count row 1).
    assert.equal(s.auth.pendingInvitationCount, 2)
    assert.equal(s.vm.loading, false)
    assert.equal(s.counts.length, 1)
    s.counts[0].resolve(2)
    await flush()
    assert.equal(s.auth.pendingInvitationCount, 2)
  })

  test(`${kind}: reopened GET sent before success returns a new row after the refresh failed -> badge 1`, async t => {
    const s = setup(t, { scriptCounts: true })
    await openWith(s, 1)
    assert.equal(s.auth.pendingInvitationCount, 1)
    const action = act(s, 1)
    await s.setVisible(false)
    await s.setVisible(true)
    assert.equal(s.lists.length, 2)

    calls(s)[0].d.resolve({ success: true })
    await action
    assert.equal(s.auth.pendingInvitationCount, 0)
    assert.deepEqual(s.ids(), [])
    assert.equal(s.counts.length, 1)
    s.counts[0].resolve(null) // the authoritative refresh fails
    await flush()
    assert.equal(s.auth.pendingInvitationCount, 0)

    s.lists[1].resolve(list(3))
    await flush()
    assert.deepEqual(s.ids(), [3])
    assert.equal(s.auth.pendingInvitationCount, 1)
    assert.equal(s.vm.loading, false)
  })

  test(`${kind}: reopened GET [1, 3] settling before success is filtered only once row 1 is handled`, async t => {
    const s = setup(t, { scriptCounts: true })
    await openWith(s, 1)
    const action = act(s, 1)
    await s.setVisible(false)
    await s.setVisible(true)

    s.lists[1].resolve(list(1, 3))
    await flush()
    assert.deepEqual(s.ids(), [1, 3], 'row 1 is not handled yet')
    assert.equal(s.auth.pendingInvitationCount, 2)

    calls(s)[0].d.resolve({ success: true })
    await action
    assert.deepEqual(s.ids(), [3])
    assert.equal(s.auth.pendingInvitationCount, 1)
    s.counts[0].resolve(null) // refresh fails: the decrement stands
    await flush()
    assert.equal(s.auth.pendingInvitationCount, 1)
  })

  test(`${kind}: close and reopen, a GET that already excludes the row is not decremented twice`, async t => {
    const { s, action } = await actionThenReopen(t)
    s.lists[1].resolve(list(2))
    await flush()
    assert.deepEqual(s.ids(), [2])
    assert.equal(s.auth.pendingInvitationCount, 1)
    assert.equal(s.vm.loading, false)

    calls(s)[0].d.resolve({ success: true })
    await action
    assert.deepEqual(s.ids(), [2])
    assert.equal(s.auth.pendingInvitationCount, 1, 'no double decrement to 0')
  })

  test(`${kind}: a stale poll (sent before the newer GET) resolving after it is ignored`, async t => {
    const s = setup(t, { scriptCounts: true })
    await openWith(s, 1, 2)
    const action = act(s, 1)
    const poll = s.auth.fetchPendingInvitationCount() // App.vue poll, sent before the dialog reload
    await s.setVisible(false)
    await s.setVisible(true)
    s.lists[1].resolve(list(2))
    await flush()
    assert.deepEqual(s.ids(), [2])
    assert.equal(s.auth.pendingInvitationCount, 1)

    s.counts[0].resolve(2)
    await poll
    assert.equal(s.auth.pendingInvitationCount, 1, 'the older poll must not roll the badge back to 2')

    calls(s)[0].d.resolve({ success: true })
    await action
    assert.deepEqual(s.ids(), [2], 'row 1 stays excluded')
    assert.equal(s.auth.pendingInvitationCount, 1, 'the GET already excluded row 1: no decrement')
    s.counts[1].resolve(1)
    await flush()
    assert.equal(s.auth.pendingInvitationCount, 1)
  })

  test(`${kind}: a fresh poll (sent after the newer GET) that saw a new invitation is not decremented`, async t => {
    const s = setup(t, { scriptCounts: true })
    await openWith(s, 1, 2)
    const action = act(s, 1)
    await s.setVisible(false)
    await s.setVisible(true)
    s.lists[1].resolve(list(2))
    await flush()
    assert.equal(s.auth.pendingInvitationCount, 1)

    // Invitation 3 arrived: the poll sent after the GET reports 2 pending.
    const poll = s.auth.fetchPendingInvitationCount()
    s.counts[0].resolve(2)
    await poll
    assert.equal(s.auth.pendingInvitationCount, 2)

    calls(s)[0].d.resolve({ success: true })
    await action
    assert.deepEqual(s.ids(), [2], 'row 1 stays excluded')
    assert.equal(s.auth.pendingInvitationCount, 2, 'must not subtract an invitation the poll never counted')
    s.counts[1].resolve(2)
    await flush()
    assert.equal(s.auth.pendingInvitationCount, 2)
  })

  test(`${kind}: close and reopen, a GET that still has the row is decremented once and the row removed`, async t => {
    const { s, action } = await actionThenReopen(t)
    s.lists[1].resolve(list(1, 2))
    await flush()
    assert.deepEqual(s.ids(), [1, 2])
    assert.equal(s.auth.pendingInvitationCount, 2)

    calls(s)[0].d.resolve({ success: true })
    await action
    assert.deepEqual(s.ids(), [2])
    assert.equal(s.auth.pendingInvitationCount, 1)
  })

  for (const actionFirst of [true, false]) {
    test(`${kind}: sidebar rebuild, ${actionFirst ? 'action' : 'new GET'} settling first keeps [2] and count 1`, async t => {
      const s = setup(t)
      await openWith(s, 1, 2)
      const action = act(s, 1)
      s.close()
      const next = s.remount()
      await next.setVisible(true)
      assert.equal(s.lists.length, 2)
      assert.equal(next.vm.loading, true)

      if (actionFirst) {
        calls(s)[0].d.resolve({ success: true })
        await action
        s.lists[1].resolve(list(1, 2))
        await flush()
      } else {
        s.lists[1].resolve(list(1, 2))
        await flush()
        assert.deepEqual(next.ids(), [1, 2])
        assert.equal(s.auth.pendingInvitationCount, 2)
        calls(s)[0].d.resolve({ success: true })
        await action
      }
      assert.deepEqual(next.ids(), [2])
      assert.equal(s.auth.pendingInvitationCount, 1)
      assert.equal(next.vm.loading, false)
    })
  }

  test(`${kind}: logout and re-login as the same user after unmount ignores the late response`, async t => {
    const s = setup(t)
    await openWith(s, 1, 2)
    const action = act(s, 1)
    s.close()
    s.auth.user = null
    s.auth.user = { id: 'u1' }
    s.auth.setPendingInvitationCount(2)

    calls(s)[0].d.resolve({ success: true })
    await action
    assert.equal(s.auth.pendingInvitationCount, 2, 'the new session badge is untouched')
    assert.deepEqual(s.refreshes, [], 'no refreshFromAuthMe for the old session')
    assert.deepEqual(s.successes, [])

    // The row was not recorded as handled in the new session, so a fresh load still shows it.
    const next = s.remount()
    await next.setVisible(true)
    s.lists.at(-1)!.resolve(list(1, 2))
    await flush()
    assert.deepEqual(next.ids(), [1, 2])
    assert.equal(s.auth.pendingInvitationCount, 2)
  })

  test(`${kind}: handled rows are forgotten after logout and re-login`, async t => {
    const s = setup(t)
    await openWith(s, 1, 2)
    const action = act(s, 1)
    calls(s)[0].d.resolve({ success: true })
    await action
    assert.deepEqual(s.ids(), [2])
    s.close()
    s.auth.user = null
    s.auth.user = { id: 'u1' }

    const next = s.remount()
    await next.setVisible(true)
    s.lists.at(-1)!.resolve(list(1, 2))
    await flush()
    assert.deepEqual(next.ids(), [1, 2])
    assert.equal(s.auth.pendingInvitationCount, 2)
  })
}

test('two mounted visible dialogs: an older GET must not overwrite a newer shared badge', async t => {
  const s = setup(t)
  await s.setVisible(true)
  assert.equal(s.lists.length, 1)
  const newer = s.remount()
  await newer.setVisible(true)
  assert.equal(s.lists.length, 2)

  s.lists[1].resolve(list(2))
  await flush()
  assert.deepEqual(newer.ids(), [2])
  assert.equal(s.auth.pendingInvitationCount, 1)

  s.lists[0].resolve(list(1, 2))
  await flush()
  assert.deepEqual(s.ids(), [1, 2], 'the older dialog still updates its own list')
  assert.equal(s.auth.pendingInvitationCount, 1, 'shared badge stays on the newer snapshot')
})

test('two mounted visible dialogs: GETs settling in send order apply the newest snapshot last', async t => {
  const s = setup(t)
  await s.setVisible(true)
  const newer = s.remount()
  await newer.setVisible(true)

  s.lists[0].resolve(list(1, 2))
  await flush()
  assert.equal(s.auth.pendingInvitationCount, 2)
  s.lists[1].resolve(list(2))
  await flush()
  assert.deepEqual(newer.ids(), [2])
  assert.equal(s.auth.pendingInvitationCount, 1)
})

test('two mounted visible dialogs: a poll sent between their GETs orders by send time', async t => {
  const s = setup(t, { scriptCounts: true })
  await s.setVisible(true)
  const poll = s.auth.fetchPendingInvitationCount()
  const newer = s.remount()
  await newer.setVisible(true)

  s.lists[1].resolve(list(2))
  await flush()
  assert.equal(s.auth.pendingInvitationCount, 1)
  s.counts[0].resolve(2) // older than the newer dialog's GET
  await poll
  assert.equal(s.auth.pendingInvitationCount, 1)
  s.lists[0].resolve(list(1, 2)) // older than everything applied so far
  await flush()
  assert.equal(s.auth.pendingInvitationCount, 1)
})

test('reload: a response from before a same-user logout and re-login is discarded', async t => {
  const s = setup(t)
  await openWith(s, 1, 2)
  const pending = s.vm.reload()
  s.auth.user = null
  s.auth.user = { id: 'u1' }
  s.lists[1].resolve(list(9))
  await pending
  assert.deepEqual(s.ids(), [1, 2])
  assert.equal(s.auth.pendingInvitationCount, 2)
  assert.equal(s.vm.loading, false, 'the latest request still releases loading')
})

test('reload: a response arriving after unmount and a same-user re-login does nothing', async t => {
  const s = setup(t)
  await openWith(s, 1, 2)
  const pending = s.vm.reload()
  s.close()
  s.auth.user = null
  s.auth.user = { id: 'u1' }
  s.lists[1].resolve(list(9))
  await pending
  assert.deepEqual(s.ids(), [1, 2])
  assert.equal(s.auth.pendingInvitationCount, 2)
})

test('a token change within the same user is a new session', async t => {
  const s = setup(t)
  await openWith(s, 1, 2)
  const action = s.vm.onDecline(invitation(1))
  s.auth.token = 'rotated'
  s.declines[0].d.resolve({ success: true })
  await action
  assert.equal(s.auth.pendingInvitationCount, 2)
  assert.deepEqual(s.ids(), [1, 2])
})

test('accept: refreshFromAuthMe replacing the user object within the session is not a new session', async t => {
  const s = setup(t, { refresh: async () => { s.auth.user = { id: 'u1', name: 'refreshed' } } })
  await openWith(s, 1, 2)
  const action = s.vm.onAccept(invitation(1))
  s.accepts[0].d.resolve({ success: true })
  await action
  assert.deepEqual(s.successes, ['tenantInvitation.myInbox.acceptSuccess'])
  assert.deepEqual(s.ids(), [2])
  assert.equal(s.auth.pendingInvitationCount, 1)
  // A later action in the same session is still recognised as current.
  const decline = s.vm.onDecline(invitation(2))
  s.declines[0].d.resolve({ success: true })
  await decline
  assert.deepEqual(s.ids(), [])
  assert.equal(s.auth.pendingInvitationCount, 0)
})

test('accept: unmounting while refreshFromAuthMe is pending skips the success toast', async t => {
  const refresh = deferred<void>()
  const s = setup(t, { refresh: () => refresh.promise })
  await openWith(s, 1, 2)
  const action = s.vm.onAccept(invitation(1))
  s.accepts[0].d.resolve({ success: true })
  await flush()
  assert.deepEqual(s.refreshes, ['u1'])
  assert.equal(s.auth.pendingInvitationCount, 1)
  s.close()
  refresh.resolve()
  await action
  assert.deepEqual(s.successes, [])
  assert.deepEqual(s.errors, [])
})

test('accept: switching the user while refreshFromAuthMe is pending skips the success toast', async t => {
  const refresh = deferred<void>()
  const s = setup(t, { refresh: () => refresh.promise })
  await openWith(s, 1, 2)
  const action = s.vm.onAccept(invitation(1))
  s.accepts[0].d.resolve({ success: true })
  await flush()
  assert.deepEqual(s.refreshes, ['u1'])
  s.auth.user = { id: 'u2' }
  refresh.resolve()
  await action
  assert.deepEqual(s.successes, [])
  assert.deepEqual(s.errors, [])
})
