import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { ref } from 'vue'
import type { KBMemberRole } from '../../../api/knowledge-base/members'
import type { TenantMember, TenantRole } from '../../../api/tenant/members'
import * as kbMemberRole from '../../../utils/kbMemberRole.ts'
import { fixture, flush } from '../../../test-utils/vueFixture.ts'

// PR-F3 slice for the add-members dialog (design v2 §2.6/§7.5): candidate search
// with load-more, locally decidable disable rules, the role-cap intersection of
// the selection, SERIAL submission, 409 `member_exists` -> skipped and the
// partial-failure summary. The fixture only replaces the two API boundaries and
// `vue-i18n`; the real role helpers and the dialog's reactive logic run.

const SEARCH_DEBOUNCE_MS = 300

type CandidateRequest = {
  params: { page?: number; page_size?: number; q?: string }
  resolve: (response: any) => void
  reject: (reason: unknown) => void
}

type AddRequest = {
  kbId: string
  body: { user_id: string; role: KBMemberRole }
  resolve: (response: any) => void
  reject: (reason: unknown) => void
}

function reasonOf(err: any): string {
  const status = err?.status
  const reason = err?.error?.details?.reason
  switch (reason) {
    case 'role_exceeds_tenant_cap':
      return 'roleCap'
    case 'role_exceeds_grantor':
    case 'no_manage_authority':
      return 'forbidden'
    case 'member_not_found':
      return 'memberNotFound'
    case 'user_not_found':
    case 'user_not_in_workspace':
      return 'userNotFound'
    case 'member_exists':
      return 'memberExists'
    case 'creator_protected':
      return 'creatorProtected'
    default:
      if (status === 403) return 'forbidden'
      if (status === 409) return 'blockedUnknown'
      if (status === 503) return 'serviceUnavailable'
      if (typeof status === 'number' && status >= 500) return 'server'
      return 'network'
  }
}

function candidate(
  userId: string,
  role: TenantRole = 'viewer',
  status: TenantMember['status'] = 'active',
  extra: Partial<TenantMember> = {},
): TenantMember {
  return {
    user_id: userId,
    username: userId,
    email: `${userId}@example.test`,
    role,
    status,
    joined_at: '2026-01-01T00:00:00Z',
    ...extra,
  }
}

function candidatesResponse(rows: TenantMember[], total = rows.length, page = 1, pageSize = 50) {
  return { success: true, data: { members: rows, total, page, page_size: pageSize } }
}

async function dialogFixture(t: TestContext, props: Record<string, unknown> = {}) {
  const f = fixture(t)
  const candidateRequests: CandidateRequest[] = []
  const addRequests: AddRequest[] = []
  const emitted: Array<[string, unknown]> = []
  const messages: Array<{ type: string; message: string }> = []
  const { vm, close } = f.component(
    new URL('./KBAddMemberDialog.vue', import.meta.url),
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
      },
      '@/api/tenant/members': {
        listCurrentWorkspaceMembers: (params: CandidateRequest['params']) =>
          new Promise((resolve, reject) => {
            candidateRequests.push({ params: { ...params }, resolve, reject })
          }),
      },
      '@/api/knowledge-base/members': {
        addKBMember: (kbId: string, body: AddRequest['body']) =>
          new Promise((resolve, reject) => {
            addRequests.push({ kbId, body, resolve, reject })
          }),
        kbMemberErrorReason: reasonOf,
      },
      '@/utils/kbMemberRole': kbMemberRole,
    },
    {
      visible: true,
      kbId: 'kb-1',
      kbCreatorId: 'u-creator',
      currentUserId: 'u-me',
      'onUpdate:visible': (value: boolean) => emitted.push(['update:visible', value]),
      'onAdded': (result: unknown) => emitted.push(['added', result]),
      ...props,
    },
  )
  await flush()
  return {
    ...f,
    ...{ vm, close },
    candidateRequests,
    addRequests,
    emitted,
    messages,
    async respondCandidates(index: number, response: any) {
      const request = candidateRequests[index]
      assert.ok(request, `expected candidate request #${index}`)
      request.resolve(response)
      await flush()
    },
    async failCandidates(index: number, reason: unknown) {
      const request = candidateRequests[index]
      assert.ok(request, `expected candidate request #${index}`)
      request.reject(reason)
      await flush()
    },
    async respondAdd(index: number, response: any) {
      addRequests[index].resolve(response)
      await flush()
    },
    async failAdd(index: number, reason: unknown) {
      addRequests[index].reject(reason)
      await flush()
    },
    /** Debounced search helper: set the query and fire the 300ms debounce. */
    async search(query: string) {
      vm.searchQuery = query
      await flush()
      t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
      await flush()
    },
    selectedNames() {
      return Array.from(vm.selectedCandidates, (item: TenantMember) => item.user_id)
    },
    candidateById(userId: string): TenantMember {
      const row = vm.candidates.find((item: TenantMember) => item.user_id === userId)
      assert.ok(row, `expected candidate ${userId}`)
      return row
    },
  }
}

