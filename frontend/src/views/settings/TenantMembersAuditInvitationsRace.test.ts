import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { nextTick, reactive, ref } from 'vue'
import type { AuditLog, ListAuditLogParams, ListAuditLogResponse } from '../../api/tenant/audit-log'
import type {
  ListInvitationsResponse,
  ListTenantInvitationsParams,
  TenantInvitation,
} from '../../api/tenant/invitations'
import type { SimpleResponse, TenantMember, TenantRole } from '../../api/tenant/members'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

type PendingRequest<P, R> = {
  tenantId: number
  params: P
  resolve: (response: R) => void
  reject: (reason: unknown) => void
}
type AuditRequest = PendingRequest<ListAuditLogParams, ListAuditLogResponse>
type InvitationRequest = PendingRequest<ListTenantInvitationsParams, ListInvitationsResponse>
type RoleRequest = PendingRequest<{ userId: string; role: TenantRole }, SimpleResponse>

/** 与成员页测试一致：只替换接口边界，审计与邀请的状态机由组件真实逻辑驱动。 */
async function raceFixture(t: TestContext, tenantId = 7, initialRole = 'owner') {
  const f = fixture(t)
  const auditRequests: AuditRequest[] = []
  const invitationRequests: InvitationRequest[] = []
  const roleRequests: RoleRequest[] = []
  const successToasts: string[] = []
  // 按空间返回成员；未配置的空间保持原来的空列表。
  const membersByTenant = new Map<number, TenantMember[]>()
  const auth = reactive({
    memberships: [] as Array<{ tenant_id: number; role: string }>,
    setMemberships(next: Array<{ tenant_id: number; role: string }>) { auth.memberships = next },
    // 真实 authStore 切空间时只先更新它；未设置时组件回退到 currentTenantId。
    effectiveTenantId: undefined as number | undefined,
    currentTenantId: tenantId,
    currentTenantRole: initialRole,
    canAccessAllTenants: false,
    user: { id: 'current-user' },
  })
  const { vm, close } = f.component(new URL('./TenantMembers.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, tm: () => ({}), locale: ref('zh-CN') }) },
    'tdesign-vue-next': { MessagePlugin: { success: (message: string) => { successToasts.push(message) }, error: assert.fail } },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/utils/clipboard': { copyWithToast: async () => {} },
    '@/utils/docsUrl': { docsUrl: () => '' },
    '@/i18n/auditActionRegistry': { AUDIT_ACTION_I18N_ROOTS: { tenantMember: '' } },
    '@/i18n/auditActionLabel': { auditActionLabel: () => '' },
    '@/api/tenant/members': {
      listMembers: async (id: number) => {
        const members = (membersByTenant.get(id) ?? []).map(member => ({ ...member }))
        return { success: true, data: { members, total: members.length, page: 1, page_size: 20 } }
      },
      updateMemberRole: (id: number, userId: string, role: TenantRole) =>
        new Promise<SimpleResponse>((resolve, reject) => {
          roleRequests.push({ tenantId: id, params: { userId, role }, resolve, reject })
        }),
    },
    '@/api/tenant/invitations': {
      listTenantInvitations: (id: number, params: ListTenantInvitationsParams) =>
        new Promise<ListInvitationsResponse>((resolve, reject) => {
          invitationRequests.push({ tenantId: id, params: { ...params }, resolve, reject })
        }),
    },
    '@/api/tenant/audit-log': {
      listAuditLog: (id: number, params: ListAuditLogParams) =>
        new Promise<ListAuditLogResponse>((resolve, reject) => {
          auditRequests.push({ tenantId: id, params: { ...params }, resolve, reject })
        }),
    },
  })
  await flush()
  return {
    vm, close, auth, auditRequests, invitationRequests, roleRequests, successToasts, membersByTenant,
    async tenant(id: number) { auth.currentTenantId = id; await flush() },
    async role(role: string) { auth.currentTenantRole = role; await flush() },
  }
}

type RaceFixture = Awaited<ReturnType<typeof raceFixture>>

const staleOutcomes = ['success', 'failure', 'exception'] as const
type StaleOutcome = typeof staleOutcomes[number]

function auditRow(id: number, actor = `actor-${id}`): AuditLog {
  return {
    id, tenant_id: 7, actor_user_id: actor, actor_role: 'admin', action: 'rbac.member_added',
    scope_type: '', scope_id: '', target_type: '', target_id: '', target_user_id: '',
    request_path: '', request_method: '', outcome: 'success', details: null,
    created_at: '2026-11-30T00:00:00Z',
  }
}

function auditPage(rows: AuditLog[], nextCursor = 0): ListAuditLogResponse {
  return { success: true, data: rows, next_cursor: nextCursor }
}

