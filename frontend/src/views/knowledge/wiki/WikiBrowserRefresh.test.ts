import assert from 'node:assert/strict'
import { test, type TestContext } from 'node:test'
import { readFileSync } from 'node:fs'
import * as vue from 'vue'
import { parse, compileScript } from '@vue/compiler-sfc'
import { fixture, flush } from '../../../test-utils/vueFixture.ts'
import * as folderRefresh from './wikiFolderRefresh.ts'

function deferred<T = any>() {
  let resolve!: (value: T) => void
  let reject!: (error: Error) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}
const page = (slug = 'first', version = 1) => ({ id: slug, slug, title: slug, content: `body-${version}`, version })

function browser(t: TestContext, api: Record<string, unknown> = {}) {
  const f = fixture(t)
  const { descriptor } = parse(readFileSync(new URL('./WikiBrowser.vue', import.meta.url), 'utf8'))
  const source = compileScript(descriptor, { id: 'wiki-browser-refresh' }).content
    .replace('__expose();', '')
    .replace('return __returned__', '__expose(__returned__); return __returned__')
  const route = vue.reactive({ query: {} })
  const compiled = f.evaluate(source, {
    // Suppress unrelated initial list/stats network work, retaining real Vue
    // reactivity, watchers, component teardown and the actual SFC script.
    vue: { ...vue, onMounted() {} },
    'vue-router': { useRoute: () => route, useRouter: () => ({}) },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/stores/menu': { useMenuStore: () => ({}) },
    '@/stores/settings': { useSettingsStore: () => ({}) },
    '@/api/wiki': { getWikiPage: async () => ({ data: page() }), listWikiIssues: async () => ({ data: [] }), ...api },
    './wikiDirectoryState': { expandedWikiDirectoryPaths: () => new Set(), expandWikiDirectoryPath() {} },
    './wikiFolderRefresh': folderRefresh,
  }, name => {
    if (name.endsWith('.vue')) return { default: {} }
    if (name === 'marked') return { marked: { parse: () => '' } }
    if (name === '@/utils/security') return { sanitizeMarkdownHTML: (html: string) => html, hydrateProtectedFileImages: async () => {} }
    if (name === 'vue-virtual-scroller') return { RecycleScroller: {} }
    if (name === 'tdesign-vue-next') return { MessagePlugin: { success() {}, error() {} } }
    if (name === '@/utils/loadErrorPresentation') return { classifyLoadError: () => 'unknown' }
    if (name === '@/api/knowledge-base') return { getKnowledgeDetails: async () => ({}) }
    if (name === '@/api/chat') return { createSessions: async () => ({}) }
    assert.fail(`Unexpected wiki dependency: ${name}`)
  })
  const state = f.mount(compiled.default, { knowledgeBaseId: 'kb-one' })
  return { ...state, f }
}

test('background refresh does not read while editing', async t => {
  let calls = 0
  const { vm } = browser(t, { getWikiPage: async () => { calls++; return { data: page() } } })
  vm.selectedPage = page()
  await flush()
  vm.startEditPage()
  await vm.refreshSelectedPage()
  assert.equal(calls, 0)
  assert.equal(vm.editingPage, true)
})

test('a refresh begun before editing cannot replace the draft base', async t => {
  const response = deferred()
  const { vm } = browser(t, { getWikiPage: () => response.promise })
  vm.selectedPage = page()
  await flush()
  const pending = vm.refreshSelectedPage()
  vm.startEditPage()
  vm.editForm.content = 'unsaved exact table'
  response.resolve({ data: page('first', 2) })
  await pending
  assert.equal(vm.selectedPage.version, 1)
  assert.equal(vm.editBaseVersion, 1)
  assert.equal(vm.editForm.content, 'unsaved exact table')
})

test('refresh response cannot restore a page after navigation', async t => {
  const response = deferred()
  const { vm } = browser(t, { getWikiPage: () => response.promise })
  vm.selectedPage = page()
  await flush()
  const pending = vm.refreshSelectedPage()
  vm.selectedPage = page('second')
  response.resolve({ data: page('first', 2) })
  await pending
  assert.equal(vm.selectedPage.slug, 'second')
})

test('only the latest refresh may publish content', async t => {
  const first = deferred(), second = deferred()
  let calls = 0
  const { vm } = browser(t, { getWikiPage: () => (++calls === 1 ? first.promise : second.promise) })
  vm.selectedPage = page()
  await flush()
  const old = vm.refreshSelectedPage(), current = vm.refreshSelectedPage()
  second.resolve({ data: page('first', 3) })
  await current
  first.resolve({ data: page('first', 2) })
  await old
  assert.equal(vm.selectedPage.version, 3)
})

