import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import * as pinia from 'pinia'
import { marked } from 'marked'
import { fixture, flush } from '../test-utils/vueFixture.ts'
import * as manualDraft from '../utils/manualKnowledgeDraft.ts'
import * as markdownEditing from '../utils/markdownEditing.ts'
import * as sidebarWidth from '../utils/sidebarWidth.ts'

function deferred<T = any>() {
  let resolve!: (value: T) => void
  let reject!: (error: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}
function detail(id: string) {
  return { data: { id, knowledge_base_id: 'kb', title: `Title ${id}`, parse_status: 'draft',
    metadata: { content: `Content ${id}`, status: 'draft', updated_at: `Time ${id}` }, tags: [{ id: `tag-${id}` }] } }
}
function setup(t: TestContext, api: Record<string, unknown> = {}, ensure = async () => {}) {
  const f = fixture(t)
  pinia.setActivePinia(pinia.createPinia())
  const { useUIStore } = f.evaluate(readFileSync(new URL('../stores/ui.ts', import.meta.url), 'utf8'), {
    pinia, '../utils/sidebarWidth': sidebarWidth,
  })
  const ui = useUIStore()
  const messages: string[] = []
  const writes: any[] = []
  const page = f.component(new URL('./manual-knowledge-editor.vue', import.meta.url), {
    marked: { marked },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { DialogPlugin: { confirm: () => ({ destroy() {} }) }, MessagePlugin: {
      success: (s: string) => messages.push(s), error: (s: string) => messages.push(s), warning: (s: string) => messages.push(s),
    } },
    '@/utils/unsavedChanges': { registerUnsavedChanges: () => () => {} },
    '@/stores/ui': { useUIStore: () => ui },
    '@/utils/manualKnowledgeDraft': manualDraft,
    '@/api/knowledge-base': {
      getKnowledgeDetails: async (id: string) => detail(id),
      updateManualKnowledge: async (id: string, payload: unknown) => { writes.push({ id, payload }); return { success: true } },
      ...api,
    },
    '@/stores/uploadConfirm': { useUploadConfirmStore: () => ({}) },
    '@/stores/organization': { useOrganizationStore: () => ({ sharedKnowledgeBases: [] }) },
    '@/stores/chatResources': { useChatResourcesStore: () => ({
      ensureKnowledgeBases: ensure, rawKnowledgeBases: [{ id: 'kb', name: 'Documents', type: 'document' }],
    }) },
    '@/utils/security': { sanitizeHTML: (s: string) => s, safeMarkdownToHTML: (s: string) => s, hydrateProtectedFileImages: async () => {} },
    '@/utils/markdownEditing': markdownEditing,
  })
  async function open(id: string) {
    ui.openManualEditor({ mode: 'edit', knowledgeId: id, kbId: 'kb' })
    await flush()
  }
  async function hide() { ui.closeManualEditor(); await flush() }
  return { ...page, ui, messages, writes, open, hide }
}

test('formatting a loaded draft uses textarea offsets without changing untouched content', async t => {
  const draft = detail('a')
  draft.data.metadata.content = 'Project notes\r\nReview the release today.'
  const p = setup(t, { getKnowledgeDetails: async () => draft })
  await p.open('a')
  assert.equal(p.vm.form.content, draft.data.metadata.content)
  assert.equal(p.vm.isDirty(), false)

  const start = 'Project notes\nReview the '.length
  p.vm.setSelectionRange(start, start + 'release'.length)
  p.vm.wrapSelection('**', '**', 'placeholder')
  assert.equal(p.vm.form.content, 'Project notes\nReview the **release** today.')
  assert.equal(p.vm.selectionRange.start, start + 2)
  assert.equal(p.vm.selectionRange.end, start + 2 + 'release'.length)
})

test('a seeded draft starts at the textarea end even with mixed line endings', async t => {
  const p = setup(t)
  p.ui.openManualEditor({ mode: 'create', kbId: 'kb', content: 'One\rTwo\r\nThree' })
  await flush()
  assert.equal(p.vm.selectionRange.start, 'One\nTwo\nThree'.length)
  p.vm.applyHeading(2)
  assert.equal(p.vm.form.content, 'One\nTwo\n## Three')
})

test('a late document response cannot replace the current document then save its content to the wrong ID', async t => {
  const old = deferred()
  const p = setup(t, { getKnowledgeDetails: (id: string) => id === 'a' ? old.promise : Promise.resolve(detail(id)) })
  await p.open('a')
  await p.hide()
  await p.open('b')
  assert.equal(p.vm.form.content, 'Content b')
  old.resolve(detail('a'))
  await flush()
  const displayed = { title: p.vm.form.title, updated: p.vm.lastUpdatedAt }
  await p.vm.handleSave('draft')
  assert.equal(p.writes[0].id, 'b')
  assert.equal(p.writes[0].payload.content, 'Content b')
  assert.deepEqual([...p.writes[0].payload.tag_ids], ['tag-b'])
  assert.deepEqual(displayed, { title: 'Title b', updated: 'Time b' })
})

for (const outcome of ['success', 'failure'] as const) {
  test(`an old ${outcome} cannot unlock a new document still loading`, async t => {
    const a = deferred(), b = deferred()
    const p = setup(t, { getKnowledgeDetails: (id: string) => id === 'a' ? a.promise : b.promise })
    await p.open('a')
    await p.hide()
    await p.open('b')
    if (outcome === 'success') a.resolve(detail('a'))
    else a.reject(new Error('Old load failed'))
    await flush()
    assert.equal(p.vm.initialLoaded, false)
    assert.equal(p.vm.contentLoading, true)
    assert.deepEqual(p.messages, [])
    b.resolve(detail('b'))
    await flush()
    assert.equal(p.vm.initialLoaded, true)
    assert.equal(p.vm.form.content, 'Content b')
  })
}

test('a slow knowledge-base list from a closed visit cannot restart document loading', async t => {
  const old = deferred()
  let lists = 0
  const ids: string[] = []
  const p = setup(t, { getKnowledgeDetails: async (id: string) => { ids.push(id); return detail(id) } },
    () => ++lists === 1 ? old.promise : Promise.resolve())
  await p.open('a')
  await p.hide()
  await p.open('b')
  p.vm.form.content = 'Unsaved B changes'
  old.resolve(undefined)
  await flush()
  assert.deepEqual(ids, ['b'])
  assert.equal(p.vm.form.content, 'Unsaved B changes')
  assert.equal(p.vm.isDirty(), true)
})

test('A to B to A rejects the first visit response even with the same document ID', async t => {
  const old = deferred()
  let aCalls = 0
  const p = setup(t, { getKnowledgeDetails: (id: string) => id === 'a' && ++aCalls === 1 ? old.promise : Promise.resolve(detail(id)) })
  await p.open('a'); await p.hide(); await p.open('b'); await p.hide(); await p.open('a')
  p.vm.form.content = 'Latest A draft'
  old.resolve(detail('a'))
  await flush()
  assert.equal(p.vm.form.content, 'Latest A draft')
  assert.equal(p.vm.isDirty(), true)
})

test('unmount ignores pending content reads and their errors', async t => {
  const request = deferred()
  const p = setup(t, { getKnowledgeDetails: () => request.promise })
  await p.open('a')
  p.close()
  request.reject(new Error('Unmounted request'))
  await flush()
  assert.deepEqual(p.messages, [])
  assert.equal(p.vm.initialLoaded, false)
})

test('a late edit read cannot overwrite a new manual draft seeded from chat', async t => {
  const request = deferred()
  const p = setup(t, { getKnowledgeDetails: () => request.promise })
  await p.open('a')
  await p.hide()
  p.ui.openManualEditor({ mode: 'create', kbId: 'kb', title: 'Chat answer', content: 'Saved chat answer' })
  await flush()
  p.vm.form.content = 'Edited chat answer'
  request.resolve(detail('a'))
  await flush()
  assert.equal(p.vm.currentKnowledgeId, null)
  assert.equal(p.vm.form.title, 'Chat answer')
  assert.equal(p.vm.form.content, 'Edited chat answer')
  assert.equal(p.vm.isDirty(), true)
})

test('a closed load cannot mark the hidden editor initialized', async t => {
  const request = deferred()
  const p = setup(t, { getKnowledgeDetails: () => request.promise })
  await p.open('a')
  await p.hide()
  request.resolve(detail('a'))
  await flush()
  assert.equal(p.vm.initialLoaded, false)
  assert.equal(p.vm.form.content, '')
  assert.equal(p.vm.contentLoading, false)
})

test('a current detail error is still reported', async t => {
  const p = setup(t, { getKnowledgeDetails: async () => { throw new Error('Current failure') } })
  await p.open('a')
  assert.deepEqual(p.messages, ['manualEditor.error.fetchDetailFailed'])
  assert.equal(p.vm.contentLoading, false)
})

const screenshot = { name: 'screen.png', type: 'image/png', size: 100 } as File

test('pasting a screenshot uploads it to the current document and saves a short reference', async t => {
  const uploads: any[] = []
  const p = setup(t, { uploadManualImage: async (id: string, file: File) => {
    uploads.push({ id, file }); return { success: true, data: { url: 'resource://image' } }
  } })
  await p.open('a')
  p.vm.textareaEl = { selectionStart: 8, selectionEnd: 9, focus() {}, setSelectionRange() {} }
  let prevented = false
  p.vm.handleImagePaste({ clipboardData: { files: [screenshot] }, preventDefault() { prevented = true } })
  await flush()
  assert.equal(prevented, true)
  assert.equal(uploads[0].id, 'a')
  assert.equal(uploads[0].file, screenshot)
  assert.equal(p.vm.form.content, 'Content ![manualEditor.placeholders.imageAlt](resource://image)')
  await p.vm.handleSave('draft')
  assert.equal(p.writes[0].payload.content, 'Content ![manualEditor.placeholders.imageAlt](resource://image)')
})

test('uploading into an unsaved draft requires saving it first and preserves content', async t => {
  const p = setup(t)
  p.ui.openManualEditor({ mode: 'create', kbId: 'kb', title: 'Manual', content: 'Steps' })
  await flush()
  await p.vm.uploadImages([screenshot])
  assert.deepEqual(p.messages, ['manualEditor.images.saveFirst'])
  assert.equal(p.vm.form.content, 'Steps')
})

test('a pending upload cannot insert into another visit or clear its upload state', async t => {
  const a = deferred(), b = deferred()
  const p = setup(t, { uploadManualImage: (id: string) => id === 'a' ? a.promise : b.promise })
  await p.open('a')
  const first = p.vm.uploadImages([screenshot])
  await p.hide(); await p.open('b')
  const second = p.vm.uploadImages([screenshot])
  a.resolve({ success: true, data: { url: 'resource://a' } })
  await first
  assert.equal(p.vm.form.content, 'Content b')
  assert.equal(p.vm.imageUploading, true)
  b.resolve({ success: true, data: { url: 'resource://b' } })
  await second
  assert.equal(p.vm.imageUploading, false)
  assert.ok(p.vm.form.content.includes('resource://b'))
  assert.ok(!p.vm.form.content.includes('resource://a'))
})

test('a failed image upload preserves the selected text and permits retry', async t => {
  const p = setup(t, { uploadManualImage: async () => { throw new Error('Storage full') } })
  await p.open('a')
  await p.vm.uploadImages([screenshot])
  assert.equal(p.vm.form.content, 'Content a')
  assert.equal(p.vm.imageUploading, false)
  assert.deepEqual(p.messages, ['Storage full'])
})

test('ordinary text paste is left to the textarea and oversized images never reach the API', async t => {
  const p = setup(t)
  await p.open('a')
  p.vm.handleImagePaste({ clipboardData: { files: [] }, preventDefault() { assert.fail('text paste prevented') } })
  await p.vm.uploadImages([{ ...screenshot, size: 11 * 1024 * 1024 }])
  assert.deepEqual(p.messages, ['manualEditor.images.invalid'])
  assert.equal(p.vm.form.content, 'Content a')
})


test('a multi-image upload retains earlier successful images if a later upload fails', async t => {
  let count = 0
  const p = setup(t, { uploadManualImage: async () => {
    if (++count === 2) throw new Error('Storage full')
    return { success: true, data: { url: 'resource://first' } }
  } })
  await p.open('a')
  await p.vm.uploadImages([screenshot, screenshot])
  assert.ok(p.vm.form.content.includes('resource://first'))
  assert.equal(p.vm.imageUploading, false)
  assert.deepEqual(p.messages, ['Storage full'])
})
