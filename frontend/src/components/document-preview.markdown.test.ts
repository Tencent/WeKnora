import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import { DOMParser } from '@xmldom/xmldom'
import { createRenderer, defineComponent, h, nextTick, reactive } from 'vue'
import { renderDocumentPreviewMarkdown } from '../utils/documentPreviewMarkdown.ts'
import { SOURCE_HIGHLIGHT_NAME, highlightRanges } from '../utils/sourceLocatorDom.ts'
import { findInText, normalizeForMatch, quotedSourceExcerpt, type SourceLocateRequest } from '../utils/sourceLocator.ts'
import { sourceOverlapLength } from '../utils/fragmentedSource.ts'
import { buildItemSourceTarget, buildReferenceList, resolveReferenceSource, type ReferenceSourceTarget } from '../utils/referenceSources.ts'

const require = createRequire(import.meta.url)

// Minimal DOM adapter on top of @xmldom/xmldom supporting the exact subset
// used by buildTextIndex, findTextRange, findMarkdownSourceRange, and locateMarkdown.
const SHOW_TEXT = 4
const TEXT_NODE = 3
const ELEMENT_NODE = 1
const RangeConst = {
  START_TO_START: 0,
  START_TO_END: 1,
  END_TO_END: 2,
  END_TO_START: 3,
}

function collectNodes(root: any, out: any[] = []): any[] {
  out.push(root)
  if (root.childNodes) {
    for (let i = 0; i < root.childNodes.length; i++) {
      collectNodes(root.childNodes[i], out)
    }
  }
  return out
}

function comparePoints(order: Map<any, number>, nodeA: any, offsetA: number, nodeB: any, offsetB: number): number {
  if (nodeA === nodeB) return offsetA === offsetB ? 0 : offsetA < offsetB ? -1 : 1
  const ia = order.get(nodeA) ?? -1
  const ib = order.get(nodeB) ?? -1
  return ia < ib ? -1 : ia > ib ? 1 : 0
}

function makeRange(doc: any) {
  const getOrder = () => {
    const nodes = collectNodes(doc.documentElement || doc)
    const map = new Map<any, number>()
    nodes.forEach((n, i) => map.set(n, i))
    return map
  }
  const range: any = {
    startContainer: null,
    startOffset: 0,
    endContainer: null,
    endOffset: 0,
    get collapsed() {
      return range.startContainer === range.endContainer && range.startOffset === range.endOffset
    },
    setStart(node: any, offset: number) {
      range.startContainer = node
      range.startOffset = offset
    },
    setEnd(node: any, offset: number) {
      range.endContainer = node
      range.endOffset = offset
    },
    cloneRange() {
      const copy = makeRange(doc)
      copy.setStart(range.startContainer, range.startOffset)
      copy.setEnd(range.endContainer, range.endOffset)
      return copy
    },
    compareBoundaryPoints(how: number, sourceRange: any): number {
      const order = getOrder()
      switch (how) {
        case RangeConst.START_TO_START:
          return comparePoints(order, range.startContainer, range.startOffset, sourceRange.startContainer, sourceRange.startOffset)
        case RangeConst.START_TO_END:
          return comparePoints(order, range.endContainer, range.endOffset, sourceRange.startContainer, sourceRange.startOffset)
        case RangeConst.END_TO_END:
          return comparePoints(order, range.endContainer, range.endOffset, sourceRange.endContainer, sourceRange.endOffset)
        case RangeConst.END_TO_START:
          return comparePoints(order, range.startContainer, range.startOffset, sourceRange.endContainer, sourceRange.endOffset)
        default:
          throw new Error(`Unsupported compareBoundaryPoints mode: ${how}`)
      }
    },
    isPointInRange(node: any, offset: number): boolean {
      const order = getOrder()
      return comparePoints(order, node, offset, range.startContainer, range.startOffset) >= 0 &&
        comparePoints(order, node, offset, range.endContainer, range.endOffset) <= 0
    },
    intersectsNode(node: any): boolean {
      const order = getOrder()
      const idx = order.get(node) ?? -1
      const startIdx = order.get(range.startContainer) ?? -1
      const endIdx = order.get(range.endContainer) ?? -1
      if (idx === -1) return false
      if (idx >= startIdx && idx <= endIdx) return true
      const descendants = collectNodes(node)
      return descendants.some((d) => {
        const di = order.get(d) ?? -1
        return di >= startIdx && di <= endIdx
      })
    },
    toString(): string {
      const all = collectNodes(doc.documentElement || doc)
      const startIdx = all.indexOf(range.startContainer)
      const endIdx = all.indexOf(range.endContainer)
      if (startIdx === -1 || endIdx === -1 || endIdx < startIdx) return ''
      if (startIdx === endIdx) {
        return String(range.startContainer.nodeValue || '').slice(range.startOffset, range.endOffset)
      }
      let text = ''
      for (let i = startIdx; i <= endIdx; i++) {
        const node = all[i]
        if (node.nodeType !== TEXT_NODE) continue
        const value = String(node.nodeValue || '')
        if (i === startIdx) text += value.slice(range.startOffset)
        else if (i === endIdx) text += value.slice(0, range.endOffset)
        else text += value
      }
      return text
    },
  }
  return range
}

