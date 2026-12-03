import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import test from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'
import * as vue from 'vue'
import * as historyPagination from '../utils/historyPagination.ts'
import * as suspendedRun from '../utils/suspendedRun.ts'
import * as embedContext from '../utils/embedContext.ts'
import type { useEmbedChatSession as EmbedChatSession } from './useEmbedChatSession.ts'
import * as finalContent from '../utils/finalArtifactContent.ts'
import * as pipelineHistory from '../utils/rag-pipeline-history.ts'
import * as timestamps from '../utils/messageTimestamp.ts'
import * as steering from '../utils/steerStreamFork.ts'
import * as dataChange from '../utils/assistantDataChange.ts'
import * as thinkBlocks from '../utils/thinkBlocks.ts'
import * as hostApproval from '../views/chat/components/hostApproval.ts'
import type { useChatStreamHandler as StreamHandler } from './useChatStreamHandler.ts'

const require = createRequire(import.meta.url)
const source = readFileSync(new URL('./useEmbedChatSession.ts', import.meta.url), 'utf8')
const compiled = ts.transpileModule(source, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

const streamModules: Record<string, unknown> = {
  vue, 'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
  '@/utils/finalArtifactContent': finalContent, '@/utils/rag-pipeline-history': pipelineHistory,
  '@/utils/messageTimestamp': timestamps, '@/utils/steerStreamFork': steering,
  '@/utils/assistantDataChange': dataChange, '@/utils/thinkBlocks': thinkBlocks,
  '@/views/chat/components/hostApproval': hostApproval,
}
const streamExports: { useChatStreamHandler?: typeof StreamHandler; isPromptCard?: unknown } = {}
vm.runInNewContext(ts.transpileModule(readFileSync(new URL('./useChatStreamHandler.ts', import.meta.url), 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText, {
  exports: streamExports, console,
  require: (id: string) => { assert(id in streamModules, `Unexpected stream import: ${id}`); return streamModules[id] },
})

const flush = async () => {
  await Promise.resolve()
  await Promise.resolve()
  await new Promise<void>((resolve) => setImmediate(resolve))
}

test('embedded history remains retryable after a transient page failure', async (t) => {
  const requests: string[] = []
  const page = (count: number, prefix: string) => Array.from({ length: count }, (_, index) => ({
    id: `${prefix}-${index}`,
    role: index % 2 === 0 ? 'user' : 'assistant',
    content: `${prefix} message ${index}`,
    created_at: `2026-10-12T04:${String(index).padStart(2, '0')}:00Z`,
  }))
  const responses = [
    () => Promise.resolve({ data: page(20, 'latest') }),
    () => Promise.reject(new Error('temporary network failure')),
    () => Promise.resolve({ data: page(19, 'older') }),
  ]

  const exports: { useEmbedChatSession?: typeof EmbedChatSession } = {}
  vm.runInNewContext(compiled, {
    exports,
    console,
    queueMicrotask,
    setTimeout: (callback: () => void) => {
      queueMicrotask(callback)
      return 1
    },
    clearTimeout: () => {},
    require: (id: string) => {
      if (id === 'vue') return { ...vue, onMounted: (callback: () => void) => callback(), onUnmounted: () => {} }
      if (id === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key }) }
      if (id === '@/utils/historyPagination') return historyPagination
      if (id === '@/utils/suspendedRun') return suspendedRun
      if (id === '@/utils/embedToast') return { embedToast: () => {} }
      if (id === '@/utils/embedContext') return embedContext
      if (id === '@/utils/embedFile') return { fileToDataURI: async () => '' }
      if (id === '@/composables/useStickyBottomOnResize') return { useStickyBottomOnResize: () => {} }
      if (id === '@/api/chat/streame') {
        return {
          useStream: () => ({
            onChunk: () => {},
            error: vue.ref(''),
            startStream: async () => {},
            stopStream: () => {},
          }),
        }
      }
      if (id === '@/api/embed') {
        return {
          getEmbedMessageList: (_channel: string, _token: string, sessionId: string) => {
            requests.push(sessionId)
            return responses[requests.length - 1]()
          },
          postEmbedMessageSent: () => {},
          postEmbedMessageReceived: () => {},
          relayEmbedWebhookEvent: () => {},
          stopEmbedSession: async () => {},
        }
      }
      if (id === '@/composables/useChatStreamHandler') {
        return {
          useChatStreamHandler: () => ({
            shouldRenderAssistantMessage: () => true,
            shouldShowGlobalTypingIndicator: vue.computed(() => false),
            handleMsgList: async () => {},
            processStreamChunk: () => {},
            prepareForNewOutgoingMessage: () => {},
            markInFlightAssistantStopped: () => {},
          }),
        }
      }
      throw new Error(`Unexpected import: ${id}`)
    },
  })

  const effects = vue.effectScope()
  t.after(() => effects.stop())
  const session = effects.run(() => exports.useEmbedChatSession!({
    sessionId: vue.ref('session-1'),
    sessionSig: vue.ref('signature'),
    visitorId: vue.ref('visitor'),
    channelId: 'channel',
    token: vue.ref('token'),
    agentId: 'agent',
    kbIds: [],
  }))!
  session.scrollContainer.value = {
    scrollTop: 0,
    scrollHeight: 400,
    clientHeight: 200,
  } as HTMLElement

  await flush()
  assert.equal(requests.length, 1, 'initial history page should load')

  session.handleScroll()
  await flush()
  assert.equal(requests.length, 2, 'first top-scroll should reach the failed request')

  session.handleScroll()
  await flush()
  assert.equal(requests.length, 3, 'next top-scroll should retry after connectivity recovers')
})

test('getUserQuery strips injected host context from the preceding user message', async (t) => {
  const compiled = ts.transpileModule(
    readFileSync(new URL('./useEmbedChatSession.ts', import.meta.url), 'utf8'),
    { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } },
  ).outputText

  const exports: { useEmbedChatSession?: typeof EmbedChatSession } = {}
  vm.runInNewContext(compiled, {
    exports,
    console,
    queueMicrotask,
    setTimeout: (callback: () => void) => {
      queueMicrotask(callback)
      return 1
    },
    clearTimeout: () => {},
    require: (id: string) => {
      if (id === 'vue') return { ...vue, onMounted: (callback: () => void) => callback(), onUnmounted: () => {} }
      if (id === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key }) }
      if (id === '@/utils/historyPagination') return historyPagination
      if (id === '@/utils/suspendedRun') return suspendedRun
      if (id === '@/utils/embedToast') return { embedToast: () => {} }
      if (id === '@/utils/embedContext') return embedContext
      if (id === '@/utils/embedFile') return { fileToDataURI: async () => '' }
      if (id === '@/composables/useStickyBottomOnResize') return { useStickyBottomOnResize: () => {} }
      if (id === '@/api/chat/streame') {
        return {
          useStream: () => ({
            onChunk: () => {},
            error: vue.ref(''),
            startStream: async () => {},
            stopStream: () => {},
          }),
        }
      }
      if (id === '@/api/embed') {
        return {
          getEmbedMessageList: async () => ({ data: [] }),
          postEmbedMessageSent: () => {},
          postEmbedMessageReceived: () => {},
          relayEmbedWebhookEvent: () => {},
          stopEmbedSession: async () => {},
        }
      }
      if (id === '@/composables/useChatStreamHandler') {
        return {
          useChatStreamHandler: () => ({
            shouldRenderAssistantMessage: () => true,
            shouldShowGlobalTypingIndicator: vue.computed(() => false),
            handleMsgList: async () => {},
            processStreamChunk: () => {},
            prepareForNewOutgoingMessage: () => {},
            markInFlightAssistantStopped: () => {},
          }),
        }
      }
      throw new Error(`Unexpected import: ${id}`)
    },
  })

  const effects = vue.effectScope()
  t.after(() => effects.stop())
  const session = effects.run(() => exports.useEmbedChatSession!({
    sessionId: vue.ref('session-1'),
    sessionSig: vue.ref('signature'),
    visitorId: vue.ref('visitor'),
    channelId: 'channel',
    token: vue.ref('token'),
    agentId: 'agent',
    kbIds: [],
  }))!

  const rawContent = '[Host context]\nuserId: 21\npage: /ai-agent\n\n我的userId是多少'
  session.messagesList.push({ id: 'u-0', role: 'user', content: rawContent, created_at: '2026-11-04T04:00:00Z' })

  assert.equal(session.getUserQuery(1), '我的userId是多少')
  assert.equal(session.getUserQuery(0), '')
})

