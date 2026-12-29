import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import { DOMParser } from '@xmldom/xmldom'
import { marked, type MarkedExtension } from 'marked'
import { computed, createRenderer, h, nextTick, reactive, ref, watch } from 'vue'
import {
  clearProtectedFileCache,
  clearProtectedFileFailureCache,
  hydrateProtectedFileImages,
  protectProviderImageSrcInHTML,
} from '../utils/security.ts'
import { resolveProtectedFileAccess, setDefaultProtectedFileAccess } from '../utils/protectedFileAccess.ts'
import { planArtifactDownload } from '../utils/artifactDownloadRequest.ts'

const require = createRequire(import.meta.url)

const SHARED_KB_A = '11111111-1111-4111-8111-111111111111'
const SHARED_KB_B = '22222222-2222-4222-8222-222222222222'
const IMAGE_A = 'resource://ShArEdDoCiMg0000000001'
const IMAGE_B = 'resource://ShArEdDoCiMg0000000002'
const IMAGE_C = 'resource://ShArEdDoCiMg0000000003'
const IMAGE_D = 'resource://ShArEdDoCiMg0000000004'
const IMAGE_E = 'resource://ShArEdDoCiMg0000000005'
const IMAGE_F = 'resource://ShArEdDoCiMg0000000006'
const IMAGE_G = 'resource://ShArEdDoCiMg0000000007'

const flush = async () => {
  for (let i = 0; i < 4; i++) {
    await new Promise(resolve => setImmediate(resolve))
    await nextTick()
  }
}

function deferred<T = any>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

function extractProtectedImagesFromHtml(html: string) {
  const imgs: any[] = []
  const re = /<img\b([^>]*)>/gi
  let match: RegExpExecArray | null
  while ((match = re.exec(html)) !== null) {
    const raw = match[1]
    const attrs: Record<string, string> = {}
    const attrRe = /([a-zA-Z0-9_-]+)="([^"]*)"/g
    let a: RegExpExecArray | null
    while ((a = attrRe.exec(raw)) !== null) {
      attrs[a[1]] = a[2]
    }
    const img: any = {
      tagName: 'IMG',
      alt: attrs.alt || '',
      dataset: {},
      style: { display: '' },
      get src() { return attrs.src || '' },
      set src(value: string) { attrs.src = value },
      getAttribute: (key: string) => attrs[key] ?? null,
      setAttribute: (key: string, value: string) => { attrs[key] = value },
      removeAttribute: (key: string) => { delete attrs[key] },
      hasAttribute: (key: string) => Object.prototype.hasOwnProperty.call(attrs, key),
    }
    imgs.push(img)
  }
  return imgs
}

function createHtmlContainer() {
  let html = ''
  let imgs: any[] = []
  return {
    isConnected: true,
    focus() {},
    get innerHTML() { return html },
    set innerHTML(value: string) {
      html = value || ''
      imgs = extractProtectedImagesFromHtml(html)
    },
    get images() { return imgs },
    querySelector(selector: string) {
      return this.querySelectorAll(selector)[0] ?? null
    },
    querySelectorAll(selector: string) {
      if (selector.includes('data-protected-src')) {
        return imgs.filter(img => img.hasAttribute('data-protected-src') || /^resource:\/\//.test(img.src))
      }
      return imgs
    },
  }
}

function installBrowserEnv(onFetch: (url: string, init?: RequestInit) => Promise<Response>) {
  const originalWindow = (globalThis as any).window
  const originalDocument = (globalThis as any).document
  const originalLocalStorageDesc = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  const originalFetch = globalThis.fetch

  ;(globalThis as any).window = {
    location: { origin: 'http://localhost' },
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() { return true },
  }
  ;(globalThis as any).document = {
    activeElement: null,
    body: {},
    fullscreenElement: null,
    addEventListener() {},
    removeEventListener() {},
  }
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem(key: string) {
        if (key === 'weknora_token') return 'jwt-token'
        if (key === 'weknora_selected_tenant_id') return '10006'
        return null
      },
    },
  })
  globalThis.fetch = ((input: any, init?: RequestInit) => onFetch(String(input), init)) as typeof fetch
  setDefaultProtectedFileAccess(null)
  clearProtectedFileFailureCache()

  return () => {
    setDefaultProtectedFileAccess(null)
    clearProtectedFileFailureCache()
    ;(globalThis as any).window = originalWindow
    ;(globalThis as any).document = originalDocument
    if (originalLocalStorageDesc) {
      Object.defineProperty(globalThis, 'localStorage', originalLocalStorageDesc)
    } else {
      delete (globalThis as any).localStorage
    }
    globalThis.fetch = originalFetch
  }
}

