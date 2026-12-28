import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import { createPinia } from 'pinia'
import { useUploadConfirmStore } from '../../stores/uploadConfirm.ts'
import * as imageProcessing from '../../utils/imageProcessingConfig.ts'
import * as stall from '../../utils/knowledgeProcessingStall.ts'
import { change, fixture, flush } from '../../test-utils/vueFixture.ts'

async function setup(t: TestContext, translate = (key: string, _params?: unknown) => key, upload?: ReturnType<typeof useUploadConfirmStore>) {
  const f = fixture(t)
  const reparseKnowledge = t.mock.fn()
  const route = vue.reactive({ params: { kbId: 'kb' }, query: {} })
  const hook = {
    cardList: vue.ref([{ id: 'doc', parse_status: 'completed' }]), total: vue.ref(1), moreIndex: vue.ref(-1),
    details: vue.reactive({ id: 'doc' }), getKnowled: t.mock.fn(async (_query?: { page: number }, _kbId?: string) => {}),
    getCardDetails: t.mock.fn(), getfDetails() {}, onVisibleChange() {},
  }
  const listKnowledgeFolders = t.mock.fn(async (_id: string) => ({ data: { folders: [] } }))
  const batchQueryKnowledge = t.mock.fn(async (query: string, _kbId?: string) => {
    const ids = new URLSearchParams(query).getAll('ids')
    return { success: true, data: hook.cardList.value.filter(card => ids.includes(card.id)).map(card => ({ ...card })) }
  })
  const getKnowledgeDetails = t.mock.fn(async (id: string): Promise<any> => ({
    success: true, data: { id, knowledge_base_id: 'kb', file_name: '使用说明.pdf' },
  }))
  const open = t.mock.fn(async (_options: any) => ({}))
  const confirm = { visible: false, mode: 'file', open, rejectConfirm: t.mock.fn() }
  const createKnowledgeFromURL = t.mock.fn(async (_kb: string, _data: any) => ({ success: true }))
  const fetchKnowledgeBaseById = t.mock.fn(async (_id: string, _force: boolean) => ({ id: 'kb', type: 'document' }))
  let settle: () => void = () => {}
  const waitForKnowledgeDeletion = t.mock.fn((_ids: string[]) => new Promise<string>((resolve) => {
    settle = () => resolve('completed')
  }))
  const page = f.component(new URL('./KnowledgeBase.vue', import.meta.url), {
    'vue-router': { useRoute: () => route, useRouter: () => ({ replace() {} }) },
    'vue-i18n': { useI18n: () => ({ t: translate }) },
    'tdesign-vue-next': { MessagePlugin: { success() {}, error() {}, info() {}, warning() {} } },
    '@/hooks/useKnowledgeBase': () => hook,
    '@/stores/ui': { useUIStore: () => ({ clearSelectedTagIds() {} }) },
    '@/stores/organization': { useOrganizationStore: () => ({ sharedKnowledgeBases: [], getKBPermission: () => 'owner' }) },
    '@/stores/auth': { useAuthStore: () => ({ hasRole: () => true }) },
    '@/stores/chatResources': { useChatResourcesStore: () => ({
      fetchKnowledgeBaseById, rawKnowledgeBases: [], async ensureKnowledgeBases() {},
    }) },
    '@/stores/editorResources': { useEditorResourcesStore: () => ({ parserEngines: [], async ensureParserEngines() {} }) },
    '@/stores/uploadConfirm': { useUploadConfirmStore: () => upload ?? confirm },
    '@/stores/uploadTasks': { useUploadTasksStore: () => ({}) },
    '@/hooks/useMarqueeSelect': { useMarqueeSelect: () => ({}) },
    '@/composables/useAssistantPageContext': { useAssistantPageContext() {} },
    '@/utils/kbPermission': { permissionCanEditKB: () => true, permissionCanManageKB: () => true },
    '@/utils/knowledgeDeletion': { waitForKnowledgeDeletion }, '@/utils/knowledgeTrace': {},
    '@/utils/knowledgeProcessingStall': stall, '@/api/wiki': {}, '@/api/knowledge-base': {},
    '@/api/knowledge-base/index': {
      reparseKnowledge,
      listKnowledgeFolders, listKnowledgeTags: async () => ({ data: { data: [], total: 0 } }),
      batchReparseKnowledge: async () => ({ success: true }),
      batchQueryKnowledge, getKnowledgeDetails, createKnowledgeFromURL,
    },
  })
  await flush()
  page.vm.isCardDetails = true
  hook.getKnowled.mock.resetCalls()
  listKnowledgeFolders.mock.resetCalls()
  fetchKnowledgeBaseById.mock.resetCalls()
  return {
    ...f, ...page, route, hook, listKnowledgeFolders, fetchKnowledgeBaseById, waitForKnowledgeDeletion, batchQueryKnowledge,
    open, getKnowledgeDetails, confirm, createKnowledgeFromURL,
    settleDeletion: () => settle(),
    reparseKnowledge,
  }
}

