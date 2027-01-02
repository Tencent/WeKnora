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
import * as uploadLimit from '../utils/uploadLimit.ts'
import type { useEmbedChatSession as EmbedChatSession } from './useEmbedChatSession.ts'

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
      if (id === '@/utils/uploadLimit') return uploadLimit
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
      if (id === '@/utils/uploadLimit') return uploadLimit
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

test('sendMsg rejects oversized embed attachments before reading data URI or starting stream', async (t) => {
  const prevWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const toasts: string[] = []
  let readCount = 0
  let streamStarted = 0
  let preparedCount = 0

  const setRuntimeLimit = (limit?: number) => {
    if (limit === undefined) {
      Reflect.deleteProperty(globalThis, 'window')
    } else {
      Object.defineProperty(globalThis, 'window', {
        configurable: true,
        value: { __RUNTIME_CONFIG__: { MAX_FILE_SIZE_MB: limit } },
      })
    }
  }
  t.after(() => {
    if (prevWindow) Object.defineProperty(globalThis, 'window', prevWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  })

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
      if (id === 'vue-i18n') {
        return {
          useI18n: () => ({
            t: (key: string, params?: Record<string, unknown>) =>
              params ? `${key}:${JSON.stringify(params)}` : key,
          }),
        }
      }
      if (id === '@/utils/historyPagination') return historyPagination
      if (id === '@/utils/suspendedRun') return suspendedRun
      if (id === '@/utils/embedToast') return { embedToast: (msg: string) => toasts.push(msg) }
      if (id === '@/utils/embedContext') return embedContext
      if (id === '@/utils/embedFile') return { fileToDataURI: async () => { readCount++; return '' } }
      if (id === '@/utils/uploadLimit') return uploadLimit
      if (id === '@/composables/useStickyBottomOnResize') return { useStickyBottomOnResize: () => {} }
      if (id === '@/api/chat/streame') {
        return {
          useStream: () => ({
            onChunk: () => {},
            error: vue.ref(''),
            startStream: async () => { streamStarted++ },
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
    allowFileUpload: true,
  }))!

  const mb = 1024 * 1024
  setRuntimeLimit(50)
  await session.sendMsg('hello', {
    attachmentFiles: [{ name: 'audio.mp3', size: 51 * mb } as File],
    onPrepared: () => { preparedCount++ },
  })
  assert.deepEqual(toasts, ['input.fileUpload.tooLarge:{"size":50}'])
  assert.equal(readCount, 0)
  assert.equal(streamStarted, 0)
  assert.equal(preparedCount, 0)
  assert.equal(session.messagesList.length, 0)

  setRuntimeLimit(500)
  await session.sendMsg('hello', {
    attachmentFiles: [
      { name: 'part1.mp3', size: 60 * mb } as File,
      { name: 'part2.mp3', size: 60 * mb } as File,
    ],
    onPrepared: () => { preparedCount++ },
  })
  assert.deepEqual(toasts, [
    'input.fileUpload.tooLarge:{"size":50}',
    'error.payloadTooLarge:{"size":100}',
  ])
  assert.equal(readCount, 0)
  assert.equal(streamStarted, 0)
  assert.equal(preparedCount, 0)
  assert.equal(session.messagesList.length, 0)
})
