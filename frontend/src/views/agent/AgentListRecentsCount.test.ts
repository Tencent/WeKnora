import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

// The recents/favorites tabs resolve localStorage pin entries against the
// agents the page can actually see (own + shared) and silently drop the ones
// that are gone — deleted agent, revoked share. The tab counts used to be
// computed from the raw pin entries instead, so a stale pin kept inflating
// the header count above a shorter list — the same bug the knowledge-base
// page had (Tencent/WeKnora#5278).
//
// The fixture mounts the real list page with 5 agent pins where only three
// still resolve (two own agents + one shared agent), and asserts both counts
// equal the resolved lists. Before the fix agentRecentsCount reported 5 and
// agentFavoritesCount 2.

function makePins(ids: Array<[string, string]>) {
  return ids.map(([type, id], i) => ({ type, id, ts: 1_700_000_000_000 + i }))
}

async function setup(t: TestContext, agentsSnapshot: { data: any[]; disabled_own_agent_ids?: string[] }) {
  const f = fixture(t)
  const route = vue.reactive({ params: {}, query: {} })

  const shared = [{
    agent: { id: 'agent-shared-live', name: '跨空间共享智能体', updated_at: '2026-11-02T00:00:00Z' },
    permission: 'viewer', shared_at: '2026-11-02T00:00:00Z', share_id: 'share-1',
    organization_id: 'org-1', org_name: '协作空间',
  }]

  const pins = {
    favorites: vue.ref(makePins([
      ['agent', 'agent-live'],      // resolves
      ['agent', 'agent-deleted'],   // stale: agent was deleted
      ['kb', 'kb-live'],            // different resource type, not counted here
    ])),
    recents: vue.ref(makePins([
      ['agent', 'agent-live'],         // resolves
      ['agent', 'agent-second'],       // resolves
      ['agent', 'agent-deleted-1'],    // stale
      ['agent', 'agent-shared-live'],  // resolves via the shared-agent index
      ['agent', 'agent-revoked'],      // stale: share revoked
    ])),
    touchRecent: t.mock.fn(),
    toggleFavorite: t.mock.fn(),
    isFavorite: () => false,
    refresh: async () => {},
  }

  const creator = vue.ref('all')
  const page = f.component(new URL('./AgentList.vue', import.meta.url), {
    'vue-router': { useRoute: () => route, useRouter: () => ({ replace() {}, push() {} }) },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: {}, Icon: {} },
    '../../utils/agentMcp': { agentUsesMcp: () => false },
    '@/utils/assistantDataChange': { useAssistantDataChange() {} },
    '@/components/settings/useConfirmDelete': { useConfirmDelete: () => ({}) },
    '@/api/agent': {
      deleteAgent: async () => ({}),
      copyAgent: async () => ({}),
    },
    '@/api/chat/index': { createSessions: async () => ({}) },
    '@/api/organization': {
      setSharedAgentDisabledByMe: async () => ({}),
      listOrganizationSharedAgents: async () => ({ success: true, data: [] }),
    },
    '@/stores/chatResources': { useChatResourcesStore: () => ({
      fetchAgentsForList: async () => agentsSnapshot,
    }) },
    '@/stores/auth': { useAuthStore: () => ({
      hasRole: () => false, isLiteMode: false, effectiveTenantId: 1,
    }) },
    '@/stores/organization': { useOrganizationStore: () => vue.reactive({
      sharedAgents: shared, organizations: [],
      fetchOrganizations: async () => {}, fetchSharedAgents: async () => {},
      resourceCounts: undefined,
    }) },
    '@/stores/settings': { useSettingsStore: () => ({ selectAgent() {} }) },
    '@/stores/menu': { useMenuStore: () => ({
      changeIsFirstSession() {}, updataMenuChildren() {},
    }) },
    '@/stores/assistant': { useAssistantStore: () => ({}) },
    '@/stores/ui': { useUIStore: () => vue.reactive({ openSettings() {} }) },
    '@/composables/useAssistantPageContext': { useAssistantPageContext: () => ({}) },
    '@/composables/useTenantModelReadiness': { useTenantModelReadiness: () => ({
      loaded: vue.ref(true), isReadyForAgent: vue.computed(() => true),
    }) },
    '@/composables/useListUrlState': { useListUrlState: () => ({
      scope: vue.ref('all'), creator, query: vue.ref(''),
    }) },
    '@/composables/useResourcePins': { useResourcePins: () => pins },
    '@/config/contextualGuides': { focusAgentEditorSection() {}, markContextualGuideDone() {} },
    '@/config/settingsRoute': { integrationSectionKey: 'integration' },
    '@/utils/resourceListSearch': { matchesResourceQuery: () => true },
    '@/utils/resourceSorting': {
      DEFAULT_RESOURCE_SORT: 'updated_desc',
      sortResourcesWithinGroups: (items: any[]) => items,
    },
    '@/utils/card-list-badge': { shouldShowResourceOriginBadge: () => false },
    '@/components/EmptyState.vue': {},
    '@/components/icons/ResourceIcon.vue': {},
    '@/components/ContextualGuide.vue': {},
    '@/components/TenantModelsGuide.vue': {},
    '@/components/ResourceCardAvatar.vue': {},
    '@/components/ResourceListToolbar.vue': {},
    '@/components/ResourceSortControl.vue': {},
    '@/components/ResourceOriginBadge.vue': {},
    './AgentEditorModal.vue': {},
    '@/components/assistant/AssistantCreateDialog.vue': {},
  })
  await flush()
  await flush()
  return { ...f, ...page, pins, creator, shared }
}

test('recent and favorite counts match the resolved lists, not the raw pins', async t => {
  const f = await setup(t, {
    data: [
      { id: 'agent-live', name: '存活智能体', updated_at: '2026-11-01T00:00:00Z' },
      { id: 'agent-second', name: '另一个存活智能体', updated_at: '2026-11-03T00:00:00Z' },
    ],
    disabled_own_agent_ids: [],
  })

  // The recents view renders the resolved list: two own agents + one shared.
  assert.equal(f.vm.recentsAgentList.length, 3)
  assert.equal(f.vm.agentRecentsCount, 3)
  // The raw pin store still holds 5 agent entries — counting those was the bug.
  assert.equal(f.pins.recents.value.filter((e: any) => e.type === 'agent').length, 5)

  // Favorites resolve to exactly one own agent; the deleted one is dropped.
  assert.equal(f.vm.favoritesAgentList.length, 1)
  assert.equal(f.vm.agentFavoritesCount, 1)
})