test('single-document reparse skips Wiki once without saving the choice in process_config', async t => {
  const upload = useUploadConfirmStore(createPinia())
  const f = await setup(t, undefined, upload)
  const { vm: dialog } = f.component(new URL('./components/UploadConfirmDialog.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': {}, '@/utils/files': {}, '../utils/uploadSources': {}, '@/utils/imageAttrDisplay': {},
    '@/stores/chatResources': { useChatResourcesStore: () => ({}) },
    '@/stores/editorResources': { useEditorResourcesStore: () => ({}) },
    '@/stores/ui': { useUIStore: () => ({}) },
    '@/utils/imageProcessingConfig': imageProcessing,
    '@/api/knowledge-base': { mergeImageActions: () => ({ ocr: { on: [] } }) },
  }, { visible: false, kbInfo: null, onConfirm: upload.resolveConfirm })

  const kb = { id: 'kb', type: 'document', indexing_strategy: { wiki_enabled: true } }
  const doc = { id: 'doc', knowledge_base_id: 'kb', metadata: { process_overrides: { summary_enabled: false } } }
  f.fetchKnowledgeBaseById.mock.mockImplementation(async () => kb)
  f.getKnowledgeDetails.mock.mockImplementation(async () => ({ success: true, data: doc }))
  for (const skip of [true, false]) {
    const pending = f.vm.confirmRebuildKnowledge(0, doc)
    await flush()
    const { visible, mode, kbInfo, reparse } = upload
    assert.equal(visible, true)
    Object.assign(dialog.$.props, { visible, mode, kbInfo, reparsePreview: reparse })
    await vue.nextTick()
    assert.equal(dialog.generateWiki, true)
    dialog.generateWiki = false
    if (!skip) {
      dialog.resetProcessSettings()
      assert.equal(dialog.generateWiki, true)
    }
    dialog.handleConfirm()
    dialog.$.props.visible = false
    await pending
    const [id, body] = f.reparseKnowledge.mock.calls.at(-1)!.arguments
    assert.equal(id, 'doc')
    assert.equal(body.skip_wiki, skip || undefined)
    if (skip) assert.equal(body.process_config, undefined)
    else assert.deepEqual(JSON.parse(JSON.stringify(body.process_config)), {})
  }
  dialog.$.props.kbInfo = { indexing_strategy: { wiki_enabled: true }, wiki_config: { auto_generate: false } }
  dialog.$.props.visible = true
  await vue.nextTick()
  assert.equal(dialog.generateWiki, false)
  assert.equal(dialog.canGenerateWiki, false)
  dialog.resetProcessSettings()
  assert.equal(dialog.generateWiki, false)
})

test('batch assistant actions include only explicitly selected IDs and disable single-document comparison', async t => {
  const f = await setup(t, (key, params) => JSON.stringify({ key, params }))
  f.hook.cardList.value = ['selected-a', 'selected-b', 'unselected'].map(id => ({ id, parse_status: 'completed' }))
  await flush()
  f.vm.selectedIds = new Set(['selected-a', 'selected-b'])
  const actions = f.vm.selectedDocumentAssistantActions
  for (const action of actions) {
    const params = JSON.parse(action.query).params
    assert.equal(params.kb, 'kb')
    assert.deepEqual(JSON.parse(params.ids), ['selected-a', 'selected-b'])
  }
  assert.equal(actions.find((action: any) => action.key === 'compare').disabled, false)
  f.vm.selectedIds = new Set(['selected-a'])
  assert.equal(f.vm.selectedDocumentAssistantActions.find((action: any) => action.key === 'compare').disabled, true)
  assert.deepEqual(JSON.parse(JSON.parse(actions[0].query).params.ids), ['selected-a', 'selected-b'])
})

