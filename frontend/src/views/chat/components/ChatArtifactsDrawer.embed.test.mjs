import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'
import { parse } from '@vue/compiler-sfc'
import { reactive } from 'vue'
import { planArtifactDownload } from '../../../utils/artifactDownloadRequest.ts'

const source = readFileSync(new URL('./ChatArtifactsDrawer.vue', import.meta.url), 'utf8')
const start = source.indexOf('async function handleDownload(')
const end = source.indexOf('\nonMounted(', start)
assert.ok(start >= 0 && end > start)
const code = ts.transpile(source.slice(start, end))

function setup(overrides = {}) {
  const embedCalls = []
  const adminCalls = []
  const errors = []
  const downloads = []
  const props = {
    sessionId: 'sess-embed',
    messageId: 'msg-embed',
    ...overrides,
  }
  const downloading = reactive({})
  const state = vm.runInNewContext(`${code}; ({ handleDownload })`, {
    props,
    downloading,
    reactive,
    planArtifactDownload,
    downloadEmbedArtifact: async (...args) => {
      embedCalls.push(args)
      return new Blob(['embed'])
    },
    downloadArtifact: async (...args) => {
      adminCalls.push(args)
      return new Blob(['admin'])
    },
    MessagePlugin: { error: (message) => errors.push(message) },
    t: (key) => key,
    URL: {
      createObjectURL: (blob) => `blob:${blob.type || 'artifact'}`,
      revokeObjectURL: () => {},
    },
    document: {
      createElement: () => ({
        click() {},
        set href(value) { this._href = value },
        set download(value) { downloads.push(value) },
      }),
      body: {
        appendChild() {},
        removeChild() {},
      },
    },
    setTimeout: (fn) => { fn(); return 1 },
    console,
  })
  return { ...state, embedCalls, adminCalls, errors, downloads }
}

test('embed artifact downloads stay on the channel-scoped endpoint', async () => {
  const embed = {
    channelId: 'ch-1',
    token: 'ems_tok',
    sessionSig: 'sig-embed',
    visitorId: 'visitor-1',
  }
  const ctx = setup({ embed })
  await ctx.handleDownload({ index: 3, file_name: '报告.pdf' })

  assert.deepEqual(ctx.embedCalls, [[
    'ch-1', 'ems_tok', 'sess-embed', 'msg-embed', 3, 'sig-embed', 'visitor-1',
  ]])
  assert.deepEqual(ctx.adminCalls, [])
  assert.deepEqual(ctx.downloads, ['报告.pdf'])
  assert.deepEqual(ctx.errors, [])
})

test('non-embed artifact downloads still use the authenticated session endpoint', async () => {
  const ctx = setup()
  await ctx.handleDownload({ index: 0, file_name: 'report.csv' })

  assert.deepEqual(ctx.embedCalls, [])
  assert.deepEqual(ctx.adminCalls, [['sess-embed', 'msg-embed', 0]])
  assert.deepEqual(ctx.downloads, ['report.csv'])
})

test('artifact drawer forwards the embed context to DocumentPreview', () => {
  const descriptor = parse(source).descriptor
  const findNode = (node, tag) => {
    if (!node || typeof node !== 'object') return null
    if (node.tag === tag) return node
    for (const child of [...(node.children || [])]) {
      const found = findNode(child, tag)
      if (found) return found
    }
    return null
  }
  const preview = findNode(descriptor.template.ast, 'DocumentPreview')
  assert.ok(preview)
  assert.ok(preview.props.some(
    (prop) => prop.arg?.content === 'embed' && prop.exp?.content === 'embed',
  ))
})
