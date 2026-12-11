import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import { fixture, flush } from '../../test-utils/vueFixture.ts'
import * as kbMemberRole from '../../utils/kbMemberRole.ts'
import * as kbPermission from '../../utils/kbPermission.ts'

// The recents/favorites tabs resolve localStorage pin entries against the
// knowledge bases the page can actually see (own + shared) and silently drop
// the ones that are gone — deleted KB, revoked share. The tab counts used to
// be computed from the raw pin entries instead, so after deleting a KB the
// header kept saying 「最近 4」 above a list of 1 (Tencent/WeKnora#5278).
//
// The fixture mounts the real list page with 4 kb pins where only one KB (and
// one shared KB) still resolves, and asserts both counts equal the resolved
// lists. Before the fix kbRecentsCount reported 3 and kbFavoritesCount 2.

function makePins(ids: Array<[string, string]>) {
  return ids.map(([type, id], i) => ({ type, id, ts: 1_700_000_000_000 + i }))
}

const ROLE_LEVELS: Record<string, number> = { viewer: 10, contributor: 20, admin: 30, owner: 40 }

function roleAuth(role: string, userId = 'u-member') {
  return {
    currentTenantRole: role,
    isLiteMode: false,
    effectiveTenantId: 1,
    user: { id: userId },
    hasRole: (min: string) => (ROLE_LEVELS[role] ?? 0) >= (ROLE_LEVELS[min] ?? 0),
  }
}

async function setup(t: TestContext, kbsByCall: any[][], authOverrides: Record<string, unknown> = {}) {
  const f = fixture(t)
  const route = vue.reactive({ params: {}, query: {} })

  const shared = [{
    knowledge_base: { id: 'kb-shared-live', name: '跨空间共享库', updated_at: '2026-11-02T00:00:00Z' },
    permission: 'viewer', shared_at: '2026-11-02T00:00:00Z', share_id: 'share-1',
    organization_id: 'org-1', org_name: '协作空间',
  }]
  let call = 0

  const pins = {
    favorites: vue.ref(makePins([
      ['kb', 'kb-live'],          // resolves
      ['kb', 'kb-deleted'],       // stale: KB was deleted
      ['agent', 'agent-live'],    // different resource type, not counted here
    ])),
    recents: vue.ref(makePins([
      ['kb', 'kb-live'],          // resolves
      ['kb', 'kb-second'],        // resolves until its deletion snapshot
      ['kb', 'kb-deleted-1'],     // stale
      ['kb', 'kb-shared-live'],   // resolves via the shared-KB index
      ['kb', 'kb-revoked'],       // stale: share revoked
    ])),
    touchRecent: t.mock.fn(),
    toggleFavorite: t.mock.fn(),
    isFavorite: () => false,
    refresh: async () => {},
  }

  const creator = vue.ref('all')
  const page = f.component(new URL('./KnowledgeBaseList.vue', import.meta.url), {
    'vue-router': { useRoute: () => route, useRouter: () => ({ replace() {} }) },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: {} },
    '@/utils/assistantDataChange': { useAssistantDataChange() {} },
    '@/components/settings/useConfirmDelete': { useConfirmDelete: () => ({}) },
    '@/api/knowledge-base': {
      deleteKnowledgeBase: async () => ({}),
      duplicateKnowledgeBase: async () => ({}),
      togglePinKnowledgeBase: async () => ({}),
    },
    '@/stores/chatResources': { useChatResourcesStore: () => ({
      // Each refetch returns the next snapshot, so a later test can model a
      // KB deletion through the component's own reload path.
      fetchKnowledgeBasesForList: async () => kbsByCall[Math.min(call++, kbsByCall.length - 1)],
      invalidateKnowledgeBaseDetail() {},
    }) },
    '@/stores/ui': { useUIStore: () => vue.reactive({
      showKBEditorModal: false, kbEditorMode: 'create', currentKBId: '', kbEditorType: 'document',
      closeKBEditor() {}, openKBSettings() {}, openCreateKB() {},
    }) },
    '@/stores/auth': { useAuthStore: () => ({
      hasRole: () => false, isLiteMode: false, effectiveTenantId: 1,
      currentTenantRole: '', user: { id: 'u-member' }, ...authOverrides,
    }) },
    '@/stores/organization': { useOrganizationStore: () => vue.reactive({
      sharedKnowledgeBases: shared, organizations: [],
      fetchSharedKnowledgeBases: async () => {}, fetchOrganizations: async () => {},
      resourceCounts: undefined, getKBPermission: () => 'owner',
    }) },
    '@/api/organization': { listOrganizationSharedKnowledgeBases: async () => ({ success: true, data: [] }) },
    '@/utils/index': { formatStringDate: (d: Date) => d.toISOString().slice(0, 10) },
    '@/utils/resourceListSearch': { matchesResourceQuery: () => true },
    '@/utils/resourceSorting': { sortResourcesWithinGroups: (items: any[]) => items },
    '@/utils/card-list-badge': { shouldShowResourceOriginBadge: () => false },
    '@/utils/kbPermission': { ...kbPermission, permissionCanManageKB: () => true },
    '@/utils/kbMemberRole': kbMemberRole,
    '@/config/contextualGuides': { isContextualGuideDone: () => true, markContextualGuideDone() {} },
    '@/composables/useTenantModelReadiness': { useTenantModelReadiness: () => ({
      loaded: vue.ref(true), isReadyForDocumentKb: vue.computed(() => true),
    }) },
    '@/composables/useListUrlState': { useListUrlState: () => ({
      scope: vue.ref('all'), creator, query: vue.ref(''),
    }) },
    '@/composables/useResourcePins': { useResourcePins: () => pins },
  })
  await flush()
  await flush()
  return { ...f, ...page, pins, creator, shared }
}

