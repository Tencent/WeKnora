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
import { fixture } from '../test-utils/vueFixture'
import type { StreamStartParams } from '../api/chat/streame'

const require = createRequire(import.meta.url)
const source = readFileSync(new URL('./useEmbedChatSession.ts', import.meta.url), 'utf8')
const compiled = ts.transpileModule(source, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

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


test('relays message_sent with the accepted stream token and the original signed session', async (t) => {
  const f = fixture(t)
  const posts: Array<{ url: string; body: Record<string, unknown>; headers: Record<string, string> }> = []
  const streamRequests: StreamStartParams[] = []
  const { relayEmbedWebhookEvent } = f.evaluate(
    readFileSync(new URL('../api/embed/index.ts', import.meta.url), 'utf8'),
    {
      '@/utils/request': {
        post: async (url: string, body: Record<string, unknown>, { headers }: { headers: Record<string, string> }) => {
          posts.push({ url, body, headers })
        },
      },
      '@/utils/embedBaseUrl': {},
    },
  )
  const { useEmbedChatSession } = f.evaluate(source, {
    vue,
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/utils/historyPagination': historyPagination,
    '@/utils/suspendedRun': suspendedRun,
    '@/utils/embedToast': { embedToast() {} },
    '@/utils/embedContext': embedContext,
    '@/utils/embedFile': {},
    '@/composables/useStickyBottomOnResize': { useStickyBottomOnResize() {} },
    '@/api/chat/streame': { useStream: () => ({
      onChunk() {},
      error: vue.ref(''),
      startStream: async (params: StreamStartParams) => { streamRequests.push(params) },
      stopStream() {},
    }) },
    '@/api/embed': {
      getEmbedMessageList: async () => ({ data: [] }),
      postEmbedMessageSent() {},
      relayEmbedWebhookEvent,
    },
    '@/composables/useChatStreamHandler': {
      useChatStreamHandler: () => ({ prepareForNewOutgoingMessage() {} }),
    },
  })
  const sessionId = vue.ref('session-1')
  const token = vue.ref('ems_old')
  const getEmbedToken = async () => 'ems_new'
  let chat!: ReturnType<typeof EmbedChatSession>
  f.mount(vue.defineComponent({
    setup() {
      chat = useEmbedChatSession({
        sessionId, sessionSig: vue.ref('signed-session'), visitorId: vue.ref('visitor'),
        channelId: 'channel', token, getEmbedToken, agentId: 'agent', kbIds: [],
      })
      return {}
    },
  }))

  await chat.sendMsg('first question')
  assert.equal(posts.length, 0)
  assert.equal(streamRequests[0].get_embed_token, getEmbedToken)
  assert.equal(streamRequests[0].embed_token, 'ems_old')

  streamRequests[0].on_embed_accepted!('ems_new')
  assert.equal(posts.length, 1)
  const event = posts[0]
  assert.equal(event.url, '/api/v1/embed/channel/sessions/session-1/events')
  assert.equal(event.body.type, 'message_sent')
  assert.equal(event.body.query, 'first question')
  assert.equal(event.headers.Authorization, 'Embed ems_new')
  assert.equal(event.headers['X-Embed-Session'], 'signed-session')

  await chat.sendMsg('next question')
  sessionId.value = 'session-2'
  streamRequests[1].on_embed_accepted!('ems_late')
  assert.equal(posts.length, 1, 'an acceptance for a superseded chat must not be reported')
})
