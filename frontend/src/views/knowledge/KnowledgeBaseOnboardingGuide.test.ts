import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import * as stall from '../../utils/knowledgeProcessingStall.ts'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

// The kbDetail onboarding guide opens with "the knowledge base is still empty",
// so it must fire only for a base with no documents anywhere — not for a root
// folder view that merely has no direct documents because everything lives in
// sub-folders. The gate is the folder tree's recursive total.

async function setup(t: TestContext, tree: unknown) {
  const f = fixture(t)
  const route = vue.reactive({ params: { kbId: 'kb' }, query: {} })
  const hook = {
    cardList: vue.ref<any[]>([]), total: vue.ref(0), moreIndex: vue.ref(-1),
    details: vue.reactive({ id: 'doc' }), getKnowled: t.mock.fn(async () => {}),
    getCardDetails: t.mock.fn(), getfDetails() {}, onVisibleChange() {},
  }
  const listKnowledgeFolders = t.mock.fn(async (_id: string) => ({ data: tree }))
  const fetchKnowledgeBaseById = t.mock.fn(async (_id: string, _force: boolean) => ({ id: 'kb', type: 'document' }))
  const page = f.component(new URL('./KnowledgeBase.vue', import.meta.url), {
    'vue-router': { useRoute: () => route, useRouter: () => ({ replace() {} }) },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: {} },
    '@/hooks/useKnowledgeBase': () => hook,
    '@/stores/ui': { useUIStore: () => ({ clearSelectedTagIds() {} }) },
    '@/stores/organization': { useOrganizationStore: () => ({ sharedKnowledgeBases: [], getKBPermission: () => 'owner' }) },
    '@/stores/auth': { useAuthStore: () => ({ hasRole: () => true }) },
    '@/stores/chatResources': { useChatResourcesStore: () => ({
      fetchKnowledgeBaseById, rawKnowledgeBases: [], async ensureKnowledgeBases() {},
    }) },
    '@/stores/editorResources': { useEditorResourcesStore: () => ({ parserEngines: [], async ensureParserEngines() {} }) },
    '@/stores/uploadConfirm': { useUploadConfirmStore: () => ({}) },
    '@/stores/uploadTasks': { useUploadTasksStore: () => ({}) },
    '@/hooks/useMarqueeSelect': { useMarqueeSelect: () => ({}) },
    '@/composables/useAssistantPageContext': { useAssistantPageContext() {} },
    '@/utils/kbPermission': { permissionCanEditKB: () => true },
    '@/utils/knowledgeDeletion': {}, '@/utils/knowledgeTrace': {},
    '@/utils/knowledgeProcessingStall': stall, '@/api/wiki': {}, '@/api/knowledge-base': {},
    '@/api/knowledge-base/index': { listKnowledgeFolders, listKnowledgeTags: async () => ({ data: { data: [], total: 0 } }) },
  })
  await flush()
  return { ...f, ...page, hook, listKnowledgeFolders }
}

test('a base whose documents live in sub-folders gets no empty-base guide', async t => {
  const f = await setup(t, {
    root_document_count: 0,
    total_document_count: 182,
    folders: [{ path: '1. 资料1101', name: '1. 资料1101', document_count: 0, total_count: 182 }],
  })
  // The root list really is empty and the page already says why; the guide
  // must not contradict it by calling the whole base empty.
  assert.equal(f.vm.folderEmptyState, 'subfolders')
  assert.equal(f.vm.showKbDetailContextualGuide, false)
})

test('an empty list with no loaded tree cannot prove the base empty', async t => {
  const f = await setup(t, null)
  assert.equal(f.vm.folderTree, null)
  assert.equal(f.vm.showKbDetailContextualGuide, false)
})

test('a base with no documents anywhere still gets the onboarding guide', async t => {
  const f = await setup(t, { root_document_count: 0, total_document_count: 0, folders: [] })
  assert.equal(f.vm.showKbDetailContextualGuide, true)
})
