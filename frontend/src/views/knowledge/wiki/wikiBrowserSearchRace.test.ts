import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import test, { type TestContext } from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import * as marked from 'marked'
import * as vue from 'vue'
import * as literalTilde from '../../../utils/markedLiteralTilde.ts'
import { fixture, flush } from '../../../test-utils/vueFixture.ts'

const DEBOUNCE_MS = 300
const GRAPH_DEBOUNCE_MS = 200
const file = new URL('./WikiBrowser.vue', import.meta.url)

function wikiPage(id: string) {
  return { id, slug: id, title: id, content: '', version: 1 }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

/**
 * Mounts the real WikiBrowser script behind a wrapper so the test can change
 * `knowledgeBaseId` after mount. Every searchWikiPages call is held open until
 * the test settles it, which lets tests choose the response order.
 */
async function setup(t: TestContext) {
  const f = fixture(t)
  const requests: { kbId: string; query: string; limit?: number; settle: ReturnType<typeof deferred<any>> }[] = []
  const searchWikiPages = (kbId: string, query: string, limit?: number) => {
    const settle = deferred<any>()
    requests.push({ kbId, query, limit, settle })
    return settle.promise
  }
  // While `hold` is set, listWikiPages stays pending so loadPages() can overlap a search.
  const pageLoads = { hold: false, calls: 0, pending: [] as ReturnType<typeof deferred<any>>[] }
  const listWikiPages = async () => {
    pageLoads.calls++
    if (!pageLoads.hold) return { pages: [], total: 0 }
    const settle = deferred<any>()
    pageLoads.pending.push(settle)
    return settle.promise
  }
  // While `hold` is set, listWikiFolders stays pending so loadCategoriesForType can be interrupted.
  const folderLoads = { hold: false, pending: [] as ReturnType<typeof deferred<any>>[] }
  const listWikiFolders = async () => {
    if (!folderLoads.hold) return { folders: [] }
    const settle = deferred<any>()
    folderLoads.pending.push(settle)
    return settle.promise
  }
  // While `hold` is set, getWikiGraph stays pending so select→ego can be interrupted mid-await.
  const graphLoads = { hold: false, kbIds: [] as string[], pending: [] as ReturnType<typeof deferred<any>>[] }
  const getWikiGraph = async (kbId: string) => {
    graphLoads.kbIds.push(kbId)
    if (!graphLoads.hold) return { data: { nodes: [], edges: [], meta: {} } }
    const settle = deferred<any>()
    graphLoads.pending.push(settle)
    return settle.promise
  }
  // While hold is set, getWikiIndex stays pending so loadIndex can be interrupted mid-await.
  const indexLoads = { hold: false, kbIds: [] as string[], pending: [] as ReturnType<typeof deferred<any>>[] }
  const getWikiIndex = async (kbId: string) => {
    indexLoads.kbIds.push(kbId)
    if (!indexLoads.hold) return { groups: [] }
    const settle = deferred<any>()
    indexLoads.pending.push(settle)
    return settle.promise
  }
  // handleGraphSearchSelect ends in openGraphDrawer(), which is its observable side effect.
  const drawerOpens: [string, string][] = []
  const pageDrawerLoads = { hold: false, pending: [] as ReturnType<typeof deferred<any>>[] }
  const getWikiPage = async (kbId: string, slug: string) => {
    drawerOpens.push([kbId, slug])
    if (!pageDrawerLoads.hold) return { data: wikiPage(slug) }
    const settle = deferred<any>()
    pageDrawerLoads.pending.push(settle)
    return settle.promise
  }
  const statsLoads = { hold: false, calls: 0, pending: [] as ReturnType<typeof deferred<any>>[] }
  const getWikiStats = async () => {
    statsLoads.calls++
    if (!statsLoads.hold) return {}
    const settle = deferred<any>()
    statsLoads.pending.push(settle)
    return settle.promise
  }
  const statusChanges: any[] = []
  const { descriptor } = parse(readFileSync(file, 'utf8'), { filename: file.pathname })
  const script = compileScript(descriptor, { id: 'wiki-search-race-test' }).content
    .replace('__expose();', '')
    .replace('return __returned__', '__expose(__returned__); return __returned__')
  const nodeRequire = createRequire(file)
  const dependencies: Record<string, unknown> = {
    vue,
    marked,
    'vue-router': { useRouter: () => ({}), useRoute: () => ({ query: {} }) },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: { success() {}, error() {} } },
    '@/stores/assistant': { useAssistantStore: () => ({ visible: false }) },
    '@/composables/useAssistantPageContext': { useAssistantPageContext() {} },
    '@/stores/settings': { useSettingsStore: () => ({}) },
    '@/api/wiki': {
      searchWikiPages,
      listWikiIssues: async () => [],
      listWikiPages,
      getWikiPage,
      getWikiGraph,
      listWikiFolders,
      getWikiIndex,
      getWikiStats,
    },
    '@/utils/security': { sanitizeMarkdownHTML: (html: string) => html, hydrateProtectedFileImages: async () => {} },
    '@/utils/markedLiteralTilde': literalTilde,
    'vue-virtual-scroller': {}, '@/api/knowledge-base': {}, '@/api/chat': {},
  }
  const compiled = f.evaluate(script, { ...dependencies, '@/utils/assistantDataChange': f.dataChange }, name => {
    if (name.endsWith('.vue')) return { default: {} }
    if (name.startsWith('.')) return nodeRequire(name)
    assert.fail(`Unexpected component dependency: ${name}`)
  })

  const state = vue.reactive({ knowledgeBaseId: 'kb' })
  const inner = vue.shallowRef<any>(null)
  const Inner = compiled.default
  Inner.render = () => null
  const Wrapper = {
    setup: () => () => vue.h(Inner, {
      knowledgeBaseId: state.knowledgeBaseId,
      onStatusChange: (payload: any) => { statusChanges.push(payload) },
      ref: inner,
    }),
  }
  const { close } = f.mount(Wrapper)
  await flush()
  const vm = inner.value
  assert.equal(vm.loading, false)

  const errors = t.mock.method(console, 'error', () => {})
  return {
    vm, requests, close, errors, drawerOpens, pageLoads, graphLoads, folderLoads, indexLoads, pageDrawerLoads, statsLoads, statusChanges,
    /** Starts an async vm call while getWikiGraph is held; wrapped so the pending promise is never returned raw. */
    async startGraphCall(call: () => Promise<void>) {
      graphLoads.hold = true
      const done = call()
      await flush()
      assert.ok(graphLoads.pending.length > 0, 'call must be waiting on getWikiGraph')
      return { done }
    },
    /** Resolves one held getWikiGraph request (default: the oldest) with the given nodes. */
    async resolveGraph(nodes: { slug: string; title: string }[], index = 0, mode: 'overview' | 'ego' = 'overview') {
      const [settle] = graphLoads.pending.splice(index, 1)
      settle.resolve({
        data: { nodes, edges: [], meta: { mode, total: nodes.length, returned: nodes.length, truncated: false } },
      })
      await flush()
    },
    /** Starts an async vm call while listWikiPages is held; wrapped like startGraphCall. */
    async startPageCall(call: () => Promise<unknown>) {
      pageLoads.hold = true
      const done = call()
      await flush()
      assert.ok(pageLoads.pending.length > 0, 'call must be waiting on listWikiPages')
      return { done }
    },
    async resolvePage(pages: unknown[], index = 0) {
      const [settle] = pageLoads.pending.splice(index, 1)
      settle.resolve({ data: { pages, total: pages.length } })
      await flush()
    },
    /** Starts a real loadPages() and leaves it pending on its page requests. */
    async startPagesLoad() {
      pageLoads.hold = true
      const done = vm.loadPages() as Promise<void>
      await flush()
      assert.ok(pageLoads.pending.length > 0, 'loadPages must be waiting on listWikiPages')
      return { done }
    },
    /** Resolves every page request loadPages() makes, including follow-up ones. */
    async finishPagesLoad(pending: { done: Promise<void> }, pages: unknown[] = []) {
      while (pageLoads.pending.length) {
        pageLoads.pending.shift()!.resolve({ data: { pages, total: pages.length } })
        await flush()
      }
      pageLoads.hold = false
      await pending.done
    },
    /** Starts select→ego and leaves it pending on getWikiGraph. */
    async startEgoSelect(slug: string) {
      graphLoads.hold = true
      const done = vm.handleGraphSearchSelect(slug) as Promise<void>
      await flush()
      assert.ok(graphLoads.pending.length > 0, 'select must be waiting on ego getWikiGraph')
      return { done }
    },
    async finishEgoSelect(pending: { done: Promise<void> }, nodes: { slug: string; title: string }[] = []) {
      while (graphLoads.pending.length) {
        graphLoads.pending.shift()!.resolve({
          data: { nodes, edges: [], meta: { mode: 'ego', total: nodes.length, returned: nodes.length, truncated: false } },
        })
        await flush()
      }
      graphLoads.hold = false
      await pending.done
    },
    /** Presses Enter in the graph search box and flushes until the fallback request is in flight. */
    async enter(inputValue: string) {
      void vm.handleGraphSearchEnter({ inputValue })
      await flush()
    },
    /** Types a query and lets the sidebar debounce fire, leaving one request in flight. */
    async search(query: string) {
      vm.searchQuery = query
      t.mock.timers.tick(DEBOUNCE_MS)
      await flush()
    },
    async switchKb(id: string) {
      state.knowledgeBaseId = id
      await flush()
    },
    async settle(index: number, pages: unknown[]) {
      requests[index].settle.resolve({ data: { pages } })
      await flush()
    },
    async fail(index: number) {
      requests[index].settle.reject(new Error(`boom-${index}`))
      await flush()
    },
    tick(ms: number) { t.mock.timers.tick(ms) },
  }
}