function attachDomHelpers(root: any, doc: any) {
  const all = collectNodes(root)
  for (const node of all) {
    Object.defineProperty(node, 'ownerDocument', { value: doc, configurable: true, writable: true })
    if (node.nodeType === TEXT_NODE) {
      Object.defineProperty(node, 'parentElement', {
        value: node.parentNode?.nodeType === ELEMENT_NODE ? node.parentNode : null,
        configurable: true,
      })
    }
    if (node.nodeType === ELEMENT_NODE) {
      Object.defineProperty(node, 'parentElement', {
        value: node.parentNode?.nodeType === ELEMENT_NODE ? node.parentNode : null,
        configurable: true,
      })
      Object.defineProperty(node, 'tagName', {
        value: String(node.tagName || node.nodeName || '').toUpperCase(),
        configurable: true,
      })
      node.querySelector = (selector: string) => node.querySelectorAll(selector)[0] || null
      node.querySelectorAll = (selector: string) => {
        const tags = new Set(selector.split(',').map((s) => s.trim().toUpperCase()))
        return collectNodes(node).slice(1).filter((n) => n.nodeType === ELEMENT_NODE && tags.has(String(n.tagName || n.nodeName).toUpperCase()))
      }
    }
  }
}

function createDomDocument(html: string) {
  const wrapped = `<div id="root">${html}</div>`
  const doc: any = new DOMParser().parseFromString(wrapped, 'text/html')
  const root: any = doc.documentElement
  doc.createRange = () => makeRange(doc)
  doc.createTreeWalker = (startNode: any, whatToShow: number, filter?: { acceptNode?: (n: any) => number }) => {
    const nodes = collectNodes(startNode).slice(1).filter((node) => {
      if (whatToShow === SHOW_TEXT && node.nodeType !== TEXT_NODE) return false
      if (filter?.acceptNode) return filter.acceptNode(node) === 1
      return true
    })
    let cursor = -1
    return {
      nextNode() {
        cursor++
        return cursor < nodes.length ? nodes[cursor] : null
      },
    }
  }
  doc.createElement = (tag: string) => {
    if (tag.toLowerCase() === 'template') {
      let innerDoc: any
      const tpl: any = {
        content: null,
        set innerHTML(markup: string) {
          innerDoc = createDomDocument(markup)
          tpl.content = innerDoc.root
          tpl.content.ownerDocument = innerDoc.doc
        },
      }
      return tpl
    }
    return doc.createElementNS ? doc.createElementNS(null, tag) : { tagName: tag.toUpperCase() }
  }
  attachDomHelpers(root, doc)
  return { doc, root }
}

