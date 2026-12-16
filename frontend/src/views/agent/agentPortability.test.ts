import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import type { CustomAgent } from '../../api/agent'
import { fixture } from '../../test-utils/vueFixture.ts'
import {
  EXCLUDED_CONFIG_FIELDS, MAPPED_CONFIG_FIELDS, PORTABLE_CONFIG_FIELDS,
  createImportedAgentRequest, exportAgentFile, exportAgentFilename,
  extractErrorMessage, parseAgentFile, pruneUnavailableMapping,
  resolveImportedAllowedTools, suggestAgentMapping,
  type AgentResources,
} from './agentPortability'

const source: AgentResources = {
  models: [
    { id: 'source-chat', name: 'Chat', kind: 'KnowledgeQA' },
    { id: 'source-rerank', name: 'Rerank', kind: 'Rerank' },
  ],
  knowledgeBases: [
    { id: 'source-kb', name: 'Runbooks', kind: 'document' },
    { id: 'source-shared-kb', name: 'Shared Wiki', kind: 'wiki', label: 'Shared Wiki (Ops)' },
  ],
}
const target: AgentResources = {
  models: [
    { id: 'target-chat', name: 'Chat', kind: 'KnowledgeQA' },
    { id: 'target-rerank', name: 'Rerank', kind: 'Rerank' },
  ],
  knowledgeBases: [
    { id: 'target-kb', name: 'Runbooks', kind: 'document' },
    { id: 'target-shared-kb', name: 'Shared Wiki', kind: 'wiki', label: 'Shared Wiki (Platform)' },
  ],
  availableTools: ['thinking', 'search_knowledge', 'read_document', 'wiki_search'],
  switchManagedTools: ['web_search'],
}
const agent: CustomAgent = {
  id: 'source-agent',
  tenant_id: 42,
  created_by: 'source-owner',
  name: '运维 Runbook 助手',
  description: 'Find operational procedures',
  avatar: '📘',
  is_builtin: false,
  config: {
    agent_mode: 'smart-reasoning',
    agent_type: 'hybrid-rag-wiki',
    system_prompt: 'Use the runbooks.',
    context_template_id: 'source-template',
    max_completion_tokens: 0,
    thinking: false,
    reasoning_effort: 'high',
    fallback_strategy: 'fixed',
    fallback_response: 'No match found.',
    rerank_threshold: -1.5,
    supported_file_types: ['md', 'pdf'],
    memory_enabled: false,
    data_analysis_enabled: true,
    faq_priority_enabled: true,
    faq_direct_answer_threshold: 0.92,
    faq_score_boost: 1.35,
    attachment_ocr_max_pages: 15,
    attachment_parse_wait_timeout_sec: 45,
    allowed_tools: ['thinking', 'knowledge_search', 'wiki_search', 'web_search'],
    intent_prompts: { greeting: 'Hi from Ops' },
    chat_parser_engine_rules: [
      { file_types: ['xlsx', 'csv'], engine: 'builtin', xlsx_first_row_as_header: false },
    ],
    question_suggestions: {
      starters: { enabled: true, mode: 'curated', items: ['How to rollback?', '  '], count: 4 },
      follow_ups: {
        enabled: true,
        mode: 'hybrid',
        count: 3,
        model_id: 'source-followup-model',
        additional_instruction: 'Keep concise',
        categories: ['clarify', 'action'],
        max_context_turns: 3,
        suppress_on_fallback: true,
        suppress_when_answer_asks_question: false,
        knowledge_fallback: true,
        allow_regenerate: true,
      },
    },
    model_id: 'source-chat',
    rerank_model_id: 'source-rerank',
    kb_selection_mode: 'selected',
    knowledge_bases: ['source-kb', 'source-shared-kb'],
    mcp_services: ['source-mcp'],
    sandbox_config_id: 'source-sandbox',
    web_search_provider_id: 'source-search',
    access_level: 'auto_write',
  },
}