function invitation(id: number, email = `invitee-${id}@example.test`): TenantInvitation {
  return {
    id, tenant_id: 7, invitee_user_id: `user-${id}`, invitee_email: email, role: 'viewer',
    status: 'pending', expires_at: '2026-12-07T00:00:00Z', created_at: '2026-11-30T00:00:00Z',
  }
}

function invitationPage(rows: TenantInvitation[], total = rows.length, page = 1, pageSize = 20): ListInvitationsResponse {
  return { success: true, data: { invitations: rows, total, page, page_size: pageSize } }
}

async function resolveRequest<R>(request: PendingRequest<unknown, R>, value: R) {
  request.resolve(value)
  await flush()
}

async function settleStaleAudit(request: AuditRequest, outcome: StaleOutcome) {
  if (outcome === 'success') {
    request.resolve(auditPage([auditRow(9001, 'stale-actor')], 0))
  } else if (outcome === 'failure') {
    request.resolve({ success: false, message: '过期业务错误' })
  } else {
    request.reject(new Error('过期网络错误'))
  }
  await flush()
}

async function settleStaleInvitations(request: InvitationRequest, outcome: StaleOutcome) {
  if (outcome === 'success') {
    request.resolve(invitationPage([invitation(9001)], 1))
  } else if (outcome === 'failure') {
    request.resolve({ success: false, message: '过期业务错误' })
  } else {
    request.reject(new Error('过期网络错误'))
  }
  await flush()
}

/** 只保留可见状态；通过 JSON 往返剥离沙箱 realm 的数组原型，避免 deepEqual 误报。 */
function auditSnapshot(f: RaceFixture) {
  return JSON.parse(JSON.stringify({
    ids: f.vm.auditEntries.map((row: AuditLog) => row.id),
    loading: f.vm.auditLoading,
    error: f.vm.auditError,
    cursor: f.vm.auditCursor,
    hasMore: f.vm.auditHasMore,
    loadedOnce: f.vm.auditLoadedOnce,
    drawer: f.vm.auditDrawerVisible,
    expanded: f.vm.auditExpandedRowKeys,
  }))
}

function invitationSnapshot(f: RaceFixture) {
  return JSON.parse(JSON.stringify({
    ids: f.vm.invitations.map((row: TenantInvitation) => row.id),
    total: f.vm.invitationsTotal,
    page: f.vm.invitationsPage,
    pageSize: f.vm.invitationsPageSize,
    loading: f.vm.invitationsLoading,
    error: f.vm.invitationsError,
    tab: f.vm.activeListTab,
  }))
}

/** 打开抽屉并完成首次审计加载；默认 next_cursor 非 0，保证分页请求可以发出。 */
async function openLoadedAuditDrawer(f: RaceFixture, rows = [auditRow(100)], nextCursor = 99) {
  f.vm.openAuditDrawer()
  await flush()
  await resolveRequest(f.auditRequests[0], auditPage(rows, nextCursor))
}

/** 挂载后先完成初始邀请加载，使测试从干净的邀请状态开始。 */
async function readyInvitations(f: RaceFixture, rows = [invitation(1)], total = rows.length) {
  await resolveRequest(f.invitationRequests[0], invitationPage(rows, total))
}

test('分页在途时刷新不会被吞掉，旧分页响应不能覆盖刷新结果', async t => {
  const f = await raceFixture(t)
  await openLoadedAuditDrawer(f, [auditRow(100), auditRow(99)], 99)
  assert.equal(f.vm.auditCursor, 99)

  void f.vm.loadAuditLog(false)
  await flush()
  assert.deepEqual(f.auditRequests[1].params, { after_id: 99, limit: 50 })

  f.vm.reloadAuditLog()
  await flush()
  assert.equal(f.auditRequests.length, 3, '刷新必须发出新请求，不能被在途分页吞掉')
  assert.deepEqual(f.auditRequests[2].params, { after_id: undefined, limit: 50 })
  assert.equal(f.vm.auditLoading, true)

  await resolveRequest(f.auditRequests[1], auditPage([auditRow(1, 'stale-page')], 0))
  assert.equal(f.vm.auditLoading, true, '旧分页的 finally 不能提前结束刷新的 loading')
  assert.deepEqual(auditSnapshot(f).ids, [100, 99])
  assert.equal(f.vm.auditHasMore, true, '旧分页的 next_cursor=0 不能关闭刷新结果之后的分页')

  await resolveRequest(f.auditRequests[2], auditPage([auditRow(200)], 150))
  assert.deepEqual(auditSnapshot(f).ids, [200])
  assert.equal(f.vm.auditCursor, 150)
  assert.equal(f.vm.auditLoading, false)
})