test('recent and favorite counts match the resolved lists, not the raw pins', async t => {
  const f = await setup(t, [
    [{ id: 'kb-live', name: '存活知识库', updated_at: '2026-11-01T00:00:00Z' }],
  ])

  // The recents view renders the resolved list: one own KB + one shared KB.
  assert.equal(f.vm.recentsList.length, 2)
  assert.equal(f.vm.kbRecentsCount, 2)
  // The raw pin store still holds 5 kb entries — counting those was the bug.
  assert.equal(f.pins.recents.value.filter((e: any) => e.type === 'kb').length, 5)

  // Favorites resolve to exactly one own KB; the deleted one is dropped.
  assert.equal(f.vm.favoritesList.length, 1)
  assert.equal(f.vm.kbFavoritesCount, 1)
})

test('a later deletion moves the list and the count together', async t => {
  // Second refetch snapshot: one of the two own KBs was deleted meanwhile.
  const f = await setup(t, [
    [{ id: 'kb-live', name: '存活知识库', updated_at: '2026-11-01T00:00:00Z' },
     { id: 'kb-second', name: '稍后删除的库', updated_at: '2026-11-03T00:00:00Z' }],
    [{ id: 'kb-live', name: '存活知识库', updated_at: '2026-11-01T00:00:00Z' }],
  ])
  assert.equal(f.vm.recentsList.length, 3)
  assert.equal(f.vm.kbRecentsCount, 3)

  // The creator-filter watcher refetches through the component's own path.
  f.creator.value = 'mine'
  await flush()
  await flush()

  assert.equal(f.vm.recentsList.length, 2)
  assert.equal(f.vm.kbRecentsCount, 2)
})

// --- KB ACL v2 (frontend PR-F2 / design v2 §3.3): list card entry & badge ----
//
// The card menu renders "Manage members" only for a members-only KB `admin`
// member who cannot open the KB settings; the lock badge is driven by
// `visibility` alone. The tenant-viewer + KB-admin combination (review
// P1-7 ④) must never surface the entry.

const MEMBERS_KB = {
  id: 'kb-members',
  name: '仅成员可见知识库',
  updated_at: '2026-11-01T00:00:00Z',
  visibility: 'members',
  my_kb_role: 'admin',
  creator_id: 'u-creator',
}

function membersCard(f: any) {
  const kb = f.vm.filteredKnowledgeBases.find((item: any) => item.id === MEMBERS_KB.id)
  assert.ok(kb, 'expected the members-only KB in the rendered list')
  return kb
}