test('refresh after unmount cannot publish content', async t => {
  const response = deferred()
  const { vm, close } = browser(t, { getWikiPage: () => response.promise })
  vm.selectedPage = page()
  await flush()
  const pending = vm.refreshSelectedPage()
  close()
  response.resolve({ data: page('first', 2) })
  await pending
  assert.equal(vm.selectedPage.version, 1)
})

for (const failed of [false, true]) {
  test(`stale issue ${failed ? 'failure' : 'success'} preserves current page issues`, async t => {
    const response = deferred()
    const { vm } = browser(t, { listWikiIssues: () => response.promise })
    vm.selectedPage = page()
    await flush()
    const pending = vm.loadPageIssues('first')
    vm.selectedPage = page('second')
    vm.pageIssues = [{ id: 'current' }]
    if (failed) response.reject(new Error('old request'))
    else response.resolve({ data: [{ id: 'old' }] })
    await pending
    assert.equal(vm.pageIssues[0]?.id, 'current')
  })
}

test('a read started before an edit then cancel stays obsolete', async t => {
  const response = deferred()
  const { vm } = browser(t, { getWikiPage: () => response.promise })
  vm.selectedPage = page()
  await flush()
  const pending = vm.refreshSelectedPage()
  vm.startEditPage()
  vm.cancelEditPage()
  response.resolve({ data: page('first', 2) })
  await pending
  assert.equal(vm.selectedPage.version, 1)
})

test('a read cannot publish after navigation away and back in one tick', async t => {
  const response = deferred()
  const { vm } = browser(t, { getWikiPage: () => response.promise })
  vm.selectedPage = page()
  await flush()
  const original = vm.selectedPage
  const pending = vm.refreshSelectedPage()
  vm.selectedPage = page('second')
  vm.selectedPage = original
  response.resolve({ data: page('first', 2) })
  await pending
  assert.equal(vm.selectedPage.version, 1)
})

test('a read cannot publish into a different knowledge base', async t => {
  const response = deferred()
  const { vm } = browser(t, { getWikiPage: () => response.promise })
  vm.selectedPage = page()
  await flush()
  const pending = vm.refreshSelectedPage()
  // Change the actual component props, as a parent KB switch would do.
  vm.$.props.knowledgeBaseId = 'kb-two'
  response.resolve({ data: page('first', 2) })
  await pending
  assert.equal(vm.selectedPage.version, 1)
})

test('latest issue response wins on the same page', async t => {
  const first = deferred(), second = deferred()
  let calls = 0
  const { vm } = browser(t, { listWikiIssues: () => (++calls === 1 ? first.promise : second.promise) })
  vm.selectedPage = page()
  await flush()
  const old = vm.loadPageIssues('first'), current = vm.loadPageIssues('first')
  second.resolve({ data: [{ id: 'current' }] })
  await current
  first.resolve({ data: [{ id: 'obsolete' }] })
  await old
  assert.equal(vm.pageIssues[0].id, 'current')
})

test('a current refresh updates the reader and its issue list', async t => {
  const { vm } = browser(t, { getWikiPage: async () => ({ data: page('first', 2) }), listWikiIssues: async () => ({ data: [{ id: 'issue' }] }) })
  vm.selectedPage = page()
  await flush()
  await vm.refreshSelectedPage()
  assert.equal(vm.selectedPage.version, 2)
  assert.equal(vm.pageIssues[0].id, 'issue')
})

test('directory refresh changes counts without replacing the active reader or expansion', async t => {
  let count = 4
  const { vm } = browser(t, { listWikiFolders: async () => ({ data: {
    folders: [{ id: 'folder', path: 'Networking', page_count: count }],
  } }) })
  const type = vm.KNOWLEDGE_TAB
  await vm.loadCategoriesForType(type)
  vm.selectedPage = page()
  vm.collapsedDirectories = new Set(['kept-expansion'])
  await flush()
  const reader = vm.selectedPage
  count = 8
  await vm.refreshLoadedDirectoryCounts()
  assert.equal(vm.pagesByType[type].categoryPaths[0].count, 8)
  assert.equal(vm.selectedPage, reader)
  assert.equal(vm.collapsedDirectories.has('kept-expansion'), true)
})

test('malformed directory count keeps the previous data and marks the level unavailable', async t => {
  let count: unknown = 4
  const { vm } = browser(t, { listWikiFolders: async () => ({ data: {
    folders: [{ id: 'folder', path: 'Networking', page_count: count }],
  } }) })
  const type = vm.KNOWLEDGE_TAB
  vm.activeTab = type
  await vm.loadCategoriesForType(type)
  count = undefined
  await vm.refreshLoadedDirectoryCounts()
  assert.equal(vm.pagesByType[type].categoryPaths[0].count, 4)
  assert.equal(vm.directoryCountsFailed, true)
  assert.equal(vm.directoryCountFailed(['Networking']), true)
  count = 5
  await vm.refreshLoadedDirectoryCounts()
  assert.equal(vm.directoryCountsFailed, false)
  assert.equal(vm.pagesByType[type].categoryPaths[0].count, 5)
})

