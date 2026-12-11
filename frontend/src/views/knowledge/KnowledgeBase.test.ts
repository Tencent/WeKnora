import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import * as stall from '../../utils/knowledgeProcessingStall.ts'
import * as kbMemberRole from '../../utils/kbMemberRole.ts'
import * as kbPermission from '../../utils/kbPermission.ts'
import { change, fixture, flush } from '../../test-utils/vueFixture.ts'

type SetupOverrides = {
  auth?: Record<string, unknown>
  orgStore?: Record<string, unknown>
  /** Extra mocks for `@/api/knowledge-base` (move targets / move request). */
  api?: Record<string, unknown>
}

/** Mirrors `kbMemberErrorReason` (F1 unit-tested) for the transfer 403 token. */
function reasonOf(err: any): string {
  const status = err?.status
  const reason = err?.error?.details?.reason
  if (reason === 'kb_transfer_visibility_mismatch') return 'transferVisibilityMismatch'
  if (reason === 'kb_copy_requires_owner') return 'copyRequiresOwner'
  if (reason === 'kb_not_found' || reason === 'kb_not_visible' || reason === 'not_own_workspace') return 'notFound'
  if (status === 403) return 'forbidden'
  if (status === 404) return 'notFound'
  if (status === 409) return 'blockedUnknown'
  if (status === 503) return 'serviceUnavailable'
  if (typeof status === 'number' && status >= 500) return 'server'
  return 'network'
}

async function setup(
  t: TestContext,
  translate = (key: string, _params?: unknown) => key,
  overrides: SetupOverrides = {},
) {
  const f = fixture(t)
  const route = vue.reactive({ params: { kbId: 'kb' }, query: {} })
  const auth = overrides.auth ?? { hasRole: () => true }
  const orgStore = overrides.orgStore ?? {
    sharedKnowledgeBases: [],
    getKBPermission: () => 'owner',
  }
  const messages: Array<{ type: string; message: string }> = []
  const hook = {
    cardList: vue.ref([{ id: 'doc', parse_status: 'completed' }]), total: vue.ref(1), moreIndex: vue.ref(-1),
    details: vue.reactive({ id: 'doc' }), getKnowled: t.mock.fn(async (_query?: { page: number }, _kbId?: string) => {}),
    getCardDetails: t.mock.fn(), getfDetails() {}, onVisibleChange() {},
  }
  const listKnowledgeFolders = t.mock.fn(async (_id: string) => ({ data: { folders: [] } }))
  const batchQueryKnowledge = t.mock.fn(async (query: string, _kbId?: string) => {
    const ids = new URLSearchParams(query).getAll('ids')
    return { success: true, data: hook.cardList.value.filter(card => ids.includes(card.id)).map(card => ({ ...card })) }
  })
  const fetchKnowledgeBaseById = t.mock.fn(async (_id: string, _force: boolean) => ({ id: 'kb', type: 'document' }))
  let settle: () => void = () => {}
  const waitForKnowledgeDeletion = t.mock.fn((_ids: string[]) => new Promise<string>((resolve) => {
    settle = () => resolve('completed')
  }))
  const page = f.component(new URL('./KnowledgeBase.vue', import.meta.url), {
    'vue-router': { useRoute: () => route, useRouter: () => ({ replace() {} }) },
    'vue-i18n': { useI18n: () => ({ t: translate }) },
    'tdesign-vue-next': {
      MessagePlugin: {
        success: (message: string) => messages.push({ type: 'success', message }),
        error: (message: string) => messages.push({ type: 'error', message }),
        info: (message: string) => messages.push({ type: 'info', message }),
        warning: (message: string) => messages.push({ type: 'warning', message }),
      },
    },
    '@/hooks/useKnowledgeBase': () => hook,
    '@/stores/ui': { useUIStore: () => ({ clearSelectedTagIds() {} }) },
    '@/stores/organization': { useOrganizationStore: () => orgStore },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/stores/chatResources': { useChatResourcesStore: () => ({
      fetchKnowledgeBaseById, rawKnowledgeBases: [], async ensureKnowledgeBases() {},
    }) },
    '@/stores/editorResources': { useEditorResourcesStore: () => ({ parserEngines: [], async ensureParserEngines() {} }) },
    '@/stores/uploadConfirm': { useUploadConfirmStore: () => ({}) },
    '@/stores/uploadTasks': { useUploadTasksStore: () => ({}) },
    '@/hooks/useMarqueeSelect': { useMarqueeSelect: () => ({}) },
    '@/composables/useAssistantPageContext': { useAssistantPageContext() {} },
    '@/utils/kbPermission': {
      ...kbPermission,
      permissionCanEditKB: () => true,
      permissionCanManageKB: () => true,
    },
    '@/utils/knowledgeDeletion': { waitForKnowledgeDeletion }, '@/utils/knowledgeTrace': {},
    '@/utils/knowledgeProcessingStall': stall, '@/api/wiki': {},
    '@/api/knowledge-base': overrides.api ?? {},
    '@/api/knowledge-base/members': { kbMemberErrorReason: reasonOf },
    '@/utils/kbMemberRole': kbMemberRole,
    '@/api/knowledge-base/index': {
      listKnowledgeFolders, listKnowledgeTags: async () => ({ data: { data: [], total: 0 } }),
      batchReparseKnowledge: async () => ({ success: true }),
      batchQueryKnowledge,
    },
  })
  await flush()
  page.vm.isCardDetails = true
  hook.getKnowled.mock.resetCalls()
  listKnowledgeFolders.mock.resetCalls()
  fetchKnowledgeBaseById.mock.resetCalls()
  return {
    ...f, ...page, route, hook, listKnowledgeFolders, fetchKnowledgeBaseById, waitForKnowledgeDeletion, batchQueryKnowledge,
    messages,
    settleDeletion: () => settle(),
  }
}

