import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import * as vue from 'vue'

const source = readFileSync(new URL('./ParserEngineSettings.vue', import.meta.url), 'utf8')
const { descriptor } = parse(source)
const script = compileScript(descriptor, { id: 'marker-settings-test' }).content
const compiled = ts.transpileModule(script, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

test('Marker endpoint loads, checks and saves through the actual settings setup', async () => {
  const saved: any[] = []
  const checked: any[] = []
  const engines = [{ Name: 'marker', Available: true, FileTypes: ['pdf'], Description: 'Marker' }]
  const exports: { default?: any } = {}
  runInNewContext(compiled, {
    exports,
    setTimeout: () => 0,
    require(name: string) {
      if (name === 'vue') return { ...vue, onMounted() {} }
      if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key }) }
      if (name === '@/stores/ui') return { useUIStore: () => ({}) }
      if (name === '@/stores/auth') return { useAuthStore: () => ({ hasRole: () => true }) }
      if (name === 'tdesign-vue-next') return { MessagePlugin: {} }
      if (name === '@/components/settings/SettingDrawer.vue') return { default: {} }
      if (name === '@/api/model') return { getWeKnoraCloudStatus: async () => ({}) }
      if (name === '@/api/system') return {
        getParserEngineConfig: async () => ({ data: { marker_endpoint: 'http://marker:8000' } }),
        getParserEngines: async () => ({ data: engines, connected: false }),
        checkParserEngines: async (value: unknown) => { checked.push(value); return { data: engines, connected: false } },
        updateParserEngineConfig: async (value: unknown) => { saved.push(value) },
      }
      throw new Error(`Unexpected import: ${name}`)
    },
  })
  const state = exports.default.setup({}, { expose() {} })
  await state.loadConfig()
  assert.equal(state.config.value.marker_endpoint, 'http://marker:8000')
  state.config.value.marker_endpoint = ' http://marker:8001/ '
  state.openDrawer(engines[0])
  assert.equal(state.needsTestButton.value, true)
  assert.equal(state.engineDocLink('marker'), 'https://github.com/datalab-to/marker')
  await state.onCheck()
  assert.equal(checked[0].marker_endpoint, 'http://marker:8001/')
  assert.equal(state.saveSuccess.value, true, 'a self-hosted engine works without DocReader')
  await state.onSave()
  assert.equal(saved[0].marker_endpoint, 'http://marker:8001/')
})