test('refreshes files and folders for the open KB and ignores unrelated areas and KBs', async t => {
  const f = await setup(t)
  f.emit(change('knowledge.create_manual', { knowledge_base_id: ['other'] }))
  f.emit(change('agent.create'))
  t.mock.timers.tick(300)
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
  f.emit(change('knowledge.create_manual', { knowledge_base_id: ['kb'] }))
  f.emit(change('knowledge.rename_folder', { knowledge_base_id: ['kb'] }))
  t.mock.timers.tick(300)
  await flush()
  assert.equal(f.hook.getKnowled.mock.callCount(), 1)
  assert.equal(f.listKnowledgeFolders.mock.callCount(), 1)
  assert.equal(f.listKnowledgeFolders.mock.calls[0].arguments[0], 'kb')
  assert.equal(f.hook.getCardDetails.mock.callCount(), 0)
})

test('reloads KB metadata with force without adding file requests beyond the existing loader', async t => {
  const f = await setup(t)
  await f.vm.loadKnowledgeBaseInfo('kb', true)
  await flush()
  const fileRequests = f.hook.getKnowled.mock.callCount()
  f.hook.getKnowled.mock.resetCalls()
  f.fetchKnowledgeBaseById.mock.resetCalls()
  f.emit(change('knowledge_base.generate_profile', { knowledge_base_id: ['kb'] }))
  t.mock.timers.tick(300)
  await flush()
  assert.deepEqual(Array.from(f.fetchKnowledgeBaseById.mock.calls[0].arguments), ['kb', true])
  assert.equal(f.fetchKnowledgeBaseById.mock.callCount(), 1)
  assert.equal(f.hook.getKnowled.mock.callCount(), fileRequests)
})

for (const operation of ['knowledge.update', 'knowledge.reparse', 'knowledge.cancel_parse', 'chunk.update', 'chunk.revert']) {
  test(`refreshes the open document on ${operation}`, async t => {
    const f = await setup(t)
    f.emit(change(operation, { knowledge_id: ['doc'] }))
    t.mock.timers.tick(300)
    await flush()
    assert.equal(f.hook.getCardDetails.mock.callCount(), 1)
    assert.deepEqual(structuredClone(f.hook.getCardDetails.mock.calls[0].arguments[0]), { id: 'doc' })
    assert.equal(f.hook.getKnowled.mock.callCount(), 1)
    assert.equal(f.vm.isCardDetails, true)
  })
}

test('ignores chunk changes in another document outside this knowledge base', async t => {
  const f = await setup(t)
  f.emit(change('chunk.update', { knowledge_id: ['other-doc'] }))
  t.mock.timers.tick(300)
  assert.equal(f.hook.getCardDetails.mock.callCount(), 0)
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
})

test('closes a deleted drawer even when the same burst includes an update', async t => {
  const f = await setup(t)
  f.emit(change('knowledge.update', { knowledge_id: ['doc'] }))
  f.emit(change('knowledge.batch_delete', { knowledge_base_id: ['kb'], knowledge_id: ['doc'] }))
  t.mock.timers.tick(300)
  assert.equal(f.vm.isCardDetails, false)
  assert.equal(f.hook.getCardDetails.mock.callCount(), 0)
})

test('refreshes ID-only changes outside the loaded page without refreshing an unrelated drawer', async t => {
  const f = await setup(t)
  f.emit(change('knowledge.delete', { knowledge_id: ['unloaded-doc'] }))
  t.mock.timers.tick(300)
  assert.equal(f.hook.getKnowled.mock.callCount(), 1)
  assert.equal(f.hook.getCardDetails.mock.callCount(), 0)
  assert.equal(f.vm.isCardDetails, true)
})

test('reloads the list again once a delete the assistant started has finished', async t => {
  const f = await setup(t)
  f.emit(change('knowledge.delete', { knowledge_id: ['doc'] }))
  t.mock.timers.tick(300)
  await flush()
  assert.equal(f.vm.isCardDetails, false)
  assert.equal(f.hook.getKnowled.mock.callCount(), 1)
  assert.deepEqual(Array.from(f.waitForKnowledgeDeletion.mock.calls[0].arguments[0] as string[]), ['doc'])
  f.settleDeletion()
  await flush()
  assert.equal(f.hook.getKnowled.mock.callCount(), 2)
})

test('uses the current route when a queued change fires', async t => {
  const f = await setup(t)
  f.emit(change('knowledge.create_manual', { knowledge_base_id: ['kb'] }))
  f.route.params.kbId = 'other'
  await flush()
  f.hook.getKnowled.mock.resetCalls()
  f.vm.isCardDetails = false
  t.mock.timers.tick(300)
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
})