test('batch assistant actions include only explicitly selected IDs and disable single-document comparison', async t => {
  const f = await setup(t, (key, params) => JSON.stringify({ key, params }))
  f.hook.cardList.value = ['selected-a', 'selected-b', 'unselected'].map(id => ({ id, parse_status: 'completed' }))
  await flush()
  f.vm.selectedIds = new Set(['selected-a', 'selected-b'])
  const actions = f.vm.selectedDocumentAssistantActions
  for (const action of actions) {
    const params = JSON.parse(action.query).params
    assert.equal(params.kb, 'kb')
    assert.deepEqual(JSON.parse(params.ids), ['selected-a', 'selected-b'])
  }
  assert.equal(actions.find((action: any) => action.key === 'compare').disabled, false)
  f.vm.selectedIds = new Set(['selected-a'])
  assert.equal(f.vm.selectedDocumentAssistantActions.find((action: any) => action.key === 'compare').disabled, true)
  assert.deepEqual(JSON.parse(JSON.parse(actions[0].query).params.ids), ['selected-a', 'selected-b'])
})

test('refreshes files and folders for the open KB and ignores unrelated areas and KBs', async t => {
  const f = await setup(t)
  f.emit(change('knowledge.create_manual', { knowledge_base_id: ['other'] }))
  f.emit(change('agent.create'))
  t.mock.timers.tick(300)
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
  f.emit(change('knowledge.create_manual', { knowledge_base_id: ['kb'] }))
  f.emit(change('knowledge.rename_folder', { knowledge_base_id: ['kb'] }))
  t.mock.timers.tick(300)
  await flush()
  assert.equal(f.hook.getKnowled.mock.callCount(), 1)
  assert.equal(f.listKnowledgeFolders.mock.callCount(), 1)
  assert.equal(f.listKnowledgeFolders.mock.calls[0].arguments[0], 'kb')
  assert.equal(f.hook.getCardDetails.mock.callCount(), 0)
})