// Arrays created in the fixture's VM realm fail deepStrictEqual's prototype check.
const ids = (pages: any[] | null) => pages && Array.from(pages, p => p.id)

test('ignores out-of-order responses for results, seeded pages and loading', async t => {
  const s = await setup(t)
  await s.search('a')
  await s.search('ab')
  assert.deepEqual(s.requests.map(r => r.query), ['a', 'ab'])

  await s.settle(0, [wikiPage('stale')])
  assert.equal(s.vm.searchResults, null)
  assert.equal(s.vm.loading, true, 'stale response must not clear the newer search loading state')
  assert.equal(s.vm.pages.some((p: any) => p.id === 'stale'), false)

  await s.settle(1, [wikiPage('fresh')])
  assert.deepEqual(ids(s.vm.searchResults), ['fresh'])
  assert.equal(s.vm.loading, false)

  assert.deepEqual(ids(s.vm.pages), ['fresh'])
})

test('a stale response arriving after the newer one cannot overwrite it', async t => {
  const s = await setup(t)
  await s.search('a')
  await s.search('ab')

  await s.settle(1, [wikiPage('fresh')])
  await s.settle(0, [wikiPage('stale')])
  assert.deepEqual(ids(s.vm.searchResults), ['fresh'])
  assert.deepEqual(ids(s.vm.pages), ['fresh'])
  assert.equal(s.vm.loading, false)
})

test('invalidates the in-flight search as soon as the query changes inside the debounce window', async t => {
  const s = await setup(t)
  await s.search('a')
  assert.equal(s.vm.loading, true)

  s.vm.searchQuery = 'ab'
  assert.equal(s.vm.loading, false, 'loading is released synchronously')
  await s.settle(0, [wikiPage('stale')])
  assert.equal(s.vm.searchResults, null)
  assert.equal(s.vm.pages.length, 0)

  s.tick(DEBOUNCE_MS - 1)
  assert.equal(s.requests.length, 1)
  s.tick(1)
  assert.deepEqual(s.requests.map(r => r.query), ['a', 'ab'])
})

test('restarts the debounce on every keystroke and only searches the last query', async t => {
  const s = await setup(t)
  s.vm.searchQuery = 'a'
  s.tick(DEBOUNCE_MS - 100)
  s.vm.searchQuery = '  ab  '
  s.tick(DEBOUNCE_MS - 1)
  assert.equal(s.requests.length, 0)
  s.tick(1)
  assert.deepEqual(s.requests.map(r => [r.kbId, r.query]), [['kb', 'ab']])
})

test('clearing the query while a request is in flight keeps results cleared', async t => {
  const s = await setup(t)
  s.vm.searchResults = [wikiPage('old')]
  await s.search('a')

  s.vm.searchQuery = ''
  assert.equal(s.vm.searchResults, null, 'results reset immediately')
  assert.equal(s.vm.loading, false)

  await s.settle(0, [wikiPage('late')])
  assert.equal(s.vm.searchResults, null)
  assert.equal(s.vm.pages.length, 0)
  s.tick(DEBOUNCE_MS)
  assert.equal(s.requests.length, 1, 'clearing does not start another request')
})

test('whitespace-only Enter search resets results and invalidates the previous request', async t => {
  const s = await setup(t)
  await s.search('a')
  s.vm.searchQuery = '   '
  await s.vm.doSearch()
  assert.equal(s.vm.searchResults, null)
  assert.equal(s.vm.loading, false)
  await s.settle(0, [wikiPage('late')])
  assert.equal(s.vm.searchResults, null)
})

test('stale errors are ignored and do not clear or log over the newer search', async t => {
  const s = await setup(t)
  await s.search('a')
  await s.search('ab')

  await s.fail(0)
  assert.equal(s.errors.mock.callCount(), 0)
  assert.equal(s.vm.loading, true)

  await s.fail(1)
  assert.equal(s.errors.mock.callCount(), 1)
  assert.equal(s.vm.loading, false)
  assert.equal(s.vm.searchResults, null)
})

test('loading stays on until both overlapping loadPages and search finish: search finishes first', async t => {
  const s = await setup(t)
  const pagesDone = await s.startPagesLoad()
  assert.equal(s.vm.loading, true)
  await s.search('a')

  await s.settle(0, [wikiPage('hit')])
  assert.deepEqual(ids(s.vm.searchResults), ['hit'])
  assert.equal(s.vm.loading, true, 'finishing the search must not clear loadPages loading')

  await s.finishPagesLoad(pagesDone)
  assert.equal(s.vm.loading, false)
})

test('loading stays on until both overlapping loadPages and search finish: loadPages finishes first', async t => {
  const s = await setup(t)
  const pagesDone = await s.startPagesLoad()
  await s.search('a')

  await s.finishPagesLoad(pagesDone)
  assert.equal(s.vm.loading, true, 'finishing loadPages must not clear search loading')

  await s.settle(0, [wikiPage('hit')])
  assert.deepEqual(ids(s.vm.searchResults), ['hit'])
  assert.equal(s.vm.loading, false)
})

