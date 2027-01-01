import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { fixture, flush } from '../../../test-utils/vueFixture'

interface FakeEntry {
  id: string
  standard_question: string
  answers: string[]
  is_enabled: boolean
}

function entry(id: string, question: string): FakeEntry {
  return { id, standard_question: question, answers: [`answer for ${question}`], is_enabled: true }
}

function pageRes(rows: FakeEntry[], total: number) {
  return { data: { data: rows, total } }
}

type Handler = (page: number, keyword?: string) => Promise<unknown>

function setup(t: TestContext) {
  const f = fixture(t)
  let handler: Handler = async () => pageRes([], 0)
  const api = {
    createFAQEntry: t.mock.fn(async (_kb: string, _payload: { answers: string[] }) => ({})),
    updateFAQEntry: t.mock.fn(async (_kb: string, _id: number, _payload: { answers: string[] }) => ({})),
    listFAQEntries: t.mock.fn((_kbId: string, opts: { page: number; keyword?: string }) =>
      handler(opts.page, opts.keyword)),
    listKnowledgeTags: t.mock.fn(async () => pageRes([], 0)),
    getFAQImportProgress: t.mock.fn(async () => ({ data: null })),
    getKnowledgeBaseById: t.mock.fn(async () => ({ data: { id: 'kb-faq-1', type: 'faq' } })),
  }
  const messageError = t.mock.fn()
  const { vm } = f.component(
    new URL('./FAQEntryManager.vue', import.meta.url),
    {
      'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
      'tdesign-vue-next': {
        MessagePlugin: { success() {}, error: messageError, warning() {}, info() {} },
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
      '@/api/knowledge-base': api,
      xlsx: {},
      papaparse: {},
    },
    { kbId: 'kb-faq-1' },
  )
  return { vm, api, messageError, setHandler: (h: Handler) => { handler = h } }
}

test('a stale paged response landing after a filter reset is discarded', async (t) => {
  const { vm, api, setHandler } = setup(t)
  await flush()
  const fillers = Array.from({ length: 20 }, (_, i) => entry(`f${i + 1}`, `Filler entry ${i + 1}`))
  setHandler(async (page, keyword) => {
    if (keyword === 'Alpha') return pageRes([entry('a1', 'Alpha entry 01')], 1)
    if (page === 1) return pageRes(fillers, 30)
    return pageRes([], 0)
  })
  // 挂载时的 immediate watcher 已经用默认空实现跑过首次加载，这里用真实分页数据重载一次
  vm.loadEntries()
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

test('does not retry page 2 after 503 when a short first page leaves more pages and viewport space', async (t) => {
  const { vm, api, messageError, setHandler } = setup(t)
  await flush()
  vm.scrollContainer = { scrollHeight: 300, clientHeight: 600 }

  setHandler(async (page) => {
    if (page === 1) return pageRes([entry('1', 'Q1'), entry('2', 'Q2')], 6)
    if (page === 2) throw Object.assign(new Error('503 Service Unavailable'), { status: 503 })
    return pageRes([], 0)
  })

  await vm.loadEntries()
  assert.equal(vm.entries.length, 2)
  assert.equal(vm.hasMore, true)
  assert.equal(vm.loading, false)
  assert.equal(vm.loadingMore, false)
  assert.equal(messageError.mock.callCount(), 0)

  t.mock.timers.tick(350)
  await flush()

  const page2CallsAfterFirstAttempt = api.listFAQEntries.mock.calls.filter(
    (c) => c.arguments[1].page === 2,
  ).length
  assert.equal(page2CallsAfterFirstAttempt, 1)
  assert.equal(messageError.mock.callCount(), 1)
  assert.equal(vm.loading, false)
  assert.equal(vm.loadingMore, false)
  assert.equal(vm.hasMore, true)

  t.mock.timers.tick(350)
  await flush()

  const page2CallsAfterWait = api.listFAQEntries.mock.calls.filter(
    (c) => c.arguments[1].page === 2,
  ).length
  assert.equal(page2CallsAfterWait, 1)
  assert.equal(messageError.mock.callCount(), 1)
  assert.equal(vm.loading, false)
  assert.equal(vm.loadingMore, false)
})

test('continues auto-paging when page 2 succeeds and viewport still has space', async (t) => {
  const { vm, api, messageError, setHandler } = setup(t)
  await flush()
  vm.scrollContainer = { scrollHeight: 300, clientHeight: 600 }

  setHandler(async (page) => {
    if (page === 1) return pageRes([entry('1', 'Q1'), entry('2', 'Q2')], 6)
    if (page === 2) return pageRes([entry('3', 'Q3'), entry('4', 'Q4')], 6)
    if (page === 3) return pageRes([entry('5', 'Q5'), entry('6', 'Q6')], 6)
    return pageRes([], 0)
  })

  await vm.loadEntries()
  assert.equal(vm.entries.length, 2)
  assert.equal(vm.hasMore, true)

  t.mock.timers.tick(350)
  await flush()
  assert.equal(vm.entries.length, 4)
  assert.equal(vm.hasMore, true)
  assert.equal(vm.loadingMore, false)

  t.mock.timers.tick(350)
  await flush()
  assert.equal(vm.entries.length, 6)
  assert.equal(vm.hasMore, false)
  assert.equal(vm.loading, false)
  assert.equal(vm.loadingMore, false)
  assert.equal(messageError.mock.callCount(), 0)
  assert.equal(api.listFAQEntries.mock.calls.filter((c) => c.arguments[1].page === 2).length, 1)
  assert.equal(api.listFAQEntries.mock.calls.filter((c) => c.arguments[1].page === 3).length, 1)

  t.mock.timers.tick(350)
  await flush()
  assert.equal(api.listFAQEntries.mock.calls.filter((c) => c.arguments[1].page === 4).length, 0)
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