test('reloads KB metadata with force without adding file requests beyond the existing loader', async t => {
  const f = await setup(t)
  await f.vm.loadKnowledgeBaseInfo('kb', true)
  await flush()
  const fileRequests = f.hook.getKnowled.mock.callCount()
  f.hook.getKnowled.mock.resetCalls()
  f.fetchKnowledgeBaseById.mock.resetCalls()
  f.emit(change('knowledge_base.generate_profile', { knowledge_base_id: ['kb'] }))
  t.mock.timers.tick(300)
  await flush()
  assert.deepEqual(Array.from(f.fetchKnowledgeBaseById.mock.calls[0].arguments), ['kb', true])
  assert.equal(f.fetchKnowledgeBaseById.mock.callCount(), 1)
  assert.equal(f.hook.getKnowled.mock.callCount(), fileRequests)
})

for (const operation of ['knowledge.update', 'knowledge.reparse', 'knowledge.cancel_parse', 'chunk.update', 'chunk.revert']) {
  test(`refreshes the open document on ${operation}`, async t => {
    const f = await setup(t)
    f.emit(change(operation, { knowledge_id: ['doc'] }))
    t.mock.timers.tick(300)
    await flush()
    assert.equal(f.hook.getCardDetails.mock.callCount(), 1)
    assert.deepEqual(structuredClone(f.hook.getCardDetails.mock.calls[0].arguments[0]), { id: 'doc' })
    assert.equal(f.hook.getKnowled.mock.callCount(), 1)
    assert.equal(f.vm.isCardDetails, true)
  })
}

test('ignores chunk changes in another document outside this knowledge base', async t => {
  const f = await setup(t)
  f.emit(change('chunk.update', { knowledge_id: ['other-doc'] }))
  t.mock.timers.tick(300)
  assert.equal(f.hook.getCardDetails.mock.callCount(), 0)
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
})

test('closes a deleted drawer even when the same burst includes an update', async t => {
  const f = await setup(t)
  f.emit(change('knowledge.update', { knowledge_id: ['doc'] }))
  f.emit(change('knowledge.batch_delete', { knowledge_base_id: ['kb'], knowledge_id: ['doc'] }))
  t.mock.timers.tick(300)
  assert.equal(f.vm.isCardDetails, false)
  assert.equal(f.hook.getCardDetails.mock.callCount(), 0)
})

test('refreshes ID-only changes outside the loaded page without refreshing an unrelated drawer', async t => {
  const f = await setup(t)
  f.emit(change('knowledge.delete', { knowledge_id: ['unloaded-doc'] }))
  t.mock.timers.tick(300)
  assert.equal(f.hook.getKnowled.mock.callCount(), 1)
  assert.equal(f.hook.getCardDetails.mock.callCount(), 0)
  assert.equal(f.vm.isCardDetails, true)
})

test('reloads the list again once a delete the assistant started has finished', async t => {
  const f = await setup(t)
  f.emit(change('knowledge.delete', { knowledge_id: ['doc'] }))
  t.mock.timers.tick(300)
  await flush()
  assert.equal(f.vm.isCardDetails, false)
  assert.equal(f.hook.getKnowled.mock.callCount(), 1)
  assert.deepEqual(Array.from(f.waitForKnowledgeDeletion.mock.calls[0].arguments[0] as string[]), ['doc'])
  f.settleDeletion()
  await flush()
  assert.equal(f.hook.getKnowled.mock.callCount(), 2)
})

test('uses the current route when a queued change fires', async t => {
  const f = await setup(t)
  f.emit(change('knowledge.create_manual', { knowledge_base_id: ['kb'] }))
  f.route.params.kbId = 'other'
  await flush()
  f.hook.getKnowled.mock.resetCalls()
  f.vm.isCardDetails = false
  t.mock.timers.tick(300)
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
})

