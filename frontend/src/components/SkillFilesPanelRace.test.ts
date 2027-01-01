import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import { fixture, flush } from '../test-utils/vueFixture.ts'

const COMPONENT_URL = new URL('./SkillFilesPanel.vue', import.meta.url)
const DEFAULT_NAV_RIGHT = 300
const SPLIT_HANDLE_OFFSET = 12

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: Error) => void
  const done = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { done, resolve, reject }
}

type ListRequest = ReturnType<typeof deferred<any>> & { key: string }
type FileRequest = ReturnType<typeof deferred<any>> & { key: string; path: string }

function listResponse(paths: string[]) {
  return { data: paths.map(path => ({ path, size: 1 })) }
}

function fileResponse(path: string, content: string) {
  return { data: { path, encoding: 'utf-8', content, binary: false, truncated: false } }
}

interface SkillScenario {
  name: string
  first: Record<string, string>
  second: Record<string, string>
  firstKey: string
  secondKey: string
  empty: Record<string, string>
}

const SCENARIOS: SkillScenario[] = [
  {
    name: 'catalog',
    first: { catalogId: 'cat-1' },
    second: { catalogId: 'cat-2' },
    firstKey: 'cat-1',
    secondKey: 'cat-2',
    empty: { catalogId: '' },
  },
  {
    name: 'config',
    first: { configId: 'cfg', skillId: 'skill-1' },
    second: { configId: 'cfg', skillId: 'skill-2' },
    firstKey: 'cfg/skill-1',
    secondKey: 'cfg/skill-2',
    empty: { configId: '', skillId: '' },
  },
]

/**
 * Mount the real SkillFilesPanel script and control only API / renderer boundaries.
 *
 * The shared fixture exposes neither `ResizeObserver` nor `document.body`, so the vue
 * dependency handed to the component installs them into the component's own VM global
 * the first time the component registers `onMounted`.
 */
function setup(t: TestContext, initialProps: Record<string, unknown> = { catalogId: 'cat-1' }) {
  const lists: ListRequest[] = []
  const files: FileRequest[] = []
  const observers: FakeResizeObserver[] = []
  const enhance = t.mock.fn(async (_el: unknown, _options?: { isCancelled?: () => boolean }) => {})

  class FakeResizeObserver {
    observe = t.mock.fn()
    disconnect = t.mock.fn()
    constructor(_callback: () => void) {
      observers.push(this)
    }
  }

  function installRuntimeGlobals(hook: Function) {
    const scope = (hook.constructor as FunctionConstructor)('return globalThis')()
    scope.ResizeObserver = FakeResizeObserver
    scope.document.body = { style: { cursor: '', userSelect: '' } }
    scope.document.addEventListener = () => {}
    scope.document.removeEventListener = () => {}
  }

  const vueWithRuntimeGlobals = {
    ...vue,
    onMounted(hook: () => void, target?: any) {
      installRuntimeGlobals(hook)
      return vue.onMounted(hook, target)
    },
  }

  function track<R extends { key: string; done: Promise<any> }>(bucket: R[], request: R) {
    bucket.push(request)
    return request.done
  }

  const { vm, close } = fixture(t).component(COMPONENT_URL, {
    vue: vueWithRuntimeGlobals,
    'katex/dist/katex.min.css': {},
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/utils/highlight': { highlightCode: (text: string) => ({ html: `hl:${text}` }) },
    '@/utils/clipboard': { copyWithToast: async () => {} },
    '@/utils/files': { getFileIcon: () => 'file' },
    '@/utils/security': { sanitizeMarkdownHTML: (html: string) => html, safeMarkdownToHTML: (html: string) => html },
    '@/utils/chatMarkdownRenderer': {
      createChatMarkdownRenderer: () => ({}),
      renderChatMarkdown: (body: string) => `<p>${body}</p>`,
    },
    '@/utils/mermaidShared': {
      createMermaidCodeRenderer: () => ({}),
      enhanceMarkdownContainer: enhance,
    },
    '@/api/skill': {
      listCatalogSkillFiles: (catalogId: string) =>
        track(lists, { key: catalogId, ...deferred<any>() } as any),
      getCatalogSkillFile: (catalogId: string, path: string) =>
        track(files, { key: catalogId, path, ...deferred<any>() } as any),
    },
    '@/api/system': {
      listConfigSkillFiles: (configId: string, skillId: string) =>
        track(lists, { key: `${configId}/${skillId}`, ...deferred<any>() } as any),
      getConfigSkillFile: (configId: string, skillId: string, path: string) =>
        track(files, { key: `${configId}/${skillId}`, path, ...deferred<any>() } as any),
    },
  }, { drawerWidth: 0, ...initialProps })

  function setProps(patch: Record<string, unknown>) {
    Object.assign(vm.$.props, patch)
    return flush()
  }

  /** Start a file load directly and return its in-flight request. */
  function select(path: string): FileRequest {
    const before = files.length
    void vm.selectFile(path)
    assert.equal(files.length, before + 1, `selectFile(${path}) should issue one request`)
    return files[before]
  }

  /** Start a list load directly and return its in-flight request. */
  function reload(): ListRequest {
    const before = lists.length
    void vm.loadFiles()
    assert.equal(lists.length, before + 1, 'loadFiles should issue one request')
    return lists[before]
  }

  function state() {
    return {
      selectedPath: vm.selectedPath,
      file: vm.file,
      highlightedHtml: vm.highlightedHtml,
      markdownHtml: vm.markdownHtml,
      frontmatterFields: Array.from(vm.frontmatterFields),
      fileError: vm.fileError,
      fileLoading: vm.fileLoading,
      listError: vm.listError,
      listLoading: vm.listLoading,
      nodes: Array.from(vm.nodes, (node: { path: string }) => node.path),
    }
  }

  const EMPTY_STATE = {
    selectedPath: '',
    file: null,
    highlightedHtml: '',
    markdownHtml: '',
    frontmatterFields: [],
    fileError: '',
    fileLoading: false,
    listError: '',
    listLoading: false,
    nodes: [],
  }

  const filesFor = (key: string) => files.filter(request => request.key === key)

  return { vm, close, lists, files, observers, enhance, setProps, select, reload, state, filesFor, EMPTY_STATE }
}