test('every Go CustomAgentConfig json field is explicitly classified without overlap', () => {
  const goSource = readFileSync(
    new URL('../../../../internal/types/custom_agent.go', import.meta.url),
    'utf8',
  )
  const structMatch = goSource.match(/type CustomAgentConfig struct \{([\s\S]*?)\n\}/)
  assert.ok(structMatch, 'CustomAgentConfig struct must exist in internal/types/custom_agent.go')
  const goFields = [...structMatch[1]!.matchAll(/json:"([^",]+)(?:,[^"]*)?"/g)]
    .map(match => match[1]!)
    .filter(name => name !== '-')
  assert.ok(goFields.length >= 50, `expected >= 50 Go fields, got ${goFields.length}`)

  const portable = new Set<string>(PORTABLE_CONFIG_FIELDS)
  const mapped = new Set<string>(MAPPED_CONFIG_FIELDS)
  const excluded = new Set<string>(EXCLUDED_CONFIG_FIELDS)
  const all = [...PORTABLE_CONFIG_FIELDS, ...MAPPED_CONFIG_FIELDS, ...EXCLUDED_CONFIG_FIELDS]
  assert.equal(new Set(all).size, all.length, 'field classifications must not overlap')

  const classified = new Set<string>(all)
  const missing = goFields.filter(field => !classified.has(field))
  const stale = [...classified].filter(field => !goFields.includes(field))
  assert.deepEqual(missing, [], `unclassified CustomAgentConfig fields: ${missing.join(', ')}`)
  assert.deepEqual(stale, [], `stale classified fields not in Go struct: ${stale.join(', ')}`)
  assert.ok(portable.has('memory_enabled'))
  assert.ok(mapped.has('model_id'))
  assert.ok(excluded.has('sandbox_config_id'))
})

test('round-trips portable settings including negative rerank_threshold, structured fields, memory opt-out, and shared KBs without leaking instance IDs', () => {
  const exported = exportAgentFile({
    ...agent,
    config: Object.assign({}, agent.config, { credentials: { api_key: 'fixture-secret' } }),
  }, source)
  const json = JSON.stringify(exported)
  assert.doesNotMatch(json, /source-|source_owner|tenant_id|api_key|fixture-secret/)

  const file = parseAgentFile(json)
  const mapping = suggestAgentMapping(file, target)
  assert.equal(mapping.accessLevel, 'confirm', 'auto_write must default to confirm on import')
  const request = createImportedAgentRequest(file, file.name, mapping, target)
  assert.ok(request)
  assert.equal(request.avatar, '📘')
  assert.equal(request.config?.agent_mode, 'smart-reasoning')
  assert.equal(request.config?.agent_type, 'hybrid-rag-wiki')
  assert.equal(request.config?.reasoning_effort, 'high')
  assert.equal(request.config?.fallback_strategy, 'fixed')
  assert.equal(request.config?.fallback_response, 'No match found.')
  assert.equal(request.config?.rerank_threshold, -1.5)
  assert.deepEqual(request.config?.supported_file_types, ['md', 'pdf'])
  assert.equal(request.config?.model_id, 'target-chat')
  assert.equal(request.config?.rerank_model_id, 'target-rerank')
  assert.deepEqual(request.config?.knowledge_bases, ['target-kb', 'target-shared-kb'])
  assert.equal(request.config?.kb_selection_mode, 'selected')
  assert.equal(request.config?.system_prompt, 'Use the runbooks.')
  assert.equal(request.config?.max_completion_tokens, 0)
  assert.equal(request.config?.thinking, false)
  assert.equal(request.config?.memory_enabled, false)
  assert.equal(request.config?.data_analysis_enabled, true)
  assert.equal(request.config?.faq_priority_enabled, true)
  assert.equal(request.config?.faq_direct_answer_threshold, 0.92)
  assert.equal(request.config?.faq_score_boost, 1.35)
  assert.equal(request.config?.attachment_ocr_max_pages, 15)
  assert.equal(request.config?.attachment_parse_wait_timeout_sec, 45)
  assert.deepEqual(request.config?.intent_prompts, { greeting: 'Hi from Ops' })
  assert.deepEqual(request.config?.chat_parser_engine_rules, [
    { file_types: ['xlsx', 'csv'], engine: 'builtin', xlsx_first_row_as_header: false },
  ])
  assert.deepEqual(request.config?.question_suggestions?.starters.items, ['How to rollback?'])
  assert.equal(request.config?.question_suggestions?.follow_ups.model_id, undefined)
  assert.deepEqual(request.config?.allowed_tools, ['thinking', 'search_knowledge', 'wiki_search'])
  assert.equal(request.config?.access_level, 'confirm')
  assert.equal(request.config?.mcp_selection_mode, 'none')
  assert.equal(request.config?.skills_selection_mode, 'none')
  assert.equal(request.config?.sandbox_config_id, undefined)
})