test('batch reparse preserves loaded pages and updates statuses without reloading the list', async t => {
  const f = await setup(t)
  f.hook.cardList.value = Array.from({ length: 70 }, (_, i) => ({ id: `doc-${i}`, parse_status: 'completed' }))
  await flush()
  const cards = f.hook.cardList.value
  f.vm.selectedIds = new Set(['doc-69'])
  await f.vm.confirmBatchReparse()
  await flush()
  assert.equal(cards[69].parse_status, 'pending')
  t.mock.timers.tick(1500)
  await flush()
  assert.equal(f.vm.pendingReparseAck.has('doc-69'), false)
  assert.equal(f.batchQueryKnowledge.mock.calls[0].arguments[0], 'ids=doc-69')
  assert.equal(f.batchQueryKnowledge.mock.calls[0].arguments[1], 'kb')
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
  assert.equal(f.hook.cardList.value, cards)
  assert.equal(cards.length, 70)
  assert.equal(f.vm.docListLoading, false)
})

test('an older batch acknowledgement timeout does not clear a newer batch', async t => {
  const f = await setup(t)
  f.hook.cardList.value = [
    { id: 'older', parse_status: 'completed' },
    { id: 'newer', parse_status: 'completed' },
  ]
  f.batchQueryKnowledge.mock.mockImplementation(async (query: string) => ({
    success: true,
    data: new URLSearchParams(query).getAll('ids').map(id => ({ id, parse_status: 'completed' })),
  }))
  f.vm.selectedIds = new Set(['older'])
  await f.vm.confirmBatchReparse()
  await flush()
  for (let i = 0; i < 15; i++) {
    t.mock.timers.tick(400)
    await flush()
  }
  f.vm.selectedIds = new Set(['newer'])
  await f.vm.confirmBatchReparse()
  await flush()
  for (let i = 0; i < 15; i++) {
    t.mock.timers.tick(400)
    await flush()
  }
  assert.equal(f.vm.pendingReparseAck.has('older'), false)
  assert.equal(f.vm.pendingReparseAck.has('newer'), true)
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
})

test('batch acknowledgement waits stop once their own IDs are acknowledged', async t => {
  const f = await setup(t)
  f.hook.cardList.value = [
    { id: 'older', parse_status: 'completed' },
    { id: 'newer', parse_status: 'completed' },
  ]
  f.batchQueryKnowledge.mock.mockImplementation(async () => ({
    success: true,
    data: [
      { id: 'older', parse_status: 'processing' },
      { id: 'newer', parse_status: 'completed' },
    ],
  }))
  f.vm.selectedIds = new Set(['older', 'newer'])
  await f.vm.confirmBatchReparse()
  await flush()
  assert.equal(f.vm.pendingReparseAck.has('older'), true)
  assert.equal(f.vm.pendingReparseAck.has('newer'), true)
  t.mock.timers.tick(1500)
  await flush()
  assert.equal(f.vm.pendingReparseAck.has('older'), false)
  assert.equal(f.vm.pendingReparseAck.has('newer'), true)
  assert.equal(f.hook.cardList.value[0].parse_status, 'processing')
  assert.equal(f.hook.cardList.value[1].parse_status, 'pending')
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
})

test('accepts a rebuild completed between polls after the bounded acknowledgement window', async t => {
  const f = await setup(t)
  f.hook.cardList.value = [{ id: 'doc', parse_status: 'completed' }]
  f.batchQueryKnowledge.mock.mockImplementation(async () => ({
    success: true, data: [{ id: 'doc', parse_status: 'completed' }],
  }))
  f.vm.selectedIds = new Set(['doc'])
  await f.vm.confirmBatchReparse()
  await flush()
  for (let i = 0; i < 29; i++) {
    t.mock.timers.tick(400)
    await flush()
  }
  assert.equal(f.hook.cardList.value[0].parse_status, 'pending')
  t.mock.timers.tick(400)
  await flush()
  assert.equal(f.vm.pendingReparseAck.has('doc'), false)
  t.mock.timers.tick(1500)
  await flush()
  assert.equal(f.hook.cardList.value[0].parse_status, 'completed')
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
})

