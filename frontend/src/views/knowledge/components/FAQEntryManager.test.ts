import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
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
  const warnings: string[] = []
  const api = {
    createFAQEntry: t.mock.fn(async (_kb: string, _payload: { answers: string[] }) => ({})),
    updateFAQEntry: t.mock.fn(async (_kb: string, _id: number, _payload: { answers: string[] }) => ({})),
    listFAQEntries: t.mock.fn((_kbId: string, opts: { page: number; keyword?: string }) =>
      handler(opts.page, opts.keyword)),
    listKnowledgeTags: t.mock.fn(async () => pageRes([], 0)),
    getFAQImportProgress: t.mock.fn(async () => ({ data: null })),
    loadKnowledgeInfo: t.mock.fn(async () => ({ id: 'kb-faq-1', type: 'faq' })),
  }
  const { vm } = f.component(
    new URL('./FAQEntryManager.vue', import.meta.url),
    {
      'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
      'tdesign-vue-next': {
        MessagePlugin: {
          success() {},
          error() {},
          warning(msg: string) { warnings.push(msg) },
          info() {},
        },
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
  return { vm, api, warnings, setHandler: (h: Handler) => { handler = h } }
}

test('a stale paged response landing after a filter reset is discarded', async (t) => {
  const { vm, api, setHandler } = setup(t)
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

test('does not request the same FAQ page again after a load fails', async (t) => {
  const { vm, api, setHandler } = setup(t)
  vm.scrollContainer = { scrollHeight: 600, clientHeight: 600 }
  setHandler(async () => { throw new Error('FAQ service unavailable') })

  await vm.loadEntries()
  assert.equal(api.listFAQEntries.mock.callCount(), 1)

  t.mock.timers.tick(350)
  await flush()
  assert.equal(api.listFAQEntries.mock.callCount(), 1)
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

test('editing an existing FAQ answer inline preserves order, allows self-trim, and honors cancel', (t) => {
  const { vm, warnings } = setup(t)
  vm.openEditor({ id: 1, standard_question: 'Q', answers: ['first', 'second', 'third', 'fourth', 'fifth'] })

  vm.startEditAnswer(2)
  assert.equal(vm.editingAnswerIndex, 2)
  assert.equal(vm.editingAnswerDraft, 'third')
  vm.editingAnswerDraft = 'discard me'
  vm.cancelEditAnswer()
  assert.equal(vm.editingAnswerIndex, null)
  assert.equal(vm.editingAnswerDraft, '')
  assert.deepEqual([...vm.editorForm.answers], ['first', 'second', 'third', 'fourth', 'fifth'])

  // Editing at the 5-answer cap updates in place without hitting the count limit.
  vm.startEditAnswer(2)
  vm.editingAnswerDraft = '  third updated  '
  assert.equal(vm.saveEditAnswer(), true)
  assert.deepEqual([...vm.editorForm.answers], ['first', 'second', 'third updated', 'fourth', 'fifth'])
  assert.equal(vm.editingAnswerIndex, null)

  // Saving the same answer with extra whitespace must not be treated as a duplicate.
  vm.startEditAnswer(2)
  vm.editingAnswerDraft = '  third updated  '
  assert.equal(vm.saveEditAnswer(), true)
  assert.deepEqual(warnings, [])
  assert.deepEqual([...vm.editorForm.answers], ['first', 'second', 'third updated', 'fourth', 'fifth'])
})

test('inline answer edit rejects blank and duplicate values without dropping the draft or saving', async (t) => {
  const { vm, api, warnings } = setup(t)
  vm.openEditor({ id: 1, standard_question: 'Q', answers: ['alpha', 'beta'] })
  vm.editorFormRef = { validate: async () => true }

  vm.startEditAnswer(1)
  vm.editingAnswerDraft = '   '
  await vm.handleSubmitEntry()
  assert.equal(api.updateFAQEntry.mock.callCount(), 0)
  assert.equal(vm.editingAnswerIndex, 1)
  assert.equal(vm.editingAnswerDraft, '   ')
  assert.equal(warnings.at(-1), 'knowledgeEditor.faq.answerEmpty')

  vm.editingAnswerDraft = ' alpha '
  await vm.handleSubmitEntry()
  assert.equal(api.updateFAQEntry.mock.callCount(), 0)
  assert.equal(vm.editingAnswerIndex, 1)
  assert.equal(vm.editingAnswerDraft, ' alpha ')
  assert.equal(warnings.at(-1), 'knowledgeEditor.faq.pendingInput')
  assert.deepEqual([...vm.editorForm.answers], ['alpha', 'beta'])
})

test('saving the entry directly commits an active inline answer edit in place', async (t) => {
  const { vm, api } = setup(t)
  vm.openEditor({ id: 7, standard_question: 'Q', answers: ['one', 'two', 'three'] })
  vm.editorFormRef = { validate: async () => true }

  vm.startEditAnswer(1)
  vm.editingAnswerDraft = '  two revised  '
  await vm.handleSubmitEntry()

  assert.equal(api.updateFAQEntry.mock.callCount(), 1)
  assert.deepEqual([...api.updateFAQEntry.mock.calls[0].arguments[2].answers], ['one', 'two revised', 'three'])
  assert.equal(vm.editingAnswerIndex, null)
})

test('removing or resetting answers keeps inline edit state consistent', (t) => {
  const { vm } = setup(t)
  vm.openEditor({ id: 1, standard_question: 'Q', answers: ['a', 'b', 'c'] })

  // Removing an earlier item keeps the edit attached to the same answer.
  vm.startEditAnswer(2)
  vm.editingAnswerDraft = 'c draft'
  vm.removeAnswer(0)
  assert.deepEqual([...vm.editorForm.answers], ['b', 'c'])
  assert.equal(vm.editingAnswerIndex, 1)
  assert.equal(vm.editingAnswerDraft, 'c draft')

  // Removing the edited item clears inline edit mode.
  vm.removeAnswer(1)
  assert.deepEqual([...vm.editorForm.answers], ['b'])
  assert.equal(vm.editingAnswerIndex, null)
  assert.equal(vm.editingAnswerDraft, '')

  // Reopening or closing the editor cancels any active inline edit.
  vm.startEditAnswer(0)
  vm.editingAnswerDraft = 'b draft'
  vm.openEditor({ id: 2, standard_question: 'Q2', answers: ['x'] })
  assert.equal(vm.editingAnswerIndex, null)
  assert.equal(vm.editingAnswerDraft, '')

  vm.startEditAnswer(0)
  vm.handleEditorClose()
  assert.equal(vm.editingAnswerIndex, null)
  assert.equal(vm.editingAnswerDraft, '')
})

test('answer assistant action sits in a footer row instead of overlaying the textarea', () => {
  const sfc = readFileSync(new URL('./FAQEntryManager.vue', import.meta.url), 'utf8')
  const footerMatch = sfc.match(/<div class="faq-answer-footer">[\s\S]*?<\/div>\s*<\/div>\s*<t-button/)
  assert.ok(footerMatch, 'expected AssistantActionButton inside .faq-answer-footer below the textarea')
  assert.match(footerMatch[0], /<AssistantActionButton[\s\S]*?class="faq-answer-action"/)
  const draftStyleMatch = sfc.match(/\.faq-answer-draft\s*\{[\s\S]*?\n\}/)
  assert.ok(draftStyleMatch, 'expected .faq-answer-draft style block')
  assert.doesNotMatch(draftStyleMatch[0], /position:\s*absolute/)
  assert.doesNotMatch(draftStyleMatch[0], /padding-bottom:\s*44px/)
})
