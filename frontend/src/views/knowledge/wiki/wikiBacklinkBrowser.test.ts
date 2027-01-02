import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import { createSSRApp, nextTick } from 'vue'
import * as vue from 'vue'
import { compileScript, compileTemplate, parse } from '@vue/compiler-sfc'
import { renderToString } from 'vue/server-renderer'
import ts from 'typescript'
import * as markdown from 'marked'
import * as literalTilde from '../../../utils/markedLiteralTilde.ts'
import { fixture as vueFixture, flush } from '../../../test-utils/vueFixture.ts'

function page(slug: string, titles: Record<string, string> = {}) {
  return { id: slug, slug, title: slug, content: '', version: 1, in_links: Object.keys(titles), in_link_titles: titles }
}

async function fixture(t: TestContext, overrides: {
  getWikiPage?: (id: string, slug: string) => Promise<unknown>
  updateWikiPage?: () => Promise<unknown>
  deleteWikiPage?: () => Promise<void>
  listWikiIssues?: (id: string, slug: string) => Promise<unknown>
} = {}) {
  const calls: { name: string; args: any[] }[] = []
  const errors: unknown[][] = []
  let response: any = page('first')
  let failure: Error | undefined
  const api = {
    getWikiPage: async (...args: any[]) => {
      calls.push({ name: 'getWikiPage', args })
      if (failure) throw failure
      return { data: response }
    },
    updateWikiPage: async (...args: any[]) => {
      calls.push({ name: 'updateWikiPage', args })
      const { in_link_titles, ...updated } = response
      return { data: { ...updated, ...args[2], version: updated.version + 1 } }
    },
    listWikiIssues: async () => [],
    listWikiPages: async () => ({ pages: [], total: 0 }),
    listWikiFolders: async () => ({ folders: [] }),
    getWikiIndex: async () => ({ groups: [] }),
    getWikiStats: async () => ({}),
    ...overrides,
  }
  const harness = vueFixture(t)
  // Let Node 22 emit its MockTimers warning before capturing errors from component mount onward.
  await flush()
  t.mock.method(console, 'error', (...args: unknown[]) => errors.push(args))
  const { vm, close } = harness.component(new URL('./WikiBrowser.vue', import.meta.url), {
    marked: markdown,
    'vue-router': { useRoute: () => ({ query: {} }) },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/stores/assistant': { useAssistantStore: () => ({ visible: false }) },
    '@/composables/useAssistantPageContext': { useAssistantPageContext() {} },
    '@/api/wiki': api,
    'tdesign-vue-next': { MessagePlugin: { success() {}, error() {} } },
    // Exercise the real renderer up to the separately tested sanitization boundary.
    '@/utils/security': { sanitizeMarkdownHTML: (html: string) => html },
    '@/utils/markedLiteralTilde': literalTilde,
    '@/api/knowledge-base': {},
  }, { knowledgeBaseId: 'kb-1' })
  await flush()
  return {
    vm, calls, errors,
    respond(value: any) { response = value; failure = undefined },
    fail() { failure = new Error('page lookup failed') },
    close,
  }
}

test('page navigation consumes all response titles without a separate title request', async t => {
  const f = await fixture(t)
  try {
    const titles = Object.fromEntries(Array.from({ length: 2507 }, (_, i) => [`concept/${i}-${'a'.repeat(200)}`, `标题 ${i}`]))
    f.respond(page('first', titles))
    await f.vm.selectPage({ id: 'first', slug: 'first' })
    await nextTick()
    for (const [slug, title] of Object.entries(titles)) assert.equal(f.vm.slugDisplayName(slug), title)
    assert.equal(f.calls.length, 1)
    assert.deepEqual(f.calls[0], { name: 'getWikiPage', args: ['kb-1', 'first'] })
    assert.deepEqual(f.errors, [])
  } finally { f.close() }
})