type EmbedPage = { data: Record<string, unknown>[]; next_cursor?: unknown }
function historyFixture(fetch: (...args: unknown[]) => Promise<EmbedPage>, realHandler = false) {
  const requests: unknown[][] = []
  const applied: Record<string, unknown>[] = []
  const errors: unknown[] = []
  const disposers: (() => void)[] = []
  let resume!: (pendingId: string) => void
  let chunk!: (data: Record<string, unknown>) => void
  const streaming = vue.ref(false)
  const streams: Record<string, unknown>[] = []
  const exports: { useEmbedChatSession?: typeof EmbedChatSession } = {}
  const stubs: Record<string, unknown> = {
    vue: { ...vue, onMounted: (callback: () => void) => callback(), onUnmounted: (callback: () => void) => disposers.push(callback),
      provide: (_key: symbol, callback: typeof resume) => { resume = callback } },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/utils/historyPagination': historyPagination,
    '@/utils/suspendedRun': suspendedRun,
    '@/utils/embedToast': { embedToast: () => {} },
    '@/utils/embedContext': embedContext,
    '@/utils/embedFile': { fileToDataURI: async () => '' },
    '@/composables/useStickyBottomOnResize': { useStickyBottomOnResize: () => {} },
    '@/api/chat/streame': { useStream: () => ({
      onChunk: (callback: typeof chunk) => { chunk = callback }, error: vue.ref(''), isStreaming: streaming,
      startStream: async (request: Record<string, unknown>) => { streaming.value = true; streams.push(request) },
      stopStream() { streaming.value = false },
    }) },
    '@/api/embed': {
      getEmbedMessageList: (...args: unknown[]) => { requests.push(args); return fetch(...args) },
      postEmbedMessageSent() {}, postEmbedMessageReceived() {}, relayEmbedWebhookEvent() {}, stopEmbedSession: async () => {},
    },
    '@/composables/useChatStreamHandler': realHandler ? streamExports : { isPromptCard: () => true, useChatStreamHandler: (options: {
      messagesList: Record<string, unknown>[]
    }) => ({
      shouldRenderAssistantMessage: () => true,
      shouldShowGlobalTypingIndicator: vue.computed(() => false),
      handleMsgList: async (rows: Record<string, unknown>[]) => { applied.push(...rows); options.messagesList.push(...rows) },
      processStreamChunk() {}, prepareForNewOutgoingMessage() {}, prepareResumedMessage() {}, markInFlightAssistantStopped() {},
    }) },
  }
  vm.runInNewContext(compiled, {
    exports,
    console: { error: (...args: unknown[]) => errors.push(args) },
    setTimeout: (callback: () => void) => { queueMicrotask(callback); return 1 },
    clearTimeout() {},
    require: (id: string) => {
      assert(id in stubs, `Unexpected import: ${id}`)
      return stubs[id]
    },
  })
  const sessionId = vue.ref('A')
  const scope = vue.effectScope()
  const session = scope.run(() => exports.useEmbedChatSession!({
    sessionId, sessionSig: vue.ref('signed-session'), visitorId: vue.ref('visitor'),
    channelId: 'channel', token: vue.ref('token'), agentId: 'agent', kbIds: [],
  }))!
  session.scrollContainer.value = { scrollTop: 0, scrollHeight: 400, clientHeight: 200 } as HTMLElement
  return { session, sessionId, requests, applied, errors, streaming, streams,
    emit: (data: Record<string, unknown>) => chunk(data), resume: (id: string) => resume(id),
    dispose: () => { disposers.forEach((fn) => fn()); scope.stop() } }
}