/** Mount and settle the initial list request so file loads can be driven manually. */
async function setupLoaded(
  t: TestContext,
  paths: string[] = [],
  props?: Record<string, unknown>,
) {
  const s = setup(t, props)
  s.lists[0].resolve(listResponse(paths))
  await flush()
  return s
}

test('quick file switch ignores the late response of the previous file', async t => {
  const s = await setupLoaded(t)
  const a = s.select('a.md')
  const b = s.select('b.md')

  a.resolve(fileResponse('a.md', 'A'))
  await flush()
  assert.deepEqual(s.state(), { ...s.EMPTY_STATE, selectedPath: 'b.md', fileLoading: true })

  b.resolve(fileResponse('b.md', 'B'))
  await flush()
  assert.equal(s.state().selectedPath, 'b.md')
  assert.equal(s.state().file.path, 'b.md')
  assert.equal(s.state().markdownHtml, '<p>B</p>')
  assert.equal(s.state().highlightedHtml, 'hl:B')
  assert.equal(s.state().fileLoading, false)
})

test('quick file switch ignores the late rejection of the previous file', async t => {
  const s = await setupLoaded(t)
  const a = s.select('a.md')
  const b = s.select('b.md')

  a.reject(new Error('a failed'))
  await flush()
  assert.deepEqual(s.state(), { ...s.EMPTY_STATE, selectedPath: 'b.md', fileLoading: true })

  b.resolve(fileResponse('b.md', 'B'))
  await flush()
  assert.equal(s.state().file.path, 'b.md')
  assert.equal(s.state().fileError, '')
  assert.equal(s.state().fileLoading, false)
})

