import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { nextTick } from 'vue'
import { fixture, flush } from '../test-utils/vueFixture.ts'

type TemplateQuery = {
  ensure_standard?: boolean
  ensure_desktop?: boolean
  replace_standard?: boolean
  replace_desktop?: boolean
}

function setup(t: TestContext) {
  const queries: TemplateQuery[] = []
  const record = {
    id: 'cube-config-1',
    name: 'Cube',
    description: '',
    config: {
      sandbox_type: 'cube',
      cube: {
        api_url: 'https://cube.example.test',
        proxy_url: 'https://proxy.example.test',
        sandbox_domain: 'sandbox.example.test',
        template_id: 'previous-template',
        api_key: '***',
      },
    },
  }
  const systemApi = {
    checkSandboxConfig: async () => ({ data: { ok: true, checks: [] } }),
    createSandboxConfig: async () => ({ data: record }),
    parseSandboxConflict: () => null,
    updateSandboxConfigById: async () => ({ data: record }),
    querySandboxTemplates: async (input: TemplateQuery) => {
      queries.push(input)
      return {
        data: {
          templates: [{ id: 'building-template', standard: true, status: 'building' }],
          standard_template_id: 'building-template',
        },
      }
    },
    listConfigSkills: async () => ({ data: [] }),
    isNamedSandboxBackend: (value: string) => ['docker', 'cube', 'e2b'].includes(value),
    NAMED_SANDBOX_BACKEND_TYPES: ['docker', 'cube', 'e2b'],
  }
  const f = fixture(t).component(new URL('./SandboxConfigEditorDrawer.vue', import.meta.url), {
    'tdesign-vue-next': { MessagePlugin: { info() {}, success() {}, error() {} } },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/stores/deploymentCapabilities': {
      useDeploymentCapabilitiesStore: () => ({
        isSupported: () => true,
        ensureLoaded: async () => undefined,
      }),
    },
    '@/utils/docsUrl': { docsUrl: () => 'https://docs.example.test' },
    '@/api/system': systemApi,
  }, {
    visible: false,
    record,
  })
  return { vm: f.vm, queries }
}

test('template status polling never asks CubeSandbox to create another standard template', async t => {
  const f = setup(t)
  f.vm.$.props.visible = true
  await nextTick()
  await flush()

  await f.vm.loadTemplates({ silent: true })

  assert.equal(f.queries.length, 1)
  assert.equal(f.queries[0].ensure_standard, false)
})

test('explicit standard-template creation still requests provisioning', async t => {
  const f = setup(t)
  f.vm.$.props.visible = true
  await nextTick()
  await flush()

  await f.vm.createStandardTemplate()

  assert.equal(f.queries.length, 1)
  assert.equal(f.queries[0].ensure_standard, true)
})