test('embed opaque pages preserve the signature argument and stop at full-page EOF', async (t) => {
  let count = 0
  const f = historyFixture(async () => ({
    data: Array.from({ length: ++count === 1 ? 1 : 20 }, (_, i) => ({ id: `${count}-${i}`, created_at: 'same' })),
    next_cursor: count === 1 ? 'opaque+token/=' : '',
  }))
  t.after(f.dispose)
  await flush()
  f.session.handleScroll()
  await flush()
  assert.equal(f.requests.length, 2)
  assert.equal(f.requests[1][4], undefined, 'opaque requests omit before_time')
  assert.equal(f.requests[1][5], 'signed-session')
  assert.equal(f.requests[1][6], 'opaque+token/=')
  assert.equal(f.applied.length, 21)
  f.session.handleScroll()
  await flush()
  assert.equal(f.requests.length, 2, 'a full final page must not reload latest')
})

for (const next_cursor of [undefined, null, 0, 'older']) {
  test(`embed invalid opaque metadata preserves the last position for retry: ${next_cursor}`, async (t) => {
    let count = 0
    const f = historyFixture(async () => ({
      data: [{ id: String(++count), created_at: 'same' }],
      next_cursor: count === 1 ? 'older' : count === 2 ? next_cursor : '',
    }))
    t.after(f.dispose)
    await flush()
    f.session.handleScroll()
    await flush()
    assert.deepEqual(f.applied.map((row) => row.id), ['1'])
    assert.equal(f.errors.length, 1)
    f.session.handleScroll()
    await flush()
    assert.equal(f.requests[2][6], 'older')
    assert.deepEqual(f.applied.map((row) => row.id), ['1', '3'])
  })
}

