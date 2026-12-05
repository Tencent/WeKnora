import assert from 'node:assert/strict'
import test from 'node:test'
import { fixture } from '../../test-utils/vueFixture.ts'

test('workspace switches discard a pending agent export before building the local file', async t => {
  const auth = { currentTenantId: '1', user: { id: 'viewer' } }
  let complete = (_response: unknown) => {}
  const pending = new Promise(resolve => { complete = resolve })
  const getAgentById = t.mock.fn((_agentId: string) => pending)
  const createAgentSettingsSnapshot = t.mock.fn(() => ({}))
  const error = t.mock.fn(() => undefined)
  const { vm } = fixture(t).component(new URL('./AgentSettingsExport.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: { error } },
    '@/api/agent': { getAgentById },
    '@/stores/auth': { useAuthStore: () => auth },
    './agentSettingsSnapshot': { createAgentSettingsSnapshot, agentSnapshotFilename: () => 'fixture.json' },
  }, { agentId: 'agent-a' })

  const action = vm.exportSettings()
  assert.equal(getAgentById.mock.calls[0].arguments[0], 'agent-a')
  auth.currentTenantId = '2'
  complete({ data: { id: 'agent-a', tenant_id: 1, name: 'Agent A', is_builtin: false, config: {} } })
  await action
  assert.equal(createAgentSettingsSnapshot.mock.callCount(), 0)
  assert.equal(error.mock.callCount(), 0)
  assert.equal(vm.downloading, false)
})
