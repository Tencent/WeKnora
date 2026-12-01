import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'
import ts from 'typescript'

const filename = fileURLToPath(new URL('./UserMenu.vue', import.meta.url))
const source = readFileSync(filename, 'utf8')
const { descriptor } = parse(source, { filename })
const script = compileScript(descriptor, { id: 'user-menu-env-test' }).content

function evaluate(src: string, dependencies: Record<string, unknown>, globals: Record<string, unknown> = {}) {
  const exports: any = {}
  runInNewContext(ts.transpileModule(src, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText, {
    exports, console, ...globals,
    require(name: string) {
      if (name in dependencies) return dependencies[name]
      throw new Error(`Unexpected dependency: ${name}`)
    },
  })
  return exports
}

const emptyComponent = vue.defineComponent({ render: () => null })

function fixture(authConfig: any, opts: { systemAdmin?: boolean } = {}) {
  const calls: string[] = []
  const auth = {
    isSystemAdmin: opts.systemAdmin ?? false,
    isLiteMode: false,
    canAccessAllTenants: false,
    memberships: [],
    user: { username: 'tester', email: 't@example.com' },
    tenant: { name: 'Workspace' },
    selectedTenantName: 'Workspace',
    currentTenantRole: 'owner',
    hasRole: () => false,
    ensureAuthMe: async () => { calls.push('authMe') },
  }
  const comp = evaluate(script, {
    vue,
    'vue-router': { useRouter: () => ({ push: () => {} }) },
    '@/stores/ui': { useUIStore: () => ({ sidebarCollapsed: false }) },
    '@/stores/auth': { useAuthStore: () => auth },
    'tdesign-vue-next': { MessagePlugin: { success() {}, error() {} } },
    '@/api/auth': {
      logout: async () => ({ success: true }),
      getAuthConfig: async () => { calls.push('authConfig'); return authConfig },
    },
    'vue-i18n': { useI18n: () => ({ t: (k: string) => k, locale: vue.ref('zh-CN') }) },
    '@/components/CreateTenantDialog.vue': emptyComponent,
    '@/components/GlobalInvitationBell.vue': emptyComponent,
    '@/utils/tenantSwitch': {
      navigateAfterTenantSwitch: () => {}, persistLastActiveTenantPreference: () => {}, stashTenantSwitchToast: () => {},
    },
    '@/composables/useRoleLabel': {
      useRoleLabel: () => ({ formatRole: () => '管理员', roleIcon: () => '' }),
      useHomeTenant: () => ({ homeTenantId: vue.ref(''), isHomeTenantActive: vue.ref(true), isHomeTenant: () => true }),
    },
    '@/utils/zoom': { getRootZoom: () => 1, rectToCssPx: (v: number) => v, cssViewportSize: () => ({ width: 100, height: 100 }) },
    '@/config/contextualGuides': { openNewUserGuide: () => {} },
    '@/config/settingsAccess': { SETTINGS_MANAGEMENT_SHORTCUT_MIN_ROLE: { members: 'admin', models: 'admin' } },
    '@/utils/docsUrl': { docsUrl: () => 'https://example.com' },
    '@/components/settings/ReleasePanel.vue': emptyComponent,
  }, {
    document: { addEventListener() {}, removeEventListener() {}, querySelector: () => null },
    window: { open() {}, addEventListener() {}, removeEventListener() {} },
  }).default
  const exposed: any = {}
  const bindings = comp.setup({}, { expose: (o: any) => Object.assign(exposed, o), emit: () => {}, attrs: {}, slots: {} })
  return { exposed: { ...bindings, ...exposed }, calls }
}

const flush = async () => { await new Promise(r => setImmediate(r)); await vue.nextTick() }

test('environment label loads for non-admin users via no-auth /auth/config', async () => {
  const { exposed, calls } = fixture({ success: true, deploy_env: 'devstack' }, { systemAdmin: false })
  await exposed.loadDeployEnv()
  await flush()
  assert.ok(calls.includes('authConfig'))
  assert.equal(exposed.deployEnv.value, 'devstack')
  assert.equal(exposed.deployEnvLabel.value, '开发环境')
  assert.equal(exposed.deployEnvTheme.value, 'success')
})

test('production renders a danger label', async () => {
  const { exposed } = fixture({ success: true, deploy_env: 'production' })
  await exposed.loadDeployEnv()
  assert.equal(exposed.deployEnvLabel.value, '生产环境')
  assert.equal(exposed.deployEnvTheme.value, 'danger')
})

test('unknown env is shown as a warning, never silently hidden', async () => {
  const { exposed } = fixture({ success: true, deploy_env: 'unknown' })
  await exposed.loadDeployEnv()
  assert.equal(exposed.deployEnvLabel.value, '未知环境')
  assert.equal(exposed.deployEnvTheme.value, 'warning')
})

test('failed config fetch still yields a visible unknown label', async () => {
  const { exposed } = fixture({ success: false, deploy_env: '' })
  await exposed.loadDeployEnv()
  assert.equal(exposed.deployEnvLabel.value, '未知环境')
})

test('template keeps the signal in collapsed sidebar via avatar dot', () => {
  assert.match(source, /user-env-dot/)
  assert.match(source, /v-if="uiStore\.sidebarCollapsed"[^>]*:content="deployEnvLabel"|:content="deployEnvLabel"/)
  assert.match(source, /class="user-env-tag"/)
})
