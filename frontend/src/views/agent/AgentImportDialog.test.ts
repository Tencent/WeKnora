import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import { fixture, flush } from '../../test-utils/vueFixture.ts'
import { exportAgentFile, maxAgentFileBytes, type AgentResources } from './agentPortability.ts'

function makeFileEvent(payload: unknown, fileName = 'weknora-agent-ops.json', sizeOverride?: number) {
  const text = typeof payload === 'string' ? payload : JSON.stringify(payload)
  const file = {
    name: fileName,
    size: sizeOverride ?? Buffer.byteLength(text, 'utf8'),
    async text() { return text },
  }
  return { target: { files: [file], value: 'fake-path' } } as unknown as Event
}

function setup(t: TestContext, overrides: {
  visible?: boolean
  storage?: Map<string, string>
  loadAgentResources?: (opts?: unknown) => Promise<AgentResources>
  listAgents?: () => Promise<{ data: Array<{ name: string }> }>
  createAgent?: (payload: unknown) => Promise<{ data?: { id: string } }>
} = {}) {
  const storageMap = overrides.storage ?? new Map<string, string>([['weknora_selected_tenant_id', '1']])
  const f = fixture(t, {
    getItem: key => storageMap.get(key) ?? null,
    setItem: (key, value) => { storageMap.set(key, value) },
    removeItem: key => { storageMap.delete(key) },
  })
  const auth = vue.reactive({ effectiveTenantId: 1, user: { id: 'user-1' } })
  const visible = vue.ref(overrides.visible ?? true)
  const loadAgentResources = t.mock.fn(overrides.loadAgentResources ?? (async () => ({
    models: [{ id: 'target-chat', name: 'Chat', kind: 'KnowledgeQA' as const }],
    knowledgeBases: [{ id: 'shared-wiki', name: 'Shared Wiki', kind: 'wiki' as const, label: 'Shared Wiki (Ops)' }],
    availableTools: ['thinking', 'search_knowledge'],
    switchManagedTools: ['web_search'],
  })))
  const listAgents = t.mock.fn(overrides.listAgents ?? (async () => ({
    data: [{ name: 'Existing Agent' }],
  })))
  const createAgent = t.mock.fn(overrides.createAgent ?? (async () => ({
    data: { id: 'created-1' },
  })))

  const emitted: Array<{ event: string }> = []
  const wrapper = f.component(new URL('./AgentImportDialog.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string, params?: Record<string, string>) => params ? `${key}:${JSON.stringify(params)}` : key }) },
    '../../stores/auth': { useAuthStore: () => auth },
    '../../api/agent': { createAgent, listAgents },
    './agentPortabilityResources': { loadAgentResources },
  }, {
    visible: visible.value,
    onClose: () => emitted.push({ event: 'close' }),
    onImported: () => emitted.push({ event: 'imported' }),
  })

  return { ...f, ...wrapper, auth, visible, storageMap, emitted, loadAgentResources, listAgents, createAgent }
}

