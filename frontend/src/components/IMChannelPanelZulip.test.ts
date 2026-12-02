import assert from 'node:assert/strict'
import test from 'node:test'
import { fixture, flush } from '../test-utils/vueFixture.ts'

// Exercise the actual component setup, including its platform watcher and save payload.
test('Zulip uses webhook mode, saves all credentials and preserves untouched credentials on edit', async t => {
  const f = fixture(t)
  const created: any[] = []
  const updated: any[] = []
  const warnings: string[] = []
  const assets = Object.fromEntries(['wecom', 'feishu', 'lark', 'slack', 'telegram', 'dingtalk', 'mattermost', 'wechat', 'qqbot', 'yunzhijia']
    .map(name => [`@/assets/img/im/${name}.${name === 'qqbot' ? 'png' : 'svg'}`, { default: 'icon' }]))
  const { vm } = f.component(new URL('./IMChannelPanel.vue', import.meta.url), {
    ...assets,
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: { warning: (key: string) => warnings.push(key), success() {}, error: assert.fail } },
    '@/utils/clipboard': {},
    '@/utils/optionalString': { normalizeOptionalString: (value: string) => value || undefined },
    '@/utils/api-base': { getApiBaseUrl: () => '' },
    '@/stores/auth': { useAuthStore: () => ({ hasRole: () => true }) },
    '@/stores/chatResources': { useChatResourcesStore: () => ({
      agents: [{ id: 'agent-1', name: 'Agent' }], rawKnowledgeBases: [],
      ensureAgents: async () => {}, ensureKnowledgeBases: async () => {},
    }) },
    '@/api/agent': {
      listAllIMChannels: async () => ({ data: [] }),
      createIMChannel: async (agent: string, payload: any) => { created.push({ agent, payload }) },
      updateIMChannel: async (id: string, payload: any) => { updated.push({ id, payload }) },
    },
  })
  await flush()
  vm.formData.platform = 'zulip'
  vm.onPlatformChange('zulip')
  vm.formData.target_agent_id = 'agent-1'
  await flush()
  assert.equal(vm.formData.mode, 'webhook')
  assert.equal(vm.platformSupportsThread('zulip'), true)
  await vm.handleSave()
  assert.equal(created.length, 0)
  assert.deepEqual(warnings, ['agentEditor.im.zulipCredentialsRequired'])
  const credentials = { site_url: 'https://example.zulipchat.com', bot_email: 'bot@example.com', api_key: 'secret', outgoing_token: 'token' }
  vm.formData.credentials = { ...credentials }
  await vm.handleSave()
  assert.equal(created.length, 1)
  assert.equal(created[0].payload.platform, 'zulip')
  assert.equal(created[0].payload.mode, 'webhook')
  assert.deepEqual(JSON.parse(JSON.stringify(created[0].payload.credentials)), credentials)
  await vm.editChannel({
    id: 'channel-1', agent_id: 'agent-1', platform: 'zulip', name: 'Zulip', enabled: true,
    mode: 'webhook', output_mode: 'stream', credentials: {},
  })
  await flush()
  await vm.handleSave()
  assert.equal(updated.length, 1)
  assert.equal('credentials' in JSON.parse(JSON.stringify(updated[0].payload)), false,
    'summary-only reads must not erase existing bot credentials')
})