test('a late response of the previous file cannot replace an already loaded file', async t => {
  const s = await setupLoaded(t)
  const a = s.select('a.md')
  const b = s.select('b.md')

  b.resolve(fileResponse('b.md', 'B'))
  await flush()
  a.resolve(fileResponse('a.md', 'A'))
  await flush()
  assert.equal(s.state().selectedPath, 'b.md')
  assert.equal(s.state().file.path, 'b.md')
  assert.equal(s.state().markdownHtml, '<p>B</p>')

  const c = s.select('c.md')
  c.resolve(fileResponse('c.md', 'C'))
  await flush()
  const loaded = s.state()
  assert.equal(loaded.file.path, 'c.md')

  // `d` is still pending and gets superseded by `e`; its late failure must be ignored.
  const d = s.select('d.md')
  const e = s.select('e.md')
  e.resolve(fileResponse('e.md', 'E'))
  await flush()
  const afterE = s.state()
  assert.equal(afterE.file.path, 'e.md')
  d.reject(new Error('late failure of a superseded file'))
  await flush()
  assert.deepEqual(s.state(), afterE)
  assert.equal(s.state().fileError, '')
  assert.equal(s.state().fileLoading, false)
})

for (const scenario of SCENARIOS) {
  test(`${scenario.name} skill switch ignores the late file list of the previous skill`, async t => {
    const s = setup(t, scenario.first)
    const [first] = s.lists
    await s.setProps(scenario.second)
    assert.equal(s.lists.length, 2)
    const [, second] = s.lists
    assert.equal(second.key, scenario.secondKey)
    assert.equal(s.state().listLoading, true)

    // The previous skill answers while the current skill is still loading.
    first.resolve(listResponse(['SKILL.md', 'old.txt']))
    await flush()
    assert.deepEqual(s.state(), { ...s.EMPTY_STATE, listLoading: true })
    assert.equal(s.files.length, 0, 'the previous skill must never trigger a file request')

    second.resolve(listResponse(['new.txt']))
    await flush()
    assert.deepEqual(s.state().nodes, ['new.txt'])
    assert.equal(s.files.length, 1)
    assert.equal(s.files[0].key, scenario.secondKey)
    assert.equal(s.filesFor(scenario.firstKey).length, 0)
    // The tree is ready: only the preview pane is still loading the initial file.
    assert.equal(s.state().listLoading, false)
    assert.equal(s.state().fileLoading, true)

    s.files[0].resolve(fileResponse('new.txt', 'NEW'))
    await flush()
    assert.equal(s.state().listLoading, false)
    assert.equal(s.state().file.path, 'new.txt')
  })

  test(`${scenario.name} skill switch ignores the late list of the previous skill after the new one loaded`, async t => {
    const s = setup(t, scenario.first)
    const [first] = s.lists
    await s.setProps(scenario.second)
    const [, second] = s.lists
    second.resolve(listResponse(['new.txt']))
    await flush()
    s.files[0].resolve(fileResponse('new.txt', 'NEW'))
    await flush()
    const loaded = s.state()
    assert.deepEqual(loaded.nodes, ['new.txt'])
    assert.equal(loaded.file.path, 'new.txt')

    first.resolve(listResponse(['SKILL.md', 'old.txt']))
    await flush()
    assert.deepEqual(s.state(), loaded)
    assert.equal(s.files.length, 1)
    assert.equal(s.filesFor(scenario.firstKey).length, 0)
  })

  test(`${scenario.name} skill switch ignores the late list failure of the previous skill`, async t => {
    const s = setup(t, scenario.first)
    const [first] = s.lists
    await s.setProps(scenario.second)
    const [, second] = s.lists

    first.reject(new Error('skill 1 list failed'))
    await flush()
    assert.deepEqual(s.state(), { ...s.EMPTY_STATE, listLoading: true })

    second.resolve(listResponse(['new.txt']))
    await flush()
    s.files[0].resolve(fileResponse('new.txt', 'NEW'))
    await flush()
    assert.equal(s.state().listError, '')
    assert.equal(s.state().listLoading, false)
    assert.deepEqual(s.state().nodes, ['new.txt'])
  })

  test(`${scenario.name} skill switch ignores a late file of the previous skill while the new file is loading`, async t => {
    const s = setup(t, scenario.first)
    s.lists[0].resolve(listResponse(['SKILL.md']))
    await flush()
    const [oldFile] = s.files
    assert.equal(oldFile.key, scenario.firstKey)
    assert.equal(s.state().fileLoading, true)
    // A second, still-pending request of the old skill; it will fail late.
    const oldFailing = s.select('other.md')

    await s.setProps(scenario.second)
    // loadFiles for the new skill has started and must have reset the stale file state.
    assert.deepEqual(s.state(), { ...s.EMPTY_STATE, listLoading: true })

    oldFile.resolve(fileResponse('SKILL.md', 'OLD'))
    await flush()
    assert.deepEqual(s.state(), { ...s.EMPTY_STATE, listLoading: true })

    s.lists[1].resolve(listResponse(['SKILL.md']))
    await flush()
    const [newFile] = s.filesFor(scenario.secondKey)
    assert.equal(newFile.key, scenario.secondKey)
    assert.equal(s.state().fileLoading, true)

    // The old skill's request failing now must not clear the new file's spinner.
    oldFailing.reject(new Error('late'))
    await flush()
    assert.equal(s.state().fileLoading, true)
    assert.equal(s.state().file, null)
    assert.equal(s.state().fileError, '')

    newFile.resolve(fileResponse('SKILL.md', 'NEW'))
    await flush()
    assert.equal(s.state().file.content, 'NEW')
    assert.equal(s.state().fileLoading, false)
    assert.equal(s.state().listLoading, false)
  })

  test(`${scenario.name} skill switch drops the late file response of the previous skill after the new file loaded`, async t => {
    const s = setup(t, scenario.first)
    s.lists[0].resolve(listResponse(['SKILL.md']))
    await flush()
    const [oldFile] = s.files

    await s.setProps(scenario.second)
    s.lists[1].resolve(listResponse(['SKILL.md']))
    await flush()
    s.files[1].resolve(fileResponse('SKILL.md', 'NEW'))
    await flush()
    const loaded = s.state()
    assert.equal(loaded.file.content, 'NEW')

    oldFile.resolve(fileResponse('SKILL.md', 'OLD'))
    await flush()
    assert.deepEqual(s.state(), loaded)
  })

  test(`${scenario.name} switching to empty props clears everything immediately`, async t => {
    const s = setup(t, scenario.first)
    s.lists[0].resolve(listResponse(['SKILL.md', 'dir/a.md']))
    await flush()
    s.files[0].resolve(fileResponse('SKILL.md', 'OLD'))
    await flush()
    assert.ok(s.state().nodes.length > 0)
    assert.ok(s.state().file)
    assert.ok(s.state().markdownHtml)

    await s.setProps(scenario.empty)
    assert.deepEqual(s.state(), s.EMPTY_STATE)
    assert.equal(s.lists.length, 1, 'empty props must not issue requests')
  })

  test(`${scenario.name} switching to empty props drops the in-flight list`, async t => {
    const s = setup(t, scenario.first)
    const [first] = s.lists
    assert.equal(s.state().listLoading, true)

    await s.setProps(scenario.empty)
    assert.deepEqual(s.state(), s.EMPTY_STATE)

    first.resolve(listResponse(['SKILL.md']))
    await flush()
    assert.deepEqual(s.state(), s.EMPTY_STATE)
    assert.equal(s.files.length, 0)
  })

  test(`${scenario.name} switching to empty props drops the in-flight list failure`, async t => {
    const s = setup(t, scenario.first)
    const [first] = s.lists

    await s.setProps(scenario.empty)
    first.reject(new Error('late list failure'))
    await flush()
    assert.deepEqual(s.state(), s.EMPTY_STATE)
  })

  test(`${scenario.name} switching to empty props drops the in-flight file`, async t => {
    const s = setup(t, scenario.first)
    s.lists[0].resolve(listResponse(['SKILL.md']))
    await flush()
    const [pending] = s.files
    assert.equal(s.state().fileLoading, true)

    await s.setProps(scenario.empty)
    assert.deepEqual(s.state(), s.EMPTY_STATE)

    pending.resolve(fileResponse('SKILL.md', 'OLD'))
    await flush()
    assert.deepEqual(s.state(), s.EMPTY_STATE)
  })
}

