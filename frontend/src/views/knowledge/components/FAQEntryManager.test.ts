import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import { compileScript, compileTemplate, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'
import zhCN from '../../../i18n/locales/zh-CN/knowledge'
import { fixture, flush } from '../../../test-utils/vueFixture'

const manager = new URL('./FAQEntryManager.vue', import.meta.url)
const translate = (key: string) => key === 'knowledgeBase.untagged' ? zhCN.knowledgeBase.untagged : key

interface FakeEntry {
  id: string | number
  standard_question: string
  answers: string[]
  is_enabled: boolean
}

function entry(id: string | number, question: string): FakeEntry {
  return { id, standard_question: question, answers: [`answer for ${question}`], is_enabled: true }
}

function pageRes<T>(rows: T[], total: number) {
  return { data: { data: rows, total } }
}

type Handler = (page: number, keyword?: string) => Promise<unknown>

function setup(t: TestContext, tags: { id: string; seq_id: number; name: string }[] = []) {
  const f = fixture(t)
  let handler: Handler = async () => pageRes([], 0)
  const writes: { method: string; url: string; body: unknown }[] = []
  const capture = (method: string) => async (url: string, body: unknown) => {
    writes.push({ method, url, body: JSON.parse(JSON.stringify(body)) })
  }
  // Exercise the real FAQ write helpers up to the HTTP boundary.
  const knowledgeApi = f.evaluate(readFileSync(new URL('../../../api/knowledge-base/index.ts', import.meta.url), 'utf8'), {
    '../../utils/request': { put: capture('PUT'), post: capture('POST'), del: capture('DELETE') },
    './knowledgeFileListQuery': {},
    './knowledgeReadOptions': {},
  })
  const api = {
    createFAQEntry: t.mock.fn((...args: [kb: string, payload: { answers: string[] }]) => knowledgeApi.createFAQEntry(...args)),
    updateFAQEntry: t.mock.fn((...args: [kb: string, id: number, payload: { answers: string[] }]) => knowledgeApi.updateFAQEntry(...args)),
    listFAQEntries: t.mock.fn((_kbId: string, opts: { page: number; keyword?: string }) =>
      handler(opts.page, opts.keyword)),
    listKnowledgeTags: t.mock.fn(async (_id: string, { page, page_size, keyword }: {
      page: number; page_size: number; keyword?: string
    }) => {
      const matches = tags.filter(tag => tag.name.includes(keyword ?? ''))
      return pageRes(matches.slice((page - 1) * page_size, page * page_size), matches.length)
    }),
    getFAQImportProgress: t.mock.fn(async () => ({ data: null })),
    getKnowledgeBaseById: async (id: string) => ({ data: { id, type: 'faq' } }),
  }
  const { vm } = f.component(
    manager,
    {
      'vue-i18n': { useI18n: () => ({ t: translate }) },
      'tdesign-vue-next': {
        Icon: 't-icon',
        MessagePlugin: { success() {}, error() {}, warning() {}, info() {} },
      },
      'vue-router': { useRouter: () => ({ push() {}, replace() {} }) },
      '@/stores/auth': {
        useAuthStore: () => ({ user: { id: 'u1' }, hasRole: () => true }),
      },
      '@/stores/organization': {
        useOrganizationStore: () => ({
          sharedKnowledgeBases: [],
          canEditKB: () => true,
          canManageKB: () => true,
          fetchSharedKnowledgeBases: async () => {},
        }),
      },
      '@/stores/chatResources': {
        useChatResourcesStore: () => ({
          ensureKnowledgeBases: async () => {},
          rawKnowledgeBases: [],
        }),
      },
      '@/stores/ui': {
        useUIStore: () => ({
          clearSelectedTagIds() {},
          toggleSelectedTagId() {},
          openKBSettings() {},
        }),
      },
      '@/components/settings/useConfirmDelete': { useConfirmDelete: () => ({}) },
      '@/api/knowledge-base': { ...knowledgeApi, ...api },
      xlsx: {},
      papaparse: {},
    },
    { kbId: 'kb-faq-1' },
  )
  return { vm, api, writes, evaluate: f.evaluate, setHandler: (h: Handler) => { handler = h } }
}

test('a stale paged response landing after a filter reset is discarded', async (t) => {
  const { vm, api, setHandler } = setup(t)
  const fillers = Array.from({ length: 20 }, (_, i) => entry(`f${i + 1}`, `Filler entry ${i + 1}`))
  setHandler(async (page, keyword) => {
    if (keyword === 'Alpha') return pageRes([entry('a1', 'Alpha entry 01')], 1)
    if (page === 1) return pageRes(fillers, 30)
    return pageRes([], 0)
  })
  // The immediate watcher loads the first page after fetching the KB.
  await flush()
  assert.equal(vm.entries.length, 20)

  // 在途的"加载更多"（第 2 页）——挂起不返回
  let release!: (value: unknown) => void
  const stale = new Promise((resolve) => { release = resolve })
  setHandler(async (page, keyword) => {
    if (keyword === 'Alpha') return pageRes([entry('a1', 'Alpha entry 01')], 1)
    if (page === 2) return stale
    if (page === 1) return pageRes(fillers, 30)
    return pageRes([], 0)
  })
  const appendPromise = vm.loadEntries(true)
  await flush()
  assert.equal(vm.loadingMore, true)

  // 旧请求未返回时修改过滤条件触发重置加载
  vm.entrySearchKeyword = 'Alpha'
  const resetPromise = vm.loadEntries(false)
  await flush()
  assert.deepEqual(
    vm.entries.map((e: FakeEntry) => e.standard_question),
    ['Alpha entry 01'],
  )
  assert.equal(vm.loadingMore, false)

  // 旧分页响应晚落地：不得污染过滤结果、不得追加重复条目
  release(pageRes([entry('f10', 'Filler entry 10'), entry('a1b', 'Alpha entry 01')], 30))
  await appendPromise
  await flush()
  assert.deepEqual(
    vm.entries.map((e: FakeEntry) => e.standard_question),
    ['Alpha entry 01'],
  )
  assert.equal(vm.hasMore, false)

  // 旧响应的 finally 不得触发自动填充/翻页：请求总数保持不变
  const callCount = api.listFAQEntries.mock.callCount()
  await flush()
  await flush()
  assert.equal(api.listFAQEntries.mock.callCount(), callCount)
  await resetPromise
})

test('does not request the same FAQ page again after a load fails', async (t) => {
  const { vm, api, setHandler } = setup(t)
  vm.scrollContainer = { scrollHeight: 600, clientHeight: 600 }
  setHandler(async () => { throw new Error('FAQ service unavailable') })

  await flush()
  assert.equal(api.listFAQEntries.mock.callCount(), 1)

  t.mock.timers.tick(350)
  await flush()
  assert.equal(api.listFAQEntries.mock.callCount(), 1)
})

test('editing only the question preserves each answer strategy and keeps create defaults', async t => {
  const { vm, writes, setHandler } = setup(t)
  const rows = [
    {
      id: 41, standard_question: '如何开票？', answer_strategy: 'random', is_enabled: false,
      similar_questions: ['怎么开发票？'], negative_questions: ['如何退票？'],
      answers: ['在订单页申请', '联系财务'], tag_id: 21,
    },
    {
      id: 42, standard_question: '如何补票？', answer_strategy: 'all', is_enabled: true,
      similar_questions: [], negative_questions: [], answers: ['联系财务', '提供订单号'], tag_id: 2,
    },
  ]
  setHandler(async () => pageRes(rows, rows.length))
  await flush()
  vm.editorFormRef = { validate: async () => true }

  for (const [index, { id, is_enabled, ...fields }] of rows.entries()) {
    const question = index === 0 ? '如何申请发票？' : '如何补开发票？'
    assert.equal(vm.entries[index].is_enabled, is_enabled)
    vm.handleMenuEdit(vm.entries[index])
    vm.editorForm.standard_question = question
    await vm.handleSubmitEntry()
    // Omitting is_enabled keeps the current switch state on the server.
    assert.deepEqual(writes[index], {
      method: 'PUT', url: `/api/v1/knowledge-bases/kb-faq-1/faq/entries/${id}`,
      body: { ...fields, standard_question: question },
    })
  }

  vm.handleMenuEdit(vm.entries[0])
  vm.handleEditorClose()
  vm.handleFaqAction({ value: 'create' })
  assert.equal(vm.editorForm.answer_strategy, undefined)
  vm.editorForm.standard_question = '如何退款？'
  vm.answerInput = '联系售后'
  vm.addAnswer()
  await vm.handleSubmitEntry()
  assert.equal(writes.length, 3)
  assert.deepEqual(writes[2], {
    method: 'POST', url: '/api/v1/knowledge-bases/kb-faq-1/faq/entry',
    body: { standard_question: '如何退款？', answers: ['联系售后'], similar_questions: [], negative_questions: [] },
  })
})

// The shared fixture mounts setup() without a DOM. Render the actual template
// with the UI widgets as elements so both tag text and title are observable.
function tagRenderer({ vm, evaluate }: ReturnType<typeof setup>) {
  const { descriptor } = parse(readFileSync(manager, 'utf8'), { filename: manager.pathname })
  const id = 'faq-tags'
  const template = compileTemplate({
    source: descriptor.template!.content, filename: manager.pathname, id, transformAssetUrls: false,
    compilerOptions: { bindingMetadata: compileScript(descriptor, { id }).bindings, expressionPlugins: ['typescript'] },
  })
  assert.deepEqual(template.errors, [])
  const { render } = evaluate(template.code, { vue: { ...vue, resolveComponent: (name: string) => name } })
  return () => {
    const tags: unknown[][] = []
    function visit(node: unknown) {
      if (!vue.isVNode(node) || !Array.isArray(node.children)) return
      const [span] = node.children
      if (node.type === 't-tag' && vue.isVNode(span)) {
        tags.push([span.props?.class, span.children, node.props?.title])
      }
      node.children.forEach(visit)
    }
    visit(render({ $t: translate }, [], vm.props, vm))
    return tags
  }
}

test('grid and list keep tag labels and titles across tag searches and pagination without writes', async t => {
  const tags = Array.from({ length: 21 }, (_, i) => ({
    id: `tag-${i + 1}`, seq_id: i + 1, name: i === 20 ? '发票' : `其他${i + 1}`,
  }))
  const page = setup(t, tags)
  const { vm, api, writes, setHandler } = page
  const rows = [
    { ...entry(41, '如何开票？'), tag_id: 21, tag_name: '发票' },
    { ...entry(42, '如何退款？'), tag_id: 0, tag_name: '' },
  ]
  setHandler(async () => pageRes(rows, rows.length))
  await flush()
  const renderTags = tagRenderer(page)
  const checkViews = async () => {
    for (const mode of ['grid', 'list']) {
      vm.viewMode = mode
      await flush()
      const textClass = mode === 'grid' ? 'tag-text' : 'faq-list-tag-text'
      assert.deepEqual(renderTags(), [[textClass, '发票', '发票'], [textClass, '无标签', '无标签']])
    }
  }

  assert.equal(vm.tagList.length, 20)
  assert.equal(vm.tagHasMore, true)
  await checkViews()
  for (const query of ['其他', '无匹配', '']) {
    vm.tagSearchQuery = query
    await flush()
    t.mock.timers.tick(300)
    await flush()
    assert.equal(vm.tagList.length, query === '无匹配' ? 0 : 20)
    await checkViews()
  }
  await vm.loadTags()
  assert.equal(vm.tagList.length, 21)
  assert.equal(vm.tagHasMore, false)
  await checkViews()
  assert.deepEqual(api.listKnowledgeTags.mock.calls.map(({ arguments: [, opts] }) =>
    [opts.page, opts.page_size, opts.keyword]), [
    [1, 20, undefined], [1, 20, '其他'], [1, 20, '无匹配'], [1, 20, undefined], [2, 20, undefined],
  ])
  assert.equal(vm.entries[0].tag_id, 21)
  assert.deepEqual(writes, [])
})

test('a renamed, reassigned or cleared tag does not show the previous name', async t => {
  const page = setup(t, [
    { id: 'invoice', seq_id: 21, name: '电子发票' },
    { id: 'expense', seq_id: 2, name: '报销' },
  ])
  const { vm, writes, setHandler } = page
  let row = { ...entry(41, '如何开票？'), tag_id: 21, tag_name: '发票' }
  setHandler(async () => pageRes([row], 1))
  await flush()
  const renderTags = tagRenderer(page)
  assert.deepEqual(renderTags(), [['tag-text', '电子发票', '电子发票']])

  row = { ...row, tag_id: 2, tag_name: '报销' }
  await vm.handleEntryTagChange(row.id, '2')
  assert.deepEqual(renderTags(), [['tag-text', '报销', '报销']])

  // A cleared ID wins even if the old name is still present.
  row = { ...row, tag_id: 0 }
  vm.handleCardSelect(row.id, true)
  vm.openBatchTagDialog()
  await vm.handleBatchTag()
  assert.deepEqual(renderTags(), [['tag-text', '无标签', '无标签']])
  const url = '/api/v1/knowledge-bases/kb-faq-1/faq/entries/tags'
  assert.deepEqual(writes, [
    { method: 'PUT', url, body: { updates: { 41: 2 } } },
    { method: 'PUT', url, body: { updates: { 41: null } } },
  ])
})

test('saving directly includes pending FAQ inputs without a separate add click', async (t) => {
  const { vm, api } = setup(t)
  vm.openEditor()
  vm.editorFormRef = { validate: async () => true }
  vm.editorForm.standard_question = 'What is the return period?'
  vm.answerInput = '  30 days  '
  vm.similarInput = 'How long do I have?'
  vm.negativeInput = 'Which store?'
  await vm.handleSubmitEntry()
  assert.deepEqual(structuredClone(api.createFAQEntry.mock.calls[0].arguments[1]), {
    standard_question: 'What is the return period?',
    answers: ['30 days'],
    similar_questions: ['How long do I have?'],
    negative_questions: ['Which store?'],
    tag_id: undefined,
  })
})

test('editing preserves existing answers and refuses to silently drop excess input', async (t) => {
  const { vm, api } = setup(t)
  vm.openEditor({ id: 1, standard_question: 'Q', answers: ['a', 'b', 'c', 'd', 'e'] })
  vm.editorFormRef = { validate: async () => true }
  vm.answerInput = 'new'
  await vm.handleSubmitEntry()
  assert.equal(api.updateFAQEntry.mock.callCount(), 0)
  assert.equal(vm.answerInput, 'new')
  vm.editorForm.answers.pop()
  await vm.handleSubmitEntry()
  assert.deepEqual([...api.updateFAQEntry.mock.calls[0].arguments[2].answers], ['a', 'b', 'c', 'd', 'new'])
})