const docPreviewSfc = parse(readFileSync(new URL('./document-preview.vue', import.meta.url), 'utf8')).descriptor
const docPreviewCompiled = ts.transpileModule(
  compileScript(docPreviewSfc, { id: 'document-preview-protected-test' }).content,
  { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } },
).outputText

async function mountDocumentPreview(opts: {
  initialProps: Record<string, any>
  previewKnowledgeFile?: (id: string) => Promise<Blob>
  getKnowledgeDetails?: (id: string) => Promise<any>
  downloadArtifact?: (sid: string, mid: string, idx: number) => Promise<Blob>
  downloadEmbedArtifact?: (
    channelId: string,
    token: string,
    sid: string,
    mid: string,
    idx: number,
    sig: string,
    visitorId?: string,
  ) => Promise<Blob>
}) {
  const props: Record<string, any> = reactive({
    active: true,
    fileType: 'md',
    fileName: '共享文档.md',
    ...opts.initialProps,
  })
  const container = createHtmlContainer()
  const exports: Record<string, any> = {}

  runInNewContext(docPreviewCompiled, {
    exports,
    window: (globalThis as any).window,
    document: (globalThis as any).document,
    URL,
    Blob,
    Uint8Array,
    console,
    setTimeout,
    clearTimeout,
    require(name: string) {
      if (name === 'vue') return require('vue')
      if (name === 'vue-i18n') return { useI18n: () => ({ t: (k: string) => k }) }
      if (name === '@/utils/highlight') return { highlightCode: (s: string, lang?: string) => ({ html: s, language: lang || 'plaintext' }) }
      if (name.endsWith('.css')) return {}
      if (name === '@/utils/security') {
        return {
          sanitizeHTML: (s: string) => protectProviderImageSrcInHTML(s),
          sanitizeMarkdownHTML: (s: string) => protectProviderImageSrcInHTML(s),
          hydrateProtectedFileImages,
        }
      }
      if (name === '@/utils/protectedFileAccess') {
        return { resolveProtectedFileAccess }
      }
      if (name === '@/utils/documentPreviewMarkdown') {
        return {
          renderDocumentPreviewMarkdown: (md: string) => {
            const html = md.replace(/!\[([^\]]*)\]\(([^)]+)\)/g, '<img alt="$1" src="$2">')
            return protectProviderImageSrcInHTML(html)
          },
        }
      }
      if (name === '@/utils/markdownPreviewImages') {
        return {
          neutralizeRelativePreviewImages: (md: string) => md,
          PREVIEW_IMAGE_PAGE_SIZE: 100,
          rewriteKnowledgeMarkdownImages: async (md: string) => ({ markdown: md, objectUrls: [] }),
        }
      }
      if (name === '@/utils/filePreview') {
        return {
          FILE_PREVIEW_SNIFF_BYTES: 512,
          getHighlightLang: () => 'markdown',
          getPreviewMimeType: () => 'text/markdown',
          prettyPrintJson: (s: string) => s,
          resolveFilePreviewExt: () => 'md',
          resolvePreviewKind: () => 'markdown',
          shouldPrettyPrintJson: () => false,
          sniffPreview: () => ({ kind: 'markdown', ext: 'md' }),
          isValidUTF8: () => true,
        }
      }
      if (name === '@/api/knowledge-base/index') {
        return {
          getKnowledgeDetails: opts.getKnowledgeDetails ?? (async () => ({ data: {} })),
          listKnowledgeFiles: async () => ({ data: [], total: 0 }),
          previewKnowledgeFile: opts.previewKnowledgeFile ?? (async () => new Blob([''], { type: 'text/markdown' })),
        }
      }
      if (name === '@/api/chat/temporary-attachments') {
        return { previewTemporaryAttachment: async () => new Blob(['']) }
      }
      if (name === '@/api/chat') {
        return { downloadArtifact: opts.downloadArtifact ?? (async () => new Blob([''])) }
      }
      if (name === '@/api/embed') {
        return {
          downloadEmbedArtifact: opts.downloadEmbedArtifact ?? (async () => new Blob([''])),
        }
      }
      if (name === '@/utils/artifactDownloadRequest') {
        return { planArtifactDownload }
      }
      if (name.endsWith('.vue')) return { default: { render: () => null } }
      return new Proxy({}, { get: () => () => ({}) })
    },
  })

  exports.default.render = function render(_ctx: any, _cache: any, _props: any, $setup: any) {
    if ($setup.previewType === 'markdown' && $setup.markdownHtml) {
      container.innerHTML = $setup.markdownHtml
      return h('div', { ref: 'previewContent' })
    }
    return null
  }

  const renderer = createRenderer({
    createElement: () => container as any,
    createText: () => ({} as any),
    createComment: () => ({} as any),
    insert() {},
    remove() {},
    setElementText() {},
    setText() {},
    patchProp() {},
    parentNode: () => null,
    nextSibling: () => null,
  })
  const app = renderer.createApp({ setup: () => () => h(exports.default, { ...props }) })
  app.mount({} as any)
  await flush()

  return { props, container, dispose: () => app.unmount() }
}