const domSource = readFileSync(new URL('../utils/sourceLocatorDom.ts', import.meta.url), 'utf8')
const domCompiled = ts.transpileModule(domSource, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText
const domExports: any = {}
runInNewContext(domCompiled, {
  exports: domExports,
  NodeFilter: { SHOW_TEXT, FILTER_ACCEPT: 1, FILTER_REJECT: 2 },
  require(name: string) {
    if (name === './sourceLocator') return require('../utils/sourceLocator.ts')
    throw new Error(`Unexpected import in sourceLocatorDom: ${name}`)
  },
})

const mdLocateSource = readFileSync(new URL('../utils/markdownSourceLocate.ts', import.meta.url), 'utf8')
const mdLocateCompiled = ts.transpileModule(mdLocateSource, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText
const mdLocateExports: any = {}
runInNewContext(mdLocateCompiled, {
  exports: mdLocateExports,
  Range: RangeConst,
  require(name: string) {
    if (name === './documentPreviewMarkdown') {
      return { renderDocumentPreviewMarkdown: (md: string) => renderDocumentPreviewMarkdown(md, (html) => html) }
    }
    if (name === './sourceLocatorDom') return domExports
    if (name === './sourceLocator') return { findInText, normalizeForMatch, quotedSourceExcerpt }
    if (name === './fragmentedSource') return { sourceOverlapLength }
    throw new Error(`Unexpected import in markdownSourceLocate: ${name}`)
  },
})

// Extract actual mergeOverlappingRanges, locateMarkdown, and applyLocate from document-preview.vue.
const previewSfc = readFileSync(new URL('./document-preview.vue', import.meta.url), 'utf8')
const mdStart = previewSfc.indexOf('function mergeOverlappingRanges(')
const mdEnd = previewSfc.indexOf('\nfunction locateImage(', mdStart)
const applyStart = previewSfc.indexOf('function applyLocate(')
const applyEnd = previewSfc.indexOf('\nwatch(', applyStart)
assert.ok(mdStart >= 0 && mdEnd > mdStart && applyStart >= 0 && applyEnd > applyStart)
const previewCompiled = ts.transpileModule(
  `${previewSfc.slice(mdStart, mdEnd)}\n${previewSfc.slice(applyStart, applyEnd)}`,
  { compilerOptions: { target: ts.ScriptTarget.ES2022 } },
).outputText

// Compile ChatReferenceSourceView.vue to run end-to-end from target -> locate -> highlight ranges.
const { descriptor } = parse(readFileSync(new URL('./ChatReferenceSourceView.vue', import.meta.url), 'utf8'))
const sourceViewCompiled = ts.transpileModule(
  compileScript(descriptor, { id: 'ref-source-md-test', inlineTemplate: true }).content,
  { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } },
).outputText
const flush = async () => { await new Promise((resolve) => setImmediate(resolve)); await nextTick() }

function createPreviewHarness(fullMarkdown: string) {
  const html = renderDocumentPreviewMarkdown(fullMarkdown, (markup) => markup)
  const { root } = createDomDocument(html)
  const commitCalls: any[][] = []
  const revealed: any[] = []
  const events: any[] = []
  const props: { locate: SourceLocateRequest | null } = { locate: null }

  const registry = new Map<string, { ranges: any[] }>()
  class FakeHighlight {
    ranges: any[]
    constructor(...ranges: any[]) { this.ranges = ranges }
  }
  const prevCss = (globalThis as any).CSS
  const prevHighlight = (globalThis as any).Highlight
  ;(globalThis as any).CSS = { highlights: registry }
  ;(globalThis as any).Highlight = FakeHighlight

  let clearFns: Array<() => void> = []
  const ctx = runInNewContext(`${previewCompiled}\n({ locateMarkdown, applyLocate })`, {
    previewContent: { value: root },
    previewType: { value: 'markdown' },
    props,
    Range: RangeConst,
    findMarkdownSourceRange: mdLocateExports.findMarkdownSourceRange,
    commitMarks: (ranges: any[]) => {
      commitCalls.push(ranges)
      if (ranges.length) clearFns.push(highlightRanges(ranges))
    },
    clearLocateMarks: () => {
      for (const fn of clearFns) fn()
      clearFns = []
    },
    reveal: (_box: unknown, target: any) => revealed.push(target),
    NOT_FOUND: { found: false, precise: false },
    emit: (_name: string, payload: any) => events.push(payload),
    console,
  }) as { locateMarkdown(req: SourceLocateRequest): any; applyLocate(): void }

  return {
    apply(request: SourceLocateRequest) {
      props.locate = request
      ctx.applyLocate()
    },
    commitCalls,
    revealed,
    events,
    highlightedTexts(): string[] {
      const hEntry = registry.get(SOURCE_HIGHLIGHT_NAME)
      return hEntry ? hEntry.ranges.map((r) => r.toString()) : []
    },
    cleanup() {
      ;(globalThis as any).CSS = prevCss
      ;(globalThis as any).Highlight = prevHighlight
    },
  }
}

async function mountSourceView(options: {
  target: ReferenceSourceTarget
  chunks: Record<string, Record<string, unknown> | Error | null>
  fileHash?: string
}) {
  const props = reactive({ target: options.target, active: true })
  let preview: any
  const exports: any = {}
  const Preview = defineComponent({
    props: { knowledgeId: String, fileType: String, fileName: String, locate: Object, sourceMode: Boolean, active: Boolean, toolbarTarget: Object, fillHeight: Boolean },
    setup(p) { preview = p; return () => h('preview') },
  })
  runInNewContext(sourceViewCompiled, {
    exports,
    console,
    require(name: string) {
      if (name === 'vue') return require('vue')
      if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key }) }
      if (name === 'vue-router') return { useRouter: () => ({ resolve: () => ({ href: '/knowledge' }) }) }
      if (name === '@/stores/chatResources') {
        return { useChatResourcesStore: () => ({ fetchKnowledgeBaseById: async () => ({ name: 'Docs KB' }) }) }
      }
      if (name === '@/api/knowledge-base/index') {
        return {
          getKnowledgeDetails: async () => ({
            data: {
              type: 'file',
              source: 'upload',
              file_type: 'md',
              file_name: 'guide.md',
              file_hash: options.fileHash ?? 'hash-v2',
            },
          }),
          getChunkByIdOnly: async (id: string) => {
            const entry = options.chunks[id]
            if (entry instanceof Error) throw entry
            return { data: entry ?? null }
          },
        }
      }
      if (name === '@/components/document-preview.vue') return Preview
      if (name.endsWith('.vue')) return { render: () => null }
      if (name.startsWith('@/utils/')) return require(`../utils/${name.slice('@/utils/'.length)}.ts`)
      throw new Error(`Unexpected import: ${name}`)
    },
  })
  type Host = { parent?: Host; children: Host[]; text?: string }
  const node = (): Host => ({ children: [] })
  const renderer = createRenderer<Host, Host>({
    createElement: node,
    createText: (text: string) => ({ ...node(), text }),
    createComment: node,
    insert(child, parent) { child.parent = parent; parent.children.push(child) },
    remove(child) { const siblings = child.parent?.children; if (siblings) siblings.splice(siblings.indexOf(child), 1) },
    setElementText(el, text) { el.text = text },
    setText(el, text) { el.text = text },
    patchProp() {},
    parentNode: (el) => el.parent || null,
    nextSibling: () => null,
  })
  const app = renderer.createApp({ setup: () => () => h(exports.default, { ...props }) })
  for (const name of ['t-button', 't-icon', 't-loading']) app.component(name, { render: () => null })
  app.mount(node())
  await flush()
  return { locate: () => preview.locate as SourceLocateRequest, dispose: () => app.unmount() }
}