test('a pending rebuild does not reload another folder or KB after navigation or unmount', async t => {
  const f = await setup(t)
  f.hook.cardList.value = [{ id: 'doc', parse_status: 'completed' }]
  f.vm.selectedIds = new Set(['doc'])
  await f.vm.confirmBatchReparse()
  await flush()
  f.vm.selectedFolderPath = '/other-folder'
  await flush()
  f.route.params.kbId = 'other'
  await flush()
  f.hook.getKnowled.mock.resetCalls()
  for (let i = 0; i < 5; i++) {
    t.mock.timers.tick(400)
    await flush()
  }
  f.close()
  for (let i = 0; i < 30; i++) {
    t.mock.timers.tick(400)
    await flush()
  }
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
})


test('loads more documents without a scroll event when the viewport is not filled', async t => {
  const f = await setup(t)
  f.vm.docListLoading = true
  f.vm.knowledgeScroll = { scrollTop: 0, scrollHeight: 1800, clientHeight: 1800 }
  f.hook.cardList.value = Array.from({ length: 35 }, (_, id) => ({ id: String(id), parse_status: 'completed' }))
  f.hook.total.value = 75
  f.hook.getKnowled.mock.mockImplementation(async () => {
    const start = f.hook.cardList.value.length
    f.hook.cardList.value.push(...Array.from({ length: Math.min(35, 75 - start) }, (_, id) => ({
      id: String(start + id), parse_status: 'completed',
    })))
  })
  f.vm.docListLoading = false
  await flush()
  assert.deepEqual(f.hook.getKnowled.mock.calls.map(call => call.arguments[0]?.page), [2, 3])

  f.vm.handleScroll()
  await flush()
  assert.equal(f.hook.getKnowled.mock.callCount(), 2)
})


test('does not loop on an empty page and retries the same page on scroll', async t => {
  const f = await setup(t)
  f.vm.docListLoading = true
  f.vm.knowledgeScroll = { scrollTop: 0, scrollHeight: 1800, clientHeight: 1800 }
  f.hook.total.value = 75
  f.vm.docListLoading = false
  await flush()
  assert.deepEqual(f.hook.getKnowled.mock.calls.map(call => call.arguments[0]?.page), [2])

  f.vm.handleScroll()
  f.vm.handleScroll()
  await flush()
  assert.deepEqual(f.hook.getKnowled.mock.calls.map(call => call.arguments[0]?.page), [2, 2])
})

// --- KB ACL v2 (frontend PR-F2 / design v2 §3.3): member list entry ---------
//
// The detail page renders the standalone "manage members" entry only for a
// members-only KB `admin` who cannot open the KB settings modal; creator /
// tenant admin keep the settings entry, and the tenant-viewer + KB-admin
// combination (review P1-7 ④) must never surface either entry.

const ROLE_LEVELS: Record<string, number> = { viewer: 10, contributor: 20, admin: 30, owner: 40 }

function roleAuth(role: string, userId = 'u-member') {
  return {
    currentTenantRole: role,
    isLiteMode: false,
    user: { id: userId },
    hasRole: (min: string) => (ROLE_LEVELS[role] ?? 0) >= (ROLE_LEVELS[min] ?? 0),
  }
}

function membersKb(overrides: Record<string, unknown> = {}) {
  return {
    id: 'kb',
    type: 'document',
    visibility: 'members',
    my_kb_role: 'admin',
    creator_id: 'u-creator',
    ...overrides,
  }
}

const NO_SHARE_ORG_STORE = () => ({
  sharedKnowledgeBases: [],
  getKBPermission: () => '',
  canManageKB: () => false,
  canEditKB: () => true,
})