test('刷新期间重复触发刷新只保留最新请求，且清空旧展开行', async t => {
  const f = await raceFixture(t)
  await openLoadedAuditDrawer(f, [auditRow(100)], 0)
  f.vm.auditExpandedRowKeys = [100]

  f.vm.reloadAuditLog()
  f.vm.reloadAuditLog()
  await flush()
  assert.equal(f.auditRequests.length, 3)
  await resolveRequest(f.auditRequests[1], auditPage([auditRow(300)], 0))
  await resolveRequest(f.auditRequests[2], auditPage([auditRow(400)], 0))
  assert.deepEqual(auditSnapshot(f).ids, [400])
  assert.deepEqual(auditSnapshot(f).expanded, [])
  assert.equal(f.vm.auditLoading, false)
})

for (const outcome of staleOutcomes) {
  test(`刷新完成后旧分页 ${outcome} 不能覆盖新结果或写入错误`, async t => {
    const f = await raceFixture(t)
    await openLoadedAuditDrawer(f)
    void f.vm.loadAuditLog(false)
    await flush()
    f.vm.reloadAuditLog()
    await flush()
    await resolveRequest(f.auditRequests[2], auditPage([auditRow(500)], 0))
    const expected = auditSnapshot(f)
    await settleStaleAudit(f.auditRequests[1], outcome)
    assert.deepEqual(auditSnapshot(f), expected)
  })

  test(`新刷新在途时旧分页 ${outcome} 不能提前结束 loading`, async t => {
    const f = await raceFixture(t)
    await openLoadedAuditDrawer(f)
    void f.vm.loadAuditLog(false)
    await flush()
    f.vm.reloadAuditLog()
    await flush()
    const expected = auditSnapshot(f)
    assert.equal(expected.loading, true)
    await settleStaleAudit(f.auditRequests[1], outcome)
    assert.deepEqual(auditSnapshot(f), expected)
    await resolveRequest(f.auditRequests[2], auditPage([auditRow(600)], 0))
    assert.equal(f.vm.auditLoading, false)
    assert.deepEqual(auditSnapshot(f).ids, [600])
  })

  test(`旧刷新 ${outcome} 在新刷新之后到达时不能覆盖新结果`, async t => {
    const f = await raceFixture(t)
    f.vm.openAuditDrawer()
    await flush()
    f.vm.reloadAuditLog()
    await flush()
    await resolveRequest(f.auditRequests[1], auditPage([auditRow(700)], 0))
    const expected = auditSnapshot(f)
    await settleStaleAudit(f.auditRequests[0], outcome)
    assert.deepEqual(auditSnapshot(f), expected)
    assert.equal(f.vm.auditLoading, false)
  })
}

for (const outcome of staleOutcomes) {
  test(`切空间后旧审计 ${outcome} 不能写回，且打开抽屉重新拉取新空间`, async t => {
    const f = await raceFixture(t, 7)
    await openLoadedAuditDrawer(f, [auditRow(7001, 'tenant7-actor')], 7001)
    void f.vm.loadAuditLog(false)
    await flush()
    assert.equal(f.auditRequests[1].tenantId, 7)

    await f.tenant(8)
    assert.equal(f.vm.auditDrawerVisible, false)
    assert.equal(f.vm.auditLoadedOnce, false)
    assert.equal(f.vm.auditLoading, false)
    assert.deepEqual(auditSnapshot(f).ids, [])
    assert.equal(f.vm.auditCursor, 0)
    assert.equal(f.vm.auditHasMore, true)

    const expected = auditSnapshot(f)
    await settleStaleAudit(f.auditRequests[1], outcome)
    assert.deepEqual(auditSnapshot(f), expected)

    f.vm.openAuditDrawer()
    await flush()
    assert.equal(f.auditRequests.length, 3)
    assert.equal(f.auditRequests[2].tenantId, 8)
    assert.deepEqual(f.auditRequests[2].params, { after_id: undefined, limit: 50 })
    await resolveRequest(f.auditRequests[2], auditPage([auditRow(8001, 'tenant8-actor')], 0))
    assert.deepEqual(auditSnapshot(f).ids, [8001])
    assert.equal(f.vm.auditLoadedOnce, true)
  })
}

test('切空间后旧审计错误不能设置当前空间的错误提示', async t => {
  const f = await raceFixture(t, 7)
  await openLoadedAuditDrawer(f)
  void f.vm.loadAuditLog(false)
  await flush()
  await f.tenant(8)
  await settleStaleAudit(f.auditRequests[1], 'exception')
  assert.equal(f.vm.auditError, '')
})