test('invalidating a search keeps loadPages loading and leaves no search loading behind', async t => {
  const s = await setup(t)
  const pagesDone = await s.startPagesLoad()
  await s.search('a')

  s.vm.searchQuery = ''
  assert.equal(s.vm.loading, true, 'query change must not clear loadPages loading')
  await s.settle(0, [wikiPage('late')])
  assert.equal(s.vm.searchResults, null)
  assert.equal(s.vm.loading, true)

  await s.finishPagesLoad(pagesDone)
  assert.equal(s.vm.loading, false, 'the invalidated search left no loading behind')
})

test('doSearch invalidates the previous request on entry, without the query watcher', async t => {
  const s = await setup(t)
  s.vm.searchQuery = 'a'
  // The query never changes after this point, so the sync watcher cannot do the invalidation.
  const first = s.vm.doSearch()
  const second = s.vm.doSearch()
  await flush()
  assert.equal(s.requests.length, 2)

  await s.settle(1, [wikiPage('fresh')])
  await s.settle(0, [wikiPage('stale')])
  await Promise.all([first, second])
  assert.deepEqual(ids(s.vm.searchResults), ['fresh'])
  assert.deepEqual(ids(s.vm.pages), ['fresh'])
  assert.equal(s.vm.loading, false)
})

test('doSearch keeps loading on while a superseded request settles first', async t => {
  const s = await setup(t)
  s.vm.searchQuery = 'a'
  s.vm.doSearch()
  s.vm.doSearch()
  await flush()

  await s.settle(0, [wikiPage('stale')])
  assert.equal(s.vm.searchResults, null)
  assert.equal(s.vm.loading, true)
  await s.settle(1, [wikiPage('fresh')])
  assert.deepEqual(ids(s.vm.searchResults), ['fresh'])
  assert.equal(s.vm.loading, false)
})

test('switching knowledge bases resets sidebar and graph state that came from the previous KB', async t => {
  const s = await setup(t)
  await s.search('a')
  await s.settle(0, [wikiPage('hit')])
  assert.deepEqual(ids(s.vm.pages), ['hit'])
  s.vm.searchResults = [wikiPage('hit')]
  s.vm.graphSearchOptions = [{ label: 'Old', value: 'old' }]
  s.vm.graphSearchValue = 'old'
  s.vm.searchQuery = 'typed'

  await s.switchKb('kb2')
  assert.equal(s.vm.searchQuery, '')
  assert.equal(s.vm.graphSearchValue, '')
  assert.equal(s.vm.searchResults, null)
  assert.deepEqual(Array.from(s.vm.graphSearchOptions), [])
  assert.deepEqual(Array.from(s.vm.pages), [])

  s.tick(DEBOUNCE_MS)
  assert.equal(s.requests.length, 1, 'the typed query must not be searched in the new KB')
})

test('switching knowledge bases drops an in-flight sidebar search without touching the query first', async t => {
  const s = await setup(t)
  await s.search('a')
  assert.equal(s.vm.loading, true)

  await s.switchKb('kb2')
  assert.equal(s.vm.loading, false)
  await s.settle(0, [wikiPage('other-kb')])
  assert.equal(s.vm.searchResults, null)
  assert.deepEqual(Array.from(s.vm.pages), [])
  assert.equal(s.vm.loading, false)
})

test('switching knowledge bases drops a pending debounced graph search and its loading state', async t => {
  const s = await setup(t)
  await s.vm.handleGraphRemoteSearch('graph')
  assert.equal(s.vm.graphSearchLoading, true)

  await s.switchKb('kb2')
  assert.equal(s.vm.graphSearchLoading, false)
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.equal(s.requests.length, 0, 'the graph debounce timer does not survive the KB switch')
})

test('a graph search response in flight during a KB switch is ignored', async t => {
  const s = await setup(t)
  await s.vm.handleGraphRemoteSearch('graph')
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.deepEqual(s.requests.map(r => [r.kbId, r.query]), [['kb', 'graph']])

  await s.switchKb('kb2')
  await s.settle(0, [wikiPage('other-kb')])
  assert.deepEqual(Array.from(s.vm.graphSearchOptions), [])
  assert.equal(s.vm.graphSearchLoading, false)
})

test('clearing the graph search input invalidates the pending and in-flight request', async t => {
  const s = await setup(t)
  await s.vm.handleGraphRemoteSearch('graph')
  await s.vm.handleGraphRemoteSearch('')
  assert.equal(s.vm.graphSearchLoading, false)
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.equal(s.requests.length, 0, 'the debounced request was cancelled')

  await s.vm.handleGraphRemoteSearch('graph')
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.equal(s.requests.length, 1)
  await s.vm.handleGraphRemoteSearch('')
  await s.settle(0, [wikiPage('late')])
  assert.deepEqual(Array.from(s.vm.graphSearchOptions), [])
  assert.equal(s.vm.graphSearchLoading, false)
})

test('a delayed select @search callback delivered after a KB switch does not search the new KB', async t => {
  const s = await setup(t)
  s.vm.handleGraphSearchInput() // the user typed in `kb`; TDesign debounces @search by 300ms
  await s.switchKb('kb2')

  await s.vm.handleGraphRemoteSearch('graph')
  assert.equal(s.vm.graphSearchLoading, false)
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.equal(s.requests.length, 0)

  // Typing in the new KB works normally.
  s.vm.handleGraphSearchInput()
  await s.vm.handleGraphRemoteSearch('graph')
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.deepEqual(s.requests.map(r => [r.kbId, r.query]), [['kb2', 'graph']])
})

test('Enter in the graph search opens the first hit when nothing supersedes it', async t => {
  const s = await setup(t)
  await s.enter('  term ')
  assert.deepEqual(s.requests.map(r => [r.kbId, r.query, r.limit]), [['kb', 'term', 1]])

  await s.settle(0, [wikiPage('hit')])
  assert.deepEqual(s.drawerOpens, [['kb', 'hit']])
})

test('an earlier Enter response cannot navigate after a later Enter', async t => {
  const s = await setup(t)
  await s.enter('a')
  await s.enter('b')
  assert.equal(s.requests.length, 2)

  await s.settle(1, [wikiPage('second')])
  await s.settle(0, [wikiPage('first')])
  assert.deepEqual(s.drawerOpens, [['kb', 'second']])
})

test('an earlier Enter response arriving first is dropped in favor of the later Enter', async t => {
  const s = await setup(t)
  await s.enter('a')
  await s.enter('b')

  await s.settle(0, [wikiPage('first')])
  assert.deepEqual(s.drawerOpens, [])
  await s.settle(1, [wikiPage('second')])
  assert.deepEqual(s.drawerOpens, [['kb', 'second']])
})

test('an Enter response from the previous KB cannot navigate after a KB switch', async t => {
  const s = await setup(t)
  await s.enter('a')
  await s.switchKb('kb2')

  await s.settle(0, [wikiPage('old-kb')])
  assert.deepEqual(s.drawerOpens, [])
})

test('an Enter error from the previous KB is not logged after a KB switch', async t => {
  const s = await setup(t)
  await s.enter('a')
  await s.switchKb('kb2')

  await s.fail(0)
  assert.equal(s.errors.mock.callCount(), 0)
})