test('imports agent when target lacks rerank model and some KBs, omitting unsupported tools and preserving memory opt-out', async t => {
  const f = setup(t)
  const exported = exportAgentFile({
    id: 'src-agent',
    name: '中文智能体',
    description: 'Ops assistant',
    avatar: '🛠️',
    is_builtin: false,
    config: {
      agent_mode: 'smart-reasoning',
      system_prompt: 'Be helpful.',
      memory_enabled: false,
      model_id: 'src-chat',
      rerank_model_id: 'src-rerank',
      kb_selection_mode: 'selected',
      knowledge_bases: ['src-doc', 'src-wiki'],
      allowed_tools: ['thinking', 'knowledge_search', 'future_only_tool', 'web_search'],
      access_level: 'auto_write',
    },
  }, {
    models: [
      { id: 'src-chat', name: 'Chat', kind: 'KnowledgeQA' },
      { id: 'src-rerank', name: 'Rerank', kind: 'Rerank' },
    ],
    knowledgeBases: [
      { id: 'src-doc', name: 'Docs', kind: 'document' },
      { id: 'src-wiki', name: 'Shared Wiki', kind: 'wiki' },
    ],
  })

  await f.vm.selectFile(makeFileEvent(exported))
  await flush()

  assert.equal(f.vm.error, '')
  assert.equal(f.vm.showAccessLevel, true)
  assert.deepEqual(f.vm.omittedTools, ['future_only_tool'])
  assert.equal(f.vm.mapping.model, 'target-chat')
  assert.equal(f.vm.mapping.rerankModel, '')
  assert.deepEqual(f.vm.mapping.knowledgeBases, ['', 'shared-wiki'])
  assert.equal(f.vm.mapping.accessLevel, 'confirm')
  assert.equal(f.vm.canCreate, true)

  await f.vm.submit()
  await flush()

  assert.equal(f.createAgent.mock.callCount(), 1)
  const sent = f.createAgent.mock.calls[0].arguments[0] as any
  assert.equal(sent.name, '中文智能体')
  assert.equal(sent.avatar, '🛠️')
  assert.equal(sent.config.model_id, 'target-chat')
  assert.equal(sent.config.rerank_model_id, '')
  assert.equal(sent.config.kb_selection_mode, 'selected')
  assert.deepEqual(sent.config.knowledge_bases, ['shared-wiki'])
  assert.deepEqual(sent.config.allowed_tools, ['thinking', 'search_knowledge'])
  assert.equal(sent.config.memory_enabled, false)
  assert.equal(sent.config.access_level, 'confirm')
  assert.deepEqual(f.emitted, [{ event: 'imported' }])
})

test('recovers from invalid/oversized/unsupported files, handles nameTaken + rename, and supports clearing rerank/KB controls', async t => {
  const f = setup(t, {
    loadAgentResources: async () => ({
      models: [
        { id: 'target-chat', name: 'Chat', kind: 'KnowledgeQA' },
        { id: 'target-rr', name: 'Rerank', kind: 'Rerank' },
      ],
      knowledgeBases: [
        { id: 'kb-1', name: 'Docs', kind: 'document' },
        { id: 'kb-2', name: 'Docs', kind: 'document' },
      ],
    }),
  })
  await f.vm.selectFile(makeFileEvent('{}', 'huge.json', maxAgentFileBytes + 1))
  assert.equal(f.vm.error, 'agent.transfer.fileTooLarge')

  await f.vm.selectFile(makeFileEvent({ format: 'weknora.agent', version: 2 }))
  assert.equal(f.vm.error, 'agent.transfer.unsupportedVersion')

  await f.vm.selectFile(makeFileEvent('{not json'))
  assert.equal(f.vm.error, 'agent.transfer.invalidFile')

  const exported = exportAgentFile({
    id: 'src-1',
    name: 'Existing Agent',
    is_builtin: false,
    config: {
      agent_mode: 'quick-answer',
      model_id: 'src-chat',
      rerank_model_id: 'src-rr',
      kb_selection_mode: 'selected',
      knowledge_bases: ['s-kb-1', 's-kb-2'],
    },
  }, {
    models: [
      { id: 'src-chat', name: 'Chat', kind: 'KnowledgeQA' },
      { id: 'src-rr', name: 'Rerank', kind: 'Rerank' },
    ],
    knowledgeBases: [
      { id: 's-kb-1', name: 'A', kind: 'document' },
      { id: 's-kb-2', name: 'B', kind: 'document' },
    ],
  })
  await f.vm.selectFile(makeFileEvent(exported))
  await flush()

  assert.equal(f.vm.error, '')
  assert.equal(f.vm.showAccessLevel, false, 'quick-answer hides access_level selector')
  assert.equal(f.vm.nameTaken, true)
  assert.equal(f.vm.canCreate, false)
  // Duplicate labels get disambiguated with ID suffix
  const kbOpts = f.vm.resourceOptions(f.vm.resources.knowledgeBases, 'document')
  assert.deepEqual(kbOpts.map((o: any) => o.label), ['Docs · kb-1', 'Docs · kb-2'])

  // Rename clears nameTaken; duplicate KB selection blocks canCreate
  f.vm.name = 'Renamed Agent'
  f.vm.setKnowledgeBase(0, 'kb-1')
  f.vm.setKnowledgeBase(1, 'kb-1')
  assert.equal(f.vm.duplicateKnowledgeBases, true)
  assert.equal(f.vm.canCreate, false)

  // Clearing optional rerank and second KB restores canCreate
  f.vm.setRerankModel(undefined)
  f.vm.setKnowledgeBase(1, undefined)
  assert.equal(f.vm.mapping.rerankModel, '')
  assert.equal(f.vm.duplicateKnowledgeBases, false)
  assert.equal(f.vm.canCreate, true)

  await f.vm.submit()
  await flush()
  const sent = f.createAgent.mock.calls[0].arguments[0] as any
  assert.equal(sent.name, 'Renamed Agent')
  assert.equal(sent.config.rerank_model_id, '')
  assert.deepEqual(sent.config.knowledge_bases, ['kb-1'])
})

