import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'
import { change, fixture, flush } from '../../../test-utils/vueFixture.ts'

type Tag = { id: string; name: string; seq_id?: number }
type TagResponse = { data: { data: Tag[]; total: number } }
type TagQuery = { page: number; page_size: number; keyword?: string }

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: Error) => void
  const promise = new Promise<T>((accept, fail) => { resolve = accept; reject = fail })
  return { promise, resolve, reject }
}

const tag = (id: string, name = id, seq_id = 1): Tag => ({ id, name, seq_id })
const plain = <T>(value: T): T => JSON.parse(JSON.stringify(value))

const sourceFile = new URL('./FAQEntryManager.vue', import.meta.url)
const { descriptor } = parse(readFileSync(sourceFile, 'utf8'), { filename: sourceFile.pathname })
const script = compileScript(descriptor, { id: 'faq-tag-search-race-test' }).content
  .replace('__expose();', '')
  .replace('return __returned__', '__expose(__returned__); return __returned__')

async function setup(t: TestContext, initialKbId = 'kb-a') {
  const f = fixture(t)
  const props = vue.reactive({ kbId: initialKbId })
  const tagRequests: Array<{ kb: string; params: TagQuery; d: ReturnType<typeof deferred<TagResponse>> }> = []
  const entryCalls: Array<{ kb: string; opts: any }> = []
  let holdEntries = false
  const entryRequests: Array<{ kb: string; opts: any; d: ReturnType<typeof deferred<{ data: { data: any[]; total: number } }>> }> = []
  const kbInfoRequests: Array<{ kb: string; d: ReturnType<typeof deferred<{ data: { id: string; name?: string; type: string } }>> }> = []
  const tagUpdateRequests: Array<{ kb: string; d: ReturnType<typeof deferred<any>> }> = []
  const batchDeleteRequests: Array<{ kb: string; ids: number[]; d: ReturnType<typeof deferred<any>> }> = []
  const errors: unknown[] = []
  const successes: unknown[] = []

  const api = {
    listKnowledgeTags: t.mock.fn((kb: string, params: TagQuery) => {
      const d = deferred<TagResponse>()
      tagRequests.push({ kb, params: { ...params }, d })
      return d.promise
    }),
    listFAQEntries: t.mock.fn((kb: string, opts: any) => {
      entryCalls.push({ kb, opts: { ...opts } })
      if (!holdEntries) {
        return Promise.resolve({ data: { data: [], total: 0 } })
      }
      const d = deferred<{ data: { data: any[]; total: number } }>()
      entryRequests.push({ kb, opts: { ...opts }, d })
      return d.promise
    }),
    getKnowledgeBaseById: t.mock.fn((kb: string) => {
      const d = deferred<{ data: { id: string; name?: string; type: string } }>()
      kbInfoRequests.push({ kb, d })
      return d.promise
    }),
    getFAQImportProgress: t.mock.fn(async () => ({ data: null })),
    updateFAQEntryTagBatch: t.mock.fn((kb: string) => {
      const d = deferred<any>()
      tagUpdateRequests.push({ kb, d })
      return d.promise
    }),
    deleteFAQEntries: t.mock.fn((kb: string, ids: number[]) => {
      const d = deferred<any>()
      batchDeleteRequests.push({ kb, ids: [...ids], d })
      return d.promise
    }),
  }

  const compiled = f.evaluate(
    script,
    {
      vue,
      '@/utils/assistantDataChange': f.dataChange,
      'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
      'tdesign-vue-next': {
        Icon: {},
        MessagePlugin: {
          success: (msg: unknown) => successes.push(msg),
          error: (msg: unknown) => errors.push(msg),
          warning: t.mock.fn(),
          info: t.mock.fn(),
        },
      },
      'vue-router': { useRouter: () => ({ push() {}, replace() {} }) },
      '@/stores/auth': { useAuthStore: () => ({ user: { id: 'u1' }, hasRole: () => true }) },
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
    (name: string) => {
      if (name.endsWith('.vue')) return { default: {} }
      assert.fail(`Unexpected dependency: ${name}`)
    },
  )

  compiled.default.render = () => null
  const child = vue.ref<any>()
  const { close } = f.mount({
    setup: () => () => vue.h(compiled.default, { ...props, ref: child }),
  })
  await flush()

  // Resolve initial KB info & tag load triggered by immediate props.kbId watcher
  assert.equal(kbInfoRequests.length, 1)
  kbInfoRequests[0].d.resolve({ data: { id: initialKbId, type: 'faq' } })
  await flush()
  assert.equal(tagRequests.length, 1)
  tagRequests[0].d.resolve({ data: { data: [tag('seed', 'seed', 1)], total: 1 } })
  await flush()

  return {
    vm: child.value,
    props,
    close,
    tagRequests,
    entryCalls,
    entryRequests,
    kbInfoRequests,
    tagUpdateRequests,
    batchDeleteRequests,
    errors,
    successes,
    async mountNewInstance(nextKbId: string) {
      const nextProps = vue.reactive({ kbId: nextKbId })
      const nextChild = vue.ref<any>()
      const mounted = f.mount({
        setup: () => () => vue.h(compiled.default, { ...nextProps, ref: nextChild }),
      })
      await flush()
      return { vm: nextChild.value, props: nextProps, close: mounted.close }
    },
    emit(operation: string, ids: Record<string, string[]> = {}) {
      f.emit(change(operation, ids))
    },
    setHoldEntries(value: boolean) {
      holdEntries = value
    },
    async resolveEntry(index: number, rows: any[], totalCount = rows.length) {
      assert.ok(entryRequests[index], `expected entry request #${index}`)
      entryRequests[index].d.resolve({ data: { data: rows, total: totalCount } })
      await flush()
    },
    async switchKb(kbId: string) {
      props.kbId = kbId
      await flush()
    },
    async resolveTag(index: number, rows: Tag[], totalCount = rows.length) {
      assert.ok(tagRequests[index], `expected tag request #${index}`)
      tagRequests[index].d.resolve({ data: { data: rows, total: totalCount } })
      await flush()
    },
    async rejectTag(index: number, message = 'tag query failed') {
      assert.ok(tagRequests[index], `expected tag request #${index}`)
      tagRequests[index].d.reject(new Error(message))
      await flush()
    },
    dispatchResize() {
      f.window.dispatchEvent(new Event('resize'))
    },
    async tick(ms = 300) {
      t.mock.timers.tick(ms)
      await flush()
    },
  }
}

test('ignores out-of-order tag search responses and preserves newer loading state', async (t) => {
  const s = await setup(t)
  s.vm.tagSearchQuery = 'alpha'
  await flush()
  await s.tick(300)
  assert.equal(s.tagRequests.length, 2)
  assert.equal(s.tagRequests[1].params.keyword, 'alpha')

  s.vm.tagSearchQuery = 'beta'
  await flush()
  await s.tick(300)
  assert.equal(s.tagRequests.length, 3)
  assert.equal(s.tagRequests[2].params.keyword, 'beta')
  assert.equal(s.vm.tagLoading, true)

  // Stale alpha response arrives while beta is still loading
  await s.resolveTag(1, [tag('a1', 'alpha-1', 10)], 80)
  assert.deepEqual(plain(s.vm.tagList), [])
  assert.equal(s.vm.tagLoading, true)
  assert.equal(s.vm.tagHasMore, false)

  await s.resolveTag(2, [tag('b1', 'beta-1', 11)], 1)
  assert.deepEqual(plain(s.vm.tagList), [tag('b1', 'beta-1', 11)])
  assert.equal(s.vm.tagTotal, 1)
  assert.equal(s.vm.tagLoading, false)
})

test('ignores a stale tag response arriving during the debounce window', async (t) => {
  const s = await setup(t)
  s.vm.tagSearchQuery = 'alpha'
  await flush()
  await s.tick(300)
  assert.equal(s.tagRequests.length, 2)

  // User types beta; debounce has not fired yet, so alpha must already be invalid
  s.vm.tagSearchQuery = 'beta'
  await flush()
  await s.resolveTag(1, [tag('a1', 'alpha-1', 10)], 1)
  assert.deepEqual(plain(s.vm.tagList), [])
  assert.equal(s.vm.tagTotal, 0)

  await s.tick(300)
  assert.equal(s.tagRequests.length, 3)
  await s.resolveTag(2, [tag('b1', 'beta-1', 11)], 1)
  assert.deepEqual(plain(s.vm.tagList), [tag('b1', 'beta-1', 11)])
})

test('invalidates an in-flight Load More when a new tag search starts', async (t) => {
  const s = await setup(t)
  const resetPromise = s.vm.loadTags(true)
  await flush()
  await s.resolveTag(1, [tag('t1', 't1', 1)], 80)
  await resetPromise
  assert.equal(s.vm.tagHasMore, true)
  assert.equal(s.vm.tagPage, 2)

  // Start Load More (page 2)
  const morePromise = s.vm.loadTags()
  assert.equal(s.tagRequests.length, 3)
  assert.equal(s.tagRequests[2].params.page, 2)
  assert.equal(s.vm.tagLoadingMore, true)

  // User changes query while page 2 is still pending
  s.vm.tagSearchQuery = 'narrow'
  await flush()
  assert.equal(s.vm.tagLoadingMore, false)

  await s.resolveTag(2, [tag('stale-p2', 'stale-p2', 2)], 80)
  await morePromise
  assert.deepEqual(plain(s.vm.tagList), [tag('t1', 't1', 1)])

  await s.tick(300)
  assert.equal(s.tagRequests.length, 4)
  await s.resolveTag(3, [tag('n1', 'narrow-1', 3)], 1)
  assert.deepEqual(plain(s.vm.tagList), [tag('n1', 'narrow-1', 3)])
  assert.equal(s.vm.tagPage, 1)
})

test('ignores stale tag errors without showing error toast or clearing newer loading state', async (t) => {
  const s = await setup(t)
  s.vm.tagSearchQuery = 'alpha'
  await flush()
  await s.tick(300)

  s.vm.tagSearchQuery = 'beta'
  await flush()
  await s.tick(300)
  assert.equal(s.vm.tagLoading, true)

  await s.rejectTag(1, 'stale alpha failure')
  assert.equal(s.errors.length, 0)
  assert.equal(s.vm.tagLoading, true)

  await s.resolveTag(2, [tag('b1', 'beta-1', 11)], 1)
  assert.deepEqual(plain(s.vm.tagList), [tag('b1', 'beta-1', 11)])
  assert.equal(s.vm.tagLoading, false)
})

test('does not cancel or duplicate the new KB tag load when switching KBs clears the search box, and ignores late responses from the previous KB', async (t) => {
  const s = await setup(t)
  s.vm.tagSearchQuery = 'alpha'
  await flush()
  await s.tick(300)
  assert.equal(s.tagRequests.length, 2)

  // Switch to kb-b while kb-a tag search request #1 is still in flight
  await s.switchKb('kb-b')
  assert.equal(s.vm.tagSearchQuery, '')
  assert.equal(s.kbInfoRequests.length, 2)
  assert.equal(s.kbInfoRequests[1].kb, 'kb-b')

  // Late response from kb-a must be ignored
  await s.resolveTag(1, [tag('a1', 'alpha-1', 10)], 1)
  assert.deepEqual(plain(s.vm.tagList), [])

  // Complete kb-b metadata load -> should trigger a single kb-b tag load
  s.kbInfoRequests[1].d.resolve({ data: { id: 'kb-b', type: 'faq' } })
  await flush()
  assert.equal(s.tagRequests.length, 3)
  assert.equal(s.tagRequests[2].kb, 'kb-b')
  assert.equal(s.tagRequests[2].params.keyword, undefined)

  await s.resolveTag(2, [tag('b1', 'kb-b-1', 20)], 1)
  assert.deepEqual(plain(s.vm.tagList), [tag('b1', 'kb-b-1', 20)])
  assert.equal(s.vm.tagLoading, false)

  // Clearing tagSearchQuery during switch must not schedule a duplicate fetch
  await s.tick(350)
  assert.equal(s.tagRequests.length, 3)
})

test('cancels pending tag and entry search debounce timers on KB switch', async (t) => {
  const s = await setup(t)
  s.vm.tagSearchQuery = 'pending-tag'
  s.vm.entrySearchKeyword = 'pending-entry'
  await flush()

  await s.switchKb('kb-b')
  const tagsAfterSwitch = s.tagRequests.length
  const entriesAfterSwitch = s.entryCalls.length

  await s.tick(350)
  assert.equal(s.tagRequests.length, tagsAfterSwitch)
  assert.equal(s.entryCalls.length, entriesAfterSwitch)
})

test('cancels pending search debounce timers and ignores late tag responses on unmount', async (t) => {
  const s = await setup(t)
  s.vm.tagSearchQuery = 'pending-tag'
  s.vm.entrySearchKeyword = 'pending-entry'
  await flush()
  const entriesBeforeUnmount = s.entryCalls.length

  const activePromise = s.vm.loadTags(true)
  assert.equal(s.tagRequests.length, 2)

  s.close()
  await s.resolveTag(1, [tag('late-1', 'late-tag', 99)], 1)
  await activePromise
  assert.deepEqual(plain(s.vm.tagList), [])

  await s.tick(350)
  assert.equal(s.tagRequests.length, 2)
  assert.equal(s.entryCalls.length, entriesBeforeUnmount)
})

test('blocks Load More during tag search debounce and KB switch so page 2 cannot append stale or wrong-keyword tags', async (t) => {
  const s = await setup(t)
  const resetPromise = s.vm.loadTags(true)
  await flush()
  await s.resolveTag(1, [tag('t1', 't1', 1)], 80)
  await resetPromise
  assert.equal(s.vm.tagHasMore, true)
  assert.equal(s.vm.tagPage, 2)

  // Typing a new keyword invalidates Load More even before the debounce timer fires
  s.vm.tagSearchQuery = 'narrow'
  await flush()
  await s.vm.loadTags()
  assert.equal(s.tagRequests.length, 2, 'Load More must not fire during debounce window')

  await s.tick(300)
  assert.equal(s.tagRequests.length, 3)
  await s.resolveTag(2, [tag('n1', 'narrow-1', 2)], 80)
  assert.equal(s.vm.tagHasMore, true)
  assert.equal(s.vm.tagPage, 2)

  // Switching KB while metadata is pending must clear tags and block Load More
  await s.switchKb('kb-b')
  assert.deepEqual(plain(s.vm.tagList), [])
  assert.equal(s.vm.tagPage, 1)
  assert.equal(s.vm.tagHasMore, false)
  await s.vm.loadTags()
  assert.equal(s.tagRequests.length, 3, 'Load More must not fire while switching KB')
})

test('ignores out-of-order A-B-A loadKnowledgeInfo responses and same-KB rejections', async (t) => {
  const s = await setup(t, 'kb-init')
  await s.switchKb('kb-a') // kbInfoRequests[1]
  await s.switchKb('kb-b') // kbInfoRequests[2]
  await s.switchKb('kb-a') // kbInfoRequests[3]
  await s.switchKb('kb-a-err') // switch away and back for same-KB rejection coverage
  await s.switchKb('kb-a') // kbInfoRequests[5]
  assert.equal(s.kbInfoRequests.length, 6)

  // Latest kb-a settles first
  s.kbInfoRequests[5].d.resolve({ data: { id: 'kb-a', name: 'fresh-a', type: 'faq' } })
  await flush()
  assert.equal(s.vm.kbInfo?.name, 'fresh-a')

  // Earlier same-KB success and same-KB rejection must not overwrite or clear kbInfo
  s.kbInfoRequests[1].d.resolve({ data: { id: 'kb-a', name: 'stale-a', type: 'document' } })
  s.kbInfoRequests[3].d.reject(new Error('stale same-kb error'))
  s.kbInfoRequests[2].d.reject(new Error('stale kb-b error'))
  await flush()
  assert.equal(s.vm.kbInfo?.name, 'fresh-a')

  // Post-unmount resolution must also stay cleared (kbInfo remains null rather than writing late-c)
  await s.switchKb('kb-c') // kbInfoRequests[6]
  assert.equal(s.vm.kbInfo, null)
  s.close()
  s.kbInfoRequests[6].d.resolve({ data: { id: 'kb-c', name: 'late-c', type: 'faq' } })
  await flush()
  assert.equal(s.vm.kbInfo, null)
})

test('ignores late loadKnowledgeInfo rejection after unmount', async (t) => {
  const s = await setup(t, 'kb-a')
  s.kbInfoRequests[0].d.resolve({ data: { id: 'kb-a', name: 'active-a', type: 'faq' } })
  await flush()

  await s.switchKb('kb-b') // kbInfoRequests[1]
  await s.switchKb('kb-a') // kbInfoRequests[2]
  s.kbInfoRequests[2].d.resolve({ data: { id: 'kb-a', name: 'reentered-a', type: 'faq' } })
  await flush()
  assert.equal(s.vm.kbInfo?.name, 'reentered-a')

  // Trigger another metadata fetch on the active KB, unmount while it is pending, then reject it
  const pending = s.vm.loadKnowledgeInfo('kb-a') // kbInfoRequests[3]
  s.close()
  s.kbInfoRequests[3].d.reject(new Error('late unmount error'))
  await pending
  await flush()
  assert.equal(s.vm.kbInfo?.name, 'reentered-a')
})

test('does not fire auto-fill or debounced FAQ queries while switching to a non-FAQ KB', async (t) => {
  const s = await setup(t)
  s.vm.scrollContainer = { scrollHeight: 100, clientHeight: 900, scrollTop: 0 }
  const initialEntryCalls = s.entryCalls.length
  const initialTagCalls = s.tagRequests.length

  // Switch to kb-doc while auto-fill timer from kb-a is pending, then type in search inputs before kb-doc resolves
  await s.switchKb('kb-doc')
  s.vm.tagSearchQuery = 'q'
  s.vm.entrySearchKeyword = 'q'
  await flush()

  await s.tick(400)
  assert.equal(s.entryCalls.length, initialEntryCalls, 'pending auto-fill or search must not query entries before FAQ type is confirmed')
  assert.equal(s.tagRequests.length, initialTagCalls, 'debounced tag search must not fire before FAQ type is confirmed')

  s.kbInfoRequests[1].d.resolve({ data: { id: 'kb-doc', type: 'document' } })
  await flush()
  await s.tick(400)
  assert.equal(s.entryCalls.length, initialEntryCalls)
  assert.equal(s.tagRequests.length, initialTagCalls)
})

test('clears entries and tags on empty KB and does not fetch FAQ entries when switching to a non-FAQ KB with selected tags', async (t) => {
  const s = await setup(t)
  s.vm.selectedTagIds = ['1']
  await flush()
  s.vm.tagList = [tag('old-tag', 'old-tag', 1)]
  s.vm.entries = [{ id: 10, standard_question: 'old-q', answers: ['a'], is_enabled: true }]
  const callsBeforeSwitch = s.entryCalls.length

  // Switch to a non-FAQ KB while selectedTagIds is non-empty
  await s.switchKb('kb-doc')
  assert.deepEqual(plain(s.vm.tagList), [])
  assert.deepEqual(plain(s.vm.entries), [])
  assert.deepEqual(plain(s.vm.selectedTagIds), [])
  assert.equal(s.entryCalls.length, callsBeforeSwitch, 'clearing selectedTagIds on KB switch must not fire loadEntries')

  s.kbInfoRequests[1].d.resolve({ data: { id: 'kb-doc', type: 'document' } })
  await flush()
  assert.equal(s.entryCalls.length, callsBeforeSwitch, 'non-FAQ KB must not load FAQ entries')

  // Switch back to an FAQ KB, populate state, then switch to empty KB
  await s.switchKb('kb-a')
  s.kbInfoRequests[2].d.resolve({ data: { id: 'kb-a', type: 'faq' } })
  await flush()
  await s.resolveTag(1, [tag('a1', 'a1', 1)], 1)
  s.vm.entries = [{ id: 20, standard_question: 'q-a', answers: ['a'], is_enabled: true }]

  await s.switchKb('')
  assert.equal(s.vm.kbInfo, null)
  assert.deepEqual(plain(s.vm.tagList), [])
  assert.deepEqual(plain(s.vm.entries), [])
  assert.equal(s.vm.hasMore, false)
})

test('invalidates in-flight loadEntries on KB switch and unmount', async (t) => {
  const s = await setup(t)
  s.setHoldEntries(true)
  const p1 = s.vm.loadEntries()
  await flush()
  // Resolve overallFAQTotal count query first so main list query is in flight
  await s.resolveEntry(0, [], 1)
  assert.equal(s.entryRequests.length, 2)

  await s.switchKb('kb-b')
  await s.resolveEntry(1, [{ id: 1, standard_question: 'stale-a', answers: ['a'] }], 1)
  await p1
  assert.deepEqual(plain(s.vm.entries), [])

  // Start entry load on kb-b, then unmount before it settles
  s.kbInfoRequests[1].d.resolve({ data: { id: 'kb-b', type: 'faq' } })
  await flush()
  await s.resolveEntry(2, [], 1)
  assert.equal(s.entryRequests.length, 4)

  s.close()
  await s.resolveEntry(3, [{ id: 2, standard_question: 'late-b', answers: ['b'] }], 1)
  assert.deepEqual(plain(s.vm.entries), [])
})

test('blocks Enter and Clear search submission while switching to a non-FAQ KB', async (t) => {
  const sfc = readFileSync(new URL('./FAQEntryManager.vue', import.meta.url), 'utf8')
  assert.match(sfc, /@clear="handleEntrySearchSubmit"/)
  assert.match(sfc, /@enter="handleEntrySearchSubmit"/)

  const s = await setup(t)
  const callsBeforeSwitch = s.entryCalls.length

  await s.switchKb('kb-doc')
  s.vm.entrySearchKeyword = 'should-not-submit'
  s.vm.handleEntrySearchSubmit()
  await flush()
  assert.equal(s.entryCalls.length, callsBeforeSwitch, 'Enter/Clear submit must not query entries before FAQ type is confirmed')

  s.kbInfoRequests[1].d.resolve({ data: { id: 'kb-doc', type: 'document' } })
  await flush()
  s.vm.handleEntrySearchSubmit()
  await flush()
  assert.equal(s.entryCalls.length, callsBeforeSwitch, 'Enter/Clear submit must stay blocked on a document KB')
})

test('blocks debounced and submitted FAQ queries during A-B-A switch until the new A metadata settles', async (t) => {
  const s = await setup(t, 'kb-a')
  const entryCallsBefore = s.entryCalls.length
  const tagCallsBefore = s.tagRequests.length

  // Rapid A -> B -> A leaves new A metadata pending; stale A kbInfo must already be cleared
  await s.switchKb('kb-b')
  await s.switchKb('kb-a')
  assert.equal(s.vm.kbInfo, null)

  s.vm.tagSearchQuery = 'x'
  s.vm.entrySearchKeyword = 'x'
  s.vm.handleEntrySearchSubmit()
  await flush()
  await s.tick(400)

  assert.equal(s.tagRequests.length, tagCallsBefore, 'stale A kbInfo must not allow tag search before new A settles')
  assert.equal(s.entryCalls.length, entryCallsBefore, 'stale A kbInfo must not allow entry search before new A settles')

  // Once the new A metadata confirms FAQ, normal loads proceed
  s.kbInfoRequests[2].d.resolve({ data: { id: 'kb-a', name: 'reentered-a', type: 'faq' } })
  await flush()
  assert.equal(s.vm.kbInfo?.name, 'reentered-a')
  assert.equal(s.tagRequests.length, tagCallsBefore + 1)
  assert.equal(s.entryCalls.length, entryCallsBefore + 2)
})

test('ignores post-mutation refresh from handleEntryTagChange after switching to a non-FAQ KB', async (t) => {
  const s = await setup(t, 'kb-a')
  s.vm.entries = [{ id: 1, standard_question: 'q1', answers: ['a'], tag_id: 1, is_enabled: true }]
  const mutation = s.vm.handleEntryTagChange(1, '2')
  assert.equal(s.tagUpdateRequests.length, 1)

  // Switch to a non-FAQ KB before the tag mutation finishes
  await s.switchKb('kb-doc')
  const entriesAfterSwitch = s.entryCalls.length
  const tagsAfterSwitch = s.tagRequests.length

  s.tagUpdateRequests[0].d.resolve({ success: true })
  await mutation
  await flush()

  assert.equal(s.entryCalls.length, entriesAfterSwitch)
  assert.equal(s.tagRequests.length, tagsAfterSwitch)
})

test('ignores post-mutation loadTags(true) from handleEntryTagChange when KB switches to a confirmed FAQ KB during loadEntries', async (t) => {
  const s = await setup(t, 'kb-a')
  s.vm.entries = [{ id: 1, standard_question: 'q1', answers: ['a'], tag_id: 1, is_enabled: true }]
  s.setHoldEntries(true)
  const mutation = s.vm.handleEntryTagChange(1, '2')
  assert.equal(s.tagUpdateRequests.length, 1)

  s.tagUpdateRequests[0].d.resolve({ success: true })
  await flush()
  assert.equal(s.entryRequests.length, 1)

  s.setHoldEntries(false)
  await s.switchKb('kb-b')
  s.kbInfoRequests[1].d.resolve({ data: { id: 'kb-b', type: 'faq' } })
  await flush()
  const tagsAfterKbB = s.tagRequests.length

  s.entryRequests[0].d.resolve({ data: { data: [], total: 0 } })
  await flush()
  assert.equal(s.tagRequests.length, tagsAfterKbB)
  await mutation
  await flush()

  assert.equal(s.tagRequests.length, tagsAfterKbB)
})

test('resets batchTagDialogVisible/batchTagValue on KB switch and ignores post-mutation refresh from handleBatchTag after switching to a confirmed FAQ KB', async (t) => {
  const s = await setup(t, 'kb-a')
  s.vm.selectedRowKeys = [1, 2]
  s.vm.batchTagValue = '2'
  s.vm.batchTagDialogVisible = true
  const batch = s.vm.handleBatchTag()
  assert.equal(s.tagUpdateRequests.length, 1)

  await s.switchKb('kb-b')
  assert.equal(s.vm.batchTagDialogVisible, false)
  assert.equal(s.vm.batchTagValue, '')
  s.kbInfoRequests[1].d.resolve({ data: { id: 'kb-b', type: 'faq' } })
  await flush()
  const entriesAfterSwitch = s.entryCalls.length
  const tagsAfterSwitch = s.tagRequests.length

  // Re-open batch selection/dialog on kb-b and confirm the stale kb-a mutation does not clear kb-b UI state
  s.vm.selectedRowKeys = [99]
  s.vm.batchTagDialogVisible = true

  s.tagUpdateRequests[0].d.resolve({ success: true })
  await batch
  await flush()

  assert.equal(s.entryCalls.length, entriesAfterSwitch)
  assert.equal(s.tagRequests.length, tagsAfterSwitch)
  assert.equal(s.vm.batchTagDialogVisible, true)
  assert.deepEqual(plain(s.vm.selectedRowKeys), [99])
})

test('ignores post-mutation refresh and selection cleanup from handleBatchDelete after switching to a confirmed FAQ KB', async (t) => {
  const s = await setup(t, 'kb-a')
  s.vm.selectedRowKeys = [1, 2]
  const del = s.vm.handleBatchDelete()
  assert.equal(s.batchDeleteRequests.length, 1)

  await s.switchKb('kb-b')
  s.kbInfoRequests[1].d.resolve({ data: { id: 'kb-b', type: 'faq' } })
  await flush()
  const entriesAfterSwitch = s.entryCalls.length
  s.vm.selectedRowKeys = [88]

  s.batchDeleteRequests[0].d.resolve({ success: true })
  await del
  await flush()

  assert.equal(s.entryCalls.length, entriesAfterSwitch)
  assert.deepEqual(plain(s.vm.selectedRowKeys), [88])
})

test('refreshes target KB entries while preserving new selection and suppressing stale toast when handleBatchDelete settles after A-B-A switch', async (t) => {
  const s = await setup(t, 'kb-a')
  s.vm.selectedRowKeys = [1, 2]
  const del = s.vm.handleBatchDelete()
  assert.equal(s.batchDeleteRequests.length, 1)

  await s.switchKb('kb-b')
  await s.switchKb('kb-a')
  s.kbInfoRequests[2].d.resolve({ data: { id: 'kb-a', type: 'faq' } })
  await flush()

  const entriesAfterReturn = s.entryCalls.length
  const successesBeforeSettle = s.successes.length
  s.vm.selectedRowKeys = [77]
  s.vm.batchTagDialogVisible = true

  s.batchDeleteRequests[0].d.resolve({ success: true })
  await del
  await flush()

  assert.ok(s.entryCalls.length > entriesAfterReturn, 'returning to kb-a must refresh entries after delayed delete settles')
  assert.equal(s.entryCalls[s.entryCalls.length - 1].kb, 'kb-a')
  assert.deepEqual(plain(s.vm.selectedRowKeys), [77], 'post-switch refresh must preserve new selection on returned kb-a')
  assert.equal(s.vm.batchTagDialogVisible, true)
  assert.equal(s.successes.length, successesBeforeSettle, 'stale delete must not pop delayed success toast after A-B-A')
})

test('preserves new selection and refreshes tags/entries when handleEntryTagChange settles after A-B-A switch', async (t) => {
  const s = await setup(t, 'kb-a')
  s.vm.entries = [{ id: 1, standard_question: 'q1', answers: ['a'], tag_id: 1, is_enabled: true }]
  const mutation = s.vm.handleEntryTagChange(1, '2')
  assert.equal(s.tagUpdateRequests.length, 1)

  await s.switchKb('kb-b')
  await s.switchKb('kb-a')
  s.kbInfoRequests[2].d.resolve({ data: { id: 'kb-a', type: 'faq' } })
  await flush()

  const entriesAfterReturn = s.entryCalls.length
  const tagsAfterReturn = s.tagRequests.length
  const successesBeforeSettle = s.successes.length
  s.vm.selectedRowKeys = [55]

  s.tagUpdateRequests[0].d.resolve({ success: true })
  await flush()

  assert.ok(s.tagRequests.length > tagsAfterReturn, 'A-B-A handleEntryTagChange must refresh tags on kb-a')
  await s.resolveTag(s.tagRequests.length - 1, [])
  await mutation
  await flush()

  assert.ok(s.entryCalls.length > entriesAfterReturn, 'A-B-A handleEntryTagChange must refresh entries on kb-a')
  assert.deepEqual(plain(s.vm.selectedRowKeys), [55], 'A-B-A handleEntryTagChange refresh must preserve new selection')
  assert.equal(s.successes.length, successesBeforeSettle, 'stale tag mutation must not pop delayed toast after A-B-A')
})

test('notifies a remounted FAQEntryManager instance on the same KB after the originating instance unmounts (e.g. FAQ A -> Doc B -> FAQ A)', async (t) => {
  const s = await setup(t, 'kb-a')
  s.vm.selectedRowKeys = [1]
  const del = s.vm.handleBatchDelete()
  assert.equal(s.batchDeleteRequests.length, 1)

  // Unmount originating FAQ A instance (simulates switching to Document B)
  s.close()

  // Mount fresh FAQ A instance and resolve its metadata + initial load before stale delete settles
  const remounted = await s.mountNewInstance('kb-a')
  const kbInfoIdx = s.kbInfoRequests.length - 1
  s.kbInfoRequests[kbInfoIdx].d.resolve({ data: { id: 'kb-a', type: 'faq' } })
  await flush()

  const entriesOnRemount = s.entryCalls.length
  const successesBeforeSettle = s.successes.length
  remounted.vm.selectedRowKeys = [1, 88]

  s.batchDeleteRequests[0].d.resolve({ success: true })
  await del
  await flush()

  assert.ok(s.entryCalls.length > entriesOnRemount, 'remounted kb-a instance must refresh when unmounted delete settles')
  assert.equal(s.entryCalls[s.entryCalls.length - 1].kb, 'kb-a')
  assert.deepEqual(plain(remounted.vm.selectedRowKeys), [88], 'deleted ID [1] must be pruned while valid selection [88] stays preserved')
  assert.equal(s.successes.length, successesBeforeSettle, 'unmounted delete must not pop stale toast on remounted instance')
})

test('ignores assistant data change notifications while KB metadata is pending or non-FAQ, and refreshes confirmed FAQ KB', async (t) => {
  const s = await setup(t, 'kb-a')
  const entriesBeforeConfirmedEmit = s.entryCalls.length
  const tagsBeforeConfirmedEmit = s.tagRequests.length

  // Confirmed FAQ KB refreshes after the 300ms data-change debounce
  s.emit('faq.updated', { knowledge_base_id: ['kb-a'] })
  await s.tick(350)
  assert.ok(s.entryCalls.length > entriesBeforeConfirmedEmit, 'confirmed FAQ KB must refresh entries on matching data change')
  assert.ok(s.tagRequests.length > tagsBeforeConfirmedEmit, 'confirmed FAQ KB must refresh tags on matching data change')

  await s.switchKb('kb-doc')
  const entriesAfterSwitch = s.entryCalls.length
  const tagsAfterSwitch = s.tagRequests.length

  // Pending metadata
  s.emit('faq.updated', { knowledge_base_id: ['kb-doc'] })
  await s.tick(350)
  assert.equal(s.entryCalls.length, entriesAfterSwitch)
  assert.equal(s.tagRequests.length, tagsAfterSwitch)

  // Confirmed document KB
  s.kbInfoRequests[1].d.resolve({ data: { id: 'kb-doc', type: 'document' } })
  await flush()
  s.emit('faq.updated', { knowledge_base_id: ['kb-doc'] })
  await s.tick(350)
  assert.equal(s.entryCalls.length, entriesAfterSwitch)
  assert.equal(s.tagRequests.length, tagsAfterSwitch)
})

test('clicking Clear triggers a single entry search without a duplicate debounced query', async (t) => {
  const s = await setup(t, 'kb-a')
  s.vm.entrySearchKeyword = 'hello'
  await flush()
  await s.tick(300)
  const callsAfterSearch = s.entryCalls.length

  // Simulate TDesign Clear: v-model updates to '', then @clear calls handleEntrySearchSubmit synchronously
  s.vm.entrySearchKeyword = ''
  s.vm.handleEntrySearchSubmit()
  await flush()
  const callsAfterClear = s.entryCalls.length
  assert.ok(callsAfterClear > callsAfterSearch, 'Clear must trigger an immediate entry search')

  await s.tick(350)
  assert.equal(s.entryCalls.length, callsAfterClear, 'Clear must not trigger a second debounced fetch')
})

test('KB switch isolates same-type batch loading per KB and restores in-flight lock on A -> B -> A', async (t) => {
  const s = await setup(t, 'kb-a')
  s.vm.selectedRowKeys = [1, 2]
  const deleteA = s.vm.handleBatchDelete()
  assert.equal(s.batchDeleteRequests.length, 1)
  assert.equal(s.vm.batchDeleteLoading, true)
  assert.equal(s.vm.batchActionLoading, true)

  // Switching to FAQ KB B resets batchDeleteLoading immediately so KB B can run the same batch operation.
  await s.switchKb('kb-b')
  s.kbInfoRequests[1].d.resolve({ data: { id: 'kb-b', type: 'faq' } })
  await flush()
  assert.equal(s.vm.batchDeleteLoading, false)
  assert.equal(s.vm.batchActionLoading, false)

  // Start the SAME operation (handleBatchDelete) on KB B while KB A's delete is still in flight.
  s.vm.selectedRowKeys = [10]
  const deleteB = s.vm.handleBatchDelete()
  assert.equal(s.batchDeleteRequests.length, 2)
  assert.equal(s.vm.batchDeleteLoading, true)

  // Settling KB A's delete while viewing KB B must NOT clear KB B's batchDeleteLoading.
  s.batchDeleteRequests[0].d.resolve({ success: true })
  await deleteA
  await flush()
  assert.equal(s.vm.batchDeleteLoading, true)
  assert.equal(s.vm.batchActionLoading, true)

  s.batchDeleteRequests[1].d.resolve({ success: true })
  await deleteB
  await flush()
  assert.equal(s.vm.batchDeleteLoading, false)

  // Switch back to KB A, start batch tag, bounce A -> B -> A while in flight: KB A's lock must stay active.
  await s.switchKb('kb-a')
  s.kbInfoRequests[2].d.resolve({ data: { id: 'kb-a', type: 'faq' } })
  await flush()
  s.vm.selectedRowKeys = [3]
  const tagA = s.vm.handleBatchTag()
  assert.equal(s.tagUpdateRequests.length, 1)
  assert.equal(s.vm.batchTagLoading, true)

  await s.switchKb('kb-b')
  assert.equal(s.vm.batchTagLoading, false)
  await s.switchKb('kb-a')
  assert.equal(s.vm.batchTagLoading, true, 'returning to kb-a while its batch tag is in flight must restore its lock')
  assert.equal(s.vm.batchActionLoading, true)

  // Attempted duplicate batch tag on kb-a must be rejected while the first request is in flight.
  s.vm.selectedRowKeys = [3]
  await s.vm.handleBatchTag()
  assert.equal(s.tagUpdateRequests.length, 1)

  s.kbInfoRequests[4].d.resolve({ data: { id: 'kb-a', type: 'faq' } })
  await flush()
  s.tagUpdateRequests[0].d.resolve({ success: true })
  await flush()
  // refreshAfterPostSwitchMutation(targetKbId, true) triggers loadTags(true); settle it so tagA finishes.
  s.tagRequests.at(-1)!.d.resolve({ data: { data: [], total: 0 } })
  await tagA
  await flush()
  assert.equal(s.vm.batchTagLoading, false)
  assert.equal(s.vm.batchActionLoading, false)
})

test('loadEntries captures targetKbId so a pre-flush KB switch before total check returns does not query the new KB', async (t) => {
  const s = await setup(t, 'kb-a')
  s.vm.overallFAQTotal = 0
  s.setHoldEntries(true)

  const callsBefore = s.entryCalls.length
  const loading = s.vm.loadEntries()
  // total check (page_size: 1) for kb-a is in flight.
  assert.equal(s.entryRequests.length, 1)
  assert.equal(s.entryRequests[0].kb, 'kb-a')
  assert.equal(s.entryCalls.length, callsBefore + 1)

  // Resolve total check and advance one microtask so the VM realm's await unwraps before
  // Vue's pre-flush watcher updates loadRequestSeq, putting loadEntries into the pre-flush window.
  s.entryRequests.shift()!.d.resolve({ data: { data: [], total: 5 } })
  await Promise.resolve()
  s.vm.$.props.kbId = 'kb-b'
  await Promise.resolve()

  // Neither kb-a nor kb-b may receive a second listFAQEntries call from the stale loadEntries.
  assert.equal(s.entryCalls.length, callsBefore + 1)
  await loading
  await flush()
  assert.equal(s.entryCalls.length, callsBefore + 1)
  s.kbInfoRequests.at(-1)?.d.resolve({ data: { id: 'kb-b', type: 'document' } })
  await flush()
})

test('stale loadEntries settling with either success or error after KB switch does not affect the new KB state', async (t) => {
  const s = await setup(t, 'kb-a')
  s.vm.scrollContainer = { scrollHeight: 300, clientHeight: 600 }
  s.setHoldEntries(true)

  // 1) Old KB request succeeds after switching to a new KB
  const pA = s.vm.loadEntries()
  assert.equal(s.entryRequests.length, 1)
  assert.equal(s.entryRequests[0].kb, 'kb-a')
  s.entryRequests[0].d.resolve({ data: { data: [], total: 5 } })
  await flush()

  assert.equal(s.entryRequests.length, 2)
  const reqAPage1 = s.entryRequests[1]
  assert.equal(reqAPage1.kb, 'kb-a')

  await s.switchKb('kb-b')
  s.kbInfoRequests[1].d.resolve({ data: { id: 'kb-b', type: 'faq' } })
  await flush()
  assert.equal(s.vm.loading, true)
  const callsAfterSwitchB = s.entryCalls.length

  reqAPage1.d.resolve({
    data: { data: [{ id: 101, standard_question: 'stale-a', answers: ['a'] }], total: 5 },
  })
  await pA
  await flush()

  assert.deepEqual(plain(s.vm.entries), [])
  assert.equal(s.vm.loading, true)
  assert.equal(s.errors.length, 0)
  await s.tick(350)
  assert.equal(s.entryCalls.length, callsAfterSwitchB)

  // Settle kb-b's total check and first page
  assert.equal(s.entryRequests[2].kb, 'kb-b')
  s.entryRequests[2].d.resolve({ data: { data: [], total: 1 } })
  await flush()
  assert.equal(s.entryRequests[3].kb, 'kb-b')
  s.entryRequests[3].d.resolve({
    data: { data: [{ id: 201, standard_question: 'kb-b-1', answers: ['b1'] }], total: 1 },
  })
  await flush()
  assert.deepEqual(
    plain(s.vm.entries).map((e: any) => e.standard_question),
    ['kb-b-1'],
  )
  assert.equal(s.vm.loading, false)

  // 2) Old KB request fails after switching to kb-c
  const pBFail = s.vm.loadEntries()
  assert.equal(s.entryRequests.length, 5)
  const reqBFail = s.entryRequests[4]
  assert.equal(reqBFail.kb, 'kb-b')

  await s.switchKb('kb-c')
  s.kbInfoRequests[2].d.resolve({ data: { id: 'kb-c', type: 'faq' } })
  await flush()
  assert.equal(s.vm.loading, true)

  reqBFail.d.reject(new Error('503 Service Unavailable'))
  await pBFail
  await flush()

  assert.equal(s.errors.length, 0)
  assert.equal(s.vm.loading, true)
  assert.deepEqual(plain(s.vm.entries), [])

  // Settle kb-c's total check and short first page, then verify kb-c auto-pages normally
  assert.equal(s.entryRequests[5].kb, 'kb-c')
  s.entryRequests[5].d.resolve({ data: { data: [], total: 3 } })
  await flush()
  assert.equal(s.entryRequests[6].kb, 'kb-c')
  s.entryRequests[6].d.resolve({
    data: { data: [{ id: 301, standard_question: 'kb-c-1', answers: ['c1'] }], total: 3 },
  })
  await flush()
  assert.deepEqual(
    plain(s.vm.entries).map((e: any) => e.standard_question),
    ['kb-c-1'],
  )
  assert.equal(s.vm.loading, false)
  assert.equal(s.vm.hasMore, true)

  await s.tick(350)
  assert.equal(s.entryRequests.length, 8)
  assert.equal(s.entryRequests[7].kb, 'kb-c')
  assert.equal(s.entryRequests[7].opts.page, 2)
  assert.equal(s.errors.length, 0)
})

test('old resize timer does not retry a failed page after KB switch, while the new KB resize still auto-fills', async (t) => {
  const s = await setup(t, 'kb-a')
  s.vm.scrollContainer = { scrollHeight: 300, clientHeight: 600 }
  s.setHoldEntries(true)

  // Trigger outer 150ms resize timer on kb-a, then immediately switch to kb-b
  s.dispatchResize()
  await s.switchKb('kb-b')
  s.kbInfoRequests[1].d.resolve({ data: { id: 'kb-b', type: 'faq' } })
  await flush()

  // Settle kb-b total check and short first page (2 of 6)
  assert.equal(s.entryRequests[0].kb, 'kb-b')
  s.entryRequests[0].d.resolve({ data: { data: [], total: 6 } })
  await flush()
  assert.equal(s.entryRequests[1].kb, 'kb-b')
  s.entryRequests[1].d.resolve({
    data: {
      data: [
        { id: 201, standard_question: 'kb-b-1', answers: ['b1'] },
        { id: 202, standard_question: 'kb-b-2', answers: ['b2'] },
      ],
      total: 6,
    },
  })
  await flush()
  assert.equal(s.vm.entries.length, 2)
  assert.equal(s.vm.hasMore, true)

  // Fail page 2 on kb-b with 503
  const pB2 = s.vm.loadEntries(true)
  assert.equal(s.entryRequests.length, 3)
  assert.equal(s.entryRequests[2].kb, 'kb-b')
  assert.equal(s.entryRequests[2].opts.page, 2)
  s.entryRequests[2].d.reject(new Error('503 Service Unavailable'))
  await pB2
  await flush()

  const kbBPage2Count = () =>
    s.entryCalls.filter((c) => c.kb === 'kb-b' && c.opts.page === 2).length
  assert.equal(kbBPage2Count(), 1)
  assert.equal(s.errors.length, 1)
  assert.equal(s.vm.loading, false)
  assert.equal(s.vm.loadingMore, false)
  assert.equal(s.vm.hasMore, true)

  // Advancing 150ms + 350ms must NOT allow kb-a's resize timer to retry kb-b's page 2
  await s.tick(150)
  await s.tick(350)
  assert.equal(kbBPage2Count(), 1)
  assert.equal(s.errors.length, 1)
  assert.equal(s.vm.loading, false)
  assert.equal(s.vm.loadingMore, false)

  // A new resize triggered on kb-b itself still schedules auto-fill and loads page 2
  s.dispatchResize()
  await s.tick(150)
  assert.equal(kbBPage2Count(), 1)
  await s.tick(350)
  assert.equal(kbBPage2Count(), 2)
  assert.equal(s.entryRequests.at(-1)?.kb, 'kb-b')
  assert.equal(s.entryRequests.at(-1)?.opts.page, 2)

  s.entryRequests.at(-1)!.d.resolve({
    data: {
      data: [
        { id: 203, standard_question: 'kb-b-3', answers: ['b3'] },
        { id: 204, standard_question: 'kb-b-4', answers: ['b4'] },
      ],
      total: 6,
    },
  })
  await flush()
  assert.equal(s.vm.entries.length, 4)
  assert.equal(s.vm.loadingMore, false)
  assert.equal(s.vm.hasMore, true)
})