test('an Enter response is dropped once the user types again', async t => {
  const s = await setup(t)
  await s.enter('a')
  // Further keystrokes bump graphEnterSeq via @input-change; the delayed @search
  // callback itself must not.
  s.vm.handleGraphSearchInput()

  await s.settle(0, [wikiPage('first')])
  assert.deepEqual(s.drawerOpens, [])
})

test('clearing the graph search input drops an Enter response in flight', async t => {
  const s = await setup(t)
  await s.enter('a')
  await s.vm.handleGraphRemoteSearch('')

  await s.settle(0, [wikiPage('first')])
  assert.deepEqual(s.drawerOpens, [])
})

test('an Enter response arriving after unmount cannot navigate', async t => {
  const s = await setup(t)
  await s.enter('a')

  s.close()
  await s.settle(0, [wikiPage('late')])
  assert.deepEqual(s.drawerOpens, [])
})

test('unmount ignores an in-flight sidebar search without the query changing before close', async t => {
  const s = await setup(t)
  await s.search('a')
  assert.equal(s.vm.loading, true)

  s.close()
  assert.equal(s.vm.loading, false)
  await s.settle(0, [wikiPage('late')])
  assert.equal(s.vm.searchResults, null)
  assert.deepEqual(Array.from(s.vm.pages), [])
  assert.equal(s.vm.loading, false)
})

test('unmount cancels a pending sidebar debounce that nothing else invalidated', async t => {
  const s = await setup(t)
  s.vm.searchQuery = 'a'

  s.close()
  s.tick(DEBOUNCE_MS)
  assert.equal(s.requests.length, 0)
})

test('unmount cancels a pending graph debounce', async t => {
  const s = await setup(t)
  await s.vm.handleGraphRemoteSearch('graph')

  s.close()
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.equal(s.requests.length, 0)
})

test('unmount ignores a graph search response that is already in flight', async t => {
  const s = await setup(t)
  await s.vm.handleGraphRemoteSearch('graph')
  s.tick(GRAPH_DEBOUNCE_MS)
  s.close()

  await s.settle(0, [wikiPage('late')])
  assert.deepEqual(Array.from(s.vm.graphSearchOptions), [])
})

test('WikiBrowser template wires @input-change to handleGraphSearchInput', () => {
  const source = readFileSync(file, 'utf8')
  assert.match(source, /@input-change="handleGraphSearchInput"/)
})

test('a stale graph suggestion settling does not clear newer suggestion loading', async t => {
  const s = await setup(t)
  s.vm.handleGraphSearchInput()
  await s.vm.handleGraphRemoteSearch('a')
  s.tick(GRAPH_DEBOUNCE_MS)
  s.vm.handleGraphSearchInput()
  await s.vm.handleGraphRemoteSearch('ab')
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.equal(s.requests.length, 2)
  assert.equal(s.vm.graphSearchLoading, true)

  await s.settle(0, [wikiPage('stale')])
  assert.equal(s.vm.graphSearchLoading, true, 'stale suggestion must not clear newer loading')
  assert.deepEqual(Array.from(s.vm.graphSearchOptions), [])

  await s.settle(1, [wikiPage('fresh')])
  assert.equal(s.vm.graphSearchLoading, false)
  assert.deepEqual(
    Array.from(s.vm.graphSearchOptions, (o: { label: string; value: string }) => [o.label, o.value]),
    [['fresh', 'fresh']],
  )
})

test('type then immediate Enter survives the delayed @search callback', async t => {
  const s = await setup(t)
  // User typed; TDesign will deliver @search ~300ms later.
  s.vm.handleGraphSearchInput()
  await s.enter('term')
  assert.deepEqual(s.requests.map(r => [r.query, r.limit]), [['term', 1]])

  // Delayed @search must not bump graphEnterSeq and kill the Enter fallback.
  await s.vm.handleGraphRemoteSearch('term')
  await s.settle(0, [wikiPage('hit')])
  assert.deepEqual(s.drawerOpens, [['kb', 'hit']])
})

test('handleGraphSearchSelect ego getWikiGraph interrupted by KB switch does not open drawer', async t => {
  const s = await setup(t)
  const pending = await s.startEgoSelect('missing-slug')
  await s.switchKb('kb2')
  await s.finishEgoSelect(pending, [{ slug: 'missing-slug', title: 'Missing' }])
  assert.deepEqual(s.drawerOpens, [])
})

test('queued @search across A to B to A is dropped without a fresh input', async t => {
  const s = await setup(t)
  s.vm.handleGraphSearchInput()
  await s.switchKb('kb2')
  await s.switchKb('kb')

  await s.vm.handleGraphRemoteSearch('graph')
  assert.equal(s.vm.graphSearchLoading, false)
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.equal(s.requests.length, 0, 'A→B→A delayed @search must not search without new input')
})

test('queued @search after unmount is dropped', async t => {
  const s = await setup(t)
  s.vm.handleGraphSearchInput()
  s.close()

  await s.vm.handleGraphRemoteSearch('graph')
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.equal(s.requests.length, 0)
})

test('overlapping loadPages keep loading true until all finish', async t => {
  const s = await setup(t)
  const first = await s.startPagesLoad()
  assert.equal(s.vm.loading, true)

  // Second loadPages returns early on in-flight buckets but still owns loading.
  const second = { done: s.vm.loadPages() as Promise<void> }
  await flush()
  await second.done
  assert.equal(s.vm.loading, true, 'first loadPages still owns loading after the overlapping one finishes')

  await s.finishPagesLoad(first)
  assert.equal(s.vm.loading, false)
})

test('cross-KB loadPages cannot overwrite pages or linger default graph candidates', async t => {
  const s = await setup(t)
  s.vm.graphSearchDefaultOptions = [{ label: 'Old', value: 'old' }]
  const pending = await s.startPagesLoad()

  await s.switchKb('kb2')
  assert.deepEqual(Array.from(s.vm.graphSearchDefaultOptions), [])
  assert.deepEqual(Array.from(s.vm.pages), [])

  await s.finishPagesLoad(pending, [wikiPage('old-kb')])
  assert.equal(s.vm.pages.some((p: any) => p.id === 'old-kb'), false)
  assert.deepEqual(Array.from(s.vm.pages), [])
})

// ── Round 3 review: graph ownership ─────────────────────────────────────────

test('a stale overview loadGraph cannot overwrite the new KB graph state', async t => {
  const s = await setup(t)
  const pending = await s.startGraphCall(() => s.vm.loadGraph())
  await s.switchKb('kb2')
  assert.equal(s.vm.graphData, null)
  assert.equal(s.vm.graphLoading, false, 'KB switch releases graph loading')

  await s.resolveGraph([{ slug: 'old-kb-page', title: 'Old' }])
  await pending.done
  assert.equal(s.vm.graphData, null)
  assert.deepEqual(Array.from(s.vm.graphSearchDefaultOptions), [])
  assert.equal(s.vm.graphSelectedSlug, null)
  assert.equal(s.vm.graphLoading, false)
})

test('a stale overview loadGraph superseded by a newer one in the same KB is dropped', async t => {
  const s = await setup(t)
  const first = await s.startGraphCall(() => s.vm.loadGraph())
  const second = await s.startGraphCall(() => s.vm.loadGraph())
  assert.equal(s.graphLoads.pending.length, 2)

  await s.resolveGraph([{ slug: 'fresh', title: 'Fresh' }], 1)
  await second.done
  await s.resolveGraph([{ slug: 'stale', title: 'Stale' }], 0)
  await first.done
  assert.deepEqual(Array.from(s.vm.graphSearchDefaultOptions, (o: any) => o.value), ['fresh'])
  assert.deepEqual(Array.from(s.vm.graphData.nodes, (n: any) => n.slug), ['fresh'])
  assert.equal(s.vm.graphLoading, false)
})