test('DocumentPreview hydrates shared-KB markdown images via KB-scoped proxy, not /files', async t => {
  const requests: string[] = []
  t.after(installBrowserEnv(async (url) => {
    requests.push(url)
    return new Response(new Blob(['png'], { type: 'image/png' }), { status: 200 })
  }))

  let detailCalls = 0
  const mounted = await mountDocumentPreview({
    initialProps: { knowledgeId: 'doc-1', knowledgeBaseId: SHARED_KB_A },
    previewKnowledgeFile: async () => new Blob([`# 架构\n![示意图](${IMAGE_A})`], { type: 'text/markdown' }),
    getKnowledgeDetails: async () => {
      detailCalls++
      return { data: { knowledge_base_id: SHARED_KB_A } }
    },
  })
  t.after(mounted.dispose)

  assert.equal(detailCalls, 0, 'explicit knowledgeBaseId should not make an extra metadata call')
  assert.deepEqual(requests, [
    `/api/v1/knowledge-bases/${SHARED_KB_A}/files?file_path=${encodeURIComponent(IMAGE_A)}`,
  ])
  assert.match(mounted.container.images[0].src, /^blob:/)
})

test('DocumentPreview resolves knowledge_base_id lazily when caller only passes knowledgeId and drops stale responses', async t => {
  const requests: string[] = []
  t.after(installBrowserEnv(async (url) => {
    requests.push(url)
    return new Response(new Blob(['png'], { type: 'image/png' }), { status: 200 })
  }))

  const slowDocADetails = deferred<any>()
  const fastDocBDetails = deferred<any>()
  const mounted = await mountDocumentPreview({
    initialProps: { knowledgeId: 'doc-a' },
    previewKnowledgeFile: async (id) => new Blob(
      [id === 'doc-a' ? `![图A](${IMAGE_A})` : `![图B](${IMAGE_B})`],
      { type: 'text/markdown' },
    ),
    getKnowledgeDetails: (id) => id === 'doc-a' ? slowDocADetails.promise : fastDocBDetails.promise,
  })
  t.after(mounted.dispose)

  // Switch to doc-b before doc-a metadata resolves; doc-b resolves first, then
  // doc-a resolves late and must not trigger a fetch for doc-a's stale KB.
  mounted.props.knowledgeId = 'doc-b'
  await flush()
  fastDocBDetails.resolve({ data: { knowledge_base_id: SHARED_KB_B } })
  await flush()
  slowDocADetails.resolve({ data: { knowledge_base_id: SHARED_KB_A } })
  await flush()

  assert.deepEqual(requests, [
    `/api/v1/knowledge-bases/${SHARED_KB_B}/files?file_path=${encodeURIComponent(IMAGE_B)}`,
  ])
  assert.match(mounted.container.images[0].src, /^blob:/)
})