test('embed returning to A discards a previous visit frontier, rows and finalizer', async (t) => {
  let release!: (page: EmbedPage) => void
  const old = new Promise<EmbedPage>((resolve) => { release = resolve })
  let count = 0
  const f = historyFixture(async (...args) => ++count === 1 ? old : ({
    data: [{ id: String(args[2]), created_at: 'same' }], next_cursor: `${args[2]}-current`,
  }))
  t.after(f.dispose)
  await flush()
  f.sessionId.value = 'B'
  await flush()
  f.sessionId.value = 'A'
  await flush()
  release({ data: [{ id: 'stale' }], next_cursor: 'stale-token' })
  await flush()
  f.session.handleScroll()
  await flush()
  assert.equal(f.requests.at(-1)![6], 'A-current')
  assert.equal(f.applied.some((row) => row.id === 'stale'), false)
})

test('embed disposal rejects late history data', async () => {
  let release!: (page: EmbedPage) => void
  const f = historyFixture(() => new Promise((resolve) => { release = resolve }))
  f.dispose()
  release({ data: [{ id: 'late' }], next_cursor: 'late-token' })
  await flush()
  assert.deepEqual(f.applied, [])
})

test('embed API encodes cursor query while keeping the signature in its sixth argument header', async () => {
  const source = readFileSync(new URL('../api/embed/index.ts', import.meta.url), 'utf8')
  const start = source.indexOf('export async function getEmbedMessageList(')
  const end = source.indexOf('const EMBED_MSG_SOURCE', start)
  const code = ts.transpileModule(source.slice(start, end).replace('export ', ''), {
    compilerOptions: { target: ts.ScriptTarget.ES2022 },
  }).outputText
  const calls: { url: string; headers: Record<string, string> }[] = []
  const get = (url: string, options: { headers: Record<string, string> }) => { calls.push({ url, ...options }) }
  const load = new Function('get', `${code}; return getEmbedMessageList;`)(get)
  const rawTime = '2026-12-02T01:02:03.123456789+08:00'
  await load('channel', 'token', 'A', 20, rawTime, 'signed-session', 'opaque+/=')
  const url = new URL(calls[0].url, 'http://localhost')
  assert.equal(url.searchParams.get('cursor'), 'opaque+/=')
  assert.equal(url.searchParams.has('before_time'), false)
  assert.equal(url.searchParams.has('sig'), false)
  assert.deepEqual(calls[0].headers, { Authorization: 'Embed token', 'X-Embed-Session': 'signed-session' })
  await load('channel', 'token', 'A', 1, rawTime, 'signed-session')
  const legacy = new URL(calls[1].url, 'http://localhost')
  assert.equal(legacy.searchParams.get('before_time'), rawTime)
  assert.equal(legacy.searchParams.has('cursor'), false)
})