test('a stale overview loadGraph after unmount writes nothing', async t => {
  const s = await setup(t)
  const pending = await s.startGraphCall(() => s.vm.loadGraph())
  s.close()
  await s.resolveGraph([{ slug: 'late', title: 'Late' }])
  await pending.done
  assert.equal(s.vm.graphData, null)
  assert.deepEqual(Array.from(s.vm.graphSearchDefaultOptions), [])
})

test('a stale loadEgoGraph cannot overwrite the new KB graph state', async t => {
  const s = await setup(t)
  const pending = await s.startGraphCall(() => s.vm.loadEgoGraph('old-center'))
  await s.switchKb('kb2')
  assert.equal(s.vm.graphLoading, false)

  await s.resolveGraph([{ slug: 'old-center', title: 'Old' }], 0, 'ego')
  await pending.done
  assert.equal(s.vm.graphData, null)
  assert.equal(s.vm.graphSelectedSlug, null)
  assert.equal(s.vm.graphHighlightSlug, null)
  assert.equal(s.vm.graphMode, 'overview')
  assert.equal(s.vm.graphLoading, false)
})

test('loadEgoGraph honors the caller ownership check after getWikiGraph returns', async t => {
  const s = await setup(t)
  let current = true
  const pending = await s.startGraphCall(() => s.vm.loadEgoGraph('x', 1, () => current))
  current = false
  await s.resolveGraph([{ slug: 'x', title: 'X' }], 0, 'ego')
  await pending.done
  assert.equal(s.vm.graphData, null)
  assert.equal(s.vm.graphSelectedSlug, null)
})

test('a stale overview loadGraph does not overwrite a newer ego graph in the same KB', async t => {
  const s = await setup(t)
  const overview = await s.startGraphCall(() => s.vm.loadGraph())
  const ego = await s.startGraphCall(() => s.vm.loadEgoGraph('center'))

  await s.resolveGraph([{ slug: 'center', title: 'Center' }], 1, 'ego')
  await ego.done
  await s.resolveGraph([{ slug: 'top', title: 'Top' }], 0)
  await overview.done
  assert.equal(s.vm.graphMode, 'ego')
  assert.equal(s.vm.graphSelectedSlug, 'center')
  assert.deepEqual(Array.from(s.vm.graphSearchDefaultOptions), [], 'overview seeding is skipped for the stale load')
})

// ── Round 3 review: sidebar page ownership ──────────────────────────────────

test('KB switch clears pagesByType and releases loadPages loading', async t => {
  const s = await setup(t)
  const pagesDone = await s.startPagesLoad()
  await s.finishPagesLoad(pagesDone, [wikiPage('a')])
  assert.ok(Object.keys(s.vm.pagesByType).length > 0)

  await s.switchKb('kb2')
  assert.deepEqual(Object.keys(s.vm.pagesByType), [])
  assert.deepEqual(Array.from(s.vm.pages), [])
})

test('KB switch drops in-flight loadPages ownership so a later load keeps loading on its own', async t => {
  const s = await setup(t)
  const old = await s.startPagesLoad()
  const oldCount = s.pageLoads.pending.length
  await s.switchKb('kb2')
  assert.equal(s.vm.loading, false)

  const fresh = { done: s.vm.loadPages() as Promise<void> }
  await flush()
  assert.equal(s.vm.loading, true)

  for (let i = 0; i < oldCount; i++) await s.resolvePage([wikiPage('old-kb')])
  await old.done
  assert.equal(s.vm.loading, true, 'the finished stale load must not clear or skew the new load')
  assert.equal(s.vm.pages.some((p: any) => p.id === 'old-kb'), false)

  await s.finishPagesLoad(fresh)
  assert.equal(s.vm.loading, false)
})

test('a cross-KB loadFlatPagesForType cannot write into buckets or pages', async t => {
  const s = await setup(t)
  s.vm.ensureBucket('probe')
  const orphan = s.vm.pagesByType.probe
  const pending = await s.startPageCall(() => s.vm.loadFlatPagesForType('probe', true))

  await s.switchKb('kb2')
  await s.resolvePage([wikiPage('old-kb')])
  await pending.done
  assert.equal(orphan.flatInitialized, false)
  assert.deepEqual(Array.from(orphan.flatItems), [])
  assert.deepEqual(Array.from(s.vm.pages), [])
  assert.deepEqual(Object.keys(s.vm.pagesByType), [])
})

test('an A to B to A loadPagesForType response cannot write into the new KB-A buckets', async t => {
  const s = await setup(t)
  s.vm.ensureBucket('probe')
  const orphan = s.vm.pagesByType.probe
  const pending = await s.startPageCall(() => s.vm.loadPagesForType('probe', { reset: true }))

  await s.switchKb('kb2')
  await s.switchKb('kb')
  await s.resolvePage([wikiPage('stale-a')])
  await pending.done
  assert.equal(orphan.initialized, false)
  assert.deepEqual(Array.from(orphan.items), [])
  assert.deepEqual(Array.from(s.vm.pages), [])
  assert.deepEqual(Object.keys(s.vm.pagesByType), [])
})

test('a cross-KB loadCategoriesForType is dropped and its error is not logged', async t => {
  const s = await setup(t)
  s.vm.ensureBucket('probe')
  const orphan = s.vm.pagesByType.probe
  s.folderLoads.hold = true
  const done = s.vm.loadCategoriesForType('probe', { reset: true }) as Promise<void>
  await flush()
  assert.equal(s.folderLoads.pending.length, 1)

  await s.switchKb('kb2')
  s.folderLoads.pending[0].resolve({
    folders: [{ id: 'f1', path: 'old', page_count: 1 }],
  })
  await done
  assert.equal(orphan.categoriesInitialized, false)
  assert.deepEqual(Array.from(orphan.categoryPaths), [])

  const failing = s.vm.loadCategoriesForType('probe', { reset: true }) as Promise<void>
  await flush()
  await s.switchKb('kb3')
  s.folderLoads.pending[1].reject(new Error('boom'))
  await failing
  assert.equal(s.errors.mock.callCount(), 0)
})

// ── Round 3 review: graph suggestions invalidate while typing ───────────────

test('typing invalidates a pending debounced graph suggestion before it fires', async t => {
  const s = await setup(t)
  s.vm.handleGraphSearchInput('a')
  await s.vm.handleGraphRemoteSearch('a')
  assert.equal(s.vm.graphSearchLoading, true)

  s.vm.handleGraphSearchInput('ab')
  assert.equal(s.vm.graphSearchLoading, false)
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.equal(s.requests.length, 0, 'the debounce for the old text was cancelled by typing')

  await s.vm.handleGraphRemoteSearch('ab')
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.deepEqual(s.requests.map(r => r.query), ['ab'])
})

test('typing invalidates an in-flight graph suggestion', async t => {
  const s = await setup(t)
  s.vm.handleGraphSearchInput('a')
  await s.vm.handleGraphRemoteSearch('a')
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.equal(s.requests.length, 1)

  s.vm.handleGraphSearchInput('ab')
  assert.equal(s.vm.graphSearchLoading, false)
  await s.settle(0, [wikiPage('stale')])
  assert.deepEqual(Array.from(s.vm.graphSearchOptions), [])
})

