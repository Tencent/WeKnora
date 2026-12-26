import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import { compileTemplate, parse } from '@vue/compiler-sfc'
import { Button, Icon } from 'tdesign-vue-next'
import ts from 'typescript'
import * as vue from 'vue'
import { renderToString } from 'vue/server-renderer'
import enDatasource from '../../i18n/locales/en-US/datasource'

const filename = fileURLToPath(new URL('./ApiIntegrationSettings.vue', import.meta.url))
const { descriptor } = parse(readFileSync(filename, 'utf8'), { filename })
const compiled = ts.transpileModule(
  compileTemplate({
    source: descriptor.template!.content,
    filename,
    id: 'api-integration-settings-test',
  }).code,
  { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } },
).outputText

const exports: { render?: (...args: any[]) => any } = {}
runInNewContext(compiled, {
  exports,
  require(name: string) {
    if (name === 'vue') return vue
    throw new Error(`Unexpected import: ${name}`)
  },
})

const noopStub = vue.defineComponent({
  inheritAttrs: false,
  setup() {
    return () => null
  },
})

const passthroughStub = vue.defineComponent({
  inheritAttrs: false,
  setup(_props, { slots }) {
    return () => slots.default?.() ?? null
  },
})

async function renderToggleHtml(showHMACSecret: boolean): Promise<string> {
  const app = vue.createSSRApp({
    data: () => ({
      loading: false,
      error: '',
      apiBaseUrl: 'https://example.com/api/v1',
      showDesktopPortSetting: false,
      showDesktopBindPublicSetting: false,
      wailsApiLanBaseURL: '',
      showLanUrlUnavailableHint: false,
      apiKeysLoading: false,
      apiKeys: [],
      form: { mode: 'signed_token', require_direct_header: false },
      directHeaderName: 'X-User-ID',
      tokenHeaderName: 'X-User-Token',
      secretInput: 'demo-hmac-secret',
      secretInputType: showHMACSecret ? 'text' : 'password',
      config: { has_hmac_secret: true },
      showHMACSecret,
      saving: false,
      showSecretSavedHint: false,
      exampleTab: 'curl',
      activeExampleLabel: '',
      activeExampleText: '',
      playgroundDrawerVisible: false,
      canRunPlayground: false,
      playground: {},
      apiKeyDialogVisible: false,
      apiKeyCreating: false,
      apiKeyScopeDialogVisible: false,
      editingAPIKey: null,
      apiKeyScopeSaving: false,
    }),
    methods: {
      $t(key: string) {
        if (key === 'integrations.api.showHmacSecret') return enDatasource.integrations.api.showHmacSecret
        if (key === 'integrations.api.hideHmacSecret') return enDatasource.integrations.api.hideHmacSecret
        return key
      },
      load() {},
      copy() {},
      openApiDoc() {},
      triggerAutoSave() {},
      confirmGenerateSecret() {},
      handlePrincipalModeChange() {},
      handleRequireDirectHeaderChange() {},
      openCreateAPIKeyDialog() {},
      openPlaygroundDrawer() {},
      handlePlaygroundDrawerCancel() {},
      createScopedAPIKey() {},
      saveAPIKeyConfiguration() {},
      runPlayground() {},
      stopPlayground() {},
    },
    render: exports.render,
  })

  app.component('t-button', Button)
  app.component('t-icon', Icon)
  for (const tag of ['t-tabs', 't-tab-panel', 't-radio-group', 't-radio-button']) {
    app.component(tag, passthroughStub)
  }
  for (const tag of [
    't-loading', 't-alert', 't-input', 't-input-number', 't-switch',
    't-tag', 't-tooltip', 't-table', 't-select', 't-option', 't-checkbox',
    't-date-picker', 't-textarea', 'SettingDrawer',
  ]) {
    app.component(tag, noopStub)
  }
  return renderToString(app)
}

test('HMAC secret visibility toggle exposes state-dependent aria-label', async () => {
  const hiddenHtml = await renderToggleHtml(false)
  assert.match(
    hiddenHtml,
    /<button[^>]*aria-label="Show HMAC secret"[^>]*>[\s\S]*?t-icon-browse"[\s\S]*?<\/button>/,
  )

  const visibleHtml = await renderToggleHtml(true)
  assert.match(
    visibleHtml,
    /<button[^>]*aria-label="Hide HMAC secret"[^>]*>[\s\S]*?t-icon-browse-off"[\s\S]*?<\/button>/,
  )
})
