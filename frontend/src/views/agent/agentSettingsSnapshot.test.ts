import assert from 'node:assert/strict'
import test from 'node:test'
import type { CustomAgentConfig } from '@/api/agent'
import { agentSnapshotFilename, createAgentSettingsSnapshot } from './agentSettingsSnapshot'

test('maintains explicit options and instance references in a versioned local snapshot', () => {
  const config = {
    agent_mode: 'smart-reasoning', temperature: 0, thinking: false, allowed_tools: null,
    model_id: 'model-a', knowledge_bases: ['docs-a'], selected_skills: [],
  } satisfies CustomAgentConfig
  assert.deepEqual(createAgentSettingsSnapshot({ name: 'Support', config }), {
    format: 'weknora-agent-settings', version: 1, name: 'Support',
    settings: { agent_mode: 'smart-reasoning', temperature: 0, thinking: false, allowed_tools: null },
    dependencies: { model_id: 'model-a', knowledge_bases: ['docs-a'], selected_skills: [] },
  })
})

test('excludes prompts, provider records, credentials, and unsupported nested option values', () => {
  const config = {
    system_prompt: 'private prompt', context_template: 'private context',
    api_key: 'sample-token', provider_settings: { client_secret: 'hidden' },
    allowed_tools: ['search_knowledge', { auth: 'hidden' }],
    mcp_services: ['mcp-a', { headers: { Authorization: 'hidden' } }],
    embedding_top_k: Number.NaN,
  } as unknown as CustomAgentConfig
  assert.deepEqual(createAgentSettingsSnapshot({ name: 'Support', config }), {
    format: 'weknora-agent-settings', version: 1, name: 'Support',
    settings: { allowed_tools: ['search_knowledge'] },
    dependencies: { mcp_services: ['mcp-a'] },
  })
})

test('the download filename treats names as text, including Unicode and path separators', () => {
  assert.equal(agentSnapshotFilename('../../方案 / 2026'), 'agent-方案-2026.json')
  assert.equal(agentSnapshotFilename(' /// '), 'agent-settings.json')
})
