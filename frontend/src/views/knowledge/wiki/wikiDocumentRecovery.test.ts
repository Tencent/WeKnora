import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import * as vue from 'vue'

const source = readFileSync(new URL('./WikiDocumentRecovery.vue', import.meta.url), 'utf8')
const { descriptor } = parse(source, { filename: 'WikiDocumentRecovery.vue' })
const script = compileScript(descriptor, { id: 'wiki-document-recovery-test' }).content
  .replace(/__expose\(\{ refresh: .* \}\)/, '')
  .replace('return __returned__', '__expose(__returned__); return __returned__')
const compiled = ts.transpileModule(script, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

test('retrying the last document on a filtered page returns to the last populated page', async () => {
  const requests: number[] = []
  let total = 21
  const exported: { default?: any } = {}
  runInNewContext(compiled, {
    exports: exported,
    require(name: string) {
      if (name === 'vue') return vue
      if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key }) }
      if (name === 'tdesign-vue-next') return { MessagePlugin: { success() {} } }
      if (name === '@/api/wiki') return {
        listWikiDocuments: async (_: string, { page, page_size }: { page: number; page_size: number }) => {
          requests.push(page)
          const first = (page - 1) * page_size
          const documents = Array.from({ length: Math.max(0, Math.min(page_size, total - first)) }, (_, i) => ({
            knowledge_id: `doc-${first + i + 1}`, wiki_status: 'failed',
          }))
          return { documents, total, failed_total: total }
        },
        retryWikiDocuments: async () => { total = 20; return { requeued: 1 } },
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
    vm.status = 'failed'
    vm.page = 2
    await vm.load()
    assert.equal(vm.documents[0].knowledge_id, 'doc-21')
    await vm.retry(['doc-21'])
    assert.equal(vm.page, 1)
    assert.equal(vm.documents.length, 20)
    assert.deepEqual(requests, [1, 2, 2, 1])
  } finally {
    app.unmount()
  }
})
