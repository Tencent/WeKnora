import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { readFileSync } from 'node:fs'
import * as vue from 'vue'
import * as pinia from 'pinia'
import * as resourceCache from '../../stores/resourceCache'
import * as localizedCache from '../../stores/localizedResourceCache'
import * as organizationState from '../../stores/organizationState'
import * as versionedRequest from '../../stores/versionedRequest'
import type { ListCreatorFilter } from '../../stores/chatResources'
import { agentChatKey } from '../../utils/agentQuickUse'
import { useResourceChatLaunch } from '../../composables/useResourceChatLaunch'
import * as sorting from '../../utils/resourceSorting.ts'
import { change, fixture, flush } from '../../test-utils/vueFixture.ts'

function setup(
  t: TestContext, initialScope = 'all', storedRecents: object[] = [],
  initialCreator: ListCreatorFilter = 'all',
  options: {
    beforeAllAgents?: (locale: string) => Promise<void> | undefined
    beforeFilteredAgents?: (locale: string) => Promise<void> | undefined
    beforeSharedAgents?: (locale: string) => Promise<void> | undefined
    includeLocalInFilteredList?: boolean
  } = {},
) {
  const f = fixture(t)
  const auth = { hasRole: () => true, effectiveTenantId: 7, user: { id: 'user' } }
  const storage = new Map([['WeKnora_user_t7_resource_recents', JSON.stringify(storedRecents)]])
  const pinModule = f.evaluate(readFileSync(new URL('../../composables/useResourcePins.ts', import.meta.url), 'utf8'), {
    vue,
    '@/stores/auth': { useAuthStore: () => auth },
    '@/api/user-favorites': { listFavorites: async () => ({ data: [] }) },
    './preferenceStorage': { readUserId: () => auth.user.id, safeGetItem: storage.get.bind(storage), safeSetItem: storage.set.bind(storage) },
  })
  const create = t.mock.fn(async (_body: unknown) => 'new-session')
  const open = t.mock.fn(async (_id: string, _context: string, _query: unknown) => true)
  const creator = vue.ref(initialCreator)
  const locale = vue.ref('en-US')
  const root = pinia.createPinia()
  t.after(() => pinia.disposePinia(root))
  const sharedRequestLocales: string[] = []
  const orgApi = f.evaluate(readFileSync(new URL('../../api/organization/index.ts', import.meta.url), 'utf8'), {
    '@/utils/request': {
      async get(path: string) {
        if (path === '/api/v1/organizations') return { success: true, data: { organizations: [] } }
        assert.equal(path, '/api/v1/shared-agents')
        const language = locale.value
        sharedRequestLocales.push(language)
        await options.beforeSharedAgents?.(language)
        const external = { id: 'external', name: language === 'en-US' ? 'Original' : '共享智能体' }
        return {
          success: true,
          data: [
            { agent: { id: 'agent', name: 'Shared agent' }, source_tenant_id: 42, share_id: 's42' },
            { agent: { id: 'agent', name: 'Other share' }, source_tenant_id: 43, share_id: 's43' },
            { agent: external, source_tenant_id: 42, share_id: 'external42' },
          ],
        }
      },
    },
  })
  const { useOrganizationStore } = f.evaluate(readFileSync(new URL('../../stores/organization.ts', import.meta.url), 'utf8'), {
    vue, pinia, '@/api/organization': orgApi, '@/utils/request': { getCurrentLanguage: () => locale.value },
    './versionedRequest': versionedRequest, './localizedResourceCache': localizedCache, './organizationState': organizationState,
  })
  const orgStore = useOrganizationStore(root)
  const fullRequestLocales: string[] = []
  const listAgents = t.mock.fn(async (params?: { creator?: ListCreatorFilter }) => {
    const language = locale.value
    const local = { id: 'agent', name: language === 'en-US' ? 'Updated agent' : '本地智能体' }
    if (params?.creator === 'mine') {
      await options.beforeFilteredAgents?.(language)
      return { data: options.includeLocalInFilteredList ? [local] : [] }
    }
    fullRequestLocales.push(language)
    await options.beforeAllAgents?.(language)
    return { data: [local, { id: 'colleague-agent', name: 'Colleague agent' }] }
  })
  const { useChatResourcesStore } = f.evaluate(readFileSync(new URL('../../stores/chatResources.ts', import.meta.url), 'utf8'), {
    vue, pinia, '@/utils/assistantDataChange': f.dataChange,
    '@/api/knowledge-base': {}, '@/api/agent': { listAgents },
    '@/api/model': {}, '@/api/web-search-provider': {}, '@/api/system': {},
    '@/utils/request': { getCurrentLanguage: () => locale.value },
    '@/stores/organization': { useOrganizationStore: () => orgStore },
    './resourceCache': resourceCache, './localizedResourceCache': localizedCache,
  })
  const chatResources = useChatResourcesStore(root)
  const fetchAgentsForList = t.mock.method(chatResources, 'fetchAgentsForList')
  const listOrganizationSharedAgents = t.mock.fn(async (_orgId: string) => ({
    success: true, data: [{ agent: { id: 'shared-agent' } }],
  }))
  const mount = () => f.component(new URL('./AgentList.vue', import.meta.url), {
    'vue-router': { useRoute: () => ({ query: {} }), useRouter: () => ({}) },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, locale }) },
    'tdesign-vue-next': { MessagePlugin: {} },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/stores/ui': { useUIStore: () => ({}) },
    '@/stores/organization': { useOrganizationStore: () => orgStore },
    '@/stores/chatResources': { useChatResourcesStore: () => chatResources },
    '@/stores/settings': { useSettingsStore: () => ({}) },
    '@/stores/menu': { useMenuStore: () => ({}) },
    '@/components/settings/useConfirmDelete': { useConfirmDelete: () => ({}) },
    '@/composables/useTenantModelReadiness': { useTenantModelReadiness: () => ({ loaded: vue.ref(true), isReadyForAgent: vue.ref(true) }) },
    '@/composables/useListUrlState': { useListUrlState: () => ({ scope: vue.ref(initialScope), creator, query: vue.ref('') }) },
    '@/composables/useResourcePins': pinModule,
    '@/composables/useAgentQuickUse': { useAgentQuickUse: () => async () => ({}) },
    '@/composables/useResourceChatLaunch': { useResourceChatLaunch },
    '@/composables/useResourceChatNavigation': { useResourceChatNavigation: () => ({ create, open }) },
    '@/composables/useKnowledgeBaseQuickChat': { knowledgeBaseQuickChatContext: () => 'workspace' },
    '@/utils/agentQuickUse': { agentChatKey },
    '@/composables/useAssistantPageContext': { useAssistantPageContext() {} },
    '@/stores/assistant': { useAssistantStore: () => ({ pageAccess: true }) },
    '@/api/agent': {}, '@/api/chat/index': {}, '@/api/organization': { listOrganizationSharedAgents },
    '@/config/contextualGuides': { markContextualGuideDone() {} }, '@/config/settingsRoute': {},
    '@/utils/resourceListSearch': {}, '@/utils/card-list-badge': {}, '@/utils/resourceSorting': sorting,
  })
  return {
    ...f, ...mount(), mount, fetchAgentsForList, listOrganizationSharedAgents, create, open,
    orgStore, storage, creator, locale, listAgents, chatResources, fullRequestLocales, sharedRequestLocales,
  }
}