test('DocumentPreview discards a late Markdown download after switching documents', async t => {
  const requests: string[] = []
  t.after(installBrowserEnv(async (url) => {
    requests.push(url)
    return new Response(new Blob(['png'], { type: 'image/png' }), { status: 200 })
  }))
  t.after(() => clearProtectedFileCache())

  const slowDocABlob = deferred<Blob>()
  const fastDocBBlob = deferred<Blob>()
  const mounted = await mountDocumentPreview({
    initialProps: { knowledgeId: 'doc-late-a', knowledgeBaseId: SHARED_KB_A },
    previewKnowledgeFile: (id) => id === 'doc-late-a' ? slowDocABlob.promise : fastDocBBlob.promise,
  })
  t.after(mounted.dispose)

  // Switch to doc-b before doc-a's file download completes; doc-b renders first,
  // then doc-a resolves late and must not overwrite doc-b's HTML or hydrated image.
  mounted.props.knowledgeId = 'doc-fast-b'
  mounted.props.knowledgeBaseId = SHARED_KB_B
  await flush()
  fastDocBBlob.resolve(new Blob([`# Doc B\n![图B](${IMAGE_F})`], { type: 'text/markdown' }))
  await flush()

  const htmlAfterB = mounted.container.innerHTML
  assert.ok(htmlAfterB.includes(IMAGE_F), 'doc-b HTML must be rendered')
  assert.match(mounted.container.images[0].src, /^blob:/)

  slowDocABlob.resolve(new Blob([`# Doc A\n![图A](${IMAGE_G})`], { type: 'text/markdown' }))
  await flush()

  assert.equal(mounted.container.innerHTML, htmlAfterB, 'late doc-a download must not replace doc-b HTML')
  assert.deepEqual(requests, [
    `/api/v1/knowledge-bases/${SHARED_KB_B}/files?file_path=${encodeURIComponent(IMAGE_F)}`,
  ])
})

test('DocumentPreview routes markdown artifact previews through message proxy, falls back to /files for workspace-only images, and preserves embed plane', async t => {
  const requests: string[] = []
  t.after(installBrowserEnv(async (url) => {
    requests.push(url)
    // Shared-KB image is authorized on the message proxy; workspace-only image
    // inside the artifact body gets 403 on the message proxy and 200 on /files.
    if (url.startsWith('/api/v1/sessions/sess-1/messages/msg-1/files?')) {
      if (url.includes(encodeURIComponent(IMAGE_A))) {
        return new Response(new Blob(['shared-png'], { type: 'image/png' }), { status: 200 })
      }
      return new Response(null, { status: 403 })
    }
    if (url.startsWith('/files?') && url.includes(encodeURIComponent(IMAGE_E))) {
      return new Response(new Blob(['workspace-png'], { type: 'image/png' }), { status: 200 })
    }
    if (url.startsWith('/api/v1/embed/ch-1/files?')) {
      if (url.includes(encodeURIComponent(IMAGE_B))) {
        return new Response(new Blob(['embed-png'], { type: 'image/png' }), { status: 200 })
      }
      return new Response(null, { status: 403 })
    }
    return new Response(null, { status: 403 })
  }))
  t.after(() => clearProtectedFileCache())

  const artifact = await mountDocumentPreview({
    initialProps: { sessionId: 'sess-1', messageId: 'msg-1', artifactIndex: 0 },
    downloadArtifact: async () => new Blob([`![shared](${IMAGE_A})\n![workspace](${IMAGE_E})`], { type: 'text/markdown' }),
  })
  t.after(artifact.dispose)

  assert.deepEqual(requests, [
    `/api/v1/sessions/sess-1/messages/msg-1/files?file_path=${encodeURIComponent(IMAGE_A)}`,
    `/api/v1/sessions/sess-1/messages/msg-1/files?file_path=${encodeURIComponent(IMAGE_E)}`,
    `/files?file_path=${encodeURIComponent(IMAGE_E)}`,
  ])
  assert.match(artifact.container.images[0].src, /^blob:/)
  assert.match(artifact.container.images[1].src, /^blob:/)

  // Under embed plane, KB override must stay on /embed and a 403 artifact image
  // must never fall back to the authenticated /files proxy.
  requests.length = 0
  setDefaultProtectedFileAccess({ mode: 'embed', channelId: 'ch-1', token: 'embed-tok' })
  const embedded = await mountDocumentPreview({
    initialProps: { knowledgeId: 'doc-1', knowledgeBaseId: SHARED_KB_A },
    previewKnowledgeFile: async () => new Blob([`![chart](${IMAGE_B})`], { type: 'text/markdown' }),
  })
  t.after(embedded.dispose)

  const embeddedArtifact = await mountDocumentPreview({
    initialProps: { sessionId: 'sess-1', messageId: 'msg-1', artifactIndex: 1 },
    downloadArtifact: async () => new Blob([`![denied](${IMAGE_D})`], { type: 'text/markdown' }),
  })
  t.after(embeddedArtifact.dispose)

  assert.deepEqual(requests, [
    `/api/v1/embed/ch-1/files?file_path=${encodeURIComponent(IMAGE_B)}`,
    `/api/v1/embed/ch-1/files?file_path=${encodeURIComponent(IMAGE_D)}`,
  ])
})

