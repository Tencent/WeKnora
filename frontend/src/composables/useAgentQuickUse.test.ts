import assert from 'node:assert/strict'
import test from 'node:test'
import { effectScope, ref } from 'vue'
import type { CustomAgent } from '../api/agent'
import type { ModelConfig } from '../api/model'
import type { SharedAgentInfo } from '../api/organization'
import { agentChatKey, agentChatRoute, resolveAgentChat, type AgentChatIdentity } from '../utils/agentQuickUse'
import { useResourceChatLaunch } from './useResourceChatLaunch'

const agent = (id: string, model: string): CustomAgent => ({
  id, name: 'Same name', is_builtin: false,
  config: { model_id: model, agent_mode: 'quick-answer' } as CustomAgent['config'],
})
const share = (row: CustomAgent, source: number, disabled = false) => ({
  agent: row, source_tenant_id: source, disabled_by_me: disabled, permission: 'viewer',
}) as SharedAgentInfo
const model = (id: string) => ({ id, type: 'KnowledgeQA' }) as ModelConfig

test('same Agent id and name resolve by exact source and never fall back to another space', () => {
  const own = agent('same', 'local-model')
  const other = agent('same', 'remote-model')
  const rows = [share(other, 42), share(agent('same', 'another-model'), 43, true)]
  const models = [model('local-model')]
  const resolve = (sourceTenantId: string | null) => resolveAgentChat({ id: 'same', sourceTenantId }, [own], [], rows, models)
  assert.deepEqual(resolve('42'), { agent: other })
  assert.deepEqual(resolve('43'), { problem: 'disabled' })
  assert.deepEqual(resolve('44'), { problem: 'unavailable' })
  assert.deepEqual(resolve(null), { agent: own })
  assert.deepEqual(agentChatRoute({ agent_id: 'same' }), { id: 'same', sourceTenantId: null })
  assert.equal(agentChatRoute({ agent_id: 'same', source_tenant_id: ['42'] })?.sourceTenantId, 'invalid')
})

test('current-space disabled and unconfigured Agents cannot start', () => {
  const identity = { id: 'same', sourceTenantId: null }
  const own = agent('same', 'a')
  assert.deepEqual(resolveAgentChat(identity, [own], ['same'], [], [model('a')]), { problem: 'disabled' })
  assert.deepEqual(resolveAgentChat(identity, [own], [], [], [model('b')]), { problem: 'unconfigured' })
  assert.deepEqual(resolveAgentChat({ ...identity, sourceTenantId: '42' }, [], [], [share(agent('same', ''), 42)], []), {
    problem: 'unconfigured',
  })
})

test('concurrent cards are independent, while retry after a route failure reuses the session for that exact source', async () => {
  const scope = effectScope()
  const activeContext = ref('workspace')
  const a = { id: 'same', sourceTenantId: '42' }
  const b = { id: 'same', sourceTenantId: '43' }
  const created: string[] = []
  const opened: Array<[string, string | null]> = []
  const errors: string[] = []
  let resume!: () => void
  const hold = new Promise<void>(resolve => { resume = resolve })
  let fail = true
  const launcher = scope.run(() => useResourceChatLaunch<AgentChatIdentity, 'unavailable'>({
    context: () => activeContext.value,
    key: agentChatKey,
    async validate(identity) { if (identity.sourceTenantId === '42') await hold; return undefined },
    async create(identity) { created.push(agentChatKey(identity)); return String(created.length) },
    async open(id, identity) {
      opened.push([id, identity.sourceTenantId])
      if (identity.sourceTenantId === '42' && fail) {
        fail = false
        throw new Error('Canceled navigation')
      }
    },
    onError: error => errors.push(error),
  }))!
  try {
    const first = launcher.start(a)
    assert.equal(launcher.isPending(a), true)
    assert.equal(launcher.isPending(b), false)
    await launcher.start(a)
    await launcher.start(b)
    resume()
    await first
    await launcher.start(a)
    assert.deepEqual(created, [agentChatKey(b), agentChatKey(a)])
    assert.deepEqual(opened, [['1', '43'], ['2', '42'], ['2', '42']])
    assert.deepEqual(errors, ['retry'])
  } finally {
    scope.stop()
  }
})