test('reserved scopes do not request organization agents on mount or selection changes', async t => {
  for (const scope of ['all', 'mine', 'shared', 'favorites', 'recents', '']) {
    await t.test(scope || 'empty', async t => {
      const f = setup(t, scope)
      await flush()
      assert.equal(f.listOrganizationSharedAgents.mock.callCount(), 0)
      for (const selection of ['all', 'favorites', 'recents', 'shared', 'mine', '']) {
        f.vm.spaceSelection = selection
        await flush()
        assert.equal(f.listOrganizationSharedAgents.mock.callCount(), 0)
      }
    })
  }
})

test('organization scopes still load agents and clear them when switching to recents', async t => {
  const f = setup(t, 'organization-one')
  await flush()
  assert.equal(f.listOrganizationSharedAgents.mock.callCount(), 1)
  assert.equal(f.listOrganizationSharedAgents.mock.calls[0].arguments[0], 'organization-one')
  assert.equal(f.vm.spaceAgentsList.length, 1)

  f.vm.spaceSelection = 'recents'
  await flush()
  assert.equal(f.listOrganizationSharedAgents.mock.callCount(), 1)
  assert.equal(f.vm.spaceAgentsList.length, 0)

  f.vm.spaceSelection = 'organization-two'
  await flush()
  assert.equal(f.listOrganizationSharedAgents.mock.callCount(), 2)
  assert.equal(f.listOrganizationSharedAgents.mock.calls[1].arguments[0], 'organization-two')
  assert.equal(f.vm.spaceAgentsList.length, 1)
})