test('a partially empty config pair is treated as empty', async t => {
  const s = setup(t, { configId: 'cfg', skillId: 'skill-1' })
  s.lists[0].resolve(listResponse(['SKILL.md']))
  await flush()
  s.files[0].resolve(fileResponse('SKILL.md', 'OLD'))
  await flush()

  await s.setProps({ skillId: '' })
  assert.deepEqual(s.state(), s.EMPTY_STATE)
  assert.equal(s.lists.length, 1)
})

test('loadFiles invalidates an in-flight selectFile before the new list arrives', async t => {
  const s = await setupLoaded(t)
  const pending = s.select('a.md')
  const list = s.reload()
  assert.deepEqual(s.state(), { ...s.EMPTY_STATE, listLoading: true })

  pending.resolve(fileResponse('a.md', 'A'))
  await flush()
  assert.deepEqual(s.state(), { ...s.EMPTY_STATE, listLoading: true })

  list.resolve(listResponse([]))
  await flush()
  assert.deepEqual(s.state(), s.EMPTY_STATE)
})

test('a superseded loadFiles does not clear the spinner of the active list request', async t => {
  const s = setup(t)
  const [first] = s.lists
  const second = s.reload()

  first.resolve(listResponse(['old.txt']))
  await flush()
  assert.equal(s.state().listLoading, true)
  assert.deepEqual(s.state().nodes, [])

  second.resolve(listResponse([]))
  await flush()
  assert.equal(s.state().listLoading, false)
})