test('a delayed @search whose text no longer matches the typed text is dropped', async t => {
  const s = await setup(t)
  s.vm.handleGraphSearchInput('new')
  await s.vm.handleGraphRemoteSearch('old')
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.equal(s.requests.length, 0)
})

test('KB-B handleGraphSearchInput("") does not authorize a queued KB-A @search("old")', async t => {
  const s = await setup(t)
  s.vm.handleGraphSearchInput('old')
  await s.switchKb('kb2')
  s.vm.handleGraphSearchInput('')

  await s.vm.handleGraphRemoteSearch('old')
  assert.equal(s.vm.graphSearchLoading, false)
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.equal(s.requests.length, 0, 'the queued KB-A search must not query KB B')

  // Fresh typing in KB B is accepted again.
  s.vm.handleGraphSearchInput('new')
  await s.vm.handleGraphRemoteSearch('new')
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.deepEqual(s.requests.map(r => [r.kbId, r.query]), [['kb2', 'new']])
})

test('handleGraphRemoteSearch after unmount does nothing, even for an empty keyword', async t => {
  const s = await setup(t)
  s.vm.handleGraphSearchInput('a')
  s.close()
  await s.vm.handleGraphRemoteSearch('a')
  await s.vm.handleGraphRemoteSearch('')
  s.tick(GRAPH_DEBOUNCE_MS)
  assert.equal(s.requests.length, 0)
})

// ── Round 3 review: Enter races ─────────────────────────────────────────────

test('a queued Enter after unmount does not call searchWikiPages', async t => {
  const s = await setup(t)
  s.close()
  await s.vm.handleGraphSearchEnter({ inputValue: 'a' })
  assert.equal(s.requests.length, 0)
})

test('a queued select after unmount does nothing', async t => {
  const s = await setup(t)
  s.close()
  await s.vm.handleGraphSearchSelect('x')
  assert.deepEqual(s.drawerOpens, [])
})

test('an explicit select cancels an in-flight Enter fallback', async t => {
  const s = await setup(t)
  await s.enter('a')
  assert.equal(s.requests.length, 1)

  await s.vm.handleGraphSearchSelect('picked')
  assert.deepEqual(s.drawerOpens, [['kb', 'picked']])

  await s.settle(0, [wikiPage('late-enter')])
  assert.deepEqual(s.drawerOpens, [['kb', 'picked']], 'the late Enter response must not navigate')
})

// ── Round 3 review: 300ms select-clear timer ────────────────────────────────

test('the 300ms select clear timer clears the value when nothing superseded it', async t => {
  const s = await setup(t)
  await s.vm.handleGraphSearchSelect('one')
  s.vm.graphSearchValue = 'one'
  s.tick(300)
  assert.equal(s.vm.graphSearchValue, '')
})

test('the 300ms select clear timer does not clear after a newer selection started', async t => {
  const s = await setup(t)
  await s.vm.handleGraphSearchSelect('one')
  s.vm.graphSearchValue = 'two'
  const second = await s.startGraphCall(() => s.vm.handleGraphSearchSelect('two'))

  s.tick(300)
  assert.equal(s.vm.graphSearchValue, 'two', 'the first selection no longer owns the select text')

  await s.resolveGraph([{ slug: 'two', title: 'Two' }], 0, 'ego')
  await second.done
  s.tick(300)
  assert.equal(s.vm.graphSearchValue, '', 'the newest selection still clears it')
})

test('the 300ms select clear timer does not clear after a KB switch', async t => {
  const s = await setup(t)
  await s.vm.handleGraphSearchSelect('one')
  await s.switchKb('kb2')
  s.vm.graphSearchValue = 'typed-in-kb2'
  s.tick(300)
  assert.equal(s.vm.graphSearchValue, 'typed-in-kb2')
})

// ── Round 5 review: KB-keyed mount, index/bloom ownership, input epoch ─────

const SCHEDULE_CLEAR_MS = 300

test('KnowledgeBase.vue keys <WikiBrowser> by kbId and guards mount until kbInfo matches kbId', () => {
  const source = readFileSync(new URL('../KnowledgeBase.vue', import.meta.url), 'utf8')
  assert.match(source, /<WikiBrowser\b[^>]*v-if="kbId && kbInfo\?\.id === kbId"[^>]*:key="kbId"/)
})

test('KB switch clears reader, index, drawer and canvas state without reloading pages', async t => {
  const s = await setup(t)
  const container = { innerHTML: '<svg></svg>' }
  s.vm.graphRef = container
  s.vm.selectedPage = wikiPage('old')
  s.vm.activeSystemView = 'index'
  s.vm.indexMarkdown = 'old intro\n'
  s.vm.indexAvailable = true
  s.vm.indexLoading = true
  s.vm.graphDrawerVisible = true
  s.vm.graphDrawerPage = wikiPage('old')
  const callsBefore = s.pageLoads.calls

  await s.switchKb('kb2')
  assert.equal(s.vm.selectedPage, null)
  assert.equal(s.vm.activeSystemView, '')
  assert.equal(s.vm.indexMarkdown, '')
  assert.equal(s.vm.indexAvailable, false)
  assert.equal(s.vm.indexLoading, false)
  assert.equal(s.vm.graphDrawerVisible, false)
  assert.equal(s.vm.graphDrawerPage, null)
  assert.equal(container.innerHTML, '', 'stale SVG nodes are removed')
  assert.equal(s.pageLoads.calls, callsBefore, 'the watcher must not call loadPages')
})

test('a stale loadIndex from KB A cannot overwrite KB B index state', async t => {
  const s = await setup(t)
  s.indexLoads.hold = true
  const a = { done: s.vm.loadIndex() as Promise<void> }
  await flush()
  await s.switchKb('kb2')
  const b = { done: s.vm.loadIndex() as Promise<void> }
  await flush()
  assert.deepEqual(s.indexLoads.kbIds.slice(-2), ['kb', 'kb2'])
  assert.equal(s.indexLoads.pending.length, 2)

  s.indexLoads.pending[1].resolve({ data: { intro: 'B intro' } })
  await flush()
  await b.done
  assert.equal(s.vm.indexMarkdown, 'B intro\n')
  assert.equal(s.vm.indexAvailable, true)

  s.indexLoads.pending[0].resolve({ data: { intro: 'A intro' } })
  await flush()
  await a.done
  assert.equal(s.vm.indexMarkdown, 'B intro\n')
  assert.equal(s.vm.indexAvailable, true)
})

test('a stale loadIndex after a KB switch writes nothing and its error is not logged', async t => {
  const s = await setup(t)
  s.indexLoads.hold = true
  const ok = { done: s.vm.loadIndex() as Promise<void> }
  const failing = { done: s.vm.loadIndex() as Promise<void> }
  await flush()
  await s.switchKb('kb2')

  s.indexLoads.pending[0].resolve({ data: { intro: 'A intro' } })
  s.indexLoads.pending[1].reject(new Error('boom'))
  await flush()
  await ok.done
  await failing.done
  assert.equal(s.vm.indexMarkdown, '')
  assert.equal(s.vm.indexAvailable, false)
  assert.equal(s.errors.mock.callCount(), 0)
})