type DialogFixture = Awaited<ReturnType<typeof dialogFixture>>

function emittedOf(f: DialogFixture, event: string): unknown[] {
  return f.emitted.filter(([name]) => name === event).map(([, value]) => value)
}

/** Payloads built inside the vm realm need normalizing before deepStrictEqual. */
function jsonOf(f: DialogFixture, event: string): unknown {
  return JSON.parse(JSON.stringify(emittedOf(f, event)))
}

async function readyDialog(
  t: TestContext,
  rows = [candidate('u-1'), candidate('u-2'), candidate('u-3')],
  total = rows.length,
) {
  const f = await dialogFixture(t)
  assert.equal(f.candidateRequests.length, 1)
  await f.respondCandidates(0, candidatesResponse(rows, total))
  return f
}

// ---------------------------------------------------------------------------
// Candidate loading / search / load more (design v2 §7.5-1/2/11/12)
// ---------------------------------------------------------------------------

test('opening the dialog loads the first candidate page (50 per page, no prefetch)', async t => {
  const f = await dialogFixture(t)
  assert.equal(f.candidateRequests.length, 1)
  assert.deepEqual(f.candidateRequests[0].params, { page: 1, page_size: 50 })
  assert.equal(f.vm.candidatesPhase, 'loading')

  await f.respondCandidates(0, candidatesResponse([candidate('u-1')], 1))
  assert.equal(f.vm.candidatesPhase, 'ready')
  assert.equal(f.vm.candidates.length, 1)
})

test('search is debounced and only the latest query is sent', async t => {
  const f = await readyDialog(t)
  f.vm.searchQuery = 'li'
  await flush()
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS - 1)
  await flush()
  assert.equal(f.candidateRequests.length, 1, 'debounce must not fire early')

  f.vm.searchQuery = 'zhang'
  await flush()
  t.mock.timers.tick(SEARCH_DEBOUNCE_MS)
  await flush()
  assert.equal(f.candidateRequests.length, 2, 'only the last query is sent')
  assert.deepEqual(f.candidateRequests[1].params, { page: 1, page_size: 50, q: 'zhang' })
})

test('load more appends the next candidate page', async t => {
  const rows = Array.from({ length: 50 }, (_, i) => candidate(`u-${i}`))
  const f = await readyDialog(t, rows, 120)
  assert.equal(f.vm.showLoadMore, true)

  f.vm.loadMore()
  await flush()
  assert.equal(f.candidateRequests.length, 2)
  assert.deepEqual(f.candidateRequests[1].params, { page: 2, page_size: 50 })

  await f.respondCandidates(1, candidatesResponse([candidate('u-50')], 120, 2))
  assert.equal(f.vm.candidates.length, 51)
})

test('an empty candidate list uses the no-candidates copy and blocks the confirm', async t => {
  const f = await dialogFixture(t)
  await f.respondCandidates(0, candidatesResponse([], 0))
  assert.equal(f.vm.candidatesPhase, 'empty')
  assert.equal(f.vm.emptyDescription, 'knowledgeEditor.members.add.noCandidates')
  assert.equal(f.vm.canSubmit, false)
})

