import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import { createRenderer, defineComponent, h, nextTick, reactive } from 'vue'
import { resolveReferenceSource, type ReferenceSourceTarget } from '../utils/referenceSources.ts'

const require = createRequire(import.meta.url)
const { descriptor } = parse(readFileSync(new URL('./ChatReferenceSourceView.vue', import.meta.url), 'utf8'))
const compiled = ts.transpileModule(compileScript(descriptor, {
  id: 'reference-source-test', inlineTemplate: true,
}).content, { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } }).outputText
const flush = async () => { await new Promise(resolve => setImmediate(resolve)); await nextTick() }
const citedMarkdown = '| Model | Flagged as AI | Judged human |\n| --- | --- | --- |\n| v2 | 11 / 210 (5%) | 95% |\n\nFlagged less than half as often as the previous release.'
const refs = [{ id: 'chunk-1', knowledge_id: 'manual-doc', knowledge_title: 'Model card', knowledge_source: 'manual', chunk_type: 'text', content: citedMarkdown }]
const target = resolveReferenceSource(refs, { chunkId: 'chunk-1', anchorText: '本次版本被标记的次数不到上一版本的一半。', openSource: true })!

async function fixture(options: {
  details?: Record<string, unknown>
  chunk?: Record<string, unknown>
  chunks?: Record<string, Record<string, unknown> | Error | null>
  target?: ReferenceSourceTarget
} = {}) {
  const props = reactive({ target: options.target || target, active: true })
  const requests: string[] = [], events: string[] = []
  let preview: any, mounts = 0
  const exports: any = {}
  const Preview = defineComponent({
    props: { knowledgeId: String, fileType: String, fileName: String, locate: Object, sourceMode: Boolean, active: Boolean, toolbarTarget: Object, fillHeight: Boolean },
    setup(p) { preview = p; mounts++; return () => h('preview') },
  })
  runInNewContext(compiled, { exports, console, require(name: string) {
    if (name === 'vue') return require('vue')
    if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key }) }
    if (name === 'vue-router') return { useRouter: () => ({ resolve: () => ({ href: '/knowledge' }) }) }
    // The KB-name lookup rides the shared keyed cache; in the sandbox it
    // resolves instantly so the provenance line renders deterministically.
    if (name === '@/stores/chatResources') return {
      useChatResourcesStore: () => ({ fetchKnowledgeBaseById: async () => ({ name: '测试知识库' }) }),
    }
    if (name === '@/api/knowledge-base/index') return {
      getKnowledgeDetails: async (id: string) => {
        requests.push(`details:${id}`)
        return { data: { type: 'manual', source: 'manual', file_type: 'manual', file_name: 'Model card.md', file_path: '', ...options.details } }
      },
      getChunkByIdOnly: async (id: string) => {
        requests.push(`chunk:${id}`)
        if (options.chunks && Object.prototype.hasOwnProperty.call(options.chunks, id)) {
          const entry = options.chunks[id]
          if (entry instanceof Error) throw entry
          return { data: entry }
        }
        return { data: { knowledge_id: props.target.knowledgeId, chunk_type: 'text', content_revision: 0, content: id === 'chunk-2' ? 'The second cited paragraph.' : citedMarkdown, source_locators: null, ...options.chunk } }
      },
    }
    if (name === '@/components/document-preview.vue') return Preview
    if (name === '@/components/GlobalCommandPalette/useHighlight') return require('./GlobalCommandPalette/useHighlight.ts')
    if (name.endsWith('.vue')) return { render: () => null }
    if (name.startsWith('@/utils/')) return require(`../utils/${name.slice('@/utils/'.length)}.ts`)
    throw new Error(`Unexpected import: ${name}`)
  } })
  type Host = { parent?: Host; children: Host[]; text?: string }
  const node = (): Host => ({ children: [] })
  const renderer = createRenderer<Host, Host>({
    createElement: node, createText: (text: string) => ({ ...node(), text }), createComment: node,
    insert(child, parent) { child.parent = parent; parent.children.push(child) },
    remove(child) { const siblings = child.parent?.children; if (siblings) siblings.splice(siblings.indexOf(child), 1) },
    setElementText(el, text) { el.text = text }, setText(el, text) { el.text = text }, patchProp() {}, parentNode: el => el.parent || null, nextSibling: () => null,
  })
  const app = renderer.createApp({ setup: () => () => h(exports.default, { ...props, onUnavailable: () => events.push('unavailable') }) })
  for (const name of ['t-button', 't-icon', 't-loading']) app.component(name, { render: () => null })
  const root = node()
  app.mount(root)
  await flush()
  return { props, requests, events, preview: () => preview, mounts: () => mounts, dispose: () => app.unmount(), root }
}