test('allows skipping optional rerank and KBs, leaves ambiguous same-name KBs unset, and rejects duplicate same-kind KB IDs', () => {
  const file = exportAgentFile(agent, source)
  const sparseTarget: AgentResources = {
    models: [{ id: 'only-chat', name: 'OtherChat', kind: 'KnowledgeQA' }],
    knowledgeBases: [{ id: 'target-doc', name: 'OtherDocs', kind: 'document' }],
  }
  const mapping = suggestAgentMapping(file, sparseTarget)
  assert.deepEqual(mapping, {
    model: '',
    rerankModel: '',
    knowledgeBases: ['', ''],
    useAllKnowledgeBases: false,
    accessLevel: 'confirm',
  })
  assert.equal(createImportedAgentRequest(file, file.name, mapping, sparseTarget), null)

  // Skipping rerank and all KBs succeeds cleanly when a chat model is selected
  const skippedAll = createImportedAgentRequest(file, file.name, {
    ...mapping,
    model: 'only-chat',
  }, sparseTarget)
  assert.ok(skippedAll)
  assert.equal(skippedAll.config?.rerank_model_id, '')
  assert.equal(skippedAll.config?.kb_selection_mode, 'none')
  assert.deepEqual(skippedAll.config?.knowledge_bases, [])

  // Partial KB mapping keeps only mapped KBs in selected mode
  const partial = createImportedAgentRequest(file, file.name, {
    ...mapping,
    model: 'only-chat',
    knowledgeBases: ['target-doc', ''],
  }, sparseTarget)
  assert.equal(partial?.config?.kb_selection_mode, 'selected')
  assert.deepEqual(partial?.config?.knowledge_bases, ['target-doc'])

  // Ambiguous same-name KBs (e.g. own + shared) stay unset rather than guessing
  const ambiguousTarget: AgentResources = {
    models: target.models,
    knowledgeBases: [
      { id: 'own-runbooks', name: 'Runbooks', kind: 'document' },
      { id: 'shared-runbooks', name: 'Runbooks', kind: 'document', label: 'Runbooks (Ops)' },
    ],
  }
  assert.deepEqual(suggestAgentMapping(file, ambiguousTarget).knowledgeBases, ['', ''])

  // Quick-answer rejects wiki-only (ragCapable: false) document KBs during suggest & submit
  const quickFile = exportAgentFile({
    ...agent,
    config: {
      agent_mode: '' as CustomAgent['config']['agent_mode'],
      model_id: 'source-chat',
      kb_selection_mode: 'selected',
      knowledge_bases: ['source-kb'],
    },
  }, source)
  assert.equal(quickFile.config.agent_mode, 'quick-answer', 'legacy empty agent_mode must export as quick-answer')
  const wikiOnlyTarget: AgentResources = {
    models: target.models,
    knowledgeBases: [{ id: 'wiki-only-doc', name: 'Runbooks', kind: 'document', ragCapable: false }],
  }
  const quickSuggested = suggestAgentMapping(quickFile, wikiOnlyTarget)
  assert.deepEqual(quickSuggested.knowledgeBases, [''])
  assert.equal(createImportedAgentRequest(quickFile, quickFile.name, {
    ...quickSuggested, knowledgeBases: ['wiki-only-doc'],
  }, wikiOnlyTarget), null)
  // Skipping the incompatible KB still succeeds and preserves quick-answer mode
  const quickSkipped = createImportedAgentRequest(quickFile, quickFile.name, quickSuggested, wikiOnlyTarget)
  assert.equal(quickSkipped?.config?.agent_mode, 'quick-answer')
  assert.equal(quickSkipped?.config?.kb_selection_mode, 'none')

  // Duplicate same-kind KB IDs genuinely hit deduplication check (both slots pass kind validation)
  const twoDocFile = exportAgentFile({
    ...agent,
    config: { ...agent.config, knowledge_bases: ['doc-a', 'doc-b'] },
  }, {
    models: source.models,
    knowledgeBases: [
      { id: 'doc-a', name: 'Docs A', kind: 'document' },
      { id: 'doc-b', name: 'Docs B', kind: 'document' },
    ],
  })
  assert.equal(createImportedAgentRequest(twoDocFile, twoDocFile.name, {
    model: 'only-chat',
    rerankModel: '',
    knowledgeBases: ['target-doc', 'target-doc'],
    useAllKnowledgeBases: false,
    accessLevel: 'confirm',
  }, sparseTarget), null)

  // Wrong kind or deleted non-empty rerank ID is rejected
  assert.equal(createImportedAgentRequest(file, file.name, {
    ...mapping, model: 'only-chat', knowledgeBases: ['', 'target-doc'],
  }, sparseTarget), null)
  assert.equal(createImportedAgentRequest(file, file.name, {
    ...mapping, model: 'only-chat', rerankModel: 'deleted-rerank',
  }, sparseTarget), null)
})