test('a late resumed-run snapshot cannot reset the current embed history frontier', async (t) => {
  let release!: (page: EmbedPage) => void
  const held = new Promise<EmbedPage>((resolve) => { release = resolve })
  let count = 0
  const f = historyFixture(async (...args) => ++count === 2 ? held : ({
    data: [{ id: String(args[2]), created_at: 'same' }], next_cursor: `${args[2]}-${count}`,
  }))
  t.after(f.dispose)
  await flush()
  f.session.messagesList.push({ id: 'reply', role: 'assistant', agentEventStream: [{ pending_id: 'prompt' }] })
  f.resume('prompt')
  await flush()
  assert.equal(f.requests[1][4], undefined)
  assert.equal(f.requests[1][5], 'signed-session')
  assert.equal(f.requests[1][6], undefined, 'latest resumed-run snapshots do not carry the history cursor')
  f.sessionId.value = 'B'
  await flush()
  f.sessionId.value = 'A'
  await flush()
  const requests = f.requests.length
  release({ data: [{ id: 'reply', is_completed: true }], next_cursor: '' })
  await flush()
  assert.equal(f.requests.length, requests)
  f.session.handleScroll()
  await flush()
  assert.equal(f.requests.at(-1)![6], 'A-4')
})

test('a same-session embed refresh owns the pending-page lock and preserves its new frontier', async (t) => {
  let releaseOlder!: (page: EmbedPage) => void, releaseFresh!: (page: EmbedPage) => void
  const older = new Promise<EmbedPage>((resolve) => { releaseOlder = resolve })
  const fresh = new Promise<EmbedPage>((resolve) => { releaseFresh = resolve })
  const rows = (first: number, last: number) => Array.from({ length: last - first + 1 }, (_, i) => ({ id: String(first + i), created_at: 'same' }))
  let count = 0
  const f = historyFixture(async () => {
    count++
    if (count === 2) return older
    if (count === 3) return { data: [{ id: 'reply', is_completed: true }], next_cursor: '' }
    if (count === 4) return fresh
    return count === 1 ? { data: rows(21, 40), next_cursor: 'old-frontier' } : { data: rows(1, 21), next_cursor: '' }
  })
  t.after(f.dispose)
  await flush()
  f.session.handleScroll()
  await flush()
  f.session.messagesList.push({ id: 'reply', role: 'assistant', agentEventStream: [{ pending_id: 'prompt' }] })
  f.resume('prompt')
  await flush()
  assert.equal(f.requests.length, 4)
  releaseOlder({ data: rows(1, 20), next_cursor: '' })
  await flush()
  f.session.handleScroll()
  await flush()
  assert.equal(f.requests.length, 4, 'the fresh request retains its lock after the old page settles')
  releaseFresh({ data: rows(22, 41), next_cursor: 'fresh-frontier' })
  await flush()
  assert.deepEqual(Array.from(f.session.messagesList, (row) => row.id), rows(22, 41).map((row) => row.id))
  f.session.handleScroll()
  await flush()
  assert.equal(f.requests.at(-1)![6], 'fresh-frontier')
  assert.equal(new Set(f.session.messagesList.map((row) => row.id)).size, 41)
})

test('a failed same-session embed refresh retains its successful page and retry frontier', async (t) => {
  let count = 0
  const f = historyFixture(async () => {
    count++
    if (count === 2) return { data: [{ id: 'reply', is_completed: true }], next_cursor: '' }
    if (count === 3) throw new Error('fresh snapshot failed')
    return { data: [{ id: 'held', created_at: 'same' }], next_cursor: 'held-frontier' }
  })
  t.after(f.dispose)
  await flush()
  f.session.messagesList.push({ id: 'reply', role: 'assistant', agentEventStream: [{ pending_id: 'prompt' }] })
  f.resume('prompt')
  await flush()
  assert.deepEqual(Array.from(f.session.messagesList, (row) => row.id), ['held', 'reply'])
  f.session.handleScroll()
  await flush()
  assert.equal(f.requests.at(-1)![6], 'held-frontier')
})