test('a loadIndex response arriving after unmount writes nothing', async t => {
  const s = await setup(t)
  s.vm.indexAvailable = false // the mount-time loadPages already probed the index
  s.indexLoads.hold = true
  const pending = { done: s.vm.loadIndex() as Promise<void> }
  await flush()

  s.close()
  s.indexLoads.pending[0].resolve({ data: { intro: 'late' } })
  await flush()
  await pending.done
  assert.equal(s.vm.indexMarkdown, '')
  assert.equal(s.vm.indexAvailable, false)
})

/** Builds an ego graph centered on `slug` in the current KB. */
async function enterEgoGraph(s: Awaited<ReturnType<typeof setup>>, slug: string) {
  const ego = await s.startGraphCall(() => s.vm.loadEgoGraph(slug))
  await s.resolveGraph([{ slug, title: slug }], 0, 'ego')
  await ego.done
  s.graphLoads.hold = false
  assert.equal(s.vm.graphMode, 'ego')
}

test('a stale loadBloomNeighbors from KB A cannot merge nodes into KB B graphData', async t => {
  const s = await setup(t)
  await enterEgoGraph(s, 'a-center')
  const bloom = await s.startGraphCall(() => s.vm.loadBloomNeighbors('a-center'))
  assert.equal(s.graphLoads.kbIds.at(-1), 'kb', 'bloom queries the KB it started in')

  await s.switchKb('kb2')
  // KB B builds its own ego graph and is still loading when the stale bloom lands.
  const egoB = await s.startGraphCall(() => s.vm.loadEgoGraph('b-center'))
  await s.resolveGraph([{ slug: 'a-neighbor', title: 'A neighbor' }], 0, 'ego')
  await bloom.done
  assert.equal(s.vm.graphData, null, 'stale bloom must not write graphData while KB B loads')
  assert.equal(s.vm.graphLoading, true, 'stale bloom must not clear KB B loading')

  await s.resolveGraph([{ slug: 'b-center', title: 'B center' }], 0, 'ego')
  await egoB.done
  assert.deepEqual(Array.from(s.vm.graphData.nodes, (n: { slug: string }) => n.slug), ['b-center'])
  assert.equal(s.vm.graphLoading, false)
})

test('a stale loadBloomNeighbors cannot merge into a KB B graph that already finished loading', async t => {
  const s = await setup(t)
  await enterEgoGraph(s, 'a-center')
  const bloom = await s.startGraphCall(() => s.vm.loadBloomNeighbors('a-center'))

  await s.switchKb('kb2')
  // KB B's ego load is queued behind the stale bloom request; finish B first.
  const egoB = await s.startGraphCall(() => s.vm.loadEgoGraph('b-center'))
  await s.resolveGraph([{ slug: 'b-center', title: 'B center' }], 1, 'ego')
  await egoB.done
  assert.equal(s.vm.graphLoading, false)

  await s.resolveGraph([{ slug: 'a-neighbor', title: 'A neighbor' }], 0, 'ego')
  await bloom.done
  assert.deepEqual(Array.from(s.vm.graphData.nodes, (n: { slug: string }) => n.slug), ['b-center'])
})

test('a loadBloomNeighbors error from the previous KB is not logged', async t => {
  const s = await setup(t)
  await enterEgoGraph(s, 'a-center')
  const bloom = await s.startGraphCall(() => s.vm.loadBloomNeighbors('a-center'))

  await s.switchKb('kb2')
  const [settle] = s.graphLoads.pending.splice(0, 1)
  settle.reject(new Error('boom'))
  await flush()
  await bloom.done
  assert.equal(s.errors.mock.callCount(), 0)
})

test('a delayed empty @search("") from KB A does not cancel KB B Enter', async t => {
  const s = await setup(t)
  await s.switchKb('kb2')
  s.vm.handleGraphSearchInput('term')
  await s.enter('term')
  assert.deepEqual(s.requests.map(r => [r.kbId, r.query]), [['kb2', 'term']])

  await s.vm.handleGraphRemoteSearch('')
  await s.settle(0, [wikiPage('hit')])
  assert.deepEqual(s.drawerOpens, [['kb2', 'hit']])
})

test('a delayed empty @search("") right after a KB switch does not clear KB B suggestions', async t => {
  const s = await setup(t)
  s.vm.handleGraphSearchInput('old')
  await s.switchKb('kb2')
  s.vm.graphSearchOptions = [{ label: 'B', value: 'b' }]

  await s.vm.handleGraphRemoteSearch('')
  assert.deepEqual(Array.from(s.vm.graphSearchOptions, (o: { value: string }) => o.value), ['b'])
})

test('an empty @search("") still clears when the latest input is empty', async t => {
  const s = await setup(t)
  s.vm.handleGraphSearchInput('a')
  await s.enter('a')
  s.vm.handleGraphSearchInput('')
  await s.vm.handleGraphRemoteSearch('')
  await s.settle(0, [wikiPage('late')])
  assert.deepEqual(s.drawerOpens, [])
})

test('a queued KB-A Enter delivered after a KB switch does not search KB B', async t => {
  const s = await setup(t)
  s.vm.handleGraphSearchInput('term')
  await s.switchKb('kb2')

  await s.enter('term')
  assert.equal(s.requests.length, 0, 'no fresh input in KB B yet')

  // Fresh typing in KB B re-enables Enter.
  s.vm.handleGraphSearchInput('term')
  await s.enter('term')
  assert.deepEqual(s.requests.map(r => [r.kbId, r.query]), [['kb2', 'term']])
})

test('an Enter whose text no longer matches the latest typed text does not search', async t => {
  const s = await setup(t)
  s.vm.handleGraphSearchInput('new')
  await s.enter('old')
  assert.equal(s.requests.length, 0)
})

test('a late scheduleGraphSearchClear does not cancel a newer selection clear timer', async t => {
  const s = await setup(t)
  s.vm.graphSearchValue = 'picked'
  s.vm.scheduleGraphSearchClear(() => true)
  s.vm.scheduleGraphSearchClear(() => false)

  s.tick(SCHEDULE_CLEAR_MS)
  assert.equal(s.vm.graphSearchValue, '', 'the newer selection timer still fires')
})

test('selecting an off-canvas node then cancelling via another selection restores graphReady instead of leaving the overlay up', async t => {
  const s = await setup(t)
  s.vm.graphData = { nodes: [{ slug: 'existing', title: 'Existing' }], edges: [], meta: { mode: 'overview', total: 1, returned: 1, truncated: false } }
  s.vm.graphReady = true

  const offCanvas = await s.startEgoSelect('off-canvas')
  assert.equal(s.vm.graphReady, false)

  // User picks a newer node before off-canvas ego returns, invalidating off-canvas caller ownership.
  await s.finishEgoSelect(await s.startEgoSelect('newer'), [{ slug: 'newer', title: 'Newer' }])
  assert.equal(s.vm.graphData.nodes[0].slug, 'newer')

  // Simulate an already-ready canvas before another cancelled ego fetch begins.
  s.vm.graphReady = true
  const cancelled = await s.startGraphCall(() => s.vm.loadEgoGraph('stale', 1, () => false))
  assert.equal(s.vm.graphReady, false)
  await s.resolveGraph([{ slug: 'stale', title: 'Stale' }], 0, 'ego')
  await cancelled.done

  assert.equal(s.vm.graphLoading, false)
  assert.equal(s.vm.graphReady, true, 'dropped loadEgoGraph must restore graphReady when prior canvas stays intact')
  await offCanvas.done
})