test('the list spinner is released once the tree is ready, even if the default file is still loading', async t => {
  const s = setup(t)
  s.lists[0].resolve(listResponse(['SKILL.md', 'b.md']))
  await flush()
  const [defaultFile] = s.files
  assert.equal(defaultFile.path, 'SKILL.md')
  assert.equal(s.state().listLoading, false)
  assert.equal(s.state().fileLoading, true)
  assert.deepEqual(s.state().nodes, ['SKILL.md', 'b.md'])

  // The user picks B while the default file A is still loading.
  const b = s.select('b.md')
  b.resolve(fileResponse('b.md', 'B'))
  await flush()
  assert.equal(s.state().listLoading, false)
  assert.equal(s.state().fileLoading, false)
  assert.equal(s.state().file.path, 'b.md')

  // A finally answers (and a later failure would be equally ignored): the view stays on B.
  defaultFile.resolve(fileResponse('SKILL.md', 'A'))
  await flush()
  assert.equal(s.state().listLoading, false)
  assert.equal(s.state().fileLoading, false)
  assert.equal(s.state().selectedPath, 'b.md')
  assert.equal(s.state().file.path, 'b.md')
  assert.equal(s.state().markdownHtml, '<p>B</p>')
})

test('the list spinner is released when the list request fails', async t => {
  const s = setup(t)
  s.lists[0].reject(new Error('list failed'))
  await flush()
  assert.equal(s.state().listLoading, false)
  assert.equal(s.state().listError, 'list failed')
})

test('unmount during an in-flight list request drops the late response', async t => {
  const s = setup(t)
  const [list] = s.lists
  s.close()

  list.resolve(listResponse(['SKILL.md']))
  await flush()
  assert.deepEqual(s.state().nodes, [])
  assert.equal(s.state().selectedPath, '')
  assert.equal(s.files.length, 0, 'no file request may start after unmount')
})

test('unmount during an in-flight list request drops the late failure', async t => {
  const s = setup(t)
  const [list] = s.lists
  s.close()

  list.reject(new Error('late list failure'))
  await flush()
  assert.equal(s.state().listError, '')
})

test('unmount during an in-flight initial file request drops the late response', async t => {
  const s = setup(t)
  s.lists[0].resolve(listResponse(['SKILL.md']))
  await flush()
  const [pending] = s.files
  s.close()

  pending.resolve(fileResponse('SKILL.md', 'LATE'))
  await flush()
  assert.equal(s.state().file, null)
  assert.equal(s.state().markdownHtml, '')
  assert.equal(s.state().highlightedHtml, '')
})

test('unmount during an in-flight selectFile drops the late response', async t => {
  const s = await setupLoaded(t)
  const response = s.select('a.md')
  s.close()

  response.resolve(fileResponse('a.md', 'LATE'))
  await flush()
  assert.equal(s.state().file, null)
  assert.equal(s.state().markdownHtml, '')
  assert.equal(s.state().highlightedHtml, '')
  assert.equal(s.state().fileLoading, true, 'state must not be touched after unmount')
})

test('unmount during an in-flight selectFile drops the late failure', async t => {
  const s = await setupLoaded(t)
  const failure = s.select('a.md')
  s.close()

  failure.reject(new Error('late file failure'))
  await flush()
  assert.equal(s.state().fileError, '')
  assert.equal(s.state().fileLoading, true, 'state must not be touched after unmount')
})