test('manual citation opens Markdown with raw chunk evidence even without source locators', async t => {
  const f = await fixture(); t.after(f.dispose)
  assert.deepEqual(f.events, [])
  const preview = f.preview()
  assert.ok(preview, 'manual entries must not fall back to the reference list')
  assert.equal(preview.knowledgeId, 'manual-doc', 'use the existing authenticated preview endpoint')
  assert.equal(preview.fileType, 'md', 'manual is a storage type, not a preview extension')
  assert.equal(preview.sourceMode, true)
  assert.equal(preview.locate.sourceMarkdown, citedMarkdown)
  assert.equal(preview.locate.sentence, target.anchorText)
  assert.equal(preview.locate.unavailable, false)
  assert.equal(preview.locate.locators.length, 0)
})

test('another citation in the same manual document updates location without remounting', async t => {
  const f = await fixture(); t.after(f.dispose)
  const firstToken = f.preview().locate.token
  f.props.target = { ...target, chunkId: 'chunk-2', anchorText: 'The second cited paragraph.' }
  await flush()
  assert.equal(f.mounts(), 1)
  assert.equal(f.requests.filter(r => r.startsWith('details:')).length, 1)
  assert.equal(f.preview().locate.sourceMarkdown, 'The second cited paragraph.')
  assert.ok(f.preview().locate.token > firstToken)
})

test('manual documents without a file name still open as Markdown', async t => {
  const f = await fixture({ details: { file_name: '' } }); t.after(f.dispose)
  assert.equal(f.preview().fileName, 'Model card')
  assert.equal(f.preview().fileType, 'md')
})

for (const chunk of [{ content_revision: 1 }, { knowledge_id: 'another-document' }]) {
  test(`manual citations reject stale or mismatched evidence: ${JSON.stringify(chunk)}`, async t => {
    const f = await fixture({ chunk }); t.after(f.dispose)
    assert.equal(f.preview().locate.unavailable, true)
    assert.equal(f.preview().locate.sourceMarkdown, undefined)
    assert.equal(f.preview().locate.quotes.length, 0)
  })
}

test('manual document cards and summaries open without inventing a passage', async t => {
  for (const options of [{ target: { ...target, chunkId: undefined } }, { chunk: { chunk_type: 'summary' } }]) {
    const f = await fixture(options); t.after(f.dispose)
    assert.ok(f.preview())
    assert.equal(f.preview().locate, null)
  }
})

test('FAQ still falls back to the source list even with manual source metadata', async t => {
  const f = await fixture({ details: { type: 'faq' } }); t.after(f.dispose)
  assert.equal(f.preview(), undefined)
  assert.deepEqual(f.events, ['unavailable'])
})

test('uploaded files keep their original preview format', async t => {
  const f = await fixture({ details: { type: 'file', source: 'upload', file_type: 'pdf', file_name: 'Report.pdf' }, target: { ...target, knowledgeSource: 'upload' } }); t.after(f.dispose)
  assert.equal(f.preview().fileType, 'pdf')
})

function nodeText(root: any): string {
  const walk = (n: any): string => (n.text || '') + (n.children || []).map(walk).join('')
  return walk(root)
}

test('citation header shows the source knowledge base name', async t => {
  // 多库/跨租户检索的溯源: 引用卡头部应显示被引文档所属知识库。
  const kbTarget = { ...target, knowledgeBaseId: 'kb-77' }
  const f = await fixture({ target: kbTarget }); t.after(f.dispose)
  await flush()
  assert.ok(nodeText(f.root).includes('测试知识库'), 'KB name line must render under the title')

  // 无 KB id 的引用(如手工知识)不应渲染空行
  const f2 = await fixture(); t.after(f2.dispose)
  await flush()
  assert.ok(!nodeText(f2.root).includes('测试知识库'), 'no KB id, no provenance line')
})

const pdfDetails = { type: 'file', source: 'upload', file_type: 'pdf', file_name: 'Report.pdf', file_hash: 'hash-new' }
const makePdfChunk = (locators: unknown, overrides: Record<string, unknown> = {}) => ({
  knowledge_id: 'doc-1',
  chunk_type: 'text',
  content_revision: 0,
  content: 'Primary chunk body',
  source_locators: locators,
  ...overrides,
})