test('batch reparse preserves loaded pages and updates statuses without reloading the list', async t => {
  const f = await setup(t)
  f.hook.cardList.value = Array.from({ length: 70 }, (_, i) => ({ id: `doc-${i}`, parse_status: 'completed' }))
  await flush()
  const cards = f.hook.cardList.value
  f.vm.selectedIds = new Set(['doc-69'])
  await f.vm.confirmBatchReparse()
  await flush()
  assert.equal(cards[69].parse_status, 'pending')
  t.mock.timers.tick(1500)
  await flush()
  assert.equal(f.vm.pendingReparseAck.has('doc-69'), false)
  assert.equal(f.batchQueryKnowledge.mock.calls[0].arguments[0], 'ids=doc-69')
  assert.equal(f.batchQueryKnowledge.mock.calls[0].arguments[1], 'kb')
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
  assert.equal(f.hook.cardList.value, cards)
  assert.equal(cards.length, 70)
  assert.equal(f.vm.docListLoading, false)
})

test('an older batch acknowledgement timeout does not clear a newer batch', async t => {
  const f = await setup(t)
  f.hook.cardList.value = [
    { id: 'older', parse_status: 'completed' },
    { id: 'newer', parse_status: 'completed' },
  ]
  f.batchQueryKnowledge.mock.mockImplementation(async (query: string) => ({
    success: true,
    data: new URLSearchParams(query).getAll('ids').map(id => ({ id, parse_status: 'completed' })),
  }))
  f.vm.selectedIds = new Set(['older'])
  await f.vm.confirmBatchReparse()
  await flush()
  for (let i = 0; i < 15; i++) {
    t.mock.timers.tick(400)
    await flush()
  }
  f.vm.selectedIds = new Set(['newer'])
  await f.vm.confirmBatchReparse()
  await flush()
  for (let i = 0; i < 15; i++) {
    t.mock.timers.tick(400)
    await flush()
  }
  assert.equal(f.vm.pendingReparseAck.has('older'), false)
  assert.equal(f.vm.pendingReparseAck.has('newer'), true)
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
})

test('batch acknowledgement waits stop once their own IDs are acknowledged', async t => {
  const f = await setup(t)
  f.hook.cardList.value = [
    { id: 'older', parse_status: 'completed' },
    { id: 'newer', parse_status: 'completed' },
  ]
  f.batchQueryKnowledge.mock.mockImplementation(async () => ({
    success: true,
    data: [
      { id: 'older', parse_status: 'processing' },
      { id: 'newer', parse_status: 'completed' },
    ],
  }))
  f.vm.selectedIds = new Set(['older', 'newer'])
  await f.vm.confirmBatchReparse()
  await flush()
  assert.equal(f.vm.pendingReparseAck.has('older'), true)
  assert.equal(f.vm.pendingReparseAck.has('newer'), true)
  t.mock.timers.tick(1500)
  await flush()
  assert.equal(f.vm.pendingReparseAck.has('older'), false)
  assert.equal(f.vm.pendingReparseAck.has('newer'), true)
  assert.equal(f.hook.cardList.value[0].parse_status, 'processing')
  assert.equal(f.hook.cardList.value[1].parse_status, 'pending')
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
})

test('accepts a rebuild completed between polls after the bounded acknowledgement window', async t => {
  const f = await setup(t)
  f.hook.cardList.value = [{ id: 'doc', parse_status: 'completed' }]
  f.batchQueryKnowledge.mock.mockImplementation(async () => ({
    success: true, data: [{ id: 'doc', parse_status: 'completed' }],
  }))
  f.vm.selectedIds = new Set(['doc'])
  await f.vm.confirmBatchReparse()
  await flush()
  for (let i = 0; i < 29; i++) {
    t.mock.timers.tick(400)
    await flush()
  }
  assert.equal(f.hook.cardList.value[0].parse_status, 'pending')
  t.mock.timers.tick(400)
  await flush()
  assert.equal(f.vm.pendingReparseAck.has('doc'), false)
  t.mock.timers.tick(1500)
  await flush()
  assert.equal(f.hook.cardList.value[0].parse_status, 'completed')
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
})

test('a pending rebuild does not reload another folder or KB after navigation or unmount', async t => {
  const f = await setup(t)
  f.hook.cardList.value = [{ id: 'doc', parse_status: 'completed' }]
  f.vm.selectedIds = new Set(['doc'])
  await f.vm.confirmBatchReparse()
  await flush()
  f.vm.selectedFolderPath = '/other-folder'
  await flush()
  f.route.params.kbId = 'other'
  await flush()
  f.hook.getKnowled.mock.resetCalls()
  for (let i = 0; i < 5; i++) {
    t.mock.timers.tick(400)
    await flush()
  }
  f.close()
  for (let i = 0; i < 30; i++) {
    t.mock.timers.tick(400)
    await flush()
  }
  assert.equal(f.hook.getKnowled.mock.callCount(), 0)
})