test('a members-only KB admin member gets the standalone manage-members entry', async t => {
  const f = await setup(t, undefined, {
    auth: roleAuth('contributor'),
    orgStore: NO_SHARE_ORG_STORE(),
  })
  f.vm.kbInfo = membersKb()
  await flush()
  assert.equal(f.vm.canManageKBMembersHere, true)
  assert.equal(f.vm.canManage, false, 'KB admin members must not open KB settings')
  assert.equal(f.vm.canOpenMemberManage, true)
  assert.equal(f.vm.membersOnlyBadgeVisible, true)
})

test('a tenant viewer holding my_kb_role=admin can manage nothing (P1-7④ regression)', async t => {
  const f = await setup(t, undefined, {
    auth: roleAuth('viewer'),
    orgStore: NO_SHARE_ORG_STORE(),
  })
  f.vm.kbInfo = membersKb()
  await flush()
  assert.equal(f.vm.canManageKBMembersHere, false)
  assert.equal(f.vm.canOpenMemberManage, false)
  assert.equal(f.vm.canManage, false)
})

test('creator keeps the settings entry instead of the standalone member entry', async t => {
  const f = await setup(t, undefined, {
    auth: roleAuth('contributor', 'u-creator'),
    orgStore: NO_SHARE_ORG_STORE(),
  })
  f.vm.kbInfo = membersKb()
  await flush()
  assert.equal(f.vm.canManageKBMembersHere, true)
  assert.equal(f.vm.canManage, true)
  assert.equal(f.vm.canOpenMemberManage, false)
})

test('a tenant admin keeps the settings entry instead of the standalone member entry', async t => {
  const f = await setup(t, undefined, {
    auth: roleAuth('admin'),
    orgStore: { ...NO_SHARE_ORG_STORE(), getKBPermission: () => 'owner' },
  })
  f.vm.kbInfo = membersKb()
  await flush()
  assert.equal(f.vm.canManageKBMembersHere, true)
  assert.equal(f.vm.canManage, true)
  assert.equal(f.vm.canOpenMemberManage, false)
})

test('a tenant KB without a members-only badge renders no member UI', async t => {
  const f = await setup(t, undefined, {
    auth: roleAuth('contributor'),
    orgStore: NO_SHARE_ORG_STORE(),
  })
  f.vm.kbInfo = { id: 'kb', type: 'document', creator_id: 'u-creator' }
  await flush()
  assert.equal(f.vm.canManageKBMembersHere, false)
  assert.equal(f.vm.canOpenMemberManage, false)
  assert.equal(f.vm.membersOnlyBadgeVisible, false)
})

// --- KB ACL v2 (frontend PR-F3 / design v2 §2.11): move-out guard ------------
//
// A members-only KB may only move documents into another members-only KB, and
// only the creator (tenant Contributor+) or a tenant Owner/Admin may move at
// all. Tenant KBs keep the previous behaviour. The 403 fallback maps the
// backend `kb_transfer_visibility_mismatch` into the member-panel copy instead
// of the generic "move failed" toast.

test('a members-only KB hides move-out from an ordinary KB admin member', async t => {
  const f = await setup(t, undefined, {
    auth: roleAuth('contributor'),
    orgStore: NO_SHARE_ORG_STORE(),
  })
  f.vm.kbInfo = membersKb()
  await flush()
  assert.equal(f.vm.canMutateKnowledge, true, 'content writes still allowed')
  assert.equal(f.vm.canMoveDocumentOut, false)
})

test('the creator of a members-only KB keeps the move-out entry', async t => {
  const f = await setup(t, undefined, {
    auth: roleAuth('contributor', 'u-creator'),
    orgStore: NO_SHARE_ORG_STORE(),
  })
  f.vm.kbInfo = membersKb()
  await flush()
  assert.equal(f.vm.canMoveDocumentOut, true)
})

test('a tenant admin keeps the members-only KB move-out entry', async t => {
  const f = await setup(t, undefined, {
    auth: roleAuth('admin'),
    orgStore: NO_SHARE_ORG_STORE(),
  })
  f.vm.kbInfo = membersKb()
  await flush()
  assert.equal(f.vm.canMoveDocumentOut, true)
})