test('uses string radio choices for all-KB scope without silent escalation', async t => {
  const f = setup(t)
  const exported = exportAgentFile({
    id: 'src-all',
    name: 'All KB Agent',
    is_builtin: false,
    config: { agent_mode: 'smart-reasoning', model_id: 'src-chat', kb_selection_mode: 'all' },
  }, {
    models: [{ id: 'src-chat', name: 'Chat', kind: 'KnowledgeQA' }],
    knowledgeBases: [],
  })

  await f.vm.selectFile(makeFileEvent(exported))
  await flush()
  assert.equal(f.vm.allKbScopeChoice, 'none')
  assert.equal(f.vm.mapping.useAllKnowledgeBases, false)

  f.vm.allKbScopeChoice = 'all'
  assert.equal(f.vm.mapping.useAllKnowledgeBases, true)

  await f.vm.submit()
  await flush()
  const sent = f.createAgent.mock.calls[0].arguments[0] as any
  assert.equal(sent.config.kb_selection_mode, 'all')
  assert.deepEqual(sent.config.knowledge_bases, [])
})

test('surfaces real backend error message and allows retry after failure', async t => {
  let attempt = 0
  const f = setup(t, {
    createAgent: async () => {
      attempt++
      if (attempt === 1) throw { status: 400, message: 'allowed_tools contains unknown tools: bad_tool' }
      return { data: { id: 'created-after-retry' } }
    },
  })
  const exported = exportAgentFile({
    id: 'src-1',
    name: 'Tool Agent',
    is_builtin: false,
    config: { agent_mode: 'smart-reasoning', model_id: 'src-chat', kb_selection_mode: 'none' },
  }, {
    models: [{ id: 'src-chat', name: 'Chat', kind: 'KnowledgeQA' }],
    knowledgeBases: [],
  })

  await f.vm.selectFile(makeFileEvent(exported))
  await flush()
  await f.vm.submit()
  await flush()

  assert.equal(f.vm.error, 'allowed_tools contains unknown tools: bad_tool')
  assert.equal(f.vm.saving, false)
  assert.deepEqual(f.emitted, [])

  await f.vm.submit()
  await flush()
  assert.equal(f.vm.error, '')
  assert.deepEqual(f.emitted, [{ event: 'imported' }])
})