test('DocumentPreview fetches embed artifacts through the channel-scoped endpoint and keeps markdown images on the embed plane', async t => {
  const requests: Array<{ url: string; auth: string | null }> = []
  t.after(installBrowserEnv(async (url, init) => {
    const headers = new Headers(init?.headers)
    requests.push({ url, auth: headers.get('Authorization') })
    return new Response(new Blob(['embed-png'], { type: 'image/png' }), { status: 200 })
  }))
  t.after(() => clearProtectedFileCache())
  clearProtectedFileCache()

  const embedCalls: any[][] = []
  let adminCalls = 0
  const mounted = await mountDocumentPreview({
    initialProps: {
      sessionId: 'sess-embed',
      messageId: 'msg-embed',
      artifactIndex: 2,
      fileName: '报告.md',
      fileType: 'md',
      embed: {
        channelId: 'ch-1',
        token: 'ems_tok',
        sessionSig: 'sig-embed',
        visitorId: 'visitor-1',
      },
    },
    downloadArtifact: async () => {
      adminCalls++
      return new Blob(['admin'], { type: 'text/markdown' })
    },
    downloadEmbedArtifact: async (...args: any[]) => {
      embedCalls.push(args)
      return new Blob([`![fig](${IMAGE_A})`], { type: 'text/markdown' })
    },
  })
  t.after(mounted.dispose)

  assert.deepEqual(embedCalls, [[
    'ch-1', 'ems_tok', 'sess-embed', 'msg-embed', 2, 'sig-embed', 'visitor-1',
  ]])
  assert.equal(adminCalls, 0, 'embed previews must never call the Bearer endpoint')
  assert.deepEqual(requests.map((r) => r.url), [
    `/api/v1/embed/ch-1/files?file_path=${encodeURIComponent(IMAGE_A)}`,
  ])
  assert.equal(requests[0].auth, 'Embed ems_tok')
  assert.match(mounted.container.images[0].src, /^blob:/)
})

test('ContentPopup hydrates HTML protected images with KB-scoped proxy when knowledgeBaseId is provided', async t => {
  const requests: string[] = []
  t.after(installBrowserEnv(async (url) => {
    requests.push(url)
    return new Response(new Blob(['png'], { type: 'image/png' }), { status: 200 })
  }))

  const sfc = parse(readFileSync(new URL('../views/chat/components/tool-results/ContentPopup.vue', import.meta.url), 'utf8')).descriptor
  const compiled = ts.transpileModule(
    compileScript(sfc, { id: 'content-popup-protected-test' }).content,
    { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } },
  ).outputText

  const container = createHtmlContainer()
  const exports: Record<string, any> = {}
  runInNewContext(compiled, {
    exports,
    require(name: string) {
      if (name === 'vue') return require('vue')
      if (name === '@/utils/security') {
        return {
          sanitizeHTML: (s: string) => protectProviderImageSrcInHTML(s),
          hydrateProtectedFileImages,
        }
      }
      if (name === '@/components/GlobalCommandPalette/useHighlight') {
        return { highlightText: (s: string) => s, highlightRegex: (s: string) => s }
      }
      if (name === './contentClean') return { cleanContent: (s: string) => s }
      throw new Error(`Unexpected import: ${name}`)
    },
  })
  exports.default.render = function render(_ctx: any, _cache: any, $props: any, $setup: any) {
    if ($props.isHtml) {
      container.innerHTML = $setup.processedContent
      return h('div', { ref: 'htmlContentRef' })
    }
    return null
  }
  const renderer = createRenderer({
    createElement: () => container as any,
    createText: () => ({} as any),
    createComment: () => ({} as any),
    insert() {},
    remove() {},
    setElementText() {},
    setText() {},
    patchProp() {},
    parentNode: () => null,
    nextSibling: () => null,
  })
  const app = renderer.createApp({
    setup: () => () => h(exports.default, {
      content: `<img alt="图" src="${IMAGE_C}">`,
      isHtml: true,
      knowledgeBaseId: SHARED_KB_A,
    }),
  })
  app.mount({} as any)
  t.after(() => app.unmount())
  await flush()

  assert.deepEqual(requests, [
    `/api/v1/knowledge-bases/${SHARED_KB_A}/files?file_path=${encodeURIComponent(IMAGE_C)}`,
  ])
  assert.match(container.images[0].src, /^blob:/)
})

