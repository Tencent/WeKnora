import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { ref } from 'vue'
import type {
  KBMember,
  KBMemberCaller,
  KBMemberRole,
  KBMemberSource,
  ListKBMembersParams,
  ListKBMembersResponse,
} from '../../../api/knowledge-base/members'
import * as kbMemberRole from '../../../utils/kbMemberRole.ts'
import { fixture, flush } from '../../../test-utils/vueFixture.ts'

// PR-F2 slice of the KBMemberSettings contract (design v2 §7.4): six read-only
// page states, server-side search with latest-wins debounce, pagination edges
// (creator occupies a `page_size` slot, out-of-range clamp), creator lock and
// the read-only shell for callers without manage authority.
//
// The fixture only replaces the API boundary (`listKBMembers`) and `vue-i18n`;
// the real `utils/kbMemberRole` pure helpers and the component's real reactive
// logic run unchanged.

const SEARCH_DEBOUNCE_MS = 300
const GENERIC_LOAD_FAILED = 'knowledgeEditor.members.loadFailed'

type ListRequest = {
  kbId: string
  params: ListKBMembersParams
  resolve: (response: ListKBMembersResponse) => void
  reject: (reason: unknown) => void
}

/** Mirrors the token contract of `kbMemberErrorReason` (F1 unit-tested separately). */
function reasonOf(err: any): string {
  const status = err?.status
  const reason = err?.error?.details?.reason
  switch (reason) {
    case 'kb_not_found':
    case 'kb_not_visible':
    case 'not_own_workspace':
      return 'notFound'
    case 'member_not_found':
      return 'memberNotFound'
    case 'no_manage_authority':
      return 'forbidden'
    default:
      if (status === 403) return 'forbidden'
      if (status === 404) return 'notFound'
      if (status === 409) return 'blockedUnknown'
      if (status === 429) return 'rateLimited'
      if (status === 503) return 'serviceUnavailable'
      if (typeof status === 'number' && status >= 500) return 'server'
      return 'network'
  }
}

async function memberFixture(t: TestContext, props: Record<string, unknown> = {}) {
  const f = fixture(t)
  const requests: ListRequest[] = []
  const emitted: Array<[string, unknown]> = []
  const { vm, close } = f.component(
    new URL('./KBMemberSettings.vue', import.meta.url),
    {
      'vue-i18n': {
        useI18n: () => ({
          t: (key: string, params?: Record<string, unknown>) =>
            params ? `${key}:${JSON.stringify(params)}` : key,
          te: () => true,
          locale: ref('zh-CN'),
        }),
      },
      '@/api/knowledge-base/members': {
        listKBMembers: (kbId: string, params: ListKBMembersParams) =>
          new Promise<ListKBMembersResponse>((resolve, reject) => {
            requests.push({ kbId, params: { ...params }, resolve, reject })
          }),
        kbMemberErrorReason: reasonOf,
        kbMemberErrorMessage: (err: any) => err?.error?.message || err?.message || undefined,
      },
      '@/utils/kbMemberRole': kbMemberRole,
    },
    {
      kbId: 'kb-1',
      active: true,
      visibility: 'members',
      tenantRole: 'contributor',
      kbCreatorId: 'u-creator',
      currentUserId: 'u-me',
      showVisibility: true,
      'onUpdate:memberCount': (count: number) => emitted.push(['update:memberCount', count]),
      'onForbidden': () => emitted.push(['forbidden', true]),
      'onNot-found': () => emitted.push(['not-found', true]),
      ...props,
    },
  )
  await flush()
  return {
    ...f,
    ...{ vm, close },
    requests,
    emitted,
    /** Resolve the newest pending request with a successful envelope. */
    async respond(response: ListKBMembersResponse) {
      const request = requests[requests.length - 1]
      assert.ok(request, 'expected a pending listKBMembers request')
      request.resolve(response)
      await flush()
    },
    async respondAt(index: number, response: ListKBMembersResponse) {
      const request = requests[index]
      assert.ok(request, `expected request #${index}`)
      request.resolve(response)
      await flush()
    },
    async failAt(index: number, reason: unknown) {
      const request = requests[index]
      assert.ok(request, `expected request #${index}`)
      request.reject(reason)
      await flush()
    },
    async search(query: string) {
      vm.searchQuery = query
      await flush()
      t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
      await flush()
    },
    async paginate(page: number) {
      vm.page = page
      vm.onPageChange()
      await flush()
    },
  }
}