test('prunes vanished target resources and rejects non-boolean useAllKnowledgeBases', () => {
  const file = exportAgentFile(agent, source)
  const pruned = pruneUnavailableMapping(file, {
    model: 'gone-chat',
    rerankModel: 'gone-rerank',
    knowledgeBases: ['target-kb', 'gone-wiki'],
    useAllKnowledgeBases: false,
    accessLevel: 'confirm',
  }, target)
  assert.equal(pruned.changed, true)
  assert.deepEqual(pruned.mapping, {
    model: '',
    rerankModel: '',
    knowledgeBases: ['target-kb', ''],
    useAllKnowledgeBases: false,
    accessLevel: 'confirm',
  })

  const allKbFile = exportAgentFile({ ...agent, config: { ...agent.config, kb_selection_mode: 'all' } }, source)
  assert.equal(createImportedAgentRequest(allKbFile, allKbFile.name, {
    model: 'target-chat',
    rerankModel: '',
    knowledgeBases: [],
    useAllKnowledgeBases: 'false' as unknown as boolean,
    accessLevel: 'confirm',
  }, target), null)
})

test('preserves read_only default when exported as read_only and respects explicit access level choices', () => {
  const readOnlyFile = exportAgentFile({
    ...agent,
    config: { ...agent.config, access_level: 'read_only' },
  }, source)
  const mapping = suggestAgentMapping(readOnlyFile, target)
  assert.equal(mapping.accessLevel, 'read_only')
  const autoReq = createImportedAgentRequest(readOnlyFile, readOnlyFile.name, {
    ...mapping,
    accessLevel: 'auto_write',
  }, target)
  assert.equal(autoReq?.config?.access_level, 'auto_write')
})

test('does not widen a source agent to all destination knowledge bases without an explicit choice', () => {
  const file = exportAgentFile({ ...agent, config: { ...agent.config, kb_selection_mode: 'all' } }, source)
  const mapping = suggestAgentMapping(file, target)
  assert.equal(createImportedAgentRequest(file, file.name, mapping, target)?.config?.kb_selection_mode, 'none')
  assert.equal(createImportedAgentRequest(file, file.name, {
    ...mapping, useAllKnowledgeBases: true,
  }, target)?.config?.kb_selection_mode, 'all')
})