test('the directory row does not use a help icon for an unknown folder', () => {
  const source = readFileSync(new URL('./WikiBrowser.vue', import.meta.url), 'utf8')
  const trailing = source.slice(source.indexOf('class="wiki-tree-trailing"'), source.indexOf('class="wiki-directory-count"'))
  assert.match(trailing, /wikiFolderOriginIcon\(item\.origin\)/)
  assert.equal(trailing.includes('help-circle'), false)
})

test('directory provenance follows the API and an unknown empty folder is not drawn', async t => {
  let origin: string | undefined = 'manual'
  const { vm } = browser(t, { listWikiFolders: async () => ({ data: {
    folders: [
      { id: 'empty', path: 'Networking', page_count: 0, origin },
      { id: 'used', path: 'Used', page_count: 2, origin },
    ],
  } }) })
  const type = vm.KNOWLEDGE_TAB
  const names = () => vm.pagesByType[type].categoryPaths.map((entry: { path: string[] }) => entry.path.join('/')).join('|')
  await vm.loadCategoriesForType(type)
  assert.equal(names(), 'Networking|Used')
  assert.equal(vm.pagesByType[type].categoryPaths[0].origin, 'manual')
  origin = 'ai'
  await vm.refreshLoadedDirectoryCounts()
  assert.equal(names(), 'Networking|Used')
  assert.equal(vm.pagesByType[type].categoryPaths[0].origin, 'ai')
  origin = undefined
  await vm.refreshLoadedDirectoryCounts()
  assert.equal(names(), 'Used')
  assert.equal(vm.pagesByType[type].categoryPaths[0].origin, 'unknown')
  assert.equal(vm.pagesByType[type].categoryPaths[0].count, 2)
})

test('summary omits every empty folder and knowledge keeps an intentional one', async t => {
  const { vm } = browser(t, { listWikiFolders: async (_kb: string, _parent: string, pageTypes: string) => ({ data: {
    folders: pageTypes === 'summary'
      ? [
          { id: 'summary-empty', path: 'Empty summary', page_count: 0, origin: 'manual' },
          { id: 'summary-used', path: 'Filed', page_count: 3, origin: 'unknown' },
        ]
      : [
          { id: 'unknown-empty', path: 'Historical', page_count: 0, origin: 'unknown' },
          { id: 'manual-empty', path: 'Skeleton', page_count: 0, origin: 'manual' },
          { id: 'used', path: 'Networking', page_count: 8, origin: 'unknown' },
        ],
  } }) })
  await vm.loadCategoriesForType('summary')
  await vm.loadCategoriesForType(vm.KNOWLEDGE_TAB)
  assert.equal(vm.pagesByType.summary.categoryPaths.map((entry: { path: string[] }) => entry.path.join('/')).join('|'), 'Filed')
  assert.equal(vm.pagesByType[vm.KNOWLEDGE_TAB].categoryPaths.map((entry: { path: string[]; count: number }) => `${entry.path.join('/')}:${entry.count}`).join('|'), 'Skeleton:0|Networking:8')
})

test('a failed initial directory request can recover through the count retry', async t => {
  let failed = true
  const { vm } = browser(t, { listWikiFolders: async () => {
    if (failed) throw new Error('temporary directory failure')
    return { data: { folders: [{ id: 'folder', path: 'Recovered', page_count: 3 }] } }
  } })
  const type = vm.KNOWLEDGE_TAB
  vm.activeTab = type
  await vm.loadCategoriesForType(type)
  assert.equal(vm.pagesByType[type].categoriesInitialized, false)
  assert.equal(vm.directoryCountsFailed, true)
  failed = false
  await vm.refreshLoadedDirectoryCounts()
  assert.equal(vm.directoryCountsFailed, false)
  assert.equal(vm.pagesByType[type].categoryPaths[0].count, 3)
})

test('a late directory response cannot publish into a different knowledge base', async t => {
  const response = deferred()
  const { vm } = browser(t, { listWikiFolders: () => response.promise })
  const type = vm.KNOWLEDGE_TAB
  const pending = vm.loadCategoriesForType(type)
  vm.$.props.knowledgeBaseId = 'kb-two'
  response.resolve({ data: { folders: [{ id: 'old-folder', path: 'Old KB', page_count: 8 }] } })
  await pending
  assert.equal(vm.pagesByType[type].categoryPaths.length, 0)
})