type MemberFixture = Awaited<ReturnType<typeof memberFixture>>

function member(
  userId: string,
  role: KBMemberRole = 'viewer',
  source: KBMemberSource = 'member',
  extra: Partial<KBMember> = {},
): KBMember {
  return { user_id: userId, username: userId, email: `${userId}@example.test`, role, source, ...extra }
}

function response(
  rows: KBMember[],
  total = rows.length,
  page = 1,
  pageSize = 20,
  caller: Partial<KBMemberCaller> = {},
): ListKBMembersResponse {
  return {
    success: true,
    data: {
      members: rows,
      total,
      page,
      page_size: pageSize,
      caller: { my_kb_role: 'admin', can_manage_members: true, ...caller },
    },
  }
}

function emittedOf(f: MemberFixture, event: string): unknown[] {
  return f.emitted.filter(([name]) => name === event).map(([, value]) => value)
}

// ---------------------------------------------------------------------------
// Six page states
// ---------------------------------------------------------------------------

test('first load renders the skeleton and then the ready list with server paging params', async t => {
  const f = await memberFixture(t)
  assert.equal(f.vm.phase, 'loading')
  assert.equal(f.requests.length, 1)
  assert.deepEqual(f.requests[0].params, { page: 1, page_size: 20 })
  assert.equal(f.requests[0].kbId, 'kb-1')

  await f.respond(response([member('u-creator', 'admin', 'creator'), member('u-1')], 2))
  assert.equal(f.vm.phase, 'ready')
  assert.equal(f.vm.members.length, 2)
  assert.equal(f.vm.total, 2)
  assert.equal(f.vm.page, 1)
  assert.equal(f.vm.pageSize, 20)
  assert.equal(f.vm.caller.can_manage_members, true)
  assert.deepEqual(emittedOf(f, 'update:memberCount'), [2])
})

test('an only-creator knowledge base renders the empty state', async t => {
  const f = await memberFixture(t)
  await f.respond(response([member('u-creator', 'admin', 'creator')], 1))
  assert.equal(f.vm.phase, 'empty')
  assert.equal(f.vm.isSearchEmpty, false)
  assert.equal(f.vm.emptyDescription, 'knowledgeEditor.members.emptyDesc')
  assert.equal(f.vm.total, 1)
})

test('a search with no hits renders the empty-search state and clearing restores the list', async t => {
  const f = await memberFixture(t)
  await f.respond(response([member('u-creator', 'admin', 'creator'), member('u-1')], 2))

  await f.search('zzz')
  assert.equal(f.requests.length, 2)
  assert.deepEqual(f.requests[1].params, { page: 1, page_size: 20, q: 'zzz' })
  await f.respond(response([], 0))
  assert.equal(f.vm.phase, 'empty')
  assert.equal(f.vm.isSearchEmpty, true)
  assert.match(f.vm.emptyDescription, /knowledgeEditor\.members\.emptySearch/)
  assert.match(f.vm.emptyDescription, /zzz/)

  f.vm.clearSearch()
  await flush()
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
  await flush()
  assert.equal(f.requests.length, 3)
  assert.deepEqual(f.requests[2].params, { page: 1, page_size: 20 })
  await f.respond(response([member('u-creator', 'admin', 'creator'), member('u-1')], 2))
  assert.equal(f.vm.phase, 'ready')
})

test('load failure exposes the error state, server message and a working retry', async t => {
  const f = await memberFixture(t)
  await f.failAt(0, { status: 503, error: { message: 'upstream unavailable' } })
  assert.equal(f.vm.phase, 'error')
  assert.equal(f.vm.errorMessage, 'upstream unavailable')

  f.vm.reload()
  await flush()
  assert.equal(f.requests.length, 2)
  await f.respond(response([member('u-creator', 'admin', 'creator')], 1))
  assert.equal(f.vm.phase, 'empty')
})

test('network failures fall back to the generic load-failed copy', async t => {
  const f = await memberFixture(t)
  await f.failAt(0, {})
  assert.equal(f.vm.phase, 'error')
  assert.equal(f.vm.errorMessage, GENERIC_LOAD_FAILED)
})