test('selectFile and loadFiles are no-ops on an unmounted component', async t => {
  const s = await setupLoaded(t)
  s.close()

  void s.vm.selectFile('a.md')
  void s.vm.loadFiles()
  await flush()
  assert.equal(s.files.length, 0)
  assert.equal(s.lists.length, 1)
  assert.equal(s.state().selectedPath, '')
})

async function loadMarkdown(t: TestContext) {
  const s = await setupLoaded(t)
  const request = s.select('a.md')
  request.resolve(fileResponse('a.md', 'A'))
  await flush()
  // The bare fixture renders no template, so provide the element the template would ref.
  s.vm.markdownEl = { id: 'markdown-a' }
  s.enhance.mock.resetCalls()
  assert.equal(s.state().markdownHtml, '<p>A</p>')
  return s
}

test('enhancePreview enhances the current markdown container', async t => {
  const s = await loadMarkdown(t)

  await s.vm.enhancePreview()
  assert.equal(s.enhance.mock.callCount(), 1)
  assert.deepEqual(s.enhance.mock.calls[0].arguments[0], { id: 'markdown-a' })
})

test('enhancePreview hands enhanceMarkdownContainer a cancel callback that tracks file switches', async t => {
  const s = await loadMarkdown(t)

  await s.vm.enhancePreview()
  const options = s.enhance.mock.calls[0].arguments[1] as { isCancelled: () => boolean }
  assert.equal(options.isCancelled(), false)

  const next = s.select('b.md')
  assert.equal(options.isCancelled(), true)
  next.resolve(fileResponse('b.md', 'B'))
  await flush()
})

test('enhancePreview cancel callback reports a list reload', async t => {
  const s = await loadMarkdown(t)

  await s.vm.enhancePreview()
  const options = s.enhance.mock.calls[0].arguments[1] as { isCancelled: () => boolean }
  const list = s.reload()
  assert.equal(options.isCancelled(), true)
  list.resolve(listResponse([]))
  await flush()
})

test('enhancePreview cancel callback reports unmount', async t => {
  const s = await loadMarkdown(t)

  await s.vm.enhancePreview()
  const options = s.enhance.mock.calls[0].arguments[1] as { isCancelled: () => boolean }
  assert.equal(options.isCancelled(), false)
  s.close()
  assert.equal(options.isCancelled(), true)
})

test('enhancePreview does not enhance after unmount', async t => {
  const s = await loadMarkdown(t)

  const pending = s.vm.enhancePreview()
  s.close()
  await pending
  await s.vm.enhancePreview()
  assert.equal(s.enhance.mock.callCount(), 0)
})

test('enhancePreview does not enhance after the file switched while waiting', async t => {
  const s = await loadMarkdown(t)

  const pending = s.vm.enhancePreview()
  const next = s.select('b.md')
  await pending
  assert.equal(s.enhance.mock.callCount(), 0)

  next.resolve(fileResponse('b.md', 'B'))
  await flush()
})

test('enhancePreview does not enhance after the skill list reloaded while waiting', async t => {
  const s = await loadMarkdown(t)

  const pending = s.vm.enhancePreview()
  const list = s.reload()
  await pending
  assert.equal(s.enhance.mock.callCount(), 0)

  list.resolve(listResponse([]))
  await flush()
})

test('enhancePreview does not enhance when the markdown element is gone', async t => {
  const s = await loadMarkdown(t)

  const pending = s.vm.enhancePreview()
  s.vm.markdownEl = null
  await pending
  assert.equal(s.enhance.mock.callCount(), 0)
})

test('mounting registers one ResizeObserver and unmounting disconnects it', async t => {
  const s = setup(t)
  s.vm.navEl = { getBoundingClientRect: () => ({ right: DEFAULT_NAV_RIGHT }) }
  await flush()
  assert.equal(s.observers.length, 1)
  assert.equal(s.observers[0].observe.mock.callCount(), 1)

  s.close()
  assert.equal(s.observers[0].disconnect.mock.callCount(), 1)
})