test('300ms select clear fires even while openGraphDrawer is still pending so users can re-select the same candidate', async t => {
  const s = await setup(t)
  s.vm.graphData = { nodes: [{ slug: 'node-a', title: 'Node A' }], edges: [], meta: { mode: 'ego', total: 1, returned: 1, truncated: false } }
  s.vm.graphSearchValue = 'node-a'
  s.pageDrawerLoads.hold = true

  const pendingSelect = { done: s.vm.handleGraphSearchSelect('node-a') as Promise<void> }
  await flush()
  assert.equal(s.pageDrawerLoads.pending.length, 1)

  s.tick(SCHEDULE_CLEAR_MS)
  assert.equal(s.vm.graphSearchValue, '', 'graphSearchValue must clear after 300ms without waiting for drawer response')

  s.pageDrawerLoads.pending.shift()!.resolve({ data: wikiPage('node-a') })
  await flush()
  await pendingSelect.done
})

test('loadStats resolving after unmount does not emit status-change or start a 5s polling timer', async t => {
  const intervalCalls = t.mock.method(globalThis, 'setInterval', (() => 99999 as any))
  t.mock.method(globalThis, 'clearInterval', () => {})
  const s = await setup(t)
  s.statsLoads.hold = true
  const statDone = { done: s.vm.loadStats() as Promise<void> }
  await flush()
  const statusCountBeforeUnmount = s.statusChanges.length

  s.close()
  s.statsLoads.pending.shift()!.resolve({ data: { is_active: true, pending_tasks: 2 } })
  await flush()
  await statDone.done

  assert.equal(s.statusChanges.length, statusCountBeforeUnmount, 'unmounted loadStats must not emit status-change')
  assert.equal(intervalCalls.mock.callCount(), 0, 'unmounted loadStats must not schedule a 5s stats polling interval')
})

test('loadEgoGraph with empty type filter still clears graphLoading when superseded before nextTick', async t => {
  const s = await setup(t)
  s.vm.graphFilterTypes = new Set()
  let current = true
  const loadingPromise = s.vm.loadEgoGraph('off-canvas', 1, () => current)
  assert.equal(s.vm.graphLoading, true)

  // Caller loses ownership (e.g. an on-canvas selection superseded it) before await nextTick() settles.
  current = false
  await loadingPromise
  assert.equal(s.vm.graphLoading, false)
})

test('openGraphDrawer ignores out-of-order click/search responses, KB switches, and unmount', async t => {
  const s = await setup(t)
  s.vm.graphData = {
    nodes: [{ slug: 'page-a', title: 'Page A' }, { slug: 'page-b', title: 'Page B' }, { slug: 'page-c', title: 'Page C' }],
    edges: [],
    meta: { mode: 'overview', total: 3, returned: 3, truncated: false },
  }
  s.pageDrawerLoads.hold = true

  // 1. Canvas click on B arms the 220ms timer; a search selection for A within 220ms supersedes B.
  s.vm.scheduleGraphNodeClick('page-b')
  const searchOpen = s.vm.handleGraphSearchSelect('page-a')
  await flush()
  s.tick(220)
  await flush()
  assert.deepEqual(s.drawerOpens, [['kb', 'page-a']])
  s.pageDrawerLoads.pending.shift()!.resolve({ data: wikiPage('page-a') })
  await searchOpen
  assert.equal(s.vm.graphDrawerVisible, true)
  assert.equal(s.vm.graphDrawerPage?.slug, 'page-a')

  // 2. Canvas click on B after search A starts supersedes an in-flight search A drawer load,
  // while the 300ms search input clear timer for A still clears graphSearchValue.
  s.vm.graphDrawerVisible = false
  s.vm.graphDrawerPage = null
  s.vm.graphSearchValue = 'page-a'
  const slowSearchA = await s.startEgoSelect('page-a')
  await s.resolveGraph([{ slug: 'page-a', title: 'Page A' }, { slug: 'page-b', title: 'Page B' }], 0, 'ego')
  s.graphLoads.hold = false
  await flush()
  s.vm.scheduleGraphNodeClick('page-b')
  s.tick(220)
  await flush()
  assert.equal(s.vm.graphSelectedSlug, 'page-b')
  assert.equal(s.pageDrawerLoads.pending.length, 2)
  s.pageDrawerLoads.pending.pop()!.resolve({ data: wikiPage('page-b') })
  await flush()
  assert.equal(s.vm.graphDrawerVisible, true)
  assert.equal(s.vm.graphDrawerPage?.slug, 'page-b')
  s.pageDrawerLoads.pending.shift()!.resolve({ data: wikiPage('page-a') })
  await slowSearchA.done
  assert.equal(s.vm.graphDrawerPage?.slug, 'page-b', 'stale search drawer load must not overwrite newer canvas click')
  s.tick(100)
  await flush()
  assert.equal(s.vm.graphSearchValue, '', 'canvas click must not freeze search input value before 300ms clear')

  // 3. Pending canvas click invalidates an earlier Enter search fallback in flight,
  // and survives an intermediate renderGraph() call while the target node remains in graphData.
  s.vm.graphDrawerVisible = false
  s.vm.graphDrawerPage = null
  const origSearch = s.requests
  const beforeReqs = origSearch.length
  s.vm.handleGraphSearchInput('page-a')
  const enterPromise = s.vm.handleGraphSearchEnter({ inputValue: 'page-a' })
  assert.equal(origSearch.length, beforeReqs + 1)
  s.vm.scheduleGraphNodeClick('page-b')
  s.vm.renderGraph()
  origSearch[beforeReqs].settle.resolve({ data: { pages: [wikiPage('page-a')] } })
  await enterPromise
  await flush()
  assert.equal(s.pageDrawerLoads.pending.length, 0, 'stale Enter fallback must not open drawer A after canvas click B')
  s.tick(220)
  await flush()
  assert.equal(s.pageDrawerLoads.pending.length, 1)
  assert.deepEqual(s.drawerOpens.at(-1), ['kb', 'page-b'])
  s.pageDrawerLoads.pending.shift()!.resolve({ data: wikiPage('page-b') })
  await flush()
  assert.equal(s.vm.graphDrawerPage?.slug, 'page-b')

  // 4. KB switch drops an in-flight canvas click drawer load on the previous KB.
  s.vm.graphDrawerVisible = false
  s.vm.graphDrawerPage = null
  s.vm.scheduleGraphNodeClick('page-b')
  s.tick(220)
  await flush()
  assert.equal(s.pageDrawerLoads.pending.length, 1)
  await s.switchKb('kb2')
  s.pageDrawerLoads.pending.shift()!.resolve({ data: wikiPage('page-b') })
  await flush()
  assert.equal(s.vm.graphDrawerVisible, false)
  assert.equal(s.vm.graphDrawerPage, null)

  // 5. Unmount stops an unguarded click drawer request on the same kbId from writing state.
  s.vm.graphData = {
    nodes: [{ slug: 'page-c', title: 'Page C' }],
    edges: [],
    meta: { mode: 'overview', total: 1, returned: 1, truncated: false },
  }
  s.vm.scheduleGraphNodeClick('page-c')
  s.tick(220)
  await flush()
  assert.equal(s.pageDrawerLoads.pending.length, 1)
  s.close()
  s.pageDrawerLoads.pending.shift()!.resolve({ data: wikiPage('page-c') })
  await flush()
  assert.equal(s.vm.graphDrawerVisible, false)
  assert.equal(s.vm.graphDrawerPage, null)
})