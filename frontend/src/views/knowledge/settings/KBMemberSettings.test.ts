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
    case 'invalid_role':
    case 'invalid_visibility':
      return 'invalid'
    case 'role_exceeds_tenant_cap':
      return 'roleCap'
    case 'role_exceeds_grantor':
    case 'no_manage_authority':
      return 'forbidden'
    case 'kb_not_found':
    case 'kb_not_visible':
    case 'not_own_workspace':
      return 'notFound'
    case 'member_not_found':
      return 'memberNotFound'
    case 'user_not_found':
    case 'user_not_in_workspace':
      return 'userNotFound'
    case 'member_exists':
      return 'memberExists'
    case 'creator_protected':
      return 'creatorProtected'
    case 'kb_transfer_visibility_mismatch':
      return 'transferVisibilityMismatch'
    case 'kb_copy_requires_owner':
      return 'copyRequiresOwner'
    case 'kb_shared_to_org':
      return 'blockedKbSharedToOrg'
    case 'shared_agent_conflict':
      return 'blockedSharedAgent'
    case 'embed_channel_conflict':
      return 'blockedEmbed'
    case 'im_channel_conflict':
      return 'blockedIm'
    case 'automation_conflict':
      return 'blockedAutomation'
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

type WriteKind = 'visibility' | 'role' | 'remove'

type WriteRequest = {
  kind: WriteKind
  args: unknown[]
  resolve: (value: any) => void
  reject: (reason: unknown) => void
}