test('navigation, same-page refresh, history and clearing use the matching page map', async t => {
  const f = await fixture(t)
  try {
    f.respond(page('first', { 'concept/shared': 'First title' }))
    await f.vm.selectPage({ id: 'first', slug: 'first' })
    f.respond(page('second', { 'concept/shared': 'Second title' }))
    await f.vm.navigateToSlug('second')
    assert.equal(f.vm.slugDisplayName('concept/shared'), 'Second title')
    f.respond(page('second', { 'concept/shared': 'Refreshed title' }))
    await f.vm.refreshSelectedPage()
    assert.equal(f.vm.slugDisplayName('concept/shared'), 'Refreshed title')
    f.vm.goBack()
    assert.equal(f.vm.selectedPage.slug, 'first')
    assert.equal(f.vm.slugDisplayName('concept/shared'), 'First title')
    f.vm.selectedPage = null
    assert.equal(f.vm.slugDisplayName('concept/shared'), 'shared')
    assert.equal(f.errors.length, 0)
  } finally { f.close() }
})

test('Markdown caller handles prototype names, missing titles and explicit labels', async t => {
  const f = await fixture(t)
  try {
    f.respond(page('current'))
    await f.vm.navigateToSlug('current')
    for (const slug of ['constructor', 'toString', '__proto__', 'hasOwnProperty']) {
      const html = f.vm.renderMarkdown(`[[${slug}]]`)
      assert.ok(html.includes(`data-slug="${slug}"`))
      assert.ok(html.includes(`>${markdown.marked.parseInline(slug)}</a>`))
      assert.match(f.vm.renderMarkdown(`[[${slug}|Explicit label]]`), />Explicit label<\/a>/)
    }
    f.vm.sidebar = { pages: [{ slug: 'concept/loaded', title: 'Loaded title' }] }
    assert.match(f.vm.renderMarkdown('[[concept/loaded]] [[concept/missing]]'), />Loaded title<\/a>.*>missing<\/a>/)
    f.respond(page('current', JSON.parse('{"constructor":"构造函数","__proto__":"原型"}')))
    await f.vm.refreshSelectedPage()
    assert.match(f.vm.renderMarkdown('[[constructor]] [[__proto__]]'), />构造函数<\/a>.*>原型<\/a>/)
    assert.equal(f.errors.length, 0)
  } finally { f.close() }
})

test('reader renders relative Markdown document links as formatted text', async t => {
  const f = await fixture(t)
  try {
    const html = f.vm.renderMarkdown('[**Lark**](../lark.md) [gateway][doc]\n\n[doc]: rdm/gateway.MD?rev=1#setup')
    assert.equal(html, '<p><strong>Lark</strong> gateway</p>\n')

    const ordinary = [
      '[external](https://example.com/guide.md)', '[host](//example.com/guide.md)',
      '[site](/docs/guide.md)', '[fragment](#guide.md)', '[file](manual.pdf)',
      '![diagram](diagram.png)', '`[source](../guide.md)`',
    ].join(' ')
    assert.equal(f.vm.renderMarkdown(ordinary), markdown.marked.parse(ordinary))
    assert.match(markdown.marked.parse('[doc](guide.md)', { async: false }), /href="guide.md"/)
  } finally { f.close() }
})

test('saving page edits retains titles omitted from the mutation response', async t => {
  const f = await fixture(t)
  try {
    f.respond(page('current', { 'concept/unloaded': 'Unloaded title' }))
    await f.vm.navigateToSlug('current')
    await nextTick()
    f.vm.startEditPage()
    f.vm.editForm.title = 'Edited title'
    await f.vm.savePageEdit()
    assert.equal(f.vm.selectedPage.title, 'Edited title')
    assert.equal(f.vm.slugDisplayName('concept/unloaded'), 'Unloaded title')
    assert.equal(f.errors.length, 0)
  } finally { f.close() }
})

test('failed navigation retains the displayed page and reports the failure', async t => {
  const f = await fixture(t)
  try {
    f.respond(page('first', { 'concept/shared': 'First title' }))
    await f.vm.navigateToSlug('first')
    f.fail()
    await f.vm.navigateToSlug('second')
    assert.equal(f.vm.selectedPage.slug, 'first')
    assert.equal(f.vm.slugDisplayName('concept/shared'), 'First title')
    assert.equal(f.vm.navHistory.length, 0)
    assert.equal(f.errors.length, 1)
  } finally { f.close() }
})

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => { resolve = done })
  return { promise, resolve }
}