test('canViewAudit 降权时关闭抽屉并丢弃在途审计响应，且不再发起请求', async t => {
  const f = await raceFixture(t, 7, 'owner')
  f.vm.openAuditDrawer()
  await flush()
  assert.equal(f.auditRequests.length, 1)

  await f.role('contributor')
  assert.equal(f.vm.auditDrawerVisible, false)
  assert.equal(f.vm.auditLoading, false)
  assert.equal(f.vm.auditLoadedOnce, false)

  const expected = auditSnapshot(f)
  await resolveRequest(f.auditRequests[0], auditPage([auditRow(1)], 0))
  assert.deepEqual(auditSnapshot(f), expected)

  void f.vm.loadAuditLog(true)
  await flush()
  assert.equal(f.auditRequests.length, 1, '无审计权限时不能再发出审计请求')
})

test('卸载后在途审计成功与失败不能修改审计状态', async t => {
  const f = await raceFixture(t)
  f.vm.openAuditDrawer()
  await flush()
  void f.vm.loadAuditLog(true)
  await flush()
  f.close()
  assert.equal(f.vm.auditLoading, false)
  const expected = auditSnapshot(f)
  await resolveRequest(f.auditRequests[0], auditPage([auditRow(1)], 0))
  await settleStaleAudit(f.auditRequests[1], 'exception')
  assert.deepEqual(auditSnapshot(f), expected)
})

test('卸载后不能再挂载触底 IntersectionObserver，未卸载的对照路径会走到构造', async t => {
  const f = await raceFixture(t)
  await openLoadedAuditDrawer(f)
  f.vm.auditScrollRoot = {}
  f.vm.auditLoadSentinelEl = {}
  // 测试沙箱没有 IntersectionObserver 全局：能走到构造处即抛 ReferenceError，用来证明探针可达。
  assert.throws(
    () => f.vm.attachAuditInfiniteScroll(),
    (err: any) => err?.name === 'ReferenceError' && /IntersectionObserver/.test(err.message),
  )
  f.close()
  assert.doesNotThrow(() => f.vm.attachAuditInfiniteScroll())
})

/**
 * 异步 watcher 的异常会交给应用级 errorHandler；接管后错误留在本测试内，
 * 不会以 unhandledRejection 的形式被归因到其他测试。
 */
function captureWatcherErrors(f: RaceFixture) {
  const errors: unknown[] = []
  f.vm.$.appContext.config.errorHandler = (err: unknown) => { errors.push(err) }
  return errors
}

test('抽屉在 nextTick 前关闭时 post-tick 校验不挂载观察器', async t => {
  const f = await raceFixture(t)
  const errors = captureWatcherErrors(f)
  f.vm.auditScrollRoot = {}
  f.vm.auditLoadSentinelEl = {}
  f.vm.auditDrawerVisible = true
  // 观察器 watcher 会在 nextTick 后检查抽屉状态；这里让测试回调先于它执行并关闭抽屉。
  await nextTick()
  f.vm.auditDrawerVisible = false
  await flush()
  assert.equal(f.vm.auditDrawerVisible, false)
  assert.equal(f.auditRequests.length, 0, '抽屉关闭后不应因观察器回调触发分页')
  assert.equal(errors.length, 0, '关闭后的 post-tick 不能尝试构造 IntersectionObserver')
})

test('审计错误出现时 attach 直接返回，不挂载观察器', async t => {
  const f = await raceFixture(t)
  await openLoadedAuditDrawer(f)
  f.vm.auditScrollRoot = {}
  f.vm.auditLoadSentinelEl = {}
  f.vm.auditError = '分页失败'
  await flush()
  assert.doesNotThrow(() => f.vm.attachAuditInfiniteScroll(), '有错误时 attach 必须直接返回')
})

test('无租户时不发审计请求，reset 不被 auditLoading 吞掉', async t => {
  const f = await raceFixture(t, 0)
  void f.vm.loadAuditLog(true)
  await flush()
  assert.equal(f.auditRequests.length, 0)
  await f.tenant(7)
  void f.vm.loadAuditLog(true)
  await flush()
  assert.equal(f.auditRequests.length, 1)
  void f.vm.loadAuditLog(true)
  await flush()
  assert.equal(f.auditRequests.length, 2, 'reset 不能被 auditLoading 吞掉')
})