const chunkToc = '## Contents\n\n- Overview\n- Ingestion\n- Retrieval\n- Deployment'
const chunkOverview = '## Overview\n\nWeKnora indexes documents into searchable semantic chunks for grounded answers.'
const chunkIngestion = '## Ingestion\n\nUpload Markdown or PDF files and the pipeline generates source locators automatically.'
const chunkRetrieval = '## Retrieval\n\nHybrid search blends dense vectors with BM25 keyword signals before reranking.'
const chunkDeployment = '## Deployment\n\nStart the stack with docker compose up and configure your embedding provider.'
const fullDoc = [chunkToc, chunkOverview, chunkIngestion, chunkRetrieval, chunkDeployment].join('\n\n')

const makeMdChunk = (content: string, start: number, overrides: Record<string, unknown> = {}) => ({
  knowledge_id: 'md-doc-1',
  chunk_type: 'text',
  content_revision: 0,
  content,
  source_locators: [{ type: 'text', mapping: 'exact', start, end: start + content.length, quote: content, source_hash: 'hash-v2' }],
  ...overrides,
})

test('(a) multi-chunk read_document with TOC first highlights all 5 chunks at once and scrolls to first hit', async (t) => {
  const [item] = buildReferenceList([
    { id: 'c1', chunk_ids: ['c1', 'c2', 'c3', 'c4', 'c5'], knowledge_id: 'md-doc-1', knowledge_filename: 'guide.md', knowledge_title: 'Guide' },
  ])
  const target = buildItemSourceTarget(item!)!
  const chunks = {
    c1: makeMdChunk(chunkToc, 0),
    c2: makeMdChunk(chunkOverview, 100),
    c3: makeMdChunk(chunkIngestion, 200),
    c4: makeMdChunk(chunkRetrieval, 300),
    c5: makeMdChunk(chunkDeployment, 400),
  }

  const view = await mountSourceView({ target, chunks })
  const preview = createPreviewHarness(fullDoc)
  t.after(() => { view.dispose(); preview.cleanup() })

  const locate = view.locate()
  assert.equal(locate.unavailable, false)
  assert.equal(locate.locators.length, 5)
  assert.equal(locate.sourceMarkdowns?.length, 5)

  preview.apply(locate)

  // All 5 highlight ranges must be submitted in a single commitMarks call so
  // CSS.highlights does not overwrite earlier chunks.
  assert.equal(preview.commitCalls.length, 1)
  assert.equal(preview.commitCalls[0]!.length, 5)

  const highlighted = preview.highlightedTexts()
  assert.equal(highlighted.length, 5)
  assert.ok(highlighted[0]!.includes('Contents') && highlighted[0]!.includes('Deployment'))
  assert.ok(highlighted[1]!.includes('Overview') && highlighted[1]!.includes('semantic chunks'))
  assert.ok(highlighted[2]!.includes('Ingestion') && highlighted[2]!.includes('source locators'))
  assert.ok(highlighted[3]!.includes('Retrieval') && highlighted[3]!.includes('BM25'))
  assert.ok(highlighted[4]!.includes('Deployment') && highlighted[4]!.includes('docker compose'))

  // Scroll lands on the first hit (TOC).
  assert.equal(preview.revealed.length, 1)
  assert.ok(preview.revealed[0]!.toString().includes('Contents'))
  assert.deepEqual({ ...preview.events[0] }, { found: true, precise: true })
})