test('multi-chunk target merges and dedupes locators and markdown across loaded chunks and reloads on chunkIds change', async t => {
  const shared = { type: 'pdf', page: 1, bbox: [0.1, 0.1, 0.9, 0.2], quote: 'shared', source_hash: 'hash-new' }
  const loc2 = { type: 'pdf', page: 2, bbox: [0.1, 0.2, 0.9, 0.3], quote: 'second', source_hash: 'hash-new' }
  const loc3 = { type: 'pdf', page: 3, bbox: [0.1, 0.3, 0.9, 0.4], quote: 'third', source_hash: 'hash-new' }
  const f = await fixture({
    details: pdfDetails,
    target: { chunkId: 'c1', chunkIds: ['c1', 'c2', 'c3'], knowledgeId: 'doc-1', knowledgeSource: 'upload' },
    chunks: {
      c1: makePdfChunk([shared], { content: 'First body' }),
      c2: makePdfChunk([shared, loc2], { content: 'Second body' }),
      c3: makePdfChunk([loc3], { content: 'Third body' }),
    },
  }); t.after(f.dispose)

  assert.equal(f.preview().locate.unavailable, false)
  assert.deepEqual(f.preview().locate.locators, [shared, loc2, loc3])
  assert.equal(f.preview().locate.sourceMarkdown, 'First body')
  assert.deepEqual(Array.from(f.preview().locate.sourceMarkdowns), ['First body', 'Second body', 'Third body'])

  const firstToken = f.preview().locate.token
  f.props.target = { chunkId: 'c1', chunkIds: ['c1', 'c2'], knowledgeId: 'doc-1', knowledgeSource: 'upload' }
  await flush()
  assert.equal(f.mounts(), 1)
  assert.deepEqual(f.preview().locate.locators, [shared, loc2])
  assert.deepEqual(Array.from(f.preview().locate.sourceMarkdowns), ['First body', 'Second body'])
  assert.ok(f.preview().locate.token > firstToken)
})

test('multi-chunk loading isolates failing, missing, wrong-doc, summary, and edited extra chunks', async t => {
  const loc1 = { type: 'pdf', page: 1, bbox: [0.1, 0.1, 0.9, 0.2], quote: 'first', source_hash: 'hash-new' }
  const locOk = { type: 'pdf', page: 4, bbox: [0.1, 0.4, 0.9, 0.5], quote: 'ok', source_hash: 'hash-new' }
  const f = await fixture({
    details: pdfDetails,
    target: {
      chunkId: 'c1',
      chunkIds: ['c1', 'c-missing', 'c-wrong-doc', 'c-throws', 'c-summary', 'c-edited', 'c-ok'],
      knowledgeId: 'doc-1',
      knowledgeSource: 'upload',
    },
    chunks: {
      c1: makePdfChunk([loc1], { content: 'First valid chunk' }),
      'c-missing': null,
      'c-wrong-doc': makePdfChunk([{ type: 'pdf', page: 2, quote: 'wrong' }], { knowledge_id: 'other-doc', content: 'Wrong doc' }),
      'c-throws': new Error('network error'),
      'c-summary': makePdfChunk([{ type: 'pdf', page: 3, quote: 'summary' }], { chunk_type: 'summary', content: 'Summary text' }),
      'c-edited': makePdfChunk(null, { content_revision: 1, content: 'Edited text' }),
      'c-ok': makePdfChunk([locOk], { content: 'Later valid chunk' }),
    },
  }); t.after(f.dispose)

  assert.equal(f.preview().locate.unavailable, false)
  assert.deepEqual(f.preview().locate.locators, [loc1, locOk])
  assert.deepEqual(Array.from(f.preview().locate.sourceMarkdowns), ['First valid chunk', 'Later valid chunk'])
})