test('refreshes the mounted agent list once per burst, ignoring other areas and unmounted pages', async t => {
  const f = setup(t)
  await flush()
  assert.equal(f.fetchAgentsForList.mock.callCount(), 1)
  f.fetchAgentsForList.mock.resetCalls()
  f.emit(change('knowledge.update'))
  t.mock.timers.tick(300)
  assert.equal(f.fetchAgentsForList.mock.callCount(), 0)
  f.emit(change('agent.create'))
  f.emit(change('agent.delete'))
  t.mock.timers.tick(300)
  await flush()
  assert.equal(f.fetchAgentsForList.mock.callCount(), 1)
  assert.equal(f.fetchAgentsForList.mock.calls[0].arguments[1], true)
  assert.equal(f.vm.agents[0].name, 'Updated agent')
  f.close()
  f.emit(change('agent.update'))
  t.mock.timers.tick(300)
  assert.equal(f.fetchAgentsForList.mock.callCount(), 1)
})

test('the assistant create entry opens its own dialog instead of the editor', async t => {
  const f = setup(t)
  await flush()
  assert.equal(f.vm.assistantCreateVisible, false)
  f.vm.assistantCreateVisible = true
  assert.equal(f.vm.assistantCreateVisible, true)
  assert.equal(f.vm.editorVisible, false)
})

test('the original create entry opens the configuration form directly', async t => {
  const f = setup(t)
  await flush()
  f.vm.editingAgent = { id: 'previous-agent' }
  f.vm.editorMode = 'edit'
  f.vm.editorInitialSection = 'knowledge'
  f.vm.handleCreateAgent()
  assert.equal(f.vm.editorVisible, true)
  assert.equal(f.vm.editorMode, 'create')
  assert.equal(f.vm.editorInitialSection, 'basic')
  assert.equal(f.vm.editingAgent, null)
})

test('recent cards reopen the exact Agent even when local and shared IDs collide', async t => {
  const { vm, create, open, orgStore } = setup(t, 'recents', [{ type: 'agent', id: 'agent', ts: 1 }])
  await flush()
  const sources = () => Array.from(vm.recentsAgentList, (card: any) => vm.cardAgentIdentity(card).sourceTenantId)
  assert.deepEqual(sources(), [null]) // Old ID-only entries retain local-first lookup.
  for (const sourceTenantId of ['43', '42', '43']) {
    await vm.quickUse.start({ id: 'agent', sourceTenantId })
  }
  assert.deepEqual(sources(), ['43', '42', null])
  for (const source of ['42', null, '43']) {
    const card = vm.recentsAgentList.find((item: any) => vm.cardAgentIdentity(item).sourceTenantId === source)
    await vm.quickUse.start(vm.cardAgentIdentity(card))
    const body = create.mock.calls.at(-1)!.arguments[0]
    const query = open.mock.calls.at(-1)!.arguments[2]
    assert.deepEqual(JSON.parse(JSON.stringify(body)), {
      initial_agent: { agent_id: 'agent', ...(source && { agent_source_tenant_id: Number(source) }) },
    })
    assert.deepEqual(JSON.parse(JSON.stringify(query)), { agent_id: 'agent', ...(source && { source_tenant_id: source }) })
  }
  orgStore.sharedAgents.splice(1, 1)
  assert.deepEqual(sources(), [null, '42'])
  assert.equal(vm.agentRecentsCount, 2)
})

test('a legacy shared-only recent keeps its source when another Agent with that ID is visited', async t => {
  const { vm, orgStore } = setup(t, 'recents', [{ type: 'agent', id: 'external', ts: 1 }])
  await flush()
  assert.equal(vm.cardAgentIdentity(vm.recentsAgentList[0]).sourceTenantId, '42')
  const other = { agent: { id: 'external', name: 'Second' }, source_tenant_id: 43, share_id: 'other' }
  orgStore.sharedAgents.push(other)
  vm.handleSpaceAgentCardClick(other)
  assert.deepEqual(Array.from(vm.recentsAgentList, (card: any) => vm.cardAgentIdentity(card).sourceTenantId), ['43', '42'])
})