for (const outcome of staleOutcomes) {
  test(`邀请翻页乱序时旧第 2 页 ${outcome} 不能覆盖第 3 页状态`, async t => {
    const f = await raceFixture(t)
    await readyInvitations(f)
    f.vm.invitationsPage = 2
    f.vm.onInvitationsPageChange()
    await flush()
    f.vm.invitationsPage = 3
    f.vm.onInvitationsPageChange()
    await flush()
    assert.deepEqual(f.invitationRequests[1].params, { page: 2, page_size: 20 })
    assert.deepEqual(f.invitationRequests[2].params, { page: 3, page_size: 20 })

    await resolveRequest(f.invitationRequests[2], invitationPage([invitation(301)], 90, 3))
    const expected = invitationSnapshot(f)
    assert.equal(expected.loading, false)
    await settleStaleInvitations(f.invitationRequests[1], outcome)
    assert.deepEqual(invitationSnapshot(f), expected)
  })
}

for (const outcome of staleOutcomes) {
  test(`切空间后旧邀请 ${outcome} 不能写回，新空间在途状态保持`, async t => {
    const f = await raceFixture(t, 7)
    await readyInvitations(f, [invitation(701, 'tenant7@example.test')], 1)
    assert.equal(f.vm.invitationsTotal, 1)
    void f.vm.loadInvitations()
    await flush()
    assert.equal(f.invitationRequests[1].tenantId, 7)

    await f.tenant(8)
    assert.equal(f.vm.invitations.length, 0)
    assert.equal(f.vm.invitationsTotal, 0)
    assert.equal(f.vm.invitationsError, '')
    const latest = f.invitationRequests.at(-1)!
    assert.equal(latest.tenantId, 8)
    assert.equal(f.vm.invitationsLoading, true)

    const expected = invitationSnapshot(f)
    await settleStaleInvitations(f.invitationRequests[1], outcome)
    assert.deepEqual(invitationSnapshot(f), expected)

    await resolveRequest(latest, invitationPage([invitation(801)], 1))
    assert.deepEqual(invitationSnapshot(f).ids, [801])
    assert.equal(f.vm.invitationsLoading, false)
  })
}

test('canManage 降权时清空邀请、切回成员页并丢弃在途邀请响应', async t => {
  const f = await raceFixture(t, 7, 'owner')
  await readyInvitations(f)
  f.vm.activeListTab = 'invitations'
  void f.vm.loadInvitations()
  await flush()
  const requestCount = f.invitationRequests.length

  await f.role('contributor')
  assert.equal(f.vm.activeListTab, 'members')
  assert.equal(f.vm.invitations.length, 0)
  assert.equal(f.vm.invitationsTotal, 0)
  assert.equal(f.vm.invitationsLoading, false)
  assert.equal(f.vm.invitationsError, '')

  const expected = invitationSnapshot(f)
  await resolveRequest(f.invitationRequests[1], invitationPage([invitation(2)], 1))
  assert.deepEqual(invitationSnapshot(f), expected)

  void f.vm.loadInvitations()
  await flush()
  assert.equal(f.invitationRequests.length, requestCount, '无邀请权限时不能再发出邀请请求')
})

test('越界回退子请求保持邀请 loading，直到回退请求完成', async t => {
  const f = await raceFixture(t)
  await readyInvitations(f)
  f.vm.invitationsPage = 4
  void f.vm.loadInvitations()
  await flush()
  await resolveRequest(f.invitationRequests[1], invitationPage([], 25, 4))

  assert.equal(f.invitationRequests.length, 3)
  assert.deepEqual(f.invitationRequests[2].params, { page: 2, page_size: 20 })
  assert.equal(f.vm.invitationsPage, 2)
  assert.equal(f.vm.invitationsLoading, true)

  await resolveRequest(f.invitationRequests[2], invitationPage([invitation(202)], 25, 2))
  assert.deepEqual(invitationSnapshot(f).ids, [202])
  assert.equal(f.vm.invitationsTotal, 25)
  assert.equal(f.vm.invitationsLoading, false)
})

test('越界回退期间发起的新邀请请求在旧回退完成后仍保持 loading', async t => {
  const f = await raceFixture(t)
  await readyInvitations(f)
  f.vm.invitationsPage = 4
  void f.vm.loadInvitations()
  await flush()
  await resolveRequest(f.invitationRequests[1], invitationPage([], 25, 4))
  assert.deepEqual(f.invitationRequests[2].params, { page: 2, page_size: 20 })

  f.vm.invitationsPage = 1
  void f.vm.loadInvitations()
  await flush()
  assert.equal(f.invitationRequests.length, 4)
  const expected = invitationSnapshot(f)
  assert.equal(expected.loading, true)

  await resolveRequest(f.invitationRequests[2], invitationPage([invitation(999)], 25, 2))
  assert.deepEqual(invitationSnapshot(f), expected, '旧回退子请求不能写入新请求的状态')

  await resolveRequest(f.invitationRequests[3], invitationPage([invitation(1001)], 25, 1))
  assert.deepEqual(invitationSnapshot(f).ids, [1001])
  assert.equal(f.vm.invitationsLoading, false)
})