test('a failed candidate load exposes the error state and retry re-requests page 1', async t => {
  const f = await dialogFixture(t)
  await f.failCandidates(0, { status: 503 })
  assert.equal(f.vm.candidatesPhase, 'error')
  assert.equal(f.vm.candidatesError, 'knowledgeEditor.members.loadFailed')

  f.vm.retryCandidates()
  await flush()
  assert.equal(f.candidateRequests.length, 2)
  assert.deepEqual(f.candidateRequests[1].params, { page: 1, page_size: 50 })
})

// ---------------------------------------------------------------------------
// Local disable rules + role-cap intersection (design v2 §2.6-4/5)
// ---------------------------------------------------------------------------

test('creator, self, inactive accounts and space admins are locally disabled', async t => {
  const f = await readyDialog(t, [
    candidate('u-creator', 'contributor'),
    candidate('u-me', 'contributor'),
    candidate('u-invited', 'contributor', 'invited'),
    candidate('u-admin', 'admin'),
    candidate('u-owner', 'owner'),
    candidate('u-contributor', 'contributor'),
  ])

  assert.equal(f.vm.disabledReason(f.candidateById('u-creator')), 'knowledgeEditor.members.add.creator')
  assert.equal(f.vm.disabledReason(f.candidateById('u-me')), 'knowledgeEditor.members.add.self')
  assert.equal(f.vm.disabledReason(f.candidateById('u-invited')), 'knowledgeEditor.members.add.notActive')
  assert.equal(f.vm.disabledReason(f.candidateById('u-admin')), 'knowledgeEditor.members.tenantAdminTag')
  assert.equal(f.vm.disabledReason(f.candidateById('u-owner')), 'knowledgeEditor.members.tenantAdminTag')
  assert.equal(f.vm.disabledReason(f.candidateById('u-contributor')), '')

  // No pre-fetch: the dialog knows nothing about existing KB members, so a
  // regular candidate is selectable (the server collapses it into `skipped`).
  f.vm.toggleCandidate(f.candidateById('u-contributor'))
  assert.deepEqual(f.selectedNames(), ['u-contributor'])
})

test('the role options are the intersection of the selected candidates caps', async t => {
  const f = await readyDialog(t, [
    candidate('u-contributor', 'contributor'),
    candidate('u-viewer', 'viewer'),
  ])

  assert.deepEqual(Array.from(f.vm.roleOptions, (option: any) => option.value), ['viewer', 'editor', 'admin'])
  f.vm.toggleCandidate(f.candidateById('u-contributor'))
  assert.deepEqual(Array.from(f.vm.roleOptions, (option: any) => option.value), ['viewer', 'editor'])
  f.vm.selectedRole = 'editor'

  // Adding a tenant viewer shrinks the cap to `viewer` and re-syncs the role.
  f.vm.toggleCandidate(f.candidateById('u-viewer'))
  await flush()
  assert.deepEqual(Array.from(f.vm.roleOptions, (option: any) => option.value), ['viewer'])
  assert.equal(f.vm.selectedRole, 'viewer')
})

test('submitting without a selection warns instead of posting', async t => {
  const f = await readyDialog(t)
  await f.vm.handleSubmit()
  assert.equal(f.addRequests.length, 0)
  assert.equal(f.messages.at(-1)?.message, 'knowledgeEditor.members.add.selectRequired')
})

// ---------------------------------------------------------------------------
// Serial submission + 409 skipped + partial failure (design v2 §7.5-6/7/8/9)
// ---------------------------------------------------------------------------

test('members are added serially and a full success closes the dialog', async t => {
  const f = await readyDialog(t, [candidate('u-1', 'contributor'), candidate('u-2', 'contributor')])
  f.vm.toggleCandidate(f.candidateById('u-1'))
  f.vm.toggleCandidate(f.candidateById('u-2'))
  f.vm.selectedRole = 'editor'

  const pending = f.vm.handleSubmit()
  await flush()
  assert.equal(f.addRequests.length, 1, 'serial submission: one POST at a time')
  assert.deepEqual({ ...f.addRequests[0].body }, { user_id: 'u-1', role: 'editor' })

  await f.respondAdd(0, { success: true, data: { user_id: 'u-1', role: 'editor' } })
  assert.equal(f.addRequests.length, 2)
  assert.deepEqual({ ...f.addRequests[1].body }, { user_id: 'u-2', role: 'editor' })
  await f.respondAdd(1, { success: true, data: { user_id: 'u-2', role: 'editor' } })
  await pending

  assert.deepEqual(jsonOf(f, 'added'), [{ added: 2, skipped: 0, failed: [] }])
  assert.deepEqual(emittedOf(f, 'update:visible'), [false])
  assert.equal(f.messages.at(-1)?.message, 'knowledgeEditor.members.add.success:{"count":2}')
})

