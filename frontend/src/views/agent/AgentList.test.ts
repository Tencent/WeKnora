import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import * as sorting from '../../utils/resourceSorting.ts'
import { change, fixture, flush } from '../../test-utils/vueFixture.ts'

function setup(t: TestContext, initialScope = 'all', options: {
  isReadyForAgent?: boolean
  getAgentById?: (id: string) => Promise<unknown>
  getPromptTemplates?: () => Promise<unknown>
  loadAgentResources?: () => Promise<unknown>
  fetchAgentsForList?: (params: unknown, force: boolean) => Promise<any>
} = {}) {
  const f = fixture(t)
  const auth = vue.reactive({
    effectiveTenantId: 1,
    user: { id: 'user-1' },
    hasRole: () => true,
  })
  const fetchAgentsForList = t.mock.fn(options.fetchAgentsForList ?? (async (_params: unknown, _force: boolean) => ({
    data: [{ id: 'agent', name: 'Updated agent' }], disabled_own_agent_ids: [],
  })))
  const listOrganizationSharedAgents = t.mock.fn(async (_orgId: string) => ({
    success: true, data: [{ agent: { id: 'shared-agent' } }],
  }))
  const openSettings = t.mock.fn()
  const messageWarning = t.mock.fn()
  const messageError = t.mock.fn()
  const messageSuccess = t.mock.fn()
  const getAgentById = t.mock.fn(options.getAgentById ?? (async () => ({ data: null })))
  const getPromptTemplates = t.mock.fn(options.getPromptTemplates ?? (async () => ({
    data: { system_prompt: [], agent_system_prompt: [], context_template: [], rewrite: [], fallback: [] },
  })))
  const loadAgentResources = t.mock.fn(options.loadAgentResources ?? (async () => ({
    models: [], knowledgeBases: [],
  })))
  const page = f.component(new URL('./AgentList.vue', import.meta.url), {
    'vue-router': { useRoute: () => ({ query: {} }), useRouter: () => ({}) },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: { warning: messageWarning, error: messageError, success: messageSuccess } },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/stores/ui': { useUIStore: () => ({ openSettings }) },
    '@/stores/organization': { useOrganizationStore: () => ({
      sharedAgents: [], async fetchOrganizations() {}, async fetchSharedAgents() {},
    }) },
    '@/stores/chatResources': { useChatResourcesStore: () => ({ fetchAgentsForList }) },
    '@/stores/settings': { useSettingsStore: () => ({}) },
    '@/stores/menu': { useMenuStore: () => ({}) },
    '@/components/settings/useConfirmDelete': { useConfirmDelete: () => ({}) },
    '@/composables/useTenantModelReadiness': {
      useTenantModelReadiness: () => ({
        loaded: vue.ref(true),
        isReadyForAgent: vue.ref(options.isReadyForAgent ?? true),
      }),
    },
    '@/composables/useListUrlState': { useListUrlState: () => ({ scope: vue.ref(initialScope), creator: vue.ref('all'), query: vue.ref('') }) },
    '@/composables/useResourcePins': { useResourcePins: () => ({ favorites: vue.ref([]), recents: vue.ref([]) }) },
    '@/composables/useAssistantPageContext': { useAssistantPageContext() {} },
    '@/stores/assistant': { useAssistantStore: () => ({ pageAccess: true }) },
    '@/api/agent': { getAgentById }, '@/api/chat/index': {}, '@/api/organization': { listOrganizationSharedAgents },
    '@/api/system': { getPromptTemplates },
    '@/utils/agentPromptTemplates': {
      hydrateAgentPromptRefs(config: any, templates: any) {
        const list = config.agent_mode === 'smart-reasoning' ? templates.agent_system_prompt : templates.system_prompt
        return {
          ...config,
          system_prompt: config.system_prompt || list.find((item: any) => item.id === config.system_prompt_id)?.content || '',
        }
      },
    },
    './agentPortabilityResources': { loadAgentResources },
    '@/config/contextualGuides': { markContextualGuideDone() {} }, '@/config/settingsRoute': {},
    '@/utils/resourceListSearch': {}, '@/utils/card-list-badge': {}, '@/utils/resourceSorting': sorting,
  })
  return {
    ...f, ...page, auth, fetchAgentsForList, listOrganizationSharedAgents,
    openSettings, messageWarning, messageError, messageSuccess,
    getAgentById, getPromptTemplates, loadAgentResources,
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

test('import entry guides users to model settings when unready and opens dialog when ready', async t => {
  await t.test('unready workspace opens model settings', async st => {
    const unready = setup(st, 'all', { isReadyForAgent: false })
    await flush()
    unready.vm.handleOpenImport()
    assert.equal(unready.vm.importVisible, false)
    assert.equal(unready.messageWarning.mock.callCount(), 1)
    assert.equal(unready.openSettings.mock.calls[0].arguments[0], 'models')
  })

  await t.test('ready workspace opens import dialog', async st => {
    const ready = setup(st, 'all', { isReadyForAgent: true })
    await flush()
    ready.vm.handleOpenImport()
    assert.equal(ready.vm.importVisible, true)
  })
})

test('handleExport hydrates prompt refs, downloads Unicode filename, surfaces errors, and aborts on tenant switch', async t => {
  await t.test('hydrates system_prompt_id and downloads JSON with sanitized Unicode filename', async st => {
    let createdBlob: Blob | null = null
    const revoked: string[] = []
    const origCreate = URL.createObjectURL
    const origRevoke = URL.revokeObjectURL
    st.after(() => {
      URL.createObjectURL = origCreate
      URL.revokeObjectURL = origRevoke
    })
    URL.createObjectURL = (blob: Blob) => { createdBlob = blob; return 'blob:export-1' }
    URL.revokeObjectURL = (url: string) => { revoked.push(url) }

    const f = setup(st, 'all', {
      getAgentById: async () => ({
        data: {
          id: 'agent-1',
          name: '运维知识库助手',
          avatar: '📘',
          is_builtin: false,
          created_by: 'user-1',
          config: {
            agent_mode: 'smart-reasoning',
            system_prompt_id: 'ops_template',
            memory_enabled: false,
            model_id: 'm1',
            kb_selection_mode: 'selected',
            knowledge_bases: ['kb-shared'],
          },
        },
      }),
      getPromptTemplates: async () => ({
        data: {
          system_prompt: [],
          agent_system_prompt: [{ id: 'ops_template', content: 'Hydrated system prompt' }],
          context_template: [],
          rewrite: [],
          fallback: [],
        },
      }),
      loadAgentResources: async () => ({
        models: [{ id: 'm1', name: 'Chat', kind: 'KnowledgeQA' }],
        knowledgeBases: [{ id: 'kb-shared', name: 'Shared Wiki', kind: 'wiki', label: 'Shared Wiki (Ops)' }],
      }),
    })
    let clicked = false
    let removed = false
    const link: Record<string, any> = {
      href: '',
      download: '',
      click() { clicked = true },
      remove() { removed = true },
    }
    f.document.createElement = () => link
    f.document.body = { append() {} }
    await flush()

    await f.vm.handleExport({ id: 'agent-1', is_builtin: false, created_by: 'user-1' })
    assert.equal(f.messageError.mock.callCount(), 0)
    assert.equal(clicked, true)
    assert.equal(removed, true)
    assert.equal(link.download, 'weknora-agent-运维知识库助手.json')
    assert.ok(createdBlob)
    const exported = JSON.parse(await (createdBlob as Blob).text())
    assert.equal(exported.avatar, '📘')
    assert.equal(exported.config.system_prompt, 'Hydrated system prompt')
    assert.equal(exported.config.memory_enabled, false)
    assert.deepEqual(exported.knowledgeBases, [{ name: 'Shared Wiki', kind: 'wiki' }])

    st.mock.timers.tick(1000)
    assert.deepEqual(revoked, ['blob:export-1'])
  })

  await t.test('fails cleanly when a referenced prompt template cannot be resolved', async st => {
    const missingTemplate = setup(st, 'all', {
      getAgentById: async () => ({
        data: {
          id: 'agent-2', name: 'Broken Template', is_builtin: false, created_by: 'user-1',
          config: { agent_mode: 'smart-reasoning', system_prompt_id: 'missing_id' },
        },
      }),
    })
    await flush()
    await missingTemplate.vm.handleExport({ id: 'agent-2', is_builtin: false, created_by: 'user-1' })
    assert.equal(missingTemplate.messageError.mock.callCount(), 1)
    assert.equal(missingTemplate.messageError.mock.calls[0].arguments[0], 'agent.transfer.exportFailed')
  })

  await t.test('surfaces real API error messages on export failure', async st => {
    const apiFail = setup(st, 'all', {
      getAgentById: async () => { throw { status: 403, message: 'permission denied' } },
    })
    await flush()
    await apiFail.vm.handleExport({ id: 'agent-3', is_builtin: false, created_by: 'user-1' })
    assert.equal(apiFail.messageError.mock.calls[0].arguments[0], 'permission denied')
  })

  await t.test('aborts in-flight export silently when active effectiveTenantId switches', async st => {
    let resolveAgent!: (value: unknown) => void
    const racing = setup(st, 'all', {
      getAgentById: () => new Promise(resolve => { resolveAgent = resolve }),
    })
    await flush()
    const pendingExport = racing.vm.handleExport({ id: 'agent-4', is_builtin: false, created_by: 'user-1' })
    racing.auth.effectiveTenantId = 99
    resolveAgent({ data: null })
    await pendingExport
    assert.equal(racing.messageError.mock.callCount(), 0)
  })
})

test('handleImported closes dialog, toasts success, refreshes list, and handles refresh failure', async t => {
  await t.test('refreshes list on success', async st => {
    const f = setup(st)
    await flush()
    f.vm.importVisible = true
    f.fetchAgentsForList.mock.resetCalls()
    f.vm.handleImported()
    await flush()
    assert.equal(f.vm.importVisible, false)
    assert.equal(f.messageSuccess.mock.calls[0].arguments[0], 'agent.transfer.imported')
    assert.equal(f.fetchAgentsForList.mock.callCount(), 1)
    assert.equal(f.fetchAgentsForList.mock.calls[0].arguments[1], true)
  })

  await t.test('toasts loadFailed if post-import refresh fails', async st => {
    let count = 0
    const failing = setup(st, 'all', {
      fetchAgentsForList: async () => {
        count++
        if (count > 1) throw new Error('refresh failed')
        return { data: [], disabled_own_agent_ids: [] }
      },
    })
    await flush()
    failing.vm.handleImported()
    await flush()
    assert.equal(failing.messageError.mock.calls[0].arguments[0], 'agent.transfer.loadFailed')
  })
})