test('AgentStreamDisplay wiki drawer uses KB-scoped proxy, re-hydrates on reopen, and drops out-of-order loads', async t => {
  const requests: string[] = []
  t.after(installBrowserEnv(async (url) => {
    requests.push(url)
    return new Response(new Blob(['png'], { type: 'image/png' }), { status: 200 })
  }))

  const streamSource = readFileSync(new URL('../views/chat/components/AgentStreamDisplay.vue', import.meta.url), 'utf8')
  const start = streamSource.indexOf('// Wiki Drawer 状态')
  const end = streamSource.indexOf('\nconst wikiGraphHref = ', start)
  assert.ok(start >= 0 && end > start)
  const code = ts.transpile(streamSource.slice(start, end))

  const reqA = deferred<any>()
  const reqB = deferred<any>()
  const container = createHtmlContainer()
  const state = runInNewContext(`${code}; ({
    wikiDrawerVisible, wikiDrawerPage, wikiDrawerBodyRef, currentWikiKbId,
    wikiDrawerContent, resolveWikiDrawerFileAccess, openWikiDrawer,
  })`, {
    ref,
    computed,
    watch,
    nextTick,
    t: (k: string) => k,
    escapeHtml: (s: string) => s,
    wrapChatMarkdownTables: (s: string) => s,
    marked: { parse: (md: string) => md.replace(/!\[([^\]]*)\]\(([^)]+)\)/g, '<img alt="$1" src="$2">') },
    sanitizeMarkdownHTML: (html: string) => protectProviderImageSrcInHTML(html),
    hydrateProtectedFileImages,
    protectedFileAccess: computed(() => ({ mode: 'message', sessionId: 'sess-1', messageId: 'msg-1' })),
    MessagePlugin: { warning() {} },
    console,
    getWikiPage: (kbId: string) => kbId === SHARED_KB_A ? reqA.promise : reqB.promise,
  })

  // Open KB A then quickly switch to KB B; KB B resolves first, then stale KB A resolves.
  const loadA = state.openWikiDrawer(SHARED_KB_A, 'page-a')
  const loadB = state.openWikiDrawer(SHARED_KB_B, 'page-b')
  reqB.resolve({ data: { slug: 'page-b', knowledge_base_id: SHARED_KB_B, content: `![图B](${IMAGE_D})` } })
  await loadB
  container.innerHTML = state.wikiDrawerContent.value
  state.wikiDrawerBodyRef.value = container
  await flush()

  reqA.resolve({ data: { slug: 'page-a', knowledge_base_id: SHARED_KB_A, content: `![图A](${IMAGE_E})` } })
  await loadA
  await flush()

  assert.equal(state.currentWikiKbId.value, SHARED_KB_B)
  assert.deepEqual(requests, [
    `/api/v1/knowledge-bases/${SHARED_KB_B}/files?file_path=${encodeURIComponent(IMAGE_D)}`,
  ])
  assert.match(container.images[0].src, /^blob:/)

  // Close drawer (unmounts v-if DOM ref), then reopen the exact same page:
  // even though wikiDrawerContent is unchanged, reopening must hydrate the new DOM node.
  state.wikiDrawerVisible.value = false
  state.wikiDrawerBodyRef.value = null
  await flush()
  const freshContainer = createHtmlContainer()
  freshContainer.innerHTML = state.wikiDrawerContent.value
  state.wikiDrawerVisible.value = true
  state.wikiDrawerBodyRef.value = freshContainer
  await flush()

  assert.match(freshContainer.images[0].src, /^blob:/)
})

test('ChatReferenceSourceView, doc-content, and docInfo wire knowledgeBaseId into preview and popup components', () => {
  const refView = readFileSync(new URL('./ChatReferenceSourceView.vue', import.meta.url), 'utf8')
  const docContent = readFileSync(new URL('./doc-content.vue', import.meta.url), 'utf8')
  const docInfo = readFileSync(new URL('../views/chat/components/docInfo.vue', import.meta.url), 'utf8')

  assert.match(refView, /<DocumentPreview[\s\S]*?:knowledge-base-id="meta\.knowledgeBaseId \|\| target\.knowledgeBaseId"/)
  assert.match(docContent, /<DocumentPreview[\s\S]*?:knowledgeBaseId="props\.kbId"/)
  assert.match(docInfo, /<ContentPopup[\s\S]*?:knowledge-base-id="group\.knowledgeBaseId"/)
})