test('403 renders (and signals) the forbidden read-only shell', async t => {
  const f = await memberFixture(t)
  await f.failAt(0, { status: 403 })
  assert.equal(f.vm.phase, 'forbidden')
  assert.deepEqual(emittedOf(f, 'forbidden'), [true])
})

test('404 renders (and signals) the not-found state', async t => {
  const f = await memberFixture(t)
  await f.failAt(0, { status: 404 })
  assert.equal(f.vm.phase, 'not-found')
  assert.deepEqual(emittedOf(f, 'not-found'), [true])
})

// ---------------------------------------------------------------------------
// Server-side search + pagination semantics
// ---------------------------------------------------------------------------

test('search is debounced and out-of-order responses keep the latest query', async t => {
  const f = await memberFixture(t)
  await f.respond(response([member('u-creator', 'admin', 'creator')], 1))

  f.vm.searchQuery = 'li'
  await flush()
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS - 1)
  await flush()
  assert.equal(f.requests.length, 1, 'debounce must not fire early')

  f.vm.searchQuery = 'zhang'
  await flush()
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
  await flush()
  assert.equal(f.requests.length, 2, 'only the last query is sent after debounce')
  assert.equal(f.requests[1].params.q, 'zhang')

  // A second query while the first one is still in flight.
  f.vm.searchQuery = 'li'
  await flush()
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
  await flush()
  assert.equal(f.requests.length, 3)
  assert.equal(f.requests[2].params.q, 'li')

  // Out-of-order answers: the stale 'zhang' response must not overwrite the
  // newer 'li' one.
  await f.respondAt(2, response([member('li', 'viewer', 'member', { username: '李娜' })], 1, 1, 20))
  await f.respondAt(1, response([member('zhang', 'viewer', 'member', { username: '张伟' })], 1, 1, 20))
  assert.equal(f.vm.members.length, 1)
  assert.equal(f.vm.members[0].username, '李娜')
})

test('creator occupies one page_size slot: page 1 has page_size rows, page 2 the rest', async t => {
  const f = await memberFixture(t)
  const page1 = [member('u-creator', 'admin', 'creator')]
  for (let i = 0; i < 19; i++) page1.push(member(`u-${i}`))
  await f.respond(response(page1, 21, 1, 20))
  assert.equal(f.vm.phase, 'ready')
  assert.equal(f.vm.members.length, 20)
  assert.equal(f.vm.showPager, true)
  assert.equal(f.vm.totalPages, 2)

  await f.paginate(2)
  assert.equal(f.requests.length, 2)
  assert.equal(f.requests[1].params.page, 2)
  assert.equal(f.requests[1].params.page_size, 20)
  // The frontend renders exactly what the server returned; it never synthesises
  // an extra creator row on later pages.
  await f.respond(response([member('u-last')], 21, 2, 20))
  assert.equal(f.vm.members.length, 1)
  assert.equal(f.vm.page, 2)
  assert.equal(f.vm.showPager, true)
})

test('a shrunken total clamps the current page to the last page and refetches it', async t => {
  const f = await memberFixture(t)
  await f.respond(response([member('u-creator', 'admin', 'creator')], 41, 1, 20))
  await f.paginate(2)
  assert.equal(f.requests.length, 2)
  assert.equal(f.requests[1].params.page, 2)

  // Members were removed meanwhile: page 2 no longer exists (total=20 -> 1 page).
  await f.respond(response([], 20, 2, 20))
  assert.equal(f.vm.page, 1)
  assert.equal(f.requests.length, 3)
  assert.equal(f.requests[2].params.page, 1)

  await f.respond(response([member('u-creator', 'admin', 'creator')], 20, 1, 20))
  assert.equal(f.vm.phase, 'ready')
  assert.equal(f.vm.page, 1)
})

test('a page whose rows already fit hides the pagination', async t => {
  const f = await memberFixture(t)
  await f.respond(response([member('u-creator', 'admin', 'creator'), member('u-1')], 2, 1, 20))
  assert.equal(f.vm.showPager, false)
  assert.equal(f.vm.totalPages, 1)
})

