import assert from 'node:assert/strict'
import test from 'node:test'
import type { CustomAgent } from '../../api/agent'
import {
  createImportedAgentRequest, exportAgentFile, parseAgentFile, suggestAgentMapping,
  type AgentResources,
} from './agentPortability'

const source: AgentResources = {
  models: [
    { id: 'source-chat', name: 'Chat', kind: 'KnowledgeQA' },
    { id: 'source-rerank', name: 'Rerank', kind: 'Rerank' },
  ],
  knowledgeBases: [{ id: 'source-kb', name: 'Runbooks', kind: 'document' }],
}
const target: AgentResources = {
  models: [
    { id: 'target-chat', name: 'Chat', kind: 'KnowledgeQA' },
    { id: 'target-rerank', name: 'Rerank', kind: 'Rerank' },
  ],
  knowledgeBases: [{ id: 'target-kb', name: 'Runbooks', kind: 'document' }],
}
const agent: CustomAgent = {
  id: 'source-agent', tenant_id: 42, created_by: 'source-owner', name: 'Runbook helper',
  description: 'Find operational procedures', is_builtin: false,
  config: {
    agent_mode: 'smart-reasoning', system_prompt: 'Use the runbooks.',
    context_template_id: 'source-template', max_completion_tokens: 0, thinking: false,
    model_id: 'source-chat', rerank_model_id: 'source-rerank', kb_selection_mode: 'selected',
    knowledge_bases: ['source-kb'], mcp_services: ['source-mcp'], sandbox_config_id: 'source-sandbox',
    web_search_provider_id: 'source-search', access_level: 'auto_write',
  },
}

test('round-trips portable settings while rebuilding resource IDs in the destination workspace', () => {
  const exported = exportAgentFile({
    ...agent,
    config: Object.assign({}, agent.config, { credentials: { api_key: 'fixture-secret' } }),
  }, source)
  const json = JSON.stringify(exported)
  assert.doesNotMatch(json, /source-|source_owner|tenant_id|api_key|fixture-secret/)
  const file = parseAgentFile(json)
  const request = createImportedAgentRequest(file, file.name, suggestAgentMapping(file, target), target)
  assert.equal(request?.config?.model_id, 'target-chat')
  assert.equal(request?.config?.rerank_model_id, 'target-rerank')
  assert.deepEqual(request?.config?.knowledge_bases, ['target-kb'])
  assert.equal(request?.config?.system_prompt, 'Use the runbooks.')
  assert.equal(request?.config?.max_completion_tokens, 0)
  assert.equal(request?.config?.thinking, false)
  assert.equal(request?.config?.access_level, 'read_only')
  assert.equal(request?.config?.mcp_selection_mode, 'none')
  assert.equal(request?.config?.sandbox_config_id, undefined)
})

test('blocks creation for missing, ambiguous or incompatible mappings', () => {
  const file = exportAgentFile(agent, source)
  const available: AgentResources = {
    models: [...target.models, { id: 'another-chat', name: 'Chat', kind: 'KnowledgeQA' }],
    knowledgeBases: [{ id: 'target-faq', name: 'Runbooks', kind: 'faq' }],
  }
  const mapping = suggestAgentMapping(file, available)
  assert.deepEqual(mapping, { model: '', rerankModel: 'target-rerank', knowledgeBases: [''], useAllKnowledgeBases: false })
  assert.equal(createImportedAgentRequest(file, file.name, mapping, available), null)
  assert.equal(createImportedAgentRequest(file, file.name, {
    ...mapping, model: 'another-chat', knowledgeBases: ['target-faq'],
  }, available), null)
  assert.equal(createImportedAgentRequest(file, file.name, {
    ...mapping, model: 'target-rerank', knowledgeBases: ['target-kb'],
  }, target), null)
})

test('does not widen a source agent to all destination knowledge bases without an explicit choice', () => {
  const file = exportAgentFile({ ...agent, config: { ...agent.config, kb_selection_mode: 'all' } }, source)
  const mapping = suggestAgentMapping(file, target)
  assert.equal(createImportedAgentRequest(file, file.name, mapping, target)?.config?.kb_selection_mode, 'none')
  assert.equal(createImportedAgentRequest(file, file.name, {
    ...mapping, useAllKnowledgeBases: true,
  }, target)?.config?.kb_selection_mode, 'all')
})

test('rejects invalid files and ignores embedded permissions and instance resource identifiers', () => {
  const file = exportAgentFile(agent, source)
  assert.throws(() => parseAgentFile(JSON.stringify({ ...file, version: 2 })), /version/)
  assert.throws(() => parseAgentFile(JSON.stringify({ ...file, config: { thinking: 'true' } })), /invalid/)
  assert.throws(() => parseAgentFile(JSON.stringify({ ...file, knowledgeBases: [{ name: 'Runbooks', kind: 'other' }] })), /invalid/)
  const imported = parseAgentFile(JSON.stringify({
    ...file,
    config: { access_level: 'auto_write', model_id: 'untrusted-id', web_search_enabled: true, mcp_selection_mode: 'all' },
  }))
  const request = createImportedAgentRequest(imported, imported.name, suggestAgentMapping(imported, target), target)
  assert.equal(request?.config?.access_level, 'read_only')
  assert.equal(request?.config?.model_id, 'target-chat')
  assert.equal(request?.config?.web_search_enabled, undefined)
  assert.equal(request?.config?.mcp_selection_mode, 'none')
})