for (const empty of [true, false]) {
  test(`public embed send and live rows survive the pending initial snapshot: empty=${empty}`, async (t) => {
    let release!: (page: EmbedPage) => void
    const f = historyFixture(() => new Promise((resolve) => { release = resolve }), true)
    t.after(f.dispose)
    await f.session.sendMsg('new question')
    const user = f.session.messagesList[0]
    f.emit({ response_type: 'agent_query', id: 'request', assistant_message_id: 'assistant', data: { user_message_id: 'user' } })
    const assistant = f.session.messagesList[1]
    f.emit({ response_type: 'thinking', id: 'request', content: 'live thought' })
    release({ data: empty ? [] : [{ id: 'old', role: 'user', content: 'old question' }], next_cursor: '' })
    await flush()
    assert.equal(f.session.messagesList.includes(user), true)
    assert.equal(f.session.messagesList.includes(assistant), true)
    assert.deepEqual(Array.from(f.session.messagesList, row => row.id), empty ? ['user', 'assistant'] : ['old', 'user', 'assistant'])
    assert.equal(f.streams.length, 1)
    f.emit({ response_type: 'thinking', id: 'request', content: ' after snapshot' })
    assert.equal(f.session.messagesList.find(row => row.id === 'assistant'), assistant)
  })
}

test('known server IDs keep the live object and use the real history normalizer for older rows', async (t) => {
  let release!: (page: EmbedPage) => void
  const f = historyFixture(() => new Promise((resolve) => { release = resolve }), true)
  t.after(f.dispose)
  await f.session.sendMsg('new question')
  f.emit({ response_type: 'agent_query', id: 'request', assistant_message_id: 'assistant', data: { user_message_id: 'user' } })
  const user = f.session.messagesList[0], assistant = f.session.messagesList[1]
  release({ data: [
    { id: 'old', role: 'assistant', content: '<think>history thought</think>old answer', is_completed: true },
    { id: 'user', role: 'user', content: 'snapshot question' },
    { id: 'assistant', role: 'assistant', content: 'stale answer', is_completed: false },
    { id: 'remote', role: 'user', content: 'later remote question' },
  ], next_cursor: '' })
  await flush()
  assert.deepEqual(Array.from(f.session.messagesList, row => row.id), ['old', 'user', 'assistant', 'remote'])
  assert.equal(f.session.messagesList[1], user)
  assert.equal(f.session.messagesList[2], assistant)
  assert.equal(f.session.messagesList[0].content, 'old answer')
  assert.equal(f.session.messagesList[0].thinkContent, 'history thought')
})

test('late server-ID binding keeps live objects at the first known ID positions', async (t) => {
  let release!: (page: EmbedPage) => void
  const f = historyFixture(() => new Promise((resolve) => { release = resolve }), true)
  t.after(f.dispose)
  await f.session.sendMsg('new question')
  const user = f.session.messagesList[0]
  f.emit({ response_type: 'thinking', id: 'request', content: 'live thought' })
  const assistant = f.session.messagesList[1]
  release({ data: [
    { id: 'user', role: 'user', content: 'server question' },
    { id: 'assistant', role: 'assistant', content: 'stale answer', is_completed: false },
    { id: 'remote', role: 'user', content: 'later remote question' },
  ], next_cursor: '' })
  await flush()
  assert.equal(f.session.messagesList.includes(user), true, 'unbound objects must remain visible while awaiting identity')
  f.emit({ response_type: 'agent_query', id: 'request', assistant_message_id: 'assistant', data: { user_message_id: 'user' } })
  assert.deepEqual(Array.from(f.session.messagesList, row => row.id), ['user', 'assistant', 'remote'])
  assert.equal(f.session.messagesList[0], user)
  assert.equal(f.session.messagesList[1], assistant)
  f.emit({ response_type: 'thinking', id: 'request', content: ' more' })
  assert.equal(f.session.messagesList[1], assistant)
})