test('only the latest page selection enters the reader and its back history', async t => {
  const slow = deferred<ReturnType<typeof page>>()
  const f = await fixture(t, { getWikiPage: async (_, slug) => slug === '慢' ? slow.promise : page(slug) })
  try {
    await f.vm.navigateToSlug('起点')
    const pending = f.vm.selectPage({ id: '慢', slug: '慢' })
    await f.vm.navigateToSlug('目标')
    slow.resolve(page('慢'))
    await pending
    assert.equal(f.vm.selectedPage.slug, '目标')
    f.vm.goBack()
    assert.equal(f.vm.selectedPage.slug, '起点')
    assert.equal(f.vm.navHistory.length, 0)
    assert.equal(f.errors.length, 0)
  } finally { f.close() }
})

test('late page issues and a stale global issue action cannot follow the reader to a new page', async t => {
  const slow = deferred<{ id: string }[]>()
  const f = await fixture(t, {
    getWikiPage: async (_, slug) => page(slug),
    listWikiIssues: async (_, slug) => slug === 'first' ? slow.promise : [{ id: slug }],
  })
  try {
    const pending = f.vm.navigateToSlugAndFix('first')
    await flush()
    await f.vm.navigateToSlug('second')
    slow.resolve([{ id: 'first' }])
    await pending
    assert.equal(f.vm.selectedPage.slug, 'second')
    assert.equal(f.vm.pageIssues[0].id, 'second')
    assert.equal(f.vm.showIssuesBox, false)
  } finally { f.close() }
})

test('returning to the index cancels a pending page fetch and clears its history', async t => {
  const slow = deferred<ReturnType<typeof page>>()
  const f = await fixture(t, { getWikiPage: async (_, slug) => slug === 'slow' ? slow.promise : page(slug) })
  try {
    await f.vm.navigateToSlug('first')
    const pending = f.vm.navigateToSlug('slow')
    await f.vm.openIndexView()
    slow.resolve(page('slow'))
    await pending
    assert.equal(f.vm.selectedPage, null)
    assert.equal(f.vm.activeSystemView, 'index')
    assert.equal(f.vm.navHistory.length, 0)
  } finally { f.close() }
})

test('a late refresh cannot replace a newer selection or its history', async t => {
  const old = deferred<ReturnType<typeof page>>()
  const { vm } = await fixture(t, {
    getWikiPage: async (_, slug) => slug === 'first' ? old.promise : page(slug),
  })
  vm.selectedPage = page('first')
  const refreshing = vm.refreshSelectedPage()
  await vm.navigateToSlug('second')
  old.resolve({ ...page('first'), title: '旧请求' })
  await refreshing
  assert.equal(vm.selectedPage.slug, 'second')
  vm.goBack()
  assert.equal(vm.selectedPage.title, 'first')
})

for (const conflict of [false, true]) {
  test(`same-page background refresh preserves a pending edit's ${conflict ? 'conflict' : 'success'}`, async t => {
    const save = deferred<void>()
    const { vm } = await fixture(t, {
      getWikiPage: async (_, slug) => page(slug),
      updateWikiPage: async () => {
        await save.promise
        if (conflict) throw { status: 409, current_version: 7 }
        return { ...page('first'), title: '已保存', version: 2 }
      },
    })
    await vm.navigateToSlug('first')
    vm.startEditPage()
    const pending = vm.savePageEdit()
    await vm.refreshSelectedPage()
    save.resolve()
    await pending
    assert.equal(vm.editingPage, conflict)
    if (conflict) assert.equal(vm.editConflictVersion, 7)
    else assert.equal(vm.selectedPage.title, '已保存')
  })
}

test('a late version lookup cannot overwrite a newer draft on the same page', async t => {
  const version = deferred<ReturnType<typeof page>>()
  const { vm, calls } = await fixture(t, { getWikiPage: () => version.promise })
  vm.selectedPage = page('first')
  await nextTick()
  vm.startEditPage()
  const pending = vm.overwriteSavePage()
  vm.cancelEditPage()
  vm.startEditPage()
  vm.editForm.title = '新草稿'
  version.resolve(page('first'))
  await pending
  assert.equal(calls.length, 0)
  assert.equal(vm.editingPage, true)
})