test('409 member_exists collapses into the skipped summary and still closes', async t => {
  const f = await readyDialog(t)
  f.vm.toggleCandidate(f.candidateById('u-1'))
  f.vm.toggleCandidate(f.candidateById('u-2'))

  const pending = f.vm.handleSubmit()
  await flush()
  await f.failAdd(0, { status: 409, error: { code: 1005, details: { reason: 'member_exists' } } })
  await f.respondAdd(1, { success: true })
  await pending

  assert.deepEqual(jsonOf(f, 'added'), [{ added: 1, skipped: 1, failed: [] }])
  assert.deepEqual(emittedOf(f, 'update:visible'), [false])
  assert.ok(f.messages.some(item => item.message === 'knowledgeEditor.members.add.skippedToast:{"count":1}'))
})

test('a partial failure keeps the dialog open, selects the failures and reloads the parent', async t => {
  const f = await readyDialog(t)
  f.vm.toggleCandidate(f.candidateById('u-1'))
  f.vm.toggleCandidate(f.candidateById('u-2'))

  const pending = f.vm.handleSubmit()
  await flush()
  await f.respondAdd(0, { success: true })
  await f.failAdd(1, { status: 403 })
  await pending

  const [result] = jsonOf(f, 'added') as Array<{
    added: number
    skipped: number
    failed: Array<{ user_id: string; reason: string }>
  }>
  assert.equal(result.added, 1)
  assert.equal(result.skipped, 0)
  assert.deepEqual(result.failed.map(item => [item.user_id, item.reason]), [['u-2', 'forbidden']])
  assert.deepEqual(emittedOf(f, 'update:visible'), [], 'the dialog stays open for a retry')
  assert.match(f.vm.failureSummary, /knowledgeEditor\.members\.add\.partial/)
  assert.deepEqual(f.selectedNames(), ['u-2'])
  assert.equal(f.messages.at(-1)?.type, 'warning')
})

test('all failures keep the dialog open with the failed selection and no success toast', async t => {
  const f = await readyDialog(t)
  f.vm.toggleCandidate(f.candidateById('u-1'))
  f.vm.toggleCandidate(f.candidateById('u-2'))

  const pending = f.vm.handleSubmit()
  await flush()
  await f.failAdd(0, { status: 500 })
  await f.failAdd(1, { status: 500 })
  await pending

  const [result] = jsonOf(f, 'added') as Array<{ added: number; failed: unknown[] }>
  assert.equal(result.added, 0)
  assert.equal(result.failed.length, 2)
  assert.deepEqual(emittedOf(f, 'update:visible'), [])
  assert.ok(f.messages.every(item => item.type !== 'success'))
})

test('the dialog cannot be closed while a submission is in flight', async t => {
  const f = await readyDialog(t)
  f.vm.toggleCandidate(f.candidateById('u-1'))

  const pending = f.vm.handleSubmit()
  await flush()
  f.vm.handleRequestClose()
  assert.deepEqual(emittedOf(f, 'update:visible'), [], 'close is ignored mid-submit')

  await f.respondAdd(0, { success: true })
  await pending
  assert.deepEqual(emittedOf(f, 'update:visible'), [false])
})

test('a failed POST without a known reason is reported as a network failure', async t => {
  const f = await readyDialog(t)
  f.vm.toggleCandidate(f.candidateById('u-1'))
  const pending = f.vm.handleSubmit()
  await flush()
  await f.failAdd(0, { status: 418 })
  await pending
  const [result] = jsonOf(f, 'added') as Array<{ failed: Array<{ reason: string }> }>
  assert.equal(result.failed[0].reason, 'network')
})