test('multi-chunk validates version per chunk so invalid primary does not block later valid chunks', async t => {
  const loc1 = { type: 'pdf', page: 1, bbox: [0.1, 0.1, 0.9, 0.2], quote: 'first', source_hash: 'hash-new' }
  const locStale = { type: 'pdf', page: 2, bbox: [0.1, 0.2, 0.9, 0.3], quote: 'stale', source_hash: 'hash-old' }
  const loc3 = { type: 'pdf', page: 3, bbox: [0.1, 0.3, 0.9, 0.4], quote: 'third', source_hash: 'hash-new' }
  const f = await fixture({
    details: pdfDetails,
    target: { chunkId: 'c1', chunkIds: ['c1', 'c2', 'c3'], knowledgeId: 'doc-1', knowledgeSource: 'upload' },
    chunks: {
      c1: makePdfChunk([loc1], { content: 'Chunk 1' }),
      c2: makePdfChunk([locStale], { content: 'Chunk 2 stale' }),
      c3: makePdfChunk([loc3], { content: 'Chunk 3' }),
    },
  }); t.after(f.dispose)

  assert.equal(f.preview().locate.unavailable, false)
  assert.deepEqual(f.preview().locate.locators, [loc1, loc3])
  assert.deepEqual(Array.from(f.preview().locate.sourceMarkdowns), ['Chunk 1', 'Chunk 3'])

  // Mixed-version extra chunk is dropped as a whole (neither its valid locator nor markdown leaks).
  const fMixedExtra = await fixture({
    details: pdfDetails,
    target: { chunkId: 'c1', chunkIds: ['c1', 'c2', 'c3'], knowledgeId: 'doc-1', knowledgeSource: 'upload' },
    chunks: {
      c1: makePdfChunk([loc1], { content: 'Chunk 1' }),
      c2: makePdfChunk([loc1, locStale], { content: 'Chunk 2 mixed' }),
      c3: makePdfChunk([loc3], { content: 'Chunk 3' }),
    },
  }); t.after(fMixedExtra.dispose)
  assert.equal(fMixedExtra.preview().locate.unavailable, false)
  assert.deepEqual(fMixedExtra.preview().locate.locators, [loc1, loc3])
  assert.deepEqual(Array.from(fMixedExtra.preview().locate.sourceMarkdowns), ['Chunk 1', 'Chunk 3'])

  // If the primary chunk itself is hash-mismatched, edited, wrong-doc, summary, or fails,
  // later valid chunks in a multi-chunk target still load and highlight.
  for (const [label, primaryChunk] of [
    ['hash-mismatched', makePdfChunk([locStale], { content: 'Stale primary' })],
    ['edited', makePdfChunk(null, { content_revision: 1, content: 'Edited primary' })],
    ['wrong-doc', makePdfChunk([loc1], { knowledge_id: 'other-doc', content: 'Wrong doc primary' })],
    ['summary', makePdfChunk([loc1], { chunk_type: 'summary', content: 'Summary primary' })],
    ['network-error', new Error('boom')],
  ] as const) {
    const fPrimaryInvalid = await fixture({
      details: pdfDetails,
      target: { chunkId: 'c1', chunkIds: ['c1', 'c3'], knowledgeId: 'doc-1', knowledgeSource: 'upload' },
      chunks: {
        c1: primaryChunk,
        c3: makePdfChunk([loc3], { content: 'Valid body chunk' }),
      },
    }); t.after(fPrimaryInvalid.dispose)
    assert.equal(fPrimaryInvalid.preview().locate.unavailable, false, label)
    assert.deepEqual(fPrimaryInvalid.preview().locate.locators, [loc3], label)
    assert.equal(fPrimaryInvalid.preview().locate.sourceMarkdown, 'Valid body chunk', label)
    assert.equal(fPrimaryInvalid.preview().locate.sourceMarkdowns, undefined, label)
  }

  // If every chunk in a multi-chunk target is invalid, remain unavailable.
  const fAllInvalid = await fixture({
    details: pdfDetails,
    target: { chunkId: 'c1', chunkIds: ['c1', 'c2'], knowledgeId: 'doc-1', knowledgeSource: 'upload' },
    chunks: {
      c1: makePdfChunk([locStale], { content: 'Stale primary' }),
      c2: makePdfChunk(null, { content_revision: 1, content: 'Edited secondary' }),
    },
  }); t.after(fAllInvalid.dispose)
  assert.equal(fAllInvalid.preview().locate.unavailable, true)
  assert.equal(fAllInvalid.preview().locate.locators.length, 0)
  assert.equal(fAllInvalid.preview().locate.sourceMarkdown, undefined)

  // Single-chunk target with one matching and one mismatched locator stays all-or-nothing unavailable.
  const fSingle = await fixture({
    details: pdfDetails,
    target: { chunkId: 'c1', knowledgeId: 'doc-1', knowledgeSource: 'upload' },
    chunks: {
      c1: makePdfChunk([loc1, locStale]),
    },
  }); t.after(fSingle.dispose)
  assert.equal(fSingle.preview().locate.unavailable, true)
  assert.equal(fSingle.preview().locate.locators.length, 0)
  assert.equal(fSingle.preview().locate.quotes.length, 0)
})