test('round-trips legacy minimal v1 JSON, allowed_tools null vs [], and availableTools undefined fallback', () => {
  const legacyV1 = JSON.stringify({
    format: 'weknora.agent',
    version: 1,
    name: 'Legacy Agent',
    description: 'Pre-update export',
    config: { system_prompt: 'Answer briefly.' },
    model: 'Chat',
    rerankModel: null,
    knowledgeBases: [],
    usesAllKnowledgeBases: false,
  })
  const parsed = parseAgentFile(legacyV1)
  const request = createImportedAgentRequest(parsed, parsed.name, suggestAgentMapping(parsed, target), target)
  assert.ok(request)
  assert.equal(request.avatar, undefined)
  assert.equal(request.config?.agent_mode, 'quick-answer', 'omitted agent_mode in v1 file stays quick-answer')
  assert.equal(request.config?.access_level, 'confirm')
  assert.equal('allowed_tools' in (request.config ?? {}), false)
  assert.equal(request.config?.memory_enabled, undefined)

  // Go null allowed_tools stays unset; explicit [] stays empty array
  const unsetTools = exportAgentFile({ ...agent, config: { ...agent.config, allowed_tools: null } }, source)
  const unsetReq = createImportedAgentRequest(
    parseAgentFile(JSON.stringify(unsetTools)), unsetTools.name, suggestAgentMapping(unsetTools, target), target,
  )
  assert.equal('allowed_tools' in (unsetReq?.config ?? {}), false)

  const emptyTools = exportAgentFile({ ...agent, config: { ...agent.config, allowed_tools: [] } }, source)
  const emptyReq = createImportedAgentRequest(
    parseAgentFile(JSON.stringify(emptyTools)), emptyTools.name, suggestAgentMapping(emptyTools, target), target,
  )
  assert.deepEqual(emptyReq?.config?.allowed_tools, [])

  // Without target tool catalog (availableTools undefined), normalized tools pass through
  const withoutCatalog: AgentResources = { models: target.models, knowledgeBases: target.knowledgeBases }
  const noCatalogReq = createImportedAgentRequest(
    parseAgentFile(JSON.stringify(exportAgentFile(agent, source))),
    agent.name,
    suggestAgentMapping(exportAgentFile(agent, source), withoutCatalog),
    withoutCatalog,
  )
  assert.deepEqual(noCatalogReq?.config?.allowed_tools, ['thinking', 'search_knowledge', 'wiki_search', 'web_search'])

  const resolved = resolveImportedAllowedTools(
    ['knowledge_search', 'future_tool_v9', 'web_search', 'thinking'],
    ['search_knowledge', 'thinking'],
    ['web_search'],
  )
  assert.deepEqual(resolved.allowedTools, ['search_knowledge', 'thinking'])
  assert.deepEqual(resolved.omittedTools, ['future_tool_v9'])
})

