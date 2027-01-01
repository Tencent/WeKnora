import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import * as vue from 'vue'

const filename = 'WikiDocumentRecovery.vue'
const source = readFileSync(new URL(`./${filename}`, import.meta.url), 'utf8')
const { descriptor } = parse(source, { filename })
const script = compileScript(descriptor, { id: 'wiki-related-pages-test' }).content
  .replace(/__expose\(\{ refresh: .* \}\)/, '')
  .replace('return __returned__', '__expose(__returned__); return __returned__')
const compiled = ts.transpileModule(script, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

test('opening related pages for another document clears the old page count even if the new request fails', async () => {
  const exported: { default?: any } = {}
  runInNewContext(compiled, {
    exports: exported,
    require(name: string) {
      if (name === 'vue') return vue
      if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key }) }
      if (name === 'tdesign-vue-next') return { MessagePlugin: { success() {} } }
      if (name === '@/api/wiki') return {
        listWikiDocuments: async () => ({ documents: [], total: 0, failed_total: 0 }),
        async listWikiPages(_: string, options: { source_ref: string }) {
          if (options.source_ref === 'second') throw new Error('load failed')
          return { pages: [{ slug: 'first-page' }], total: 41 }
        },
      }
      throw new Error(`Unexpected dependency: ${name}`)
    },
  })
  exported.default.render = () => null
  const renderer = vue.createRenderer({
    createElement: () => ({}), createText: () => ({}), createComment: () => ({}),
    insert() {}, remove() {}, setElementText() {}, setText() {}, patchProp() {},
    parentNode: () => null, nextSibling: () => null,
  })
  const app = renderer.createApp(exported.default, { knowledgeBaseId: 'kb-1', canEdit: true })
  const vm: any = app.mount({})
  try {
    vm.showPages('first')
    await new Promise<void>(resolve => setImmediate(resolve))
    assert.equal(vm.pagesTotal, 41)
    vm.showPages('second')
    await new Promise<void>(resolve => setImmediate(resolve))
    assert.equal(vm.pagesError, 'load failed')
    assert.equal(vm.relatedPages.length, 0)
    assert.equal(vm.pagesTotal, 0)
  } finally {
    app.unmount()
  }
})