function docContentMarkdownRenderer() {
  const source = parse(readFileSync(new URL('./doc-content.vue', import.meta.url), 'utf8')).descriptor.scriptSetup!.content
  const script = ts.createSourceFile('doc-content.ts', source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TS)
  const dependencies = new Set([
    'marked', 'marked-katex-extension', 'highlight.js',
    '@/utils/security', '@/utils/markdownTableNormalize', '@/utils/markdownTitleDedupe',
    '@/utils/markedLiteralTilde', '@/utils/markedMath',
  ])
  const names = new Set(['renderer', 'mermaidRenderCount', 'preprocessMathDelimiters', 'processMarkdown'])
  // Run the component's actual Markdown statements, without unrelated drawer/API setup.
  const statements = script.statements.filter(statement => {
    if (ts.isImportDeclaration(statement)) {
      return ts.isStringLiteral(statement.moduleSpecifier) && dependencies.has(statement.moduleSpecifier.text)
    }
    if (ts.isVariableStatement(statement)) {
      return statement.declarationList.declarations.some(declaration => names.has(declaration.name.getText(script)))
    }
    if (ts.isExpressionStatement(statement)) {
      return /^(marked\.use|ensureLiteralSingleTildeOnGlobalMarked|ensureMarkdownMathOnGlobalMarked|renderer\.(image|code))\b/.test(statement.getText(script))
    }
    return false
  })
  const code = statements.map(statement => statement.getText(script)).join('\n') + '\nexports.render = processMarkdown;'
  const exports: { render?: (markdown: string) => string } = {}
  runInNewContext(ts.transpileModule(code, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022, esModuleInterop: true },
  }).outputText, {
    exports, props: { details: { title: '' } }, t: (key: string) => key,
    require(name: string) {
      const resolved = name.startsWith('@/utils/') ? '../utils/' + name.slice('@/utils/'.length) + '.ts' : name
      const dependency = require(resolved)
      // Match public renderer tests: inspect HTML before the browser's sanitizer.
      return name === '@/utils/security' ? { ...dependency, sanitizeHTML: (html: string) => html } : dependency
    },
  })
  assert.ok(exports.render)
  return exports.render
}

test('doc-content Markdown keeps literal code and Mermaid while rendering body math', t => {
  let mathRegistrations = 0
  const use = marked.use
  t.mock.method(marked, 'use', (...extensions: MarkedExtension[]) => {
    mathRegistrations += extensions.filter(extension =>
      extension.extensions?.some(entry => entry.name === 'escapedInlineKatex'),
    ).length
    return use.apply(marked, extensions)
  })
  const render = docContentMarkdownRenderer()
  const registrationsAfterMount = mathRegistrations
  const code = 'const pattern = /\\(hello\\)/; // \\[A-Z\\]'
  const fence = String.fromCharCode(96).repeat(3)
  const html = render(fence + 'js\n' + code + '\n' + fence + '\n\nFormula: \\(x^2\\)')
  const dom = new DOMParser().parseFromString('<body>' + html + '</body>', 'text/html')
  assert.equal(dom.getElementsByTagName('code')[0]?.textContent, code)
  assert.match(html, /class="katex/)
  const mermaid = 'flowchart LR\nA["\\(literal\\)"] --> B'
  const diagram = render(fence + 'mermaid\n' + mermaid + '\n' + fence)
  const diagramDom = new DOMParser().parseFromString('<body>' + diagram + '</body>', 'text/html')
  assert.equal(diagramDom.getElementsByTagName('div')[0]?.textContent, mermaid)
  assert.doesNotMatch(diagram, /class="katex/)
  // Re-evaluating setup models another drawer mount; math registration stays reusable.
  require('../utils/chatMarkdownRenderer.ts').configureMarkedForChatMarkdown()
  const reopened = docContentMarkdownRenderer()
  assert.equal(mathRegistrations, registrationsAfterMount)
  assert.match(reopened('\\[\nx^2\n\\] and $x$'), /class="katex/)
})