test('a late reload after resolving a conflict cannot reopen a canceled editor', async t => {
  const latest = deferred<ReturnType<typeof page>>()
  const { vm } = await fixture(t, { getWikiPage: () => latest.promise })
  vm.selectedPage = page('first')
  await nextTick()
  vm.startEditPage()
  const pending = vm.reloadLatestIntoEditor()
  vm.cancelEditPage()
  latest.resolve(page('first'))
  await pending
  assert.equal(vm.editingPage, false)
})

for (const deleteFirst of [false, true]) {
  test(`deleting a page ${deleteFirst ? 'before' : 'after'} navigation resolves never restores it`, async t => {
    const deletion = deferred<void>()
    const next = deferred<ReturnType<typeof page>>()
    const { vm } = await fixture(t, {
      getWikiPage: async (_, slug) => slug === 'second' ? next.promise : page(slug),
      deleteWikiPage: () => deletion.promise,
    })
    await vm.navigateToSlug('first')
    const deleting = vm.confirmDeletePage()
    const navigating = vm.navigateToSlug('second')
    if (deleteFirst) {
      deletion.resolve()
      await deleting
    }
    next.resolve(page('second'))
    await navigating
    if (!deleteFirst) deletion.resolve()
    await deleting
    await flush()
    assert.equal(vm.selectedPage?.slug, 'second')
    assert.equal(vm.navHistory.length, 0)
    vm.goBack()
    assert.notEqual(vm.selectedPage?.slug, 'first')
  })
}

test('shared page notes stay outside the editable root and follow the selected page', async t => {
  const f = await fixture(t)
  try {
    const note = { knowledge_id: 'doc', content: '独立来源 🧪' }
    f.respond({
      ...page('hub'), content: '手动正文', source_refs: ['doc|原始文档'],
      contribution_version: 1, contributions: [note],
    })
    await f.vm.selectPage({ id: 'hub', slug: 'hub' })
    await nextTick()
    assert.equal(f.vm.sourceNoteTitles.get('doc'), '原始文档')
    f.vm.startEditPage()
    assert.equal(f.vm.editForm.content, '手动正文')
    await f.vm.savePageEdit()
    const payload = f.calls.find(call => call.name === 'updateWikiPage')?.args[2]
    assert.ok(payload)
    assert.equal(payload.content, '手动正文')
    assert.equal(payload.contributions, undefined)
    f.respond(page('ordinary'))
    await f.vm.selectPage({ id: 'ordinary', slug: 'ordinary' })
    await nextTick()
    assert.equal(f.vm.sourceNoteTitles.size, 0)
    assert.equal(f.vm.selectedPage.contributions, undefined)
  } finally {
    f.close()
  }
})

test('WikiSourceNotes renders server-provided contribution title without resolvedTitles for bare UUID source_refs', async () => {
  const file = new URL('./WikiSourceNotes.vue', import.meta.url)
  const { descriptor } = parse(readFileSync(file, 'utf8'), { filename: file.pathname })
  const script = compileScript(descriptor, { id: 'wiki-source-notes-test' }).content
  const tpl = compileTemplate({
    source: descriptor.template!.content,
    filename: file.pathname,
    id: 'wiki-source-notes-test',
    ssr: false,
  })
  assert.deepEqual(tpl.errors, [])
  const scriptExports: any = {}
  new Function('require', 'exports', ts.transpileModule(script, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText)((id: string) => {
    if (id === 'vue') return vue
    throw new Error(`Unexpected import: ${id}`)
  }, scriptExports)
  const tplExports: any = {}
  new Function('require', 'exports', ts.transpileModule(tpl.code, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText)((id: string) => {
    if (id === 'vue') return vue
    throw new Error(`Unexpected import: ${id}`)
  }, tplExports)
  const Comp = { ...scriptExports.default, render: tplExports.render }
  const uuid = '11111111-2222-3333-4444-555555555555'
  const app = createSSRApp(Comp, {
    page: {
      ...page('hub'),
      source_refs: [uuid],
      contributions: [
        { knowledge_id: uuid, title: '中文架构指南 <script>x</script>', content: '独立来源内容' },
      ],
    },
  })
  app.config.globalProperties.$t = (key: string) => key
  const html = await renderToString(app)
  assert.ok(html.includes('中文架构指南 &lt;script&gt;x&lt;/script&gt;'), html)
  assert.ok(!html.includes(uuid), html)
  assert.ok(html.includes('独立来源内容'), html)
})