test('a creator-filtered cold start resolves legacy recents after the full Agent request completes', async t => {
  const legacy = { type: 'agent', id: 'agent', ts: 1 }
  let releaseAllAgents!: () => void
  const fullRequest = new Promise<void>(resolve => { releaseAllAgents = resolve })
  const { vm, storage, creator, listAgents, chatResources } = setup(t, 'recents', [legacy], 'mine', { beforeAllAgents: () => fullRequest })
  const records = () => JSON.parse(storage.get('WeKnora_user_t7_resource_recents')!)
  const sources = () => Array.from(vm.recentsAgentList, (card: any) => vm.cardAgentIdentity(card).sourceTenantId)

  await flush()
  assert.equal(listAgents.mock.callCount(), 2)
  assert.equal(listAgents.mock.calls.some(call => call.arguments[0]?.creator === 'mine'), true)
  assert.equal(listAgents.mock.calls.some(call => call.arguments[0] === undefined), true)
  assert.equal(chatResources.isLoaded('agents'), false)
  assert.deepEqual(sources(), [])

  await vm.quickUse.start({ id: 'agent', sourceTenantId: '43' })
  assert.deepEqual(sources(), ['43'])
  assert.deepEqual(records()[1], legacy)

  releaseAllAgents()
  await flush()
  assert.equal(chatResources.isLoaded('agents'), true)
  assert.equal(creator.value, 'mine')
  assert.deepEqual(sources(), ['43'])
  await vm.quickUse.start({ id: 'agent', sourceTenantId: '43' })
  assert.deepEqual(records().map((entry: any) => entry.sourceTenantId), ['43', null])

  creator.value = 'all'
  await flush()
  assert.deepEqual(sources(), ['43', null])
})

test('returning to filtered recents after a language change loads the current full index', async t => {
  let releaseFullRequest!: () => void
  const fullRequest = new Promise<void>(resolve => { releaseFullRequest = resolve })
  const f = setup(t, 'recents', [
    { type: 'agent', id: 'agent', ts: 1 },
    { type: 'agent', id: 'agent', sourceTenantId: '43', ts: 2 },
  ], 'all', {
    beforeAllAgents: language => language === 'zh-CN' ? fullRequest : undefined,
    includeLocalInFilteredList: true,
  })
  const sources = (vm: typeof f.vm) => Array.from(vm.recentsAgentList, (card: any) => vm.cardAgentIdentity(card).sourceTenantId)
  await flush()
  assert.deepEqual(sources(f.vm), ['43', null])
  f.close()

  f.locale.value = 'zh-CN'
  f.creator.value = 'mine'
  await flush()
  assert.equal(f.chatResources.isLoaded('agents'), false)

  const { vm } = f.mount()
  await flush()
  assert.equal(f.creator.value, 'mine')
  assert.equal(f.listAgents.mock.calls.some(call => call.arguments[0]?.creator === 'mine'), true)
  assert.equal(vm.agents[0].name, '本地智能体')
  assert.deepEqual(sources(vm), ['43'])
  assert.deepEqual(f.fullRequestLocales, ['en-US', 'zh-CN'])

  releaseFullRequest()
  await flush()
  assert.equal(f.chatResources.isLoaded('agents'), true)
  assert.equal(f.chatResources.agents.length, 2)
  assert.equal(vm.agents.length, 1)
  assert.equal(f.creator.value, 'mine')
  assert.deepEqual(sources(vm), ['43', null])
})