test('a creator_id="" KB degrades to regular pagination (no assumptions about the first row)', async t => {
  const f = await memberFixture(t)
  const rows = Array.from({ length: 20 }, (_, i) => member(`u-${i}`, 'viewer', 'member'))
  await f.respond(response(rows, 25, 1, 20))
  assert.equal(f.vm.phase, 'ready')
  assert.equal(f.vm.members.length, 20)
  assert.equal(f.vm.totalPages, 2)
  assert.equal(rows.some(row => row.source === 'creator'), false)

  await f.paginate(2)
  await f.respond(response([member('u-20')], 25, 2, 20))
  assert.equal(f.vm.members.length, 1)
})

// ---------------------------------------------------------------------------
// Read-only authority + creator lock
// ---------------------------------------------------------------------------

test('caller.can_manage_members=false renders a read-only list (no write affordances)', async t => {
  const f = await memberFixture(t, { tenantRole: 'contributor', currentUserId: 'u-me' })
  const creator = member('u-creator', 'admin', 'creator')
  const me = member('u-me', 'editor', 'member')
  await f.respond(response([creator, me], 2, 1, 20, { my_kb_role: 'editor', can_manage_members: false }))

  assert.equal(f.vm.phase, 'ready')
  assert.equal(f.vm.canManage, false)
  assert.equal(f.vm.rowCanEditRole(me), false)
  assert.equal(f.vm.rowCanRemove(me), false)
  // tenant_role is omitted for non-managers by the backend: no tag, no crash.
  assert.equal(f.vm.showTenantAdminTag(me), false)
})

test('the creator row is locked, displays the unavailable fallback and cannot be edited or removed', async t => {
  const f = await memberFixture(t)
  const unavailableCreator: KBMember = {
    user_id: 'u-creator',
    role: 'admin',
    source: 'creator',
    username: '',
    email: '',
  }
  await f.respond(response([unavailableCreator, member('u-1', 'viewer')], 2))

  assert.equal(f.vm.isCreator(unavailableCreator), true)
  assert.equal(f.vm.displayName(unavailableCreator), 'knowledgeEditor.members.creatorUnavailable')
  assert.equal(f.vm.rowCanEditRole(unavailableCreator), false)
  assert.equal(f.vm.rowCanRemove(unavailableCreator), false)
  assert.equal(f.vm.roleLabel('admin'), 'organization.role.admin')
  assert.equal(f.vm.sourceLabel(unavailableCreator), 'knowledgeEditor.members.sourceCreator')
  assert.equal(f.vm.sourceLabel(member('u-1')), 'knowledgeEditor.members.sourceMember')

  const contactableCreator = member('u-creator', 'admin', 'creator', { username: '张伟', email: 'zhang@x.test' })
  assert.equal(f.vm.displayName(contactableCreator), '张伟')
  assert.equal(f.vm.isCurrentUser(contactableCreator), false)
})

test('the row tenant_admin tag only renders for managers when tenant_role is present', async t => {
  const f = await memberFixture(t)
  const adminRow = member('u-admin', 'admin', 'member', { tenant_role: 'admin' })
  await f.respond(response([member('u-creator', 'admin', 'creator'), adminRow], 2))
  assert.equal(f.vm.showTenantAdminTag(adminRow), true)

  const roleOptions = f.vm.roleOptionsFor(adminRow)
  assert.deepEqual(roleOptions.map((option: any) => option.value), ['viewer', 'editor', 'admin'])
  assert.equal(roleOptions[0].label, 'organization.role.viewer')
})

test('visibility writes stay inert in F2 (radio group is presentation only)', async t => {
  const f = await memberFixture(t)
  await f.respond(response([member('u-creator', 'admin', 'creator')], 1))
  // No visibility write can be triggered: the component only exposes the
  // `update:visibility` *interface* for PR-F3 and never calls PUT.
  assert.equal(f.vm.props.showVisibility, true)
  assert.equal(f.vm.props.visibility, 'members')
  assert.equal(f.vm.phase, 'empty')
})

test('the standalone dialog mode hides the visibility block', async t => {
  const f = await memberFixture(t, { showVisibility: false })
  await f.respond(response([member('u-creator', 'admin', 'creator')], 1))
  assert.equal(f.vm.props.showVisibility, false)
})

test('a late response after unmount is ignored', async t => {
  const f = await memberFixture(t)
  f.close()
  await f.respondAt(0, response([member('u-creator', 'admin', 'creator')], 1))
  assert.equal(f.vm.phase, 'loading')
  assert.equal(f.vm.members.length, 0)
})
