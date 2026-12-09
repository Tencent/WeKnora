import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { compileScript, compileTemplate, parse } from '@vue/compiler-sfc'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

test('FeishuAppSettings SFC template compiles cleanly against script bindings', () => {
  const filename = new URL('./FeishuAppSettings.vue', import.meta.url).pathname
  const source = readFileSync(new URL('./FeishuAppSettings.vue', import.meta.url), 'utf8')
  const { descriptor, errors } = parse(source, { filename })
  assert.deepEqual(errors, [])
  const script = compileScript(descriptor, { id: 'feishu-app-settings-tpl-check' })
  const tpl = compileTemplate({
    source: descriptor.template!.content,
    filename,
    id: 'feishu-app-settings-tpl-check',
    compilerOptions: { bindingMetadata: script.bindings },
  })
  assert.deepEqual(tpl.errors, [])
})

test('FeishuAppSettings defaults display_name, keeps datasource_enabled independent, and renders 3-part test result', async t => {
  const calls: Array<{ method: string; args: unknown[] }> = []
  let savedResponse = {
    configured: true,
    v2_available: true,
    auth_mode: 'user_oauth',
    app_id: 'cli_admin_cfg',
    redirect_uri: '',
    enabled: false,
    datasource_enabled: true,
    display_name: '文档小助手（CSBU知识库）',
    secret_set: true,
    capabilities: { personal_enabled: false, application_enabled: false },
  }

  const f = fixture(t)
  const { vm } = f.component(
    new URL('./FeishuAppSettings.vue', import.meta.url),
    {
      'vue-i18n': {
        useI18n: () => ({ t: (key: string) => key }),
      },
      '@/i18n/feishuPersonal': {
        feishuMessages: { 'zh-CN': {}, 'en-US': {} },
      },
      '@/api/feishuPersonal': {
        async getFeishuApp() {
          calls.push({ method: 'getFeishuApp', args: [] })
          return savedResponse
        },
        async saveFeishuApp(payload: Record<string, unknown>) {
          calls.push({ method: 'saveFeishuApp', args: [payload] })
          return { saved: true }
        },
        async testFeishuApp() {
          calls.push({ method: 'testFeishuApp', args: [] })
          return {
            valid: true,
            credentials_valid: true,
            api_permissions_verified: false,
            resource_access_verified: false,
            display_name: '文档小助手（CSBU知识库）',
            datasource_enabled: true,
          }
        },
      },
    },
  )

  await flush()
  assert.equal(vm.config.display_name, '文档小助手（CSBU知识库）')
  assert.equal(vm.config.datasource_enabled, true)
  assert.equal(vm.config.enabled, false)
  // Personal OAuth disabled -> callback input should stay hidden by default.
  assert.equal(vm.showCallbackInput, false)

  await vm.save()
  const saveCall = calls.find(c => c.method === 'saveFeishuApp')
  assert.ok(saveCall)
  const payload = saveCall.args[0] as Record<string, unknown>
  assert.equal(payload.datasource_enabled, true)
  assert.equal(payload.display_name, '文档小助手（CSBU知识库）')
  assert.equal(payload.enabled, false)
  assert.equal(payload.redirect_uri, '')

  await vm.test()
  assert.deepEqual(vm.testResult, {
    valid: true,
    credentials_valid: true,
    api_permissions_verified: false,
    resource_access_verified: false,
    display_name: '文档小助手（CSBU知识库）',
    datasource_enabled: true,
  })
})