for (const remount of ['before', 'after'] as const) {
  test(`filtered recents remounted ${remount} the old shared refresh settles use the new language`, async t => {
    let releaseEnglish!: () => void
    let releaseChinese!: () => void
    const englishRefresh = new Promise<void>(resolve => { releaseEnglish = resolve })
    const chineseRefresh = new Promise<void>(resolve => { releaseChinese = resolve })
    let holdRefresh = false
    const f = setup(t, 'recents', [
      { type: 'agent', id: 'agent', ts: 1 },
      { type: 'agent', id: 'external', ts: 2 },
    ], 'mine', {
      includeLocalInFilteredList: true,
      beforeSharedAgents(language) {
        if (language === 'zh-CN') return chineseRefresh
        if (holdRefresh) return englishRefresh
      },
    })
    await flush()
    assert.equal(f.orgStore.sharedAgentsLoaded, true)
    assert.equal(f.vm.recentsAgentList.length, 2)
    const englishSnapshot = f.orgStore.sharedAgents
    f.close()
    holdRefresh = true
    const oldRefresh = f.orgStore.fetchSharedAgents({ force: true })
    f.locale.value = 'zh-CN'
    await flush()
    assert.equal(f.orgStore.sharedAgentsLoaded, false)
    let page = remount === 'before' ? f.mount() : undefined
    await flush()
    assert.deepEqual(f.sharedRequestLocales, ['en-US', 'en-US'])

    releaseEnglish()
    await oldRefresh
    await flush()
    assert.deepEqual(f.sharedRequestLocales, ['en-US', 'en-US', 'zh-CN'])
    assert.equal(f.orgStore.sharedAgentsLoaded, false)
    assert.equal(f.orgStore.sharedAgents, englishSnapshot)
    page ??= f.mount()
    await flush()
    assert.equal(page.vm.recentsAgentList.some((card: any) => card.id === 'external'), false)

    releaseChinese()
    await flush()
    const { vm } = page
    assert.deepEqual(f.sharedRequestLocales, ['en-US', 'en-US', 'zh-CN'])
    assert.deepEqual(f.fullRequestLocales, ['en-US', 'zh-CN'])
    assert.equal(f.orgStore.sharedAgentsLoaded, true)
    assert.equal(f.creator.value, 'mine')
    assert.deepEqual(Array.from(vm.agents, (card: any) => card.name), ['本地智能体'])
    assert.deepEqual(Array.from(vm.recentsAgentList, (card: any) => [card.name, vm.cardAgentIdentity(card).sourceTenantId]), [
      ['共享智能体', '42'], ['本地智能体', null],
    ])
    await vm.quickUse.start(vm.cardAgentIdentity(vm.recentsAgentList[0]))
    assert.equal((f.create.mock.calls[0].arguments[0] as any).initial_agent.agent_source_tenant_id, 42)
  })
}

test('an unavailable shared index still allows local-first recovery from the full local index', async t => {
  const f = setup(t, 'recents', [
    { type: 'agent', id: 'agent', ts: 1 },
    { type: 'agent', id: 'external', ts: 2 },
  ], 'mine', {
    includeLocalInFilteredList: true,
    beforeSharedAgents: language => language === 'zh-CN' ? Promise.reject(new Error('Unavailable')) : undefined,
  })
  await flush()
  f.close()
  f.locale.value = 'zh-CN'
  await flush()
  const { vm } = f.mount()
  await flush()
  assert.equal(f.chatResources.isLoaded('agents'), true)
  assert.equal(f.orgStore.sharedAgentsLoaded, false)
  assert.equal(f.creator.value, 'mine')
  assert.deepEqual(Array.from(vm.recentsAgentList, (card: any) => [card.id, vm.cardAgentIdentity(card).sourceTenantId]), [
    ['agent', null],
  ])
  await vm.quickUse.start(vm.cardAgentIdentity(vm.recentsAgentList[0]))
  const records = JSON.parse(f.storage.get('WeKnora_user_t7_resource_recents')!)
  assert.deepEqual(records.find((entry: any) => entry.ts === 1), { type: 'agent', id: 'agent', ts: 1 })
})

for (const creator of ['mine', 'all'] as const) {
  test(`mounted ${creator} recents refresh their cards and preserve sources when the language changes`, async t => {
    let releaseShared!: () => void
    let releaseFiltered!: () => void
    const oldShared = new Promise<void>(resolve => { releaseShared = resolve })
    const oldFiltered = new Promise<void>(resolve => { releaseFiltered = resolve })
    let refreshingEnglish = false
    const f = setup(t, 'recents', [
      { type: 'agent', id: 'agent', ts: 1 }, { type: 'agent', id: 'external', ts: 2 },
    ], creator, {
      includeLocalInFilteredList: true,
      beforeSharedAgents: language => refreshingEnglish && language === 'en-US' ? oldShared : undefined,
      beforeFilteredAgents: language => refreshingEnglish && language === 'en-US' ? oldFiltered : undefined,
    })
    await flush()
    assert.equal(f.vm.agentRecentsCount, 2)
    refreshingEnglish = true
    const refresh = f.vm.fetchList()
    f.locale.value = 'zh-CN'
    await flush()
    releaseShared()
    await flush()
    const cards = () => Array.from(f.vm.recentsAgentList, (card: any) => [card.name, f.vm.cardAgentIdentity(card).sourceTenantId])
    const expected = [['共享智能体', '42'], ['本地智能体', null]]
    assert.deepEqual(cards(), expected)
    releaseFiltered()
    await refresh
    assert.deepEqual(cards(), expected)
    assert.equal(f.creator.value, creator)
    assert.equal(f.vm.agents.length, creator === 'all' ? 2 : 1)
    assert.equal(f.sharedRequestLocales.filter(language => language === 'zh-CN').length, 1)
  })
}