async function memberFixture(t: TestContext, props: Record<string, unknown> = {}) {
  const f = fixture(t)
  const requests: ListRequest[] = []
  const writes: WriteRequest[] = []
  const emitted: Array<[string, unknown]> = []
  const messages: Array<{ type: string; message: string }> = []
  const dialogs: Array<{ kind: 'confirm' | 'alert'; options: any }> = []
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
      'tdesign-vue-next': {
        MessagePlugin: {
          success: (message: string) => messages.push({ type: 'success', message }),
          error: (message: string) => messages.push({ type: 'error', message }),
          warning: (message: string) => messages.push({ type: 'warning', message }),
          info: (message: string) => messages.push({ type: 'info', message }),
        },
        DialogPlugin: {
          confirm: (options: any) => {
            dialogs.push({ kind: 'confirm', options })
            return { hide() {}, destroy() {} }
          },
          alert: (options: any) => {
            dialogs.push({ kind: 'alert', options })
            return { hide() {}, destroy() {} }
          },
        },
      },
      '@/api/knowledge-base/members': {
        listKBMembers: (kbId: string, params: ListKBMembersParams) =>
          new Promise<ListKBMembersResponse>((resolve, reject) => {
            requests.push({ kbId, params: { ...params }, resolve, reject })
          }),
        updateKBVisibility: (kbId: string, visibility: string) =>
          new Promise((resolve, reject) => {
            writes.push({ kind: 'visibility', args: [kbId, visibility], resolve, reject })
          }),
        updateKBMemberRole: (kbId: string, userId: string, role: string) =>
          new Promise((resolve, reject) => {
            writes.push({ kind: 'role', args: [kbId, userId, role], resolve, reject })
          }),
        removeKBMember: (kbId: string, userId: string) =>
          new Promise((resolve, reject) => {
            writes.push({ kind: 'remove', args: [kbId, userId], resolve, reject })
          }),
        kbMemberErrorReason: reasonOf,
        kbMemberErrorMessage: (err: any) => err?.error?.message || err?.message || undefined,
      },
      './KBAddMemberDialog.vue': { default: {} },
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
      'onUpdate:visibility': (value: string) => emitted.push(['update:visibility', value]),
      'onForbidden': () => emitted.push(['forbidden', true]),
      'onNot-found': () => emitted.push(['not-found', true]),
      'onBack-to-list': () => emitted.push(['back-to-list', true]),
      'onNeed-reload-kb': () => emitted.push(['need-reload-kb', true]),
      ...props,
    },
  )
  await flush()
  return {
    ...f,
    ...{ vm, close },
    requests,
    emitted,
    writes,
    messages,
    dialogs,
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
    /** Confirm the newest captured DialogPlugin.confirm (does not await the write). */
    async confirmDialog(index = dialogs.length - 1) {
      const dialog = dialogs[index]
      assert.ok(dialog, `expected dialog #${index}`)
      assert.equal(dialog.kind, 'confirm')
      void dialog.options.onConfirm?.()
      await flush()
    },
    async respondWrite(index: number, response: any) {
      const write = writes[index]
      assert.ok(write, `expected write request #${index}`)
      write.resolve(response)
      await flush()
    },
    async failWrite(index: number, reason: unknown) {
      const write = writes[index]
      assert.ok(write, `expected write request #${index}`)
      write.reject(reason)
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

// ---------------------------------------------------------------------------
// PR-F3 writes: visibility switch (confirm + 5×409) — design v2 §2.4/§2.5
// ---------------------------------------------------------------------------

function apiError(status: number, reason: string, message = '') {
  return { status, error: { code: 1005, message, details: { reason } } }
}

/** Ready fixture with a creator row plus `extra` regular members. */
async function readyFixture(t: TestContext, props: Record<string, unknown> = {}, extra = 2) {
  const f = await memberFixture(t, props)
  const rows = [member('u-creator', 'admin', 'creator')]
  for (let i = 1; i <= extra; i++) rows.push(member(`u-${i}`))
  await f.respond(response(rows, rows.length))
  return f
}

test('tenant -> members asks for confirmation before the PUT and refreshes after success', async t => {
  const f = await readyFixture(t, { visibility: 'tenant', tenantRole: 'owner' })
  f.vm.handleVisibilityChange('members')
  await flush()

  assert.equal(f.writes.length, 0, 'no PUT before the confirmation')
  assert.equal(f.dialogs.length, 1)
  assert.equal(f.dialogs[0].kind, 'confirm')
  assert.match(f.dialogs[0].options.body, /confirmToMembersBody/)
  assert.match(f.dialogs[0].options.body, /"count":2/)

  await f.confirmDialog()
  assert.equal(f.writes.length, 1)
  assert.deepEqual(f.writes[0].args, ['kb-1', 'members'])
  assert.equal(f.vm.visibilityPending, true)

  await f.respondWrite(0, { success: true, data: { visibility: 'members' } })
  assert.equal(f.vm.visibilityValue, 'members')
  assert.equal(f.vm.visibilityPending, false)
  assert.deepEqual(emittedOf(f, 'update:visibility'), ['members'])
  assert.deepEqual(emittedOf(f, 'need-reload-kb'), [true])
  assert.equal(f.messages.at(-1)?.message, 'knowledgeEditor.members.visibility.updated')
  // The caller block may change: exactly one refresh GET is issued.
  assert.equal(f.requests.length, 2)
})

test('members -> tenant confirms with the tenant body and emits the new visibility', async t => {
  const f = await readyFixture(t, { visibility: 'members', tenantRole: 'owner' })
  f.vm.handleVisibilityChange('tenant')
  await flush()
  assert.match(f.dialogs[0].options.body, /confirmToTenantBody/)

  await f.confirmDialog()
  assert.deepEqual(f.writes[0].args, ['kb-1', 'tenant'])
  await f.respondWrite(0, { success: true })
  assert.deepEqual(emittedOf(f, 'update:visibility'), ['tenant'])
  assert.equal(f.vm.visibilityValue, 'tenant')
})

test('switching to the current visibility is a no-op (no dialog, no request)', async t => {
  const f = await readyFixture(t, { visibility: 'members', tenantRole: 'owner' })
  f.vm.handleVisibilityChange('members')
  await flush()
  assert.equal(f.dialogs.length, 0)
  assert.equal(f.writes.length, 0)
})

const VISIBILITY_409_CASES: Array<[string, string]> = [
  ['kb_shared_to_org', 'blockedKbSharedToOrg'],
  ['shared_agent_conflict', 'blockedSharedAgent'],
  ['embed_channel_conflict', 'blockedEmbed'],
  ['im_channel_conflict', 'blockedIm'],
  ['automation_conflict', 'blockedAutomation'],
]

for (const [reason, key] of VISIBILITY_409_CASES) {
  test(`409 ${reason} restores the radio and shows the ${key} advice dialog`, async t => {
    const f = await readyFixture(t, { visibility: 'tenant', tenantRole: 'owner' })
    f.vm.handleVisibilityChange('members')
    await flush()
    await f.confirmDialog()
    await f.failWrite(0, apiError(409, reason))

    assert.equal(f.vm.visibilityValue, 'tenant', 'radio restored to the truth value')
    assert.equal(f.vm.visibilityPending, false)
    assert.equal(f.dialogs.length, 2)
    assert.equal(f.dialogs[1].kind, 'alert')
    assert.equal(f.dialogs[1].options.body, `knowledgeEditor.members.visibility.${key}`)
    // Read-only advice: no navigation, no auto retry, no data refresh.
    assert.deepEqual(emittedOf(f, 'update:visibility'), [])
    assert.equal(f.requests.length, 1)
  })
}

test('an unknown 409 reason falls back to the generic blocked advice', async t => {
  const f = await readyFixture(t, { visibility: 'tenant', tenantRole: 'owner' })
  f.vm.handleVisibilityChange('members')
  await flush()
  await f.confirmDialog()
  await f.failWrite(0, { status: 409, error: { message: 'brand new probe' } })
  assert.equal(f.dialogs[1].options.body, 'knowledgeEditor.members.visibility.blockedUnknown')
})

test('a 403 on the visibility switch toasts the forbidden copy and reloads', async t => {
  const f = await readyFixture(t, { visibility: 'tenant', tenantRole: 'owner' })
  f.vm.handleVisibilityChange('members')
  await flush()
  await f.confirmDialog()
  await f.failWrite(0, { status: 403 })
  assert.equal(f.messages.at(-1)?.message, 'knowledgeEditor.members.forbidden')
  assert.equal(f.requests.length, 2, 'reload enters the read-only shell')
})

test('a 404 on the visibility switch enters the not-found state', async t => {
  const f = await readyFixture(t, { visibility: 'tenant', tenantRole: 'owner' })
  f.vm.handleVisibilityChange('members')
  await flush()
  await f.confirmDialog()
  await f.failWrite(0, { status: 404, error: { details: { reason: 'kb_not_found' } } })
  assert.equal(f.vm.phase, 'not-found')
  assert.deepEqual(emittedOf(f, 'not-found'), [true])
})

test('a KB admin member cannot change the visibility (creator / tenant admin only)', async t => {
  const f = await readyFixture(t, { visibility: 'members', tenantRole: 'contributor' })
  await f.respond(response([member('u-creator', 'admin', 'creator'), member('u-1')], 2, 1, 20, {
    my_kb_role: 'admin',
    can_manage_members: true,
  }))
  assert.equal(f.vm.canManage, true)
  assert.equal(f.vm.canChangeVisibility, false)
  f.vm.handleVisibilityChange('tenant')
  await flush()
  assert.equal(f.dialogs.length, 0)
  assert.equal(f.writes.length, 0)
})

// ---------------------------------------------------------------------------
// PR-F3 writes: change role (pessimistic) — design v2 §2.7
// ---------------------------------------------------------------------------

function currentRow(f: MemberFixture, userId: string): KBMember {
  const row = f.vm.members.find((item: KBMember) => item.user_id === userId)
  assert.ok(row, `expected member row ${userId}`)
  return row
}

test('a role change stays pessimistic and only updates the row from the PUT response', async t => {
  const f = await readyFixture(t, { tenantRole: 'owner' })
  const row = currentRow(f, 'u-1')
  assert.equal(row.role, 'viewer')

  void f.vm.handleRoleChange(row, 'editor')
  await flush()
  assert.equal(f.writes.length, 1)
  assert.deepEqual(f.writes[0].args, ['kb-1', 'u-1', 'editor'])
  assert.equal(f.vm.roleBusyUserId, 'u-1')
  assert.equal(currentRow(f, 'u-1').role, 'viewer', 'no optimistic update')

  await f.respondWrite(0, { success: true, data: member('u-1', 'editor') })
  assert.equal(currentRow(f, 'u-1').role, 'editor')
  assert.equal(f.vm.roleBusyUserId, '')
  assert.equal(f.messages.at(-1)?.message, 'knowledgeEditor.members.roleChange.success')
})

test('an unchanged role and the creator row never issue a request', async t => {
  const f = await readyFixture(t, { tenantRole: 'owner' })
  const row = currentRow(f, 'u-1')
  void f.vm.handleRoleChange(row, 'viewer')
  void f.vm.handleRoleChange(currentRow(f, 'u-creator'), 'viewer')
  await flush()
  assert.equal(f.writes.length, 0)
})

test('a failed role change keeps the rendered row and surfaces the error', async t => {
  const f = await readyFixture(t, { tenantRole: 'owner' })
  void f.vm.handleRoleChange(currentRow(f, 'u-1'), 'editor')
  await flush()
  await f.failWrite(0, { status: 500, error: { message: 'boom' } })
  assert.equal(currentRow(f, 'u-1').role, 'viewer')
  assert.equal(f.messages.at(-1)?.message, 'boom')
  assert.equal(f.vm.roleBusyUserId, '')
})

test('404 member_not_found on a role change converges into "already removed"', async t => {
  const f = await readyFixture(t, { tenantRole: 'owner' })
  void f.vm.handleRoleChange(currentRow(f, 'u-1'), 'editor')
  await flush()
  await f.failWrite(0, apiError(404, 'member_not_found'))
  assert.equal(f.vm.members.some((item: KBMember) => item.user_id === 'u-1'), false)
  assert.equal(f.vm.total, 2)
  assert.equal(f.messages.at(-1)?.message, 'knowledgeEditor.members.remove.alreadyRemoved')
})

test('409 creator_protected keeps the row locked', async t => {
  const f = await readyFixture(t, { tenantRole: 'owner' })
  void f.vm.handleRoleChange(currentRow(f, 'u-1'), 'editor')
  await flush()
  await f.failWrite(0, apiError(409, 'creator_protected'))
  assert.equal(currentRow(f, 'u-1').role, 'viewer')
  assert.equal(f.messages.at(-1)?.message, 'knowledgeEditor.members.roleChange.creatorLocked')
})

test('400 role_exceeds_tenant_cap surfaces the server message and reloads', async t => {
  const f = await readyFixture(t, { tenantRole: 'owner' })
  void f.vm.handleRoleChange(currentRow(f, 'u-1'), 'admin')
  await flush()
  await f.failWrite(0, {
    status: 400,
    error: { code: 1010, message: 'target role cap exceeded', details: { reason: 'role_exceeds_tenant_cap' } },
  })
  assert.equal(f.messages.at(-1)?.message, 'target role cap exceeded')
  assert.equal(f.requests.length, 2, 'reload re-derives the grant caps')
})

test('403 on a role change toasts and reloads into the read-only shell', async t => {
  const f = await readyFixture(t, { tenantRole: 'owner' })
  void f.vm.handleRoleChange(currentRow(f, 'u-1'), 'editor')
  await flush()
  await f.failWrite(0, { status: 403 })
  assert.equal(f.messages.at(-1)?.message, 'knowledgeEditor.members.forbidden')
  assert.equal(f.requests.length, 2)
})

// ---------------------------------------------------------------------------
// PR-F3 writes: remove (danger confirm) — design v2 §2.8
// ---------------------------------------------------------------------------

test('removing a member requires confirmation, then DELETEs and refreshes the page', async t => {
  const f = await readyFixture(t, { tenantRole: 'owner' })
  const row = currentRow(f, 'u-1')
  f.vm.requestRemove(row)
  await flush()
  assert.equal(f.dialogs.length, 1)
  assert.equal(f.dialogs[0].options.theme, 'danger')
  assert.match(f.dialogs[0].options.body, /remove\.confirmBody/)
  assert.equal(f.writes.length, 0, 'no DELETE before the confirmation')

  await f.confirmDialog()
  assert.equal(f.writes.length, 1)
  assert.deepEqual(f.writes[0].args, ['kb-1', 'u-1'])
  await f.respondWrite(0, { success: true })
  assert.equal(f.vm.members.some((item: KBMember) => item.user_id === 'u-1'), false)
  assert.equal(f.messages.at(-1)?.message, 'knowledgeEditor.members.remove.success')
  assert.equal(f.requests.length, 2, 'current page is re-pulled after a removal')
})

test('404 member_not_found on remove is idempotent: row disappears with the removed toast', async t => {
  const f = await readyFixture(t, { tenantRole: 'owner' })
  f.vm.requestRemove(currentRow(f, 'u-1'))
  await flush()
  await f.confirmDialog()
  await f.failWrite(0, apiError(404, 'member_not_found'))
  assert.equal(f.vm.members.some((item: KBMember) => item.user_id === 'u-1'), false)
  assert.equal(f.messages.at(-1)?.message, 'knowledgeEditor.members.remove.alreadyRemoved')
  assert.equal(f.requests.length, 2)
})

test('the creator row cannot be removed (no dialog, no request)', async t => {
  const f = await readyFixture(t, { tenantRole: 'owner' })
  f.vm.requestRemove(currentRow(f, 'u-creator'))
  await flush()
  assert.equal(f.dialogs.length, 0)
  assert.equal(f.writes.length, 0)
})

test('removing yourself asks the stronger question and signals the parent to leave', async t => {
  // The caller is a plain member, so `u-me` is an explicit row and removable.
  const f = await memberFixture(t, { tenantRole: 'contributor' })
  await f.respond(response([
    member('u-creator', 'admin', 'creator'),
    member('u-me', 'viewer', 'member'),
  ], 2, 1, 20, { my_kb_role: 'admin', can_manage_members: true }))
  f.vm.requestRemove(currentRow(f, 'u-me'))
  await flush()
  assert.match(f.dialogs[0].options.body, /remove\.confirmSelfBody/)
  await f.confirmDialog()
  await f.respondWrite(0, { success: true })
  assert.deepEqual(emittedOf(f, 'need-reload-kb'), [true])
  assert.deepEqual(emittedOf(f, 'back-to-list'), [true])
  assert.equal(f.requests.length, 1, 'no reload after losing access')
})

// ---------------------------------------------------------------------------
// Button-state matrix + read-only authority (design v2 §7.4-9/12)
// ---------------------------------------------------------------------------

test('a tenant viewer holding my_kb_role=admin gets no write affordance at all', async t => {
  const f = await memberFixture(t, { tenantRole: 'viewer', visibility: 'members', currentUserId: 'u-me' })
  await f.respond(response([
    member('u-creator', 'admin', 'creator'),
    member('u-me', 'admin', 'member', { tenant_role: undefined }),
  ], 2, 1, 20, { my_kb_role: 'admin', can_manage_members: false }))

  assert.equal(f.vm.canManage, false)
  assert.equal(f.vm.canChangeVisibility, false)

  void f.vm.handleRoleChange(currentRow(f, 'u-me'), 'viewer')
  f.vm.requestRemove(currentRow(f, 'u-me'))
  f.vm.openAddDialog()
  f.vm.handleVisibilityChange('members')
  await flush()
  assert.equal(f.writes.length, 0)
  assert.equal(f.dialogs.length, 0)
  assert.equal(f.vm.addDialogVisible, false)
})

test('the tenant admin override banner shows for a non-creator admin without a member row', async t => {
  const f = await readyFixture(t, { tenantRole: 'admin', currentUserId: 'u-admin' })
  assert.equal(f.vm.showTenantAdminOverride, true)
})

test('an explicit member row wins over the tenant admin override banner', async t => {
  const f = await memberFixture(t, { tenantRole: 'admin', currentUserId: 'u-admin' })
  await f.respond(response([
    member('u-creator', 'admin', 'creator'),
    member('u-admin', 'viewer', 'member'),
  ], 2, 1, 20, { my_kb_role: 'admin', can_manage_members: true }))
  assert.equal(f.vm.showTenantAdminOverride, false)
})

test('the creator never sees the tenant admin override banner', async t => {
  const f = await readyFixture(t, { tenantRole: 'contributor', currentUserId: 'u-creator' })
  assert.equal(f.vm.showTenantAdminOverride, false)
})

test('the add dialog opens only for managers and a result reloads the current page', async t => {
  const f = await readyFixture(t, { tenantRole: 'owner' })
  f.vm.openAddDialog()
  assert.equal(f.vm.addDialogVisible, true)

  f.vm.handleMembersAdded({ added: 2 })
  await flush()
  assert.equal(f.requests.length, 2)

  f.vm.handleMembersAdded({ added: 0 })
  await flush()
  assert.equal(f.requests.length, 2, 'skipped-only results need no reload')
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