test('unmount before the mounted nextTick does not create or observe a ResizeObserver', async t => {
  const s = setup(t)
  s.vm.navEl = { getBoundingClientRect: () => ({ right: DEFAULT_NAV_RIGHT }) }
  s.close()
  await flush()

  assert.equal(s.observers.length, 0)
  assert.equal(s.vm.splitLeft, 0)
})

test('syncSplitHandle ignores layout changes after unmount', async t => {
  const s = setup(t)
  s.vm.navEl = { getBoundingClientRect: () => ({ right: DEFAULT_NAV_RIGHT }) }
  await flush()
  assert.equal(s.vm.splitLeft, DEFAULT_NAV_RIGHT - SPLIT_HANDLE_OFFSET)

  s.close()
  s.vm.navEl = { getBoundingClientRect: () => ({ right: DEFAULT_NAV_RIGHT * 2 }) }
  s.vm.syncSplitHandle()
  assert.equal(s.vm.splitLeft, DEFAULT_NAV_RIGHT - SPLIT_HANDLE_OFFSET)
})

/** Load the real mermaidShared module with mermaid and DOM helpers replaced by controllable fakes. */
function loadMermaidShared(t: TestContext, onInitialize = () => {}) {
  const parses: Array<ReturnType<typeof deferred<void>> & { code: string }> = []
  const renders: Array<ReturnType<typeof deferred<{ svg: string }>> & { code: string }> = []
  const synced: unknown[] = []
  const mermaid = {
    initialize: onInitialize,
    parse: (code: string) => {
      const request = { code, ...deferred<void>() }
      parses.push(request)
      return request.done
    },
    render: (_id: string, code: string) => {
      const request = { code, ...deferred<{ svg: string }>() }
      renders.push(request)
      return request.done
    },
  }
  const loadMermaid = t.mock.fn(() => ({ __esModule: true, default: mermaid }))
  const source = readFileSync(new URL('../utils/mermaidShared.ts', import.meta.url), 'utf8')
  const mod = fixture(t).evaluate(source, {
    './mermaidConfig': { mermaidConfig: () => ({}) },
    '@/utils/highlight': { highlightCode: (text: string) => ({ html: text, language: 'plaintext' }) },
    '@/utils/mermaidViewer.ts': { openMermaidFullscreen: () => {} },
    '@/utils/markdownEnhancements': {
      buildCodeBlockHtml: () => '',
      buildMermaidBlockHtml: () => '',
      attachMarkdownEnhancementListeners: () => {},
      highlightCodeBlocksInContainer: () => {},
      syncMermaidExpandButtons: (root: unknown) => synced.push(root),
    },
    get mermaid() { return loadMermaid() },
  })
  // The evaluated module runs in its own VM global; give it the DOM bits mermaid init reads.
  const scope = (mod.ensureMermaidInitialized.constructor as FunctionConstructor)('return globalThis')()
  scope.document.documentElement.getAttribute = () => null
  return { mod, parses, renders, synced, loadMermaid }
}

function mermaidBlock(code: string) {
  const attributes: Record<string, string> = { 'data-mermaid': 'false' }
  return {
    innerHTML: '',
    classList: { add: () => {} },
    attributes,
    querySelector: (selector: string) => (selector === 'code' ? { textContent: code } : null),
    setAttribute: (name: string, value: string) => {
      attributes[name] = value
    },
  }
}

function mermaidRoot(...blocks: ReturnType<typeof mermaidBlock>[]) {
  return { querySelectorAll: () => blocks }
}

test('renderMermaidInContainer renders every block when never cancelled', async t => {
  const { mod, parses, renders } = loadMermaidShared(t)
  const [first, second] = [mermaidBlock('graph A'), mermaidBlock('graph B')]
  const done = mod.renderMermaidInContainer(mermaidRoot(first, second), { isCancelled: () => false })

  await flush()
  parses[0].resolve()
  await flush()
  renders[0].resolve({ svg: '<svg>A</svg>' })
  await flush()
  parses[1].resolve()
  await flush()
  renders[1].resolve({ svg: '<svg>B</svg>' })
  await done
  assert.equal(first.innerHTML, '<svg>A</svg>')
  assert.equal(second.innerHTML, '<svg>B</svg>')
  assert.equal(second.attributes['data-mermaid'], 'true')
})