test('卸载后在途邀请成功与失败不能继续写状态，卸载后也不能再发起邀请请求', async t => {
  const f = await raceFixture(t)
  await readyInvitations(f)
  void f.vm.loadInvitations()
  void f.vm.loadInvitations()
  await flush()
  f.close()
  const expected = invitationSnapshot(f)
  assert.equal(expected.loading, false)
  const requestCount = f.invitationRequests.length

  await resolveRequest(f.invitationRequests[1], invitationPage([invitation(2)], 1))
  await settleStaleInvitations(f.invitationRequests[2], 'exception')
  assert.deepEqual(invitationSnapshot(f), expected)

  void f.vm.loadInvitations()
  await flush()
  assert.equal(f.invitationRequests.length, requestCount)
})

test('切换 effectiveTenantId 时即使 currentTenantId 不变也丢弃旧空间的审计与邀请响应', async t => {
  const f = await raceFixture(t, 7)
  await openLoadedAuditDrawer(f, [auditRow(7001)], 7001)
  void f.vm.loadAuditLog(false)
  void f.vm.loadInvitations()
  await flush()
  const staleAudit = f.auditRequests[1]
  const staleInvitations = f.invitationRequests[1]
  assert.equal(staleAudit.tenantId, 7)
  assert.equal(staleInvitations.tenantId, 7)

  f.auth.effectiveTenantId = 8
  await flush()
  assert.equal(f.auth.currentTenantId, 7)
  assert.equal(f.vm.auditDrawerVisible, false)
  assert.equal(f.vm.auditLoading, false)
  const latest = f.invitationRequests.at(-1)!
  assert.equal(latest.tenantId, 8, '邀请必须按 effectiveTenantId 重新加载')

  const expectedAudit = auditSnapshot(f)
  await settleStaleAudit(staleAudit, 'success')
  assert.deepEqual(auditSnapshot(f), expectedAudit)
  const expectedInvitations = invitationSnapshot(f)
  await settleStaleInvitations(staleInvitations, 'success')
  assert.deepEqual(invitationSnapshot(f), expectedInvitations)

  await resolveRequest(latest, invitationPage([invitation(801)], 1))
  assert.deepEqual(invitationSnapshot(f).ids, [801])
})

test('同 tick 空间 A -> B -> A 作废旧 A 请求并重新拉取邀请，不留下空列表', async t => {
  const f = await raceFixture(t, 7)
  const initial = f.invitationRequests[0]
  assert.equal(f.invitationRequests.length, 1)

  f.auth.currentTenantId = 8
  f.auth.currentTenantId = 7
  await flush()
  assert.equal(f.invitationRequests.length, 2, '批处理 watcher 必须因信号变化重新拉取')
  const fresh = f.invitationRequests[1]
  assert.equal(fresh.tenantId, 7)

  const expected = invitationSnapshot(f)
  await settleStaleInvitations(initial, 'success')
  assert.deepEqual(invitationSnapshot(f), expected, '旧 A 请求必须被作废')

  await resolveRequest(fresh, invitationPage([invitation(11)], 1))
  assert.deepEqual(invitationSnapshot(f).ids, [11])
  assert.equal(f.vm.invitationsLoading, false)
})

test('同空间 canManage 降权清空邀请，恢复后重新加载', async t => {
  const f = await raceFixture(t, 7, 'owner')
  await readyInvitations(f, [invitation(1)], 1)
  assert.deepEqual(invitationSnapshot(f).ids, [1])

  await f.role('contributor')
  assert.equal(f.vm.invitations.length, 0)
  assert.equal(f.vm.invitationsTotal, 0)
  assert.equal(f.invitationRequests.length, 1)

  await f.role('owner')
  assert.equal(f.invitationRequests.length, 2, '恢复 canManage 必须重新拉取邀请')
  assert.equal(f.invitationRequests[1].tenantId, 7)
  await resolveRequest(f.invitationRequests[1], invitationPage([invitation(2)], 1))
  assert.deepEqual(invitationSnapshot(f).ids, [2])
})