test('(b) when first chunk is invalid after edit, wrong-doc, or hash mismatch, later valid chunks still highlight', async (t) => {
  const invalidCases: Array<[string, Record<string, unknown>]> = [
    ['edited without locators', makeMdChunk(chunkToc, 0, { content_revision: 1, source_locators: null })],
    ['wrong document', makeMdChunk(chunkToc, 0, { knowledge_id: 'other-doc' })],
    ['stale source hash', makeMdChunk(chunkToc, 0, { source_locators: [{ type: 'text', mapping: 'exact', start: 0, end: chunkToc.length, quote: chunkToc, source_hash: 'hash-v1' }] })],
  ]

  for (const [label, invalidPrimary] of invalidCases) {
    const view = await mountSourceView({
      target: { chunkId: 'c1', chunkIds: ['c1', 'c2', 'c3'], knowledgeId: 'md-doc-1', knowledgeSource: 'upload' },
      chunks: {
        c1: invalidPrimary,
        c2: makeMdChunk(chunkOverview, 100),
        c3: makeMdChunk(chunkIngestion, 200),
      },
    })
    const preview = createPreviewHarness(fullDoc)
    t.after(() => { view.dispose(); preview.cleanup() })

    const locate = view.locate()
    assert.equal(locate.unavailable, false, label)
    preview.apply(locate)

    assert.equal(preview.commitCalls.length, 1, label)
    const highlighted = preview.highlightedTexts()
    assert.equal(highlighted.length, 2, label)
    assert.ok(!highlighted.some((text) => text.includes('Contents')), `${label}: invalid first chunk must not highlight`)
    assert.ok(highlighted[0]!.includes('Overview') && highlighted[0]!.includes('semantic chunks'), label)
    assert.ok(highlighted[1]!.includes('Ingestion') && highlighted[1]!.includes('source locators'), label)
    assert.ok(preview.revealed[0]!.toString().includes('Overview'), `${label}: scroll to first valid hit`)
    assert.deepEqual({ ...preview.events[0] }, { found: true, precise: true }, label)
  }
})