test('loads more documents without a scroll event when the viewport is not filled', async t => {
  const f = await setup(t)
  f.vm.docListLoading = true
  f.vm.knowledgeScroll = { scrollTop: 0, scrollHeight: 1800, clientHeight: 1800 }
  f.hook.cardList.value = Array.from({ length: 35 }, (_, id) => ({ id: String(id), parse_status: 'completed' }))
  f.hook.total.value = 75
  f.hook.getKnowled.mock.mockImplementation(async () => {
    const start = f.hook.cardList.value.length
    f.hook.cardList.value.push(...Array.from({ length: Math.min(35, 75 - start) }, (_, id) => ({
      id: String(start + id), parse_status: 'completed',
    })))
  })
  f.vm.docListLoading = false
  await flush()
  assert.deepEqual(f.hook.getKnowled.mock.calls.map(call => call.arguments[0]?.page), [2, 3])

  f.vm.handleScroll()
  await flush()
  assert.equal(f.hook.getKnowled.mock.callCount(), 2)
})


test('does not loop on an empty page and retries the same page on scroll', async t => {
  const f = await setup(t)
  f.vm.docListLoading = true
  f.vm.knowledgeScroll = { scrollTop: 0, scrollHeight: 1800, clientHeight: 1800 }
  f.hook.total.value = 75
  f.vm.docListLoading = false
  await flush()
  assert.deepEqual(f.hook.getKnowled.mock.calls.map(call => call.arguments[0]?.page), [2])

  f.vm.handleScroll()
  f.vm.handleScroll()
  await flush()
  assert.deepEqual(f.hook.getKnowled.mock.calls.map(call => call.arguments[0]?.page), [2, 2])
})

test('reparse only uses fresh document choices and current knowledge base settings', async t => {
  const f = await setup(t)
  const card = { id: 'doc', metadata: { process_overrides: { enable_multimodel: true } } }
  await f.vm.confirmRebuildKnowledge(0, card)
  assert.deepEqual(Array.from(f.fetchKnowledgeBaseById.mock.calls[0].arguments), ['kb', true])
  const { reparse } = f.open.mock.calls[0].arguments[0]
  assert.equal(reparse.fileName, '使用说明.pdf')
  assert.equal(reparse.processOverrides, undefined)
  for (const status of [401, 403, 404, 410]) {
    f.getKnowledgeDetails.mock.mockImplementationOnce(async () => { throw new Error(String(status)) })
    await f.vm.confirmRebuildKnowledge(0, card)
  }
  assert.equal(f.open.mock.callCount(), 1)
})

test('a late reparse response cannot replace a newer choice or follow a KB switch', async t => {
  const f = await setup(t)
  let finish!: (data: any) => void
  const delayed = () => new Promise<any>(resolve => { finish = resolve })
  const reply = { success: true, data: { id: 'old', knowledge_base_id: 'kb' } }
  f.getKnowledgeDetails.mock.mockImplementationOnce(delayed)
  const old = f.vm.confirmRebuildKnowledge(0, { id: 'old' })
  await f.vm.confirmRebuildKnowledge(1, { id: 'new' })
  finish(reply)
  await old
  assert.equal(f.open.mock.calls[0].arguments[0].reparse.knowledgeId, 'new')
  f.getKnowledgeDetails.mock.mockImplementationOnce(delayed)
  const stale = f.vm.confirmRebuildKnowledge(0, { id: 'old' })
  f.route.params.kbId = 'other'
  await flush()
  finish(reply)
  await stale
  assert.equal(f.open.mock.callCount(), 1)
})

test('switching knowledge bases cancels a pending document confirmation', async t => {
  const f = await setup(t)
  f.confirm.visible = true
  f.route.params.kbId = 'other'
  await flush()
  assert.equal(f.confirm.rejectConfirm.mock.callCount(), 1)
})

test('a confirmed URL batch keeps the original KB across navigation', async t => {
  const f = await setup(t)
  f.createKnowledgeFromURL.mock.mockImplementationOnce(async () => {
    f.route.params.kbId = 'other'
    return { success: true }
  })
  await f.vm.handleUploadConfirmResult({ mode: 'file', urls: ['https://example.org/a', 'https://example.org/b'] })
  assert.deepEqual(f.createKnowledgeFromURL.mock.calls.map(call => call.arguments[0]), ['kb', 'kb'])
})