test('a members-only KB admin member sees the manage-members menu and the lock badge', async t => {
  const f = await setup(t, [[MEMBERS_KB]], roleAuth('contributor'))
  const kb = membersCard(f)
  assert.equal(f.vm.showMembersOnlyBadge(kb), true)
  assert.equal(f.vm.canOpenMemberManageCard(kb), true)

  f.vm.handleManageMembers(kb)
  await flush()
  assert.equal(f.vm.kbMemberManageVisible, true)
  assert.equal((f.vm.kbMemberManageKb as any)?.id, MEMBERS_KB.id)
})

test('a tenant viewer holding my_kb_role=admin gets no manage-members entry (P1-7④)', async t => {
  const f = await setup(t, [[MEMBERS_KB]], roleAuth('viewer'))
  const kb = membersCard(f)
  assert.equal(f.vm.showMembersOnlyBadge(kb), true, 'badge follows visibility only')
  assert.equal(f.vm.canOpenMemberManageCard(kb), false)
})

test('the creator keeps the settings entry instead of the standalone member entry', async t => {
  const f = await setup(t, [[MEMBERS_KB]], roleAuth('contributor', 'u-creator'))
  assert.equal(f.vm.canOpenMemberManageCard(membersCard(f)), false)
})

test('a tenant admin keeps the settings entry instead of the standalone member entry', async t => {
  const f = await setup(t, [[MEMBERS_KB]], roleAuth('admin'))
  assert.equal(f.vm.canOpenMemberManageCard(membersCard(f)), false)
})

test('a tenant KB card renders no members-only badge or entry', async t => {
  const f = await setup(t, [[{ id: 'kb-tenant', name: '全空间库', updated_at: '2026-11-01T00:00:00Z' }]])
  const kb = f.vm.filteredKnowledgeBases.find((item: any) => item.id === 'kb-tenant')
  assert.ok(kb)
  assert.equal(f.vm.showMembersOnlyBadge(kb), false)
  assert.equal(f.vm.canOpenMemberManageCard(kb), false)
})

// --- KB ACL v2 (frontend PR-F3 / design v2 §2.11): duplicate guard -----------
//
// A members-only KB may only be duplicated by its creator (tenant Contributor+)
// or a tenant Owner/Admin; an ordinary member — including a KB `admin` member —
// must not see the menu item. Tenant KBs keep the legacy contributor + `isMine`
// rule. The tenant-viewer + KB-admin combination is the review P1-7④ regression.

const MEMBERS_ONLY_KB = {
  id: 'kb-members',
  visibility: 'members',
  my_kb_role: 'admin',
  creator_id: 'u-creator',
}

test('a members-only KB hides duplicate from an ordinary member', async t => {
  const f = await setup(t, [[]], roleAuth('contributor'))
  assert.equal(f.vm.canDuplicateKBCard(MEMBERS_ONLY_KB), false)
})

test('a members-only KB creator with contributor keeps duplicate', async t => {
  const f = await setup(t, [[]], roleAuth('contributor', 'u-creator'))
  assert.equal(f.vm.canDuplicateKBCard(MEMBERS_ONLY_KB), true)
})

test('a tenant admin keeps duplicate on a members-only KB', async t => {
  const f = await setup(t, [[]], roleAuth('admin'))
  assert.equal(f.vm.canDuplicateKBCard(MEMBERS_ONLY_KB), true)
})

test('a tenant viewer holding my_kb_role=admin cannot duplicate a members-only KB', async t => {
  const f = await setup(t, [[]], roleAuth('viewer'))
  assert.equal(f.vm.canDuplicateKBCard(MEMBERS_ONLY_KB), false)
})

test('a tenant KB keeps the legacy contributor + isMine duplicate rule', async t => {
  const f = await setup(t, [[]], roleAuth('contributor'))
  assert.equal(f.vm.canDuplicateKBCard({ id: 'kb-tenant' }), true)
  assert.equal(f.vm.canDuplicateKBCard({ id: 'kb-shared', isMine: false }), false)
})

test('a tenant viewer cannot duplicate a tenant KB', async t => {
  const f = await setup(t, [[]], roleAuth('viewer'))
  assert.equal(f.vm.canDuplicateKBCard({ id: 'kb-tenant' }), false)
})