test('prunes vanished KB on submit, reports mappingChanged, and succeeds on retry with KB skipped', async t => {
  let calls = 0
  const f = setup(t, {
    loadAgentResources: async () => {
      calls++
      return {
        models: [{ id: 'target-chat', name: 'Chat', kind: 'KnowledgeQA' }],
        knowledgeBases: calls === 1
          ? [{ id: 'shared-wiki', name: 'Shared Wiki', kind: 'wiki' }]
          : [],
      }
    },
  })
  const exported = exportAgentFile({
    id: 'src-1',
    name: 'Wiki Helper',
    is_builtin: false,
    config: {
      agent_mode: 'smart-reasoning',
      model_id: 'src-chat',
      kb_selection_mode: 'selected',
      knowledge_bases: ['src-wiki'],
    },
  }, {
    models: [{ id: 'src-chat', name: 'Chat', kind: 'KnowledgeQA' }],
    knowledgeBases: [{ id: 'src-wiki', name: 'Shared Wiki', kind: 'wiki' }],
  })

  await f.vm.selectFile(makeFileEvent(exported))
  await flush()
  assert.deepEqual(f.vm.mapping.knowledgeBases, ['shared-wiki'])

  await f.vm.submit()
  await flush()

  assert.equal(f.createAgent.mock.callCount(), 0)
  assert.equal(f.vm.error, 'agent.transfer.mappingChanged')
  assert.deepEqual(f.vm.mapping.knowledgeBases, [''], 'vanished KB ID must be cleared from dropdown state')
  assert.equal(f.vm.canCreate, true)

  // Retrying after reviewing the cleared slot creates with kb_selection_mode='none'
  await f.vm.submit()
  await flush()
  assert.equal(f.createAgent.mock.callCount(), 1)
  const sent = f.createAgent.mock.calls[0].arguments[0] as any
  assert.equal(sent.config.kb_selection_mode, 'none')
  assert.deepEqual(sent.config.knowledge_bases, [])
})

test('aborts in-flight selectFile and mid-submit calls when active effectiveTenantId switches', async t => {
  let resolveLoad!: (res: AgentResources) => void
  let loadCalls = 0
  const f = setup(t, {
    loadAgentResources: () => {
      loadCalls++
      if (loadCalls === 1) {
        return Promise.resolve({
          models: [{ id: 'target-chat', name: 'Chat', kind: 'KnowledgeQA' }],
          knowledgeBases: [],
        })
      }
      return new Promise<AgentResources>(resolve => { resolveLoad = resolve })
    },
  })
  const exported = exportAgentFile({
    id: 'src-1',
    name: 'Race Agent',
    is_builtin: false,
    config: { agent_mode: 'smart-reasoning', model_id: 'src-chat', kb_selection_mode: 'none' },
  }, {
    models: [{ id: 'src-chat', name: 'Chat', kind: 'KnowledgeQA' }],
    knowledgeBases: [],
  })

  await f.vm.selectFile(makeFileEvent(exported))
  await flush()
  assert.equal(f.vm.canCreate, true)

  // Start submit, then switch effectiveTenantId before resource refresh resolves
  const pendingSubmit = f.vm.submit()
  await flush()
  f.auth.effectiveTenantId = 2
  resolveLoad({
    models: [{ id: 'target-chat', name: 'Chat', kind: 'KnowledgeQA' }],
    knowledgeBases: [],
  })
  await pendingSubmit
  await flush()

  assert.equal(f.vm.draft, null)
  assert.equal(f.createAgent.mock.callCount(), 0)
  assert.deepEqual(f.emitted, [{ event: 'close' }])
})

test('aborts import and closes if another tab switches weknora_selected_tenant_id in localStorage', async t => {
  const f = setup(t)
  const exported = exportAgentFile({
    id: 'src-1',
    name: 'Cross Tab Agent',
    is_builtin: false,
    config: { agent_mode: 'smart-reasoning', model_id: 'src-chat', kb_selection_mode: 'none' },
  }, {
    models: [{ id: 'src-chat', name: 'Chat', kind: 'KnowledgeQA' }],
    knowledgeBases: [],
  })

  await f.vm.selectFile(makeFileEvent(exported))
  await flush()
  assert.equal(f.vm.canCreate, true)

  // Another tab switches active workspace in shared localStorage before submit
  f.storageMap.set('weknora_selected_tenant_id', '2')
  await f.vm.submit()
  await flush()

  assert.equal(f.createAgent.mock.callCount(), 0)
  assert.equal(f.vm.draft, null)
  assert.deepEqual(f.emitted, [{ event: 'close' }])
})