test('renderMermaidInContainer keeps the legacy signature working without options', async t => {
  const { mod, parses, renders } = loadMermaidShared(t)
  const block = mermaidBlock('graph A')
  const done = mod.renderMermaidInContainer(mermaidRoot(block))

  await flush()
  parses[0].resolve()
  await flush()
  renders[0].resolve({ svg: '<svg>A</svg>' })
  await done
  assert.equal(block.innerHTML, '<svg>A</svg>')
})

test('renderMermaidInContainer does not parse anything when cancelled during initialization', async t => {
  let cancelled = false
  const { mod, parses } = loadMermaidShared(t, () => { cancelled = true })
  const block = mermaidBlock('graph A')

  await mod.renderMermaidInContainer(mermaidRoot(block), { isCancelled: () => cancelled })
  assert.equal(cancelled, true)
  assert.equal(parses.length, 0)
  assert.equal(block.innerHTML, '')
})

test('renderMermaidInContainer stops after parse when cancelled mid-parse', async t => {
  const { mod, parses, renders } = loadMermaidShared(t)
  let cancelled = false
  const [first, second] = [mermaidBlock('graph A'), mermaidBlock('graph B')]
  const done = mod.renderMermaidInContainer(mermaidRoot(first, second), { isCancelled: () => cancelled })

  await flush()
  assert.equal(parses.length, 1)
  cancelled = true
  parses[0].resolve()
  await done
  assert.equal(renders.length, 0, 'a cancelled run must not start rendering')
  assert.equal(parses.length, 1, 'a cancelled run must not move on to the next block')
  assert.equal(first.innerHTML, '')
  assert.equal(second.innerHTML, '')
})

test('renderMermaidInContainer drops a stale SVG and skips later blocks when cancelled mid-render', async t => {
  const { mod, parses, renders } = loadMermaidShared(t)
  let cancelled = false
  const [first, second] = [mermaidBlock('graph A'), mermaidBlock('graph B')]
  const done = mod.renderMermaidInContainer(mermaidRoot(first, second), { isCancelled: () => cancelled })

  await flush()
  parses[0].resolve()
  await flush()
  assert.equal(renders.length, 1)
  cancelled = true
  renders[0].resolve({ svg: '<svg>STALE</svg>' })
  await done
  assert.equal(first.innerHTML, '', 'the stale SVG must not be written into the old node')
  assert.equal(first.attributes['data-mermaid'], 'false')
  assert.equal(parses.length, 1, 'later blocks must not be processed')
  assert.equal(second.innerHTML, '')
})

test('renderMermaidInContainer stops before the next block when cancelled between blocks', async t => {
  const { mod, parses, renders } = loadMermaidShared(t)
  const [first, second] = [mermaidBlock('graph A'), mermaidBlock('graph B')]
  const done = mod.renderMermaidInContainer(mermaidRoot(first, second), {
    isCancelled: () => first.attributes['data-mermaid'] === 'true',
  })

  await flush()
  parses[0].resolve()
  await flush()
  renders[0].resolve({ svg: '<svg>A</svg>' })
  await done
  assert.equal(first.innerHTML, '<svg>A</svg>')
  assert.equal(parses.length, 1)
  assert.equal(second.innerHTML, '')
})

test('enhanceMarkdownContainer forwards the options and skips the expand-button sync when cancelled', async t => {
  const { mod, parses, synced } = loadMermaidShared(t)
  let cancelled = false
  const root = mermaidRoot(mermaidBlock('graph A'))
  const done = mod.enhanceMarkdownContainer(root, { isCancelled: () => cancelled })

  await flush()
  assert.equal(parses.length, 1)
  cancelled = true
  parses[0].resolve()
  await done
  assert.deepEqual(synced, [])
})

test('enhanceMarkdownContainer syncs expand buttons without loading Mermaid for plain Markdown', async t => {
  const { mod, synced, loadMermaid } = loadMermaidShared(t)
  const root = mermaidRoot()

  await mod.enhanceMarkdownContainer(root, { isCancelled: () => false })
  assert.deepEqual(synced, [root])
  await mod.enhanceMarkdownContainer(root)
  assert.deepEqual(synced, [root, root])
  assert.equal(loadMermaid.mock.callCount(), 0)
})
