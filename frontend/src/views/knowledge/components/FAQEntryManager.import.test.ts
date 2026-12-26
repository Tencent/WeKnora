import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import * as Vue from 'vue'
import { createI18n } from 'vue-i18n'
import english from '../../../i18n/locales/en-US/knowledge'
import Papa from 'papaparse'
import * as XLSX from 'xlsx'

const require = createRequire(import.meta.url)
const filename = fileURLToPath(new URL('./FAQEntryManager.vue', import.meta.url))
const { descriptor } = parse(readFileSync(filename, 'utf8'), { filename })
const script = compileScript(descriptor, { id: 'faq-import-test' }).content
  .replace('__expose();', '')
  .replace('return __returned__', '__expose(__returned__); return __returned__')
const compiled = ts.transpileModule(script, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

function fixture() {
  const i18n = createI18n({
    legacy: false,
    locale: 'en-US',
    messages: { 'en-US': english },
  })
  const requests: any[] = []
  const api = new Proxy({}, {
    get: (_, key) => async (...args: any[]) => {
      if (key === 'upsertFAQEntries') requests.push(JSON.parse(JSON.stringify(args)))
      return { data: { items: [], list: [], total: 0 } }
    },
  })
  const exports: any = {}
  runInNewContext(compiled, {
    exports,
    require(id: string) {
      if (id === 'vue') return { ...Vue, onMounted() {}, onUnmounted() {} }
      if (id === 'papaparse' || id === 'xlsx') return require(id)
      if (id === 'vue-i18n') return { useI18n: () => ({ t: i18n.global.t }) }
      if (id === 'vue-router') return { useRouter: () => ({}) }
      if (id === 'tdesign-vue-next') return { MessagePlugin: { warning() {}, error() {}, success() {} } }
      if (id === '@/api/knowledge-base') return api
      if (id === '@/stores/auth') return { useAuthStore: () => ({ hasRole: () => true }) }
      if (id === '@/stores/organization') return { useOrganizationStore: () => ({ sharedKnowledgeBases: [] }) }
      if (id === '@/stores/chatResources') return { useChatResourcesStore: () => ({ rawKnowledgeBases: [] }) }
      if (id === '@/stores/ui') return { useUIStore: () => ({ clearSelectedTagIds() {} }) }
      if (id.includes('useConfirmDelete')) return { useConfirmDelete: () => ({}) }
      if (id.includes('assistantDataChange')) return { useAssistantDataChange() {} }
      return { default: {} }
    },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    window: { addEventListener() {}, removeEventListener() {} },
    requestAnimationFrame: (callback: () => void) => { callback(); return 0 },
    setTimeout, clearTimeout, setInterval, clearInterval, console,
  })
  const component = exports.default
  component.render = () => null
  const renderer = Vue.createRenderer<any, any>({
    createElement: () => ({}), createText: () => ({}), createComment: () => ({}),
    insert() {}, remove() {}, setElementText() {}, setText() {}, patchProp() {},
    parentNode: () => null, nextSibling: () => null,
  })
  const instance = Vue.ref<any>()
  const app = renderer.createApp({ render: () => Vue.h(component, { kbId: 'faq-kb', ref: instance }) })
  app.mount({})
  return { vm: instance.value, requests, close: () => app.unmount() }
}

for (const format of ['json', 'csv', 'xlsx']) {
  for (const setting of [true, false, undefined]) {
    test(`${format} import preserves operational fields (${setting}) in the submitted request`, async () => {
      const f = fixture()
      try {
        const entry = {
          standard_question: '如何联系支持？', answers: ['邮件联系', '电话联系'],
          similar_questions: ['怎样寻求帮助？'], negative_questions: [], tag_name: '支持',
          answer_strategy: setting === undefined ? undefined : setting ? 'all' : 'random',
          is_recommended: setting, is_enabled: setting,
        }
        const row = {
          '问题(必填)': entry.standard_question, '机器人回答(必填-多个用##分隔)': entry.answers.join('##'),
          '相似问题': entry.similar_questions.join('##'), '分类': entry.tag_name,
          '是否全部回复': setting === undefined ? '' : String(setting).toUpperCase(),
          '是否禁止被推荐': setting === undefined ? '' : String(!setting).toUpperCase(),
          '是否停用': setting === undefined ? '' : String(!setting).toUpperCase(),
        }
        const workbook = XLSX.utils.book_new()
        XLSX.utils.book_append_sheet(workbook, XLSX.utils.json_to_sheet([row]), 'FAQ')
        const file = {
          name: `import.${format}`,
          text: async () => format === 'json' ? JSON.stringify([entry]) : Papa.unparse([row]),
          arrayBuffer: async () => XLSX.write(workbook, { type: 'array', bookType: 'xlsx' }),
        }
        await f.vm.processFile(file)
        await f.vm.handleImport()
        assert.equal(f.requests.length, 1)
        const [kbId, payload] = f.requests[0]
        assert.equal(kbId, 'faq-kb')
        assert.equal(payload.mode, 'append')
        assert.deepEqual(payload.entries, [JSON.parse(JSON.stringify(entry))])
      } finally { f.close() }
    })
  }
}

test('shows an English summary and an error badge when all FAQ entries fail', () => {
  const f = fixture()

  try {
    f.vm.importResult = {
      total_entries: 50,
      success_count: 0,
      failed_count: 50,
      partial_failed_count: 0,
      skipped_count: 0,
      merged_count: 0,
      added_count: 0,
      message: '导入完成 / 上传 50 条 / 成功 0 条 / 失败 50 条',
      display_status: 'open',
    }
    assert.equal(
      f.vm.importResultSummary,
      'Import Complete · Total Data 50 · Successful 0 · Failed 50',
    )
    assert.equal(f.vm.importResultBadge.icon, 'close-circle-filled')
  } finally {
    f.close()
  }
})

function pendingFile(name: string) {
  let resolve!: (text: string) => void
  const text = new Promise<string>(done => { resolve = done })
  return { file: { name, text: () => text }, resolve }
}
const faqJSON = (question: string) => JSON.stringify([{ standard_question: question, answers: ['answer'] }])

test('replacing the import file immediately clears the old preview', async () => {
  const f = fixture()
  try {
    await f.vm.processFile({ name: 'old.json', text: async () => faqJSON('old') })
    const next = pendingFile('new.json')
    const loading = f.vm.processFile(next.file)
    await f.vm.handleImport()
    assert.equal(f.requests.length, 0)
    next.resolve(faqJSON('new'))
    await loading
    await f.vm.handleImport()
    assert.equal(f.requests[0][1].entries[0].standard_question, 'new')
  } finally { f.close() }
})

test('a slow earlier file cannot overwrite the latest selection', async () => {
  const f = fixture()
  try {
    const old = pendingFile('old.json')
    const loading = f.vm.processFile(old.file)
    await f.vm.processFile({ name: 'new.json', text: async () => faqJSON('new') })
    old.resolve(faqJSON('old'))
    await loading
    await f.vm.handleImport()
    assert.equal(f.requests[0][1].entries[0].standard_question, 'new')
  } finally { f.close() }
})

test('resetting the import dialog invalidates pending file parsing', async () => {
  const f = fixture()
  try {
    const old = pendingFile('old.json')
    const loading = f.vm.processFile(old.file)
    f.vm.openImportDialog()
    old.resolve(faqJSON('old'))
    await loading
    assert.equal(f.vm.importState.preview.length, 0)
  } finally { f.close() }
})