test('同 tick owner -> contributor -> owner 且在途邀请与审计响应到达时，loading 不卡死并重新拉取邀请', async t => {
  const f = await raceFixture(t, 7, 'owner')
  f.vm.openAuditDrawer()
  await flush()
  const staleInvitation = f.invitationRequests[0]
  const staleAudit = f.auditRequests[0]
  assert.equal(f.vm.invitationsLoading, true)
  assert.equal(f.vm.auditLoading, true)

  // 同一批次内降权再恢复：批处理 watcher 只会看到 true -> true，必须靠同步 watcher 废弃请求。
  f.auth.currentTenantRole = 'contributor'
  staleInvitation.resolve(invitationPage([invitation(9001)], 1))
  staleAudit.resolve(auditPage([auditRow(9001, 'stale-actor')], 0))
  f.auth.currentTenantRole = 'owner'
  await flush()

  assert.equal(f.invitationRequests.length, 2, '恢复 canManage 后必须重新拉取邀请')
  assert.equal(f.invitationRequests[1].tenantId, 7)
  assert.equal(f.auditRequests.length, 1)
  assert.equal(f.vm.auditLoading, false, '审计 loading 不能卡死')
  assert.equal(f.vm.auditDrawerVisible, false)
  assert.deepEqual(auditSnapshot(f).ids, [], '旧审计响应必须被丢弃')
  assert.deepEqual(invitationSnapshot(f).ids, [], '旧邀请响应必须被丢弃')
  assert.equal(f.vm.invitationsLoading, true, '只有新的邀请请求在途')

  await resolveRequest(f.invitationRequests[1], invitationPage([invitation(11)], 1))
  assert.deepEqual(invitationSnapshot(f).ids, [11])
  assert.equal(f.vm.invitationsLoading, false)
})

test('onRoleChange 在切到空间 B 后才返回时，只更新 A 的 membership，不改写 B 的成员与 membership', async t => {
  const f = await raceFixture(t, 0)
  const member = (role: TenantRole): TenantMember => ({
    user_id: 'current-user', email: 'me@example.test', username: 'me', role,
    status: 'active', joined_at: '2026-11-30T00:00:00Z',
  })
  f.membersByTenant.set(7, [member('owner')])
  f.membersByTenant.set(8, [member('viewer')])
  f.auth.memberships = [{ tenant_id: 7, role: 'owner' }, { tenant_id: 8, role: 'viewer' }]
  await f.tenant(7)
  assert.equal(f.vm.members[0].role, 'owner')

  void f.vm.onRoleChange(f.vm.members[0], 'admin')
  await flush()
  assert.equal(f.roleRequests.length, 1)
  assert.equal(f.roleRequests[0].tenantId, 7)

  f.auth.effectiveTenantId = 8
  await flush()
  assert.deepEqual(f.vm.members.map((row: TenantMember) => row.role), ['viewer'])

  await resolveRequest(f.roleRequests[0], { success: true })
  assert.deepEqual(f.vm.members.map((row: TenantMember) => row.role), ['viewer'], 'B 的成员列表不能被 A 的响应改写')
  assert.deepEqual(
    JSON.parse(JSON.stringify(f.auth.memberships)),
    [{ tenant_id: 7, role: 'admin' }, { tenant_id: 8, role: 'viewer' }],
    '只能更新发起请求的 A 空间 membership',
  )
  assert.deepEqual(f.successToasts, [], '旧空间的响应不能在新空间弹出成功提示')
})

test('onRoleChange 在组件卸载后同会话回包仍更新对应空间 membership，但不同步成员行与提示', async t => {
  const f = await raceFixture(t, 0)
  const memberRow: TenantMember = {
    user_id: 'current-user', email: 'me@example.test', username: 'me', role: 'owner',
    status: 'active', joined_at: '2026-11-30T00:00:00Z',
  }
  f.membersByTenant.set(7, [memberRow])
  f.auth.memberships = [{ tenant_id: 7, role: 'owner' }, { tenant_id: 8, role: 'viewer' }]
  await f.tenant(7)

  const activeRow = f.vm.members[0]
  void f.vm.onRoleChange(activeRow, 'contributor')
  await flush()
  f.close()

  await resolveRequest(f.roleRequests[0], { success: true })
  assert.deepEqual(
    JSON.parse(JSON.stringify(f.auth.memberships)),
    [{ tenant_id: 7, role: 'contributor' }, { tenant_id: 8, role: 'viewer' }],
    '卸载后同登录会话仍应同步本人角色快照',
  )
  assert.equal(f.vm.members.length, 0, '卸载后不应重填本地成员列表')
  assert.equal(activeRow.role, 'owner', '卸载后不应改写传入成员行对象')
  assert.deepEqual(f.successToasts, [], '卸载后不应弹出提示')
})