test('multi-chunk partial match highlights found chunks and reports partial reason', (t) => {
  const preview = createPreviewHarness(fullDoc)
  t.after(() => preview.cleanup())

  preview.apply({
    token: 1,
    locators: [],
    quotes: [],
    sourceMarkdown: chunkOverview,
    sourceMarkdowns: [chunkOverview, 'This paragraph does not exist in the document.', chunkRetrieval],
  })

  const highlighted = preview.highlightedTexts()
  assert.equal(highlighted.length, 2)
  assert.ok(highlighted[0]!.includes('Overview'))
  assert.ok(highlighted[1]!.includes('Retrieval'))
  assert.ok(preview.revealed[0]!.toString().includes('Overview'))
  assert.deepEqual({ ...preview.events[0] }, { found: true, precise: false, reason: 'partial' })
})

test('overlapping markdown chunks merge into a single continuous highlight range', (t) => {
  const doc = 'Alpha sentence one. Beta sentence two. Gamma sentence three.'
  const preview = createPreviewHarness(doc)
  t.after(() => preview.cleanup())

  preview.apply({
    token: 1,
    locators: [],
    quotes: [],
    sourceMarkdown: 'Alpha sentence one. Beta sentence two.',
    sourceMarkdowns: ['Alpha sentence one. Beta sentence two.', 'Beta sentence two. Gamma sentence three.'],
  })

  const highlighted = preview.highlightedTexts()
  assert.equal(highlighted.length, 1)
  assert.equal(highlighted[0], 'Alpha sentence one. Beta sentence two. Gamma sentence three')
  assert.deepEqual({ ...preview.events[0] }, { found: true, precise: true })
})

test('single-chunk body citation marker keeps single-chunk behavior and sentence narrowing', async (t) => {
  const refs = [{ id: 'c2', chunk_ids: ['c2', 'c3'], knowledge_id: 'md-doc-1', knowledge_title: 'Guide', knowledge_source: 'upload' }]
  const singleTarget = resolveReferenceSource(refs, { chunkId: 'c2', anchorText: 'WeKnora indexes documents into searchable semantic chunks for grounded answers.' })!
  assert.equal(singleTarget.chunkIds, undefined)

  const view = await mountSourceView({
    target: singleTarget,
    chunks: {
      c2: makeMdChunk(chunkOverview, 100),
      c3: makeMdChunk(chunkIngestion, 200),
    },
  })
  const preview = createPreviewHarness(fullDoc)
  t.after(() => { view.dispose(); preview.cleanup() })

  const locate = view.locate()
  assert.equal(locate.unavailable, false)
  assert.equal(locate.sourceMarkdowns, undefined)
  assert.equal(locate.locators.length, 1)

  preview.apply(locate)
  const highlighted = preview.highlightedTexts()
  assert.equal(highlighted.length, 1)
  assert.equal(highlighted[0], 'WeKnora indexes documents into searchable semantic chunks for grounded answers')
  assert.deepEqual({ ...preview.events[0] }, { found: true, precise: true })
})
