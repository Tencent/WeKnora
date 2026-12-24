import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import * as vue from 'vue'

const require = createRequire(import.meta.url)
const renderer = vue.createRenderer<any, any>({
  createElement: () => ({}), createText: () => ({}), createComment: () => ({}),
  insert() {}, remove() {}, setElementText() {}, setText() {}, patchProp() {},
  parentNode: () => null, nextSibling: () => null,
})

const engines = [
  { Name: 'builtin', Available: true, FileTypes: ['pdf', 'pptx', 'ppt', 'xlsx'] },
  { Name: 'anydoc', Available: true, FileTypes: ['pdf', 'pptx', 'ppt', 'dps', 'xlsx', 'xls', 'et'] },
  { Name: 'mineru', Available: true, FileTypes: ['pdf', 'jpg', 'jpeg', 'png', 'bmp', 'tiff', 'doc', 'docx', 'ppt', 'pptx', 'xlsx'] },
]

function fixture() {
  const ui = vue.reactive({ showSettingsModal: false, openSettings() {} })
  const resources = { parserEngines: engines, async ensureParserEngines() {} }
  const modules: Record<string, any> = {
    vue,
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    pinia: { storeToRefs: vue.toRefs },
    '@/stores/ui': { useUIStore: () => ui },
    '@/stores/editorResources': { useEditorResourcesStore: () => resources },
  }
  function evaluate(code: string) {
    const exports: any = {}
    const compiled = ts.transpileModule(code, {
      compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
    }).outputText
    runInNewContext(compiled, {
      exports, setTimeout, clearTimeout, CustomEvent, console,
      require(name: string) {
        if (modules[name]) return modules[name]
        return require(name)
      },
    })
    return exports
  }
  function mount(props: Record<string, any>) {
    const filename = fileURLToPath(new URL('./KBParserSettings.vue', import.meta.url))
    const { descriptor } = parse(readFileSync(filename, 'utf8'), { filename })
    const script = compileScript(descriptor, { id: 'kb-parser-settings-test' }).content
      .replace('__expose();', '')
      .replace('return __returned__', '__expose(__returned__); return __returned__')
    const component = evaluate(script).default
    component.render = () => null
    const instance = vue.ref<any>()
    const app = renderer.createApp({ render: () => vue.h(component, { ...props, ref: instance }) })
    app.mount({})
    return { vm: instance.value, unmount: () => app.unmount() }
  }
  return { mount }
}

async function settle() {
  await new Promise<void>(resolve => setImmediate(resolve))
  await vue.nextTick()
}

test('choosing MinerU for a PPT or Excel group keeps it when the group has extensions MinerU cannot parse', async () => {
  const f = fixture()
  const updates: any[] = []
  const props = vue.reactive({
    parserEngineRules: [
      { file_types: ['pptx', 'ppt', 'dps'], engine: 'anydoc' },
      { file_types: ['xlsx', 'xls', 'et'], engine: 'anydoc' },
    ],
    'onUpdate:parserEngineRules': (rules: any[]) => { updates.push(rules) },
  })
  const { vm, unmount } = f.mount(props)
  try {
    await settle()
    assert.equal(vm.getEngineForGroup(['pptx', 'ppt', 'dps']), 'anydoc')

    vm.handleEngineChange(['pptx', 'ppt', 'dps'], 'mineru')
    await vue.nextTick()
    assert.equal(vm.getEngineForGroup(['pptx', 'ppt', 'dps']), 'mineru')
    const pptRules = updates[updates.length - 1]
    assert.equal(pptRules.find((r: any) => r.file_types.includes('pptx')).engine, 'mineru')
    const dpsRule = pptRules.find((r: any) => r.file_types.includes('dps'))
    assert.deepEqual(dpsRule.file_types, ['dps'])
    assert.equal(dpsRule.engine, 'anydoc')

    vm.handleEngineChange(['xlsx', 'xls', 'et'], 'mineru')
    await vue.nextTick()
    assert.equal(vm.getEngineForGroup(['xlsx', 'xls', 'et']), 'mineru')
    const excelRules = updates[updates.length - 1]
    assert.equal(excelRules.find((r: any) => r.file_types.includes('xlsx')).engine, 'mineru')
    const legacyExcel = excelRules.find((r: any) => r.file_types.includes('xls'))
    assert.deepEqual(legacyExcel.file_types, ['xls', 'et'])
    assert.equal(legacyExcel.engine, 'anydoc')
  } finally { unmount() }
})