test('rejects invalid files, out-of-range rerank_threshold, oversized avatars, invalid suggestions, and ignores embedded IDs', () => {
  const file = exportAgentFile(agent, source)
  assert.throws(() => parseAgentFile(JSON.stringify({ ...file, version: 2 })), /version/)
  assert.throws(() => parseAgentFile(JSON.stringify({ ...file, config: { thinking: 'true' } })), /invalid/)
  assert.throws(() => parseAgentFile(JSON.stringify({ ...file, config: { temperature: -0.1 } })), /invalid/)
  assert.throws(() => parseAgentFile(JSON.stringify({ ...file, config: { rerank_threshold: -10.1 } })), /invalid/)
  assert.throws(() => parseAgentFile(JSON.stringify({ ...file, config: { rerank_threshold: 10.1 } })), /invalid/)
  assert.throws(() => parseAgentFile(JSON.stringify({ ...file, knowledgeBases: [{ name: 'Runbooks', kind: 'other' }] })), /invalid/)
  assert.throws(() => parseAgentFile(JSON.stringify({ ...file, avatar: '😀'.repeat(65) })), /invalid/)
  assert.throws(() => parseAgentFile(JSON.stringify({
    ...file,
    config: {
      question_suggestions: {
        ...agent.config.question_suggestions,
        starters: { enabled: true, mode: 'curated', items: ['ok'], count: 9 },
      },
    },
  })), /invalid/)
  assert.throws(() => parseAgentFile(JSON.stringify({
    ...file,
    config: { intent_prompts: { greeting: 123 } },
  })), /invalid/)

  const imported = parseAgentFile(JSON.stringify({
    ...file,
    config: {
      access_level: 'auto_write',
      model_id: 'untrusted-id',
      web_search_enabled: true,
      mcp_selection_mode: 'all',
      intent_prompts: JSON.parse('{"__proto__":"bad","greeting":"hello"}'),
    },
  }))
  const request = createImportedAgentRequest(imported, imported.name, suggestAgentMapping(imported, target), target)
  assert.equal(request?.config?.access_level, 'confirm')
  assert.equal(request?.config?.model_id, 'target-chat')
  assert.equal(request?.config?.web_search_enabled, undefined)
  assert.equal(request?.config?.mcp_selection_mode, 'none')
  assert.deepEqual(request?.config?.intent_prompts, { greeting: 'hello' })
})

test('sanitizes exported filenames and extracts backend error messages', () => {
  assert.equal(exportAgentFilename('运维知识库助手'), 'weknora-agent-运维知识库助手.json')
  assert.equal(exportAgentFilename('Runbook / Helper: v2'), 'weknora-agent-Runbook-Helper-v2.json')
  assert.equal(exportAgentFilename('../etc/passwd'), 'weknora-agent-etc-passwd.json')
  assert.equal(exportAgentFilename('CON'), 'weknora-agent-CON.json')
  assert.equal(exportAgentFilename('///...'), 'weknora-agent.json')
  assert.equal(exportAgentFilename('测'.repeat(80)), `weknora-agent-${'测'.repeat(64)}.json`)

  assert.equal(extractErrorMessage({ status: 400, message: 'allowed_tools contains unknown tools: foo' }),
    'allowed_tools contains unknown tools: foo')
  assert.equal(extractErrorMessage({ error: { message: 'Nested server error' } }), 'Nested server error')
  assert.equal(extractErrorMessage(new Error('Boom')), 'Boom')
  assert.equal(extractErrorMessage({}), '')
})