test('a tenant KB keeps the legacy contributor move-out behaviour', async t => {
  const f = await setup(t, undefined, {
    auth: roleAuth('contributor'),
    orgStore: NO_SHARE_ORG_STORE(),
  })
  f.vm.kbInfo = { id: 'kb', type: 'document', creator_id: 'u-creator' }
  await flush()
  assert.equal(f.vm.canMoveDocumentOut, true)
})

test('a tenant viewer cannot move documents out of a tenant KB', async t => {
  const f = await setup(t, undefined, {
    auth: roleAuth('viewer'),
    orgStore: NO_SHARE_ORG_STORE(),
  })
  f.vm.kbInfo = { id: 'kb', type: 'document', creator_id: 'u-creator' }
  await flush()
  assert.equal(f.vm.canMoveDocumentOut, false)
})

test('members-only move targets are filtered to members-only/unknown visibility', async t => {
  const listMoveTargets = t.mock.fn(async () => ({
    data: [
      { id: 't-tenant', name: 'tenant', visibility: 'tenant' },
      { id: 't-members', name: 'members', visibility: 'members' },
      // Field not deployed yet: kept so the backend 403 remains the fallback.
      { id: 't-unknown', name: 'unknown' },
    ],
  }))
  const f = await setup(t, undefined, {
    auth: roleAuth('contributor', 'u-creator'),
    orgStore: NO_SHARE_ORG_STORE(),
    api: { listMoveTargets },
  })
  f.vm.kbInfo = membersKb()
  await flush()

  await f.vm.handleMoveKnowledge({ id: 'doc', parse_status: 'completed' })
  assert.equal(listMoveTargets.mock.callCount(), 1)
  assert.equal(f.vm.moveMenuMode, 'targets')
  assert.deepEqual(
    Array.from(f.vm.moveTargetKbs, (target: any) => target.id),
    ['t-members', 't-unknown'],
  )
})

test('a members-only KB with no legal target does not enter the target step', async t => {
  const listMoveTargets = t.mock.fn(async () => ({
    data: [{ id: 't-tenant', name: 'tenant', visibility: 'tenant' }],
  }))
  const f = await setup(t, undefined, {
    auth: roleAuth('contributor', 'u-creator'),
    orgStore: NO_SHARE_ORG_STORE(),
    api: { listMoveTargets },
  })
  f.vm.kbInfo = membersKb()
  await flush()

  await f.vm.handleMoveKnowledge({ id: 'doc', parse_status: 'completed' })
  assert.equal(f.vm.moveMenuMode, 'normal')
  assert.equal(f.vm.moveTargetKbs.length, 0)
  assert.equal(f.messages.at(-1)?.message, 'knowledgeEditor.members.moveVisibilityMismatch')
})

test('a 403 kb_transfer_visibility_mismatch keeps the move menu open with the member copy', async t => {
  const moveKnowledge = t.mock.fn(async () => {
    throw { status: 403, error: { code: 1002, details: { reason: 'kb_transfer_visibility_mismatch' } } }
  })
  const f = await setup(t, undefined, {
    auth: roleAuth('contributor', 'u-creator'),
    orgStore: NO_SHARE_ORG_STORE(),
    api: { moveKnowledge },
  })
  f.vm.kbInfo = membersKb()
  await flush()
  f.vm.moveSelectedTargetId = 't-tenant'
  f.vm.moveSelectedTargetName = 'tenant'
  f.vm.moveMenuMode = 'confirm'
  f.vm.moveMode = 'reuse_vectors'

  await f.vm.handleMoveConfirm()
  assert.equal(moveKnowledge.mock.callCount(), 1)
  assert.equal(f.vm.moveSubmitting, false)
  assert.equal(f.vm.moveMenuMode, 'confirm', 'menu stays open so the user can pick again')
  assert.equal(f.messages.at(-1)?.message, 'knowledgeEditor.members.moveVisibilityMismatch')
})
