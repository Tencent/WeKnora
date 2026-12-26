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
import * as faqCsv from './faqCsv'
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

const apiSource = readFileSync(new URL('../../../api/knowledge-base/index.ts', import.meta.url), 'utf8')
const compiledApi = ts.transpileModule(apiSource, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

function fixture(
  receipt?: Promise<{ task_id: string }>,
  progress?: (id: string) => Promise<{ status: string }>,
  beforeKBInfo?: (id: string) => Promise<void>,
) {
  const saved = new Map<string, string>()
  const window = new EventTarget()
  const downloads: { name: string; blob: Blob }[] = []
  const notices: string[] = []
  const calls: { url: string; body?: unknown }[] = []
  const kbId = Vue.ref('faq-kb')
  let response = new Blob()
  let object: Blob
  const transport = {
    getDown: async (url: string) => { calls.push({ url }); return response },
    post: async (url: string, body: unknown) => {
      calls.push({ url, body: JSON.parse(JSON.stringify(body)) })
      return { data: await receipt ?? {} }
    },
  }
  const apiModule = { exports: {} as Record<string, (...args: unknown[]) => unknown> }
  runInNewContext(compiledApi, { ...apiModule, require: (name: string) => name === '../../utils/request' ? transport : {} })
  const i18n = createI18n({
    legacy: false,
    locale: 'en-US',
    messages: { 'en-US': english },
  })
  const requests: any[] = []
  const api = new Proxy({}, {
    get: (_, key) => async (...args: any[]) => {
      if (key === 'getFAQImportProgress' && progress) return { data: await progress(args[0]) }
      if (key === 'getKnowledgeBaseById') {
        if (beforeKBInfo) await beforeKBInfo(args[0])
        return { data: { id: args[0], type: 'faq' } }
      }
      if (key === 'upsertFAQEntries') requests.push(JSON.parse(JSON.stringify(args)))
      if (key === 'upsertFAQEntries' || key === 'exportFAQEntries') return apiModule.exports[key](...args)
      return { data: { items: [], list: [], total: 0 } }
    },
  })
  const exports: any = {}
  runInNewContext(compiled, {
    exports,
    require(id: string) {
      if (id === 'vue') return Vue
      if (id === './faqCsv') return faqCsv
      if (id === 'papaparse' || id === 'xlsx') return require(id)
      if (id === 'vue-i18n') return { useI18n: () => ({ t: i18n.global.t }) }
      if (id === 'vue-router') return { useRouter: () => ({}) }
      if (id === 'tdesign-vue-next') return { MessagePlugin: { warning() {}, error(message: string) { notices.push(message) }, success() {} } }
      if (id === '@/api/knowledge-base') return api
      if (id === '@/stores/auth') return { useAuthStore: () => ({ hasRole: () => true }) }
      if (id === '@/stores/organization') return { useOrganizationStore: () => ({ sharedKnowledgeBases: [], fetchSharedKnowledgeBases() {} }) }
      if (id === '@/stores/chatResources') return { useChatResourcesStore: () => ({ rawKnowledgeBases: [], ensureKnowledgeBases() {} }) }
      if (id === '@/stores/ui') return { useUIStore: () => ({ clearSelectedTagIds() {} }) }
      if (id.includes('useConfirmDelete')) return { useConfirmDelete: () => ({}) }
      if (id.includes('assistantDataChange')) return { useAssistantDataChange() {} }
      return { default: {} }
    },
    Blob,
    URL: { createObjectURL(blob: Blob) { object = blob; return 'blob:faq' }, revokeObjectURL() {} },
    document: {
      createElement: () => ({ download: '', click() { downloads.push({ name: this.download, blob: object }) } }),
      body: { appendChild() {}, removeChild() {} },
    },
    localStorage: {
      getItem: (key: string) => saved.get(key) ?? null,
      setItem: (key: string, value: string) => saved.set(key, value),
      removeItem: (key: string) => saved.delete(key),
    },
    window,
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
  const mounted = Vue.ref(true)
  const app = renderer.createApp({ render: () => mounted.value ? Vue.h(component, { kbId: kbId.value, ref: instance }) : null })
  app.mount({})
  instance.value.openImportDialog()
  return {
    get vm() { return instance.value }, mounted, requests, calls, kbId, downloads, notices, saved, window,
    respond: (text: string) => { response = new Blob([text]) },
    close: () => app.unmount(),
  }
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
        if (format === 'csv') {
          await f.vm.handleImport()
          assert.equal(f.requests.length, 0)
          assert.equal(f.vm.undecided.length, 1)
          f.vm.splitRemaining()
        }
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

const csvFile = (text: string) => ({ name: 'data.csv', text: async () => text })
const plain = '问题,机器人回答\n问题一,答案一'
const mixed = Papa.unparse([
  ['问题', '机器人回答', '相似问题', '反例问题'],
  ...Array.from({ length: 5 }, (_, i) => ['Q' + i, 'a', '', '']),
  ['第六问', '请按步骤操作\n## 开票\n进入订单页', '甲##乙', '## 开票'],
  ['Q7', '甲####乙', '', ''],
])

test('download, preview and submit v2 without splitting any column or passing source IDs', async t => {
  const f = fixture()
  t.after(f.close)
  const entry = {
    standard_question: '开票##步骤', answers: ['请按步骤操作\n## 开票\n进入订单页', '甲##乙', '丙'],
    similar_questions: ['甲##问', '乙问'], negative_questions: ['反##例'], tag_name: '财务##发票',
    answer_strategy: 'random', is_enabled: false, is_recommended: true,
  }
  const json = JSON.stringify([{ ...entry, id: 41 }])
  f.respond(json)
  await f.vm.handleExportCSV()
  assert.deepEqual(f.calls, [{ url: '/api/v1/knowledge-bases/faq-kb/faq/entries/export?format=json' }])
  const [download] = f.downloads
  assert.match(download.name, /^faq_export_v2_.*\.csv$/)
  await f.vm.processFile(csvFile(await download.blob.text()))
  assert.deepEqual(JSON.parse(JSON.stringify(f.vm.importState.preview)), [entry])
  assert.equal(f.vm.review.risks.length, 0)
  await f.vm.handleImport()
  assert.deepEqual(f.calls[1], {
    url: '/api/v1/knowledge-bases/faq-kb/faq/entries', body: { mode: 'append', entries: [entry] },
  })
  await f.vm.handleExportJSON()
  assert.equal(await f.downloads[1].blob.text(), json)
})

test('legacy response never downloads as v2 or JSON, explicit compatibility export stays available', async t => {
  const f = fixture()
  t.after(f.close)
  f.respond(plain)
  await f.vm.handleExportCSV()
  await f.vm.handleExportJSON()
  assert.equal(f.downloads.length, 0)
  assert.match(f.notices[0], /CSV v2.*JSON/)
  await f.vm.handleExportFAQ('legacy')
  assert.equal(f.calls.at(-1)?.url, '/api/v1/knowledge-bases/faq-kb/faq/entries/export')
  assert.equal(await f.downloads[0].blob.text(), plain)
  f.respond('{"error":"not an export"}')
  await f.vm.handleExportCSV()
  assert.equal(f.downloads.length, 1)
})

test('both CSV example files submit the original data, only the old template needs decisions', async t => {
  for (const value of ['csv', 'legacy']) {
    const f = fixture()
    t.after(f.close)
    f.vm.handleDownloadExample({ value })
    const [file] = f.downloads
    const text = await file.blob.text()
    assert.equal(text.includes('\t'), value === 'legacy')
    await f.vm.processFile(csvFile(text))
    if (value === 'legacy') {
      assert.equal(f.vm.canSubmitImport, false)
      f.vm.splitRemaining()
    }
    await f.vm.handleImport()
    assert.equal(f.requests.length, 1)
    assert.deepEqual(f.requests[0][1].entries, JSON.parse(JSON.stringify(f.vm.exampleData.map((item: object) => ({
      ...item, answer_strategy: 'random', is_enabled: true, is_recommended: true,
    })))))
  }
})

test('record six keeps an intact title, remaining decisions are batchable and individually reversible', async t => {
  const f = fixture()
  t.after(f.close)
  const vm = f.vm
  await vm.processFile(csvFile(mixed))
  assert.equal(vm.previewRows.length, 5)
  assert.equal(vm.undecided.length, 4)
  assert.equal(vm.risksByRow.size, 2)
  await vm.showPending()
  assert.equal(vm.previewRows[0].index, 5)
  const [title, , negative] = vm.review.risks
  vm.chooseRisk(title, 'keep')
  await vm.handleImport()
  assert.equal(f.requests.length, 0)
  vm.splitRemaining()
  assert.equal(vm.undecided.length, 0)
  assert.deepEqual([...vm.importState.preview[5].negative_questions], ['开票'])
  vm.chooseRisk(negative, 'keep')
  const preview = JSON.parse(JSON.stringify(vm.importState.preview))
  assert.deepEqual(preview[5].answers, ['请按步骤操作\n## 开票\n进入订单页'])
  assert.deepEqual(preview[5].similar_questions, ['甲', '乙'])
  assert.deepEqual(preview[5].negative_questions, ['## 开票'])
  assert.deepEqual(preview[6].answers, ['甲', '乙'])
  await Promise.all([vm.handleImport(), vm.handleImport()])
  assert.equal(f.requests.length, 1)
  assert.deepEqual(f.requests[0][1].entries, preview)
})

test('replace confirmation is independent and becomes invalid on mode, decision or file changes', async t => {
  const f = fixture()
  t.after(f.close)
  const vm = f.vm
  await vm.processFile(csvFile('问题,机器人回答\nQ,##'))
  vm.importState.mode = 'replace'
  vm.review.replaceConfirmed = true
  vm.splitRemaining()
  assert.equal(vm.review.replaceConfirmed, false)
  vm.review.replaceConfirmed = true
  await vm.handleImport()
  assert.match(vm.validationError, /Record 1/)
  vm.chooseRisk(vm.review.risks[0], 'keep')
  await vm.handleImport()
  vm.review.replaceConfirmed = true
  vm.importState.mode = 'append'
  vm.importState.mode = 'replace'
  await vm.handleImport()
  vm.review.replaceConfirmed = true
  await vm.processFile(csvFile(plain))
  await vm.handleImport()
  assert.equal(f.requests.length, 0)
  vm.review.replaceConfirmed = true
  await vm.handleImport()
  assert.equal(f.requests.length, 1)
  assert.equal(f.requests[0][1].mode, 'replace')
})

test('one invalid record or header blocks the entire file in both modes', async t => {
  const f = fixture()
  t.after(f.close)
  const vm = f.vm
  const csv = faqCsv.encodeFAQCsv([
    { standard_question: 'valid', answers: ['A'], similar_questions: [], negative_questions: [] },
    { standard_question: 'bad', answers: ['B'], similar_questions: [], negative_questions: [] },
  ])
  for (const text of [csv.replace('v2', 'v9'), csv.replace('"[""B""]"', '[1]'), plain + '\n ,ok', plain + '\nbad,   ']) {
    await vm.processFile(csvFile(plain))
    await vm.processFile(csvFile(text))
    assert.ok(vm.validationError)
    for (const mode of ['append', 'replace']) {
      vm.importState.mode = mode
      vm.review.replaceConfirmed = true
      await vm.handleImport()
    }
  }
  assert.equal(f.calls.length, 0)
})

test('a late read or error cannot replace a new selection, cancelled dialog or switched KB', async t => {
  const f = fixture()
  t.after(f.close)
  const vm = f.vm
  for (const action of ['new', 'error', 'cancel', 'switch']) {
    vm.openImportDialog()
    await vm.processFile(csvFile(plain))
    let finish!: () => void
    const pending = vm.processFile({
      name: 'data.csv',
      text: () => new Promise<string>((resolve, reject) => {
        finish = () => action === 'error' ? reject(new Error('private text')) : resolve(mixed)
      }),
    })
    assert.equal(vm.importState.preview.length, 0)
    await vm.handleImport()
    if (action === 'cancel') {
      vm.handleCancelImport()
      vm.openImportDialog()
    } else if (action === 'switch') {
      f.kbId.value = 'kb-2'
      await Vue.nextTick()
      f.kbId.value = 'faq-kb'
      await Vue.nextTick()
    } else {
      await vm.processFile(csvFile(plain))
    }
    finish()
    await pending
    assert.equal(vm.review.error, '')
    assert.equal(vm.review.risks.length, 0)
    assert.equal(vm.importState.preview.length, action === 'cancel' || action === 'switch' ? 0 : 1)
    vm.handleCancelImport()
    await vm.handleImport()
  }
  assert.equal(f.calls.length, 0)
  assert.equal(f.notices.length, 0)
})

test('a late task receipt can be recovered only in its original KB', async t => {
  let resolve!: (receipt: { task_id: string }) => void
  const f = fixture(new Promise(r => { resolve = r }))
  t.after(f.close)
  await f.vm.processFile(csvFile(plain))
  const pending = f.vm.handleImport()
  f.kbId.value = 'other-kb'
  await Vue.nextTick()
  f.vm.openImportDialog()
  await f.vm.processFile(csvFile(mixed))
  resolve({ task_id: 'first-task' })
  await pending
  assert.equal(f.vm.importState.taskId, null)
  assert.equal(f.vm.review.risks.length, 4)
  assert.deepEqual([...f.saved.entries()], [['faq_import_task_faq-kb', 'first-task']])
  assert.equal(f.calls.length, 1)
})

test('a pending task blocks a second upload and retains the ID without any preview data', async t => {
  const f = fixture(Promise.resolve({ task_id: 'import-id' }))
  t.after(f.close)
  await f.vm.processFile(csvFile(plain))
  await f.vm.handleImport()
  assert.equal(f.vm.importState.taskStatus.status, 'pending')
  f.vm.openImportDialog()
  await f.vm.processFile(csvFile(mixed))
  await f.vm.handleImport()
  assert.equal(f.vm.importVisible, false)
  assert.equal(f.calls.length, 1)
  assert.deepEqual([...f.saved.values()], ['import-id'])
})

for (const format of ['legacy', 'v2']) {
  test(`${format} CSV ignores cleared spreadsheet rows but rejects incomplete records`, async t => {
    const f = fixture()
    t.after(f.close)
    const header = format === 'v2' ? faqCsv.encodeFAQCsv([]).slice(1)
      : '分类,问题,相似问题,反例问题,机器人回答,是否全部回复,是否停用,是否禁止被推荐'
    const row = (question: string) => format === 'v2'
      ? `财务,${question},[],[],"[""A""]",,,`
      : `财务,${question},,,A,,,`
    const start = [header, row('Q1'), ',,,,,,,', ' ,  , , , , , , ']
    await f.vm.processFile(csvFile([...start, '财务,Q2,,,,,,'].join('\r\n')))
    assert.match(f.vm.validationError, /Record 2 · Q2/)
    await f.vm.handleImport()
    assert.equal(f.requests.length, 0)

    await f.vm.processFile(csvFile([...start, row('Q2')].join('\r\n')))
    assert.equal(f.vm.importState.preview.length, 2)
    await f.vm.handleImport()
    assert.equal(f.requests.length, 1)
    assert.deepEqual(f.requests[0][1].entries.map((e: faqCsv.FAQEntryPayload) => e.standard_question), ['Q1', 'Q2'])
  })
}

test('legacy column conflicts and malformed v2 quotes block append and replace before POST', async t => {
  const f = fixture()
  t.after(f.close)
  const header = faqCsv.encodeFAQCsv([]).slice(1)
  const bad = [header, '财务##开票,首问,[],[],"[""A""]",TRUE,FALSE,FALSE', '', '财务,出错的第二条,[],[],"未闭合'].join('\r\n')
  for (const mode of ['append', 'replace']) {
    f.vm.importState.mode = mode
    for (const columns of ['机器人回答,机器人回答', '机器人回答(必填),机器人回答 (草稿)', '机器人回答,ANSWERS']) {
      await f.vm.processFile(csvFile(plain))
      await f.vm.processFile(csvFile('问题,' + columns + '\n开票##说明第1条,首次##备用,草稿'))
      assert.match(f.vm.validationError, /机器人回答.*same field/)
      assert.equal(f.vm.importState.preview.length, 0)
      f.vm.review.replaceConfirmed = true
      assert.equal(f.vm.canSubmitImport, false)
      await f.vm.handleImport()
    }
    for (const file of [bad, '\r\n' + bad.replace('首问', '"首\r\n问"')]) {
      await f.vm.processFile(csvFile(file))
      assert.match(f.vm.validationError, /Record 2 · 出错的第二条 · Invalid weknora_faq_v2_answers_json/)
      f.vm.review.replaceConfirmed = true
      assert.equal(f.vm.canSubmitImport, false)
      await f.vm.handleImport()
    }
  }
  assert.equal(f.calls.length, 0)
})

const flush = async () => { await new Promise(resolve => setImmediate(resolve)); await Vue.nextTick() }

test('A → B → A blocks another submit and tracks the receipt without clearing a fresh selection', async t => {
  let resolve!: (receipt: { task_id: string }) => void
  const f = fixture(new Promise(r => { resolve = r }))
  t.after(f.close)
  await f.vm.processFile(csvFile(plain))
  const first = f.vm.handleImport()
  f.kbId.value = 'kb-b'
  await flush()
  f.vm.openImportDialog()
  await f.vm.processFile(csvFile(plain))
  assert.equal(f.vm.canSubmitImport, true)
  f.kbId.value = 'faq-kb'
  await flush()
  f.vm.openImportDialog()
  await f.vm.processFile(csvFile(mixed))
  f.vm.splitRemaining()
  assert.equal(f.vm.canSubmitImport, false)
  await f.vm.handleImport()
  resolve({ task_id: 'accepted-a' })
  await first
  assert.deepEqual([...f.saved.entries()], [['faq_import_task_faq-kb', 'accepted-a']])
  assert.equal(f.vm.importState.taskId, 'accepted-a')
  assert.equal(f.vm.importState.taskStatus.status, 'pending')
  assert.ok(f.vm.importState.pollingInterval)
  assert.equal(f.vm.importState.preview.length, 7)
  assert.equal(f.vm.review.risks.length, 4)
  assert.equal(f.vm.undecided.length, 0)
  assert.equal(f.vm.importVisible, true)
  assert.equal(f.vm.canSubmitImport, false)
  await f.vm.handleImport()
  assert.equal(f.calls.length, 1)
})

for (const order of ['receipt-first', 'progress-first']) {
  test('late A receipt must not displace a newer restored A task: ' + order, async t => {
    let resolve!: (receipt: { task_id: string }) => void
    let progress!: (data: { status: string }) => void
    const f = fixture(new Promise(r => { resolve = r }), id => {
      assert.equal(id, 'newer-a')
      return new Promise(r => { progress = r })
    })
    t.after(f.close)
    await f.vm.processFile(csvFile(plain))
    const first = f.vm.handleImport()
    f.kbId.value = 'kb-b'
    await flush()
    f.saved.set('faq_import_task_faq-kb', 'newer-a')
    f.kbId.value = 'faq-kb'
    await flush()
    if (order === 'progress-first') {
      progress({ status: 'processing' })
      await flush()
    }
    resolve({ task_id: 'old-a' })
    await first
    if (order === 'receipt-first') {
      progress({ status: 'processing' })
      await flush()
    }
    assert.equal(f.vm.importState.taskId, 'newer-a')
    assert.equal(f.vm.importState.taskStatus.status, 'running')
    assert.ok(f.vm.importState.pollingInterval)
    assert.deepEqual([...f.saved.entries()], [['faq_import_task_faq-kb', 'newer-a']])
    assert.equal(f.calls.length, 1)
  })
}

const activeKey = 'faq_import_task_faq-kb'
const completedKey = 'faq_import_last_completed_faq-kb'

test('a newer completed batch keeps its failure report when the first POST arrives late', async t => {
  let accept!: (receipt: { task_id: string }) => void
  const reads: string[] = []
  const f = fixture(new Promise(resolve => { accept = resolve }), async id => {
    reads.push(id)
    return { task_id: id, status: 'completed', total: 1, success_count: 0, failed_count: 1, failed_entries_url: '/failed.csv' }
  })
  t.after(f.close)
  f.saved.set(completedKey, 'earlier')
  await f.vm.processFile(csvFile(plain))
  const first = f.vm.handleImport()
  f.kbId.value = 'kb-b'
  await flush()
  // A second tab has finished its batch and already cleared the active key.
  f.saved.set(completedKey, 'new')
  f.kbId.value = 'faq-kb'
  await flush()
  accept({ task_id: 'old' })
  await first
  await flush()
  assert.equal(f.vm.importState.taskId, null)
  assert.equal(f.vm.importState.pollingInterval, null)
  assert.deepEqual([...f.saved], [[completedKey, 'new']])
  assert.equal(f.vm.importResult.task_id, 'new')
  assert.equal(f.vm.importResult.failed_entries_url, '/failed.csv')
  assert.match(f.vm.importResultSummary, /Successful 0.*Failed 1/)
  assert.ok(reads.length > 0 && reads.every(id => id === 'new'))
})

test('a peer completion updates the result and ignores unrelated or stale storage events', async t => {
  const reads: string[] = []
  const f = fixture(undefined, async id => {
    reads.push(id)
    return { task_id: id, status: 'completed', total: 2, merged_count: 1, failed_count: 1, failed_entries_url: '/latest.csv' }
  })
  t.after(f.close)
  const notify = (key: string, newValue: string) =>
    f.window.dispatchEvent(Object.assign(new Event('storage'), { key, newValue }))
  f.saved.set(completedKey, 'new')
  notify('faq_import_last_completed_other', 'other')
  notify(completedKey, 'old')
  f.saved.set(activeKey, 'running')
  notify(completedKey, 'new')
  await flush()
  assert.deepEqual(reads, [])
  f.saved.delete(activeKey)
  notify(completedKey, 'new')
  await flush()
  assert.deepEqual(reads, ['new'])
  assert.equal(f.vm.importResult.task_id, 'new')
  assert.equal(f.vm.importResult.failed_entries_url, '/latest.csv')
  assert.equal(f.vm.importResult.merged_count, 1)
  assert.equal(f.vm.showImportResultBadge, true)
  f.mounted.value = false
  await flush()
  notify(completedKey, 'new')
  await flush()
  assert.deepEqual(reads, ['new'])
})

for (const nextStatus of ['pending', 'completed']) {
  test('an older poll cannot replace another tab’s ' + nextStatus + ' import', async t => {
    t.mock.timers.enable({ apis: ['setInterval'] })
    let release!: (data: { status: string }) => void
    const f = fixture(Promise.resolve({ task_id: 'old' }), id => {
      if (id === 'old') return new Promise(resolve => { release = resolve })
      return Promise.resolve({ task_id: id, status: nextStatus, total: 1, success_count: 1, merged_count: 1 })
    })
    t.after(f.close)
    await f.vm.processFile(csvFile(plain))
    await f.vm.handleImport()
    t.mock.timers.tick(3000)
    await flush()
    assert.equal(f.saved.get(activeKey), 'old')
    f.saved.set(activeKey, 'new')
    if (nextStatus === 'completed') {
      f.saved.set(completedKey, 'new')
      f.saved.delete(activeKey)
    }
    release({ status: 'completed' })
    await flush()
    if (nextStatus === 'completed') {
      assert.deepEqual([...f.saved], [[completedKey, 'new']])
      assert.equal(f.vm.importState.pollingInterval, null)
      assert.equal(f.vm.importResult.task_id, 'new')
      assert.equal(f.vm.importResult.merged_count, 1)
    } else {
      assert.deepEqual([...f.saved], [[activeKey, 'new']])
      assert.equal(f.vm.importState.taskId, 'new')
      assert.equal(f.vm.importState.taskStatus.status, 'pending')
      assert.ok(f.vm.importState.pollingInterval)
    }
  })
}

test('returning to A restores its task while KB info is unresolved, with no second POST', async t => {
  let accept!: (receipt: { task_id: string }) => void
  let releaseProgress!: (data: { status: string }) => void
  let releaseInfo!: () => void
  let delay = false
  const f = fixture(new Promise(resolve => { accept = resolve }),
    () => new Promise(resolve => { releaseProgress = resolve }),
    async id => { if (delay && id === 'faq-kb') await new Promise<void>(resolve => { releaseInfo = resolve }) })
  t.after(f.close)
  await f.vm.processFile(csvFile(plain))
  const first = f.vm.handleImport()
  f.kbId.value = 'kb-b'
  await flush()
  accept({ task_id: 'task-a' })
  await first
  assert.equal(f.saved.get(activeKey), 'task-a')
  f.vm.openImportDialog()
  await f.vm.processFile(csvFile(plain))
  assert.equal(f.vm.canSubmitImport, true)
  delay = true
  f.kbId.value = 'faq-kb'
  await flush()
  f.vm.openImportDialog()
  await f.vm.processFile(csvFile(plain))
  assert.equal(f.vm.canSubmitImport, false)
  await f.vm.handleImport()
  releaseProgress({ status: 'pending' })
  await flush()
  assert.equal(f.vm.importState.taskId, 'task-a')
  assert.equal(f.vm.canSubmitImport, false)
  await f.vm.handleImport()
  releaseInfo()
  await flush()
  assert.equal(f.vm.canSubmitImport, false)
  assert.equal(f.calls.length, 1)
})

for (const state of ['absent', 'completed', 'unavailable']) {
  test('a slow KB lookup does not lock submissions after restore: ' + state, async t => {
    let releaseInfo!: () => void
    let delay = false
    const f = fixture(undefined, async () => {
      if (state === 'unavailable') throw new Error('progress not found')
      return { status: 'completed' }
    }, async id => { if (delay && id === 'faq-kb') await new Promise<void>(resolve => { releaseInfo = resolve }) })
    t.after(f.close)
    f.kbId.value = 'kb-b'
    await flush()
    if (state !== 'absent') f.saved.set(activeKey, 'earlier')
    delay = true
    f.kbId.value = 'faq-kb'
    await flush()
    f.vm.openImportDialog()
    await f.vm.processFile(csvFile(plain))
    assert.equal(f.vm.canSubmitImport, true)
    releaseInfo()
    await flush()
    assert.equal(f.vm.canSubmitImport, true)
  })
}

test('closing progress for an earlier task cannot remove a newer receipt', async t => {
  const f = fixture(Promise.resolve({ task_id: 'old' }))
  t.after(f.close)
  await f.vm.processFile(csvFile(plain))
  await f.vm.handleImport()
  assert.equal(f.saved.get('faq_import_task_faq-kb'), 'old')
  f.saved.set('faq_import_task_faq-kb', 'newer')
  f.vm.handleCloseProgress()
  assert.equal(f.saved.get('faq_import_task_faq-kb'), 'newer')
})

for (const returnEarly of [true, false]) {
  test('a pending receipt survives unmount and restores on remount, mounted early=' + returnEarly, async t => {
    let resolve!: (receipt: { task_id: string }) => void
    const f = fixture(new Promise(r => { resolve = r }), async id => {
      assert.equal(id, 'accepted-a')
      return { status: 'pending' }
    })
    t.after(f.close)
    const previous = f.vm
    await previous.processFile(csvFile(plain))
    const first = previous.handleImport()
    f.mounted.value = false
    await flush()
    if (returnEarly) {
      f.mounted.value = true
      await flush()
      f.vm.openImportDialog()
      await f.vm.processFile(csvFile(plain))
      assert.equal(f.vm.canSubmitImport, false)
    }
    resolve({ task_id: 'accepted-a' })
    await first
    assert.equal(previous.importState.pollingInterval, null)
    assert.deepEqual([...f.saved.entries()], [['faq_import_task_faq-kb', 'accepted-a']])
    f.mounted.value = true
    await flush()
    assert.equal(f.vm.importState.taskId, 'accepted-a')
    assert.ok(f.vm.importState.pollingInterval)
    assert.equal(f.vm.canSubmitImport, false)
    assert.equal(f.calls.length, 1)
  })
}