test('onRoleChange 卸载后若登录用户已切换或登出，迟到回包不得污染新会话的 memberships', async t => {
  const f = await raceFixture(t, 0)
  const memberRow: TenantMember = {
    user_id: 'current-user', email: 'me@example.test', username: 'me', role: 'owner',
    status: 'active', joined_at: '2026-11-30T00:00:00Z',
  }
  f.membersByTenant.set(7, [memberRow])
  f.auth.memberships = [{ tenant_id: 7, role: 'owner' }]
  await f.tenant(7)

  void f.vm.onRoleChange(f.vm.members[0], 'contributor')
  await flush()
  f.close()
  f.auth.user = { id: 'another-user' }
  f.auth.memberships = [{ tenant_id: 7, role: 'owner' }]

  await resolveRequest(f.roleRequests[0], { success: true })
  assert.deepEqual(
    JSON.parse(JSON.stringify(f.auth.memberships)),
    [{ tenant_id: 7, role: 'owner' }],
    '跨登录会话的迟到回包不能覆盖新用户的 memberships',
  )
})

/** 在组件所在的沙箱 realm 里安装可控的 IntersectionObserver（不修改共享 fixture）。 */
function installMockIntersectionObserver(t: TestContext, f: RaceFixture) {
  const instances: any[] = []
  class MockIntersectionObserver {
    disconnected = false
    constructor(public callback: (entries: Array<{ isIntersecting: boolean }>) => void) {
      instances.push(this)
    }
    observe() {}
    disconnect() { this.disconnected = true }
  }
  // 沙箱内创建的函数，其 Function 构造器返回沙箱的 globalThis。
  const sandboxGlobal = f.vm.attachAuditInfiniteScroll.constructor('return globalThis')()
  sandboxGlobal.IntersectionObserver = MockIntersectionObserver
  t.after(() => { delete sandboxGlobal.IntersectionObserver })
  return instances
}

test('被替换或断开的 IntersectionObserver 的排队回调不能触发 loadAuditLog(false)', async t => {
  const f = await raceFixture(t)
  const observers = installMockIntersectionObserver(t, f)
  await openLoadedAuditDrawer(f, [auditRow(100)], 99)
  f.vm.auditScrollRoot = {}
  f.vm.auditLoadSentinelEl = {}
  const hit = [{ isIntersecting: true }]

  f.vm.attachAuditInfiniteScroll()
  f.vm.attachAuditInfiniteScroll()
  assert.equal(observers.length, 2)
  assert.equal(observers[0].disconnected, true)

  observers[0].callback(hit)
  await flush()
  assert.equal(f.auditRequests.length, 1, '已被替换的观察器回调必须被忽略')

  observers[1].callback(hit)
  await flush()
  assert.equal(f.auditRequests.length, 2, '当前观察器回调仍应触发分页')
  assert.deepEqual(f.auditRequests[1].params, { after_id: 99, limit: 50 })
  await resolveRequest(f.auditRequests[1], auditPage([auditRow(98)], 97))

  f.vm.auditDrawerVisible = false
  await flush()
  observers[1].callback(hit)
  await flush()
  assert.equal(f.auditRequests.length, 2, '抽屉关闭后断开的观察器回调必须被忽略')
})

test('分页在途时 auditRefreshing 保持 false，刷新按钮不被禁用；刷新才置为 true', async t => {
  const f = await raceFixture(t)
  await openLoadedAuditDrawer(f, [auditRow(100)], 99)
  assert.equal(f.vm.auditRefreshing, false)

  void f.vm.loadAuditLog(false)
  await flush()
  assert.equal(f.vm.auditLoading, true)
  assert.equal(f.vm.auditRefreshing, false)

  f.vm.reloadAuditLog()
  await flush()
  assert.equal(f.vm.auditRefreshing, true)

  await resolveRequest(f.auditRequests[1], auditPage([auditRow(1)], 0))
  assert.equal(f.vm.auditRefreshing, true, '旧分页完成不能提前结束刷新状态')

  await resolveRequest(f.auditRequests[2], auditPage([auditRow(200)], 0))
  assert.equal(f.vm.auditRefreshing, false)
  assert.equal(f.vm.auditLoading, false)
})

test('首次审计加载在途时关闭再打开抽屉，不重复发送初始请求', async t => {
  const f = await raceFixture(t)
  f.vm.openAuditDrawer()
  await flush()
  assert.equal(f.auditRequests.length, 1)
  assert.equal(f.vm.auditLoadedOnce, false)
  assert.equal(f.vm.auditLoading, true)

  f.vm.auditDrawerVisible = false
  await flush()
  f.vm.openAuditDrawer()
  await flush()
  assert.equal(f.auditRequests.length, 1, '必须复用在途的首次请求')

  await resolveRequest(f.auditRequests[0], auditPage([auditRow(100)], 0))
  assert.deepEqual(auditSnapshot(f).ids, [100])
  assert.equal(f.vm.auditLoadedOnce, true)
  assert.equal(f.vm.auditLoading, false)
})