test('loadAgentResources flattens and deduplicates owned + shared KBs, handles tool catalog fallback, and rejects shared-KB API failures', async t => {
  const f = fixture(t)
  const resourcesSource = readFileSync(new URL('./agentPortabilityResources.ts', import.meta.url), 'utf8')
  const loadWith = (deps: {
    listModels: () => Promise<unknown[]>
    listKnowledgeBases: () => Promise<unknown>
    listSharedKnowledgeBases: () => Promise<unknown>
    getAgentTools?: () => Promise<unknown>
  }) => {
    const mod = f.evaluate(resourcesSource, {
      '../../api/model': { listModels: deps.listModels },
      '../../api/knowledge-base': { listKnowledgeBases: deps.listKnowledgeBases },
      '../../api/organization': { listSharedKnowledgeBases: deps.listSharedKnowledgeBases },
      '../../api/agent': { getAgentTools: deps.getAgentTools ?? (async () => ({ data: { tools: [], switch_managed_tools: [] } })) },
    })
    return mod.loadAgentResources as (opts?: { includeTools?: boolean }) => Promise<AgentResources>
  }

  // Happy path: owned + shared KBs (deduplicated across owned & multiple orgs), model filtering, and tool catalog
  const loadOk = loadWith({
    listModels: async () => [
      { id: 'm-chat', name: 'gpt-4o', display_name: 'GPT-4o Prod', type: 'KnowledgeQA' },
      { id: 'm-rr', name: 'bge-reranker', type: 'Rerank' },
      { id: 'm-emb', name: 'bge-m3', type: 'Embedding' },
    ],
    listKnowledgeBases: async () => ({
      data: [
        { id: 'kb-own', name: 'Runbooks', type: 'document', capabilities: { vector: true, keyword: false, wiki: false } },
        { id: 'kb-wiki-only', name: 'WikiOnlyDoc', type: 'document', capabilities: { vector: false, keyword: false, wiki: true } },
      ],
    }),
    listSharedKnowledgeBases: async () => ({
      success: true,
      data: [
        { knowledge_base: { id: 'kb-own', name: 'Runbooks', type: 'document' }, org_name: 'DupOrg' },
        { knowledge_base: { id: 'kb-shared', name: 'Ops Wiki', type: 'wiki', capabilities: { vector: false, keyword: false, wiki: true } }, org_name: 'Platform' },
        { knowledge_base: { id: 'kb-shared', name: 'Ops Wiki', type: 'wiki' }, org_name: 'SecondOrg' },
      ],
    }),
    getAgentTools: async () => ({
      data: {
        tools: [{ name: 'thinking' }, { name: 'wiki_search' }],
        switch_managed_tools: ['web_search'],
      },
    }),
  })
  const loaded = structuredClone(await loadOk({ includeTools: true }))
  assert.deepEqual(loaded.models, [
    { id: 'm-chat', name: 'gpt-4o', kind: 'KnowledgeQA', label: 'GPT-4o Prod' },
    { id: 'm-rr', name: 'bge-reranker', kind: 'Rerank', label: undefined },
  ])
  assert.deepEqual(loaded.knowledgeBases, [
    { id: 'kb-own', name: 'Runbooks', kind: 'document', ragCapable: true },
    { id: 'kb-wiki-only', name: 'WikiOnlyDoc', kind: 'document', ragCapable: false },
    { id: 'kb-shared', name: 'Ops Wiki', kind: 'wiki', label: 'Ops Wiki (Platform)', ragCapable: false },
  ])
  assert.deepEqual(loaded.availableTools, ['thinking', 'wiki_search'])
  assert.deepEqual(loaded.switchManagedTools, ['web_search'])

  // Full loadAgentResources -> export -> parse -> import shared-KB round-trip
  const exported = exportAgentFile({
    id: 'a-1', name: 'Shared Agent', is_builtin: false,
    config: { agent_mode: 'smart-reasoning', model_id: 'm-chat', kb_selection_mode: 'selected', knowledge_bases: ['kb-shared'] },
  }, loaded)
  const imported = createImportedAgentRequest(
    parseAgentFile(JSON.stringify(exported)), exported.name, suggestAgentMapping(exported, loaded), loaded,
  )
  assert.deepEqual(imported?.config?.knowledge_bases, ['kb-shared'])

  // getAgentTools rejection degrades gracefully (older backend)
  const loadWithoutTools = loadWith({
    listModels: async () => [],
    listKnowledgeBases: async () => ({ data: [] }),
    listSharedKnowledgeBases: async () => ({ success: true, data: [] }),
    getAgentTools: async () => { throw new Error('404') },
  })
  const fallback = await loadWithoutTools({ includeTools: true })
  assert.equal(fallback.availableTools, undefined)

  // Shared-KB API failure throws real error message instead of silently hiding shared KBs
  const loadSharedFail = loadWith({
    listModels: async () => [],
    listKnowledgeBases: async () => ({ data: [] }),
    listSharedKnowledgeBases: async () => ({ success: false, message: 'shared kb outage' }),
  })
  await assert.rejects(() => loadSharedFail(), /shared kb outage/)

  // Malformed listKnowledgeBases throws
  const loadBadKBs = loadWith({
    listModels: async () => [],
    listKnowledgeBases: async () => ({ data: null }),
    listSharedKnowledgeBases: async () => ({ success: true, data: [] }),
  })
  await assert.rejects(() => loadBadKBs(), /Could not load knowledge bases/)
})
