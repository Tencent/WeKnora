import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import { createRenderer, defineComponent, h, nextTick, ref } from 'vue'
import type { PendingHostQuery } from '@/composables/useEmbedBridge'

const require = createRequire(import.meta.url)

type Node = {
  tag: string
  props: Record<string, any>
  style: Record<string, string>
  children: Node[]
  parent?: Node
  scrollTop: number
  scrollHeight: number
  clientHeight: number
}

const makeNode = (tag: string): Node => ({
  tag,
  props: {},
  style: { display: '' },
  children: [],
  scrollTop: 0,
  scrollHeight: 0,
  clientHeight: 0,
})

function compileTsModule(absPath: string, customRequire: (id: string) => any): any {
  const source = readFileSync(absPath, 'utf8')
  const js = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText
  const mod = { exports: {} as any }
  runInNewContext(js, {
    module: mod,
    exports: mod.exports,
    require: customRequire,
    console,
    setTimeout,
    clearTimeout,
    Date,
    Promise,
  })
  return mod.exports
}

function compileSfc(absPath: string, id: string, customRequire: (id: string) => any): any {
  const { descriptor } = parse(readFileSync(absPath, 'utf8'), { filename: absPath })
  const script = compileScript(descriptor, { id, inlineTemplate: true }).content
  const js = ts.transpileModule(script, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText
  const mod = { exports: {} as any }
  runInNewContext(js, {
    module: mod,
    exports: mod.exports,
    require: customRequire,
    console,
    setTimeout,
    clearTimeout,
    Date,
    Promise,
  })
  return mod.exports.default
}

const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await nextTick()
    await new Promise((resolve) => setImmediate(resolve))
  }
}

interface StreamCall {
  payload: Record<string, any>
  emitChunk: (chunk: Record<string, any>) => void
  complete: (replyText?: string) => void
}

function createColdStartFixture(opts: {
  initialPending: PendingHostQuery[]
  agentId?: string
  historyResolver?: () => Promise<Record<string, any>[]>
}) {
  const pendingQueue = ref<PendingHostQuery[]>(opts.initialPending.slice())
  const hostContext = ref<Record<string, unknown>>({ step: 99, mutatedLater: true })
  const streamCalls: StreamCall[] = []
  let stopCount = 0
  let chunkListener: ((data: Record<string, any>) => void) | null = null
  const streamError = ref('')

  const embedChatCorePath = fileURLToPath(new URL('./EmbedChatCore.vue', import.meta.url))

  const passthroughStub = (name: string) =>
    defineComponent({
      name,
      inheritAttrs: false,
      setup(_props, { attrs }) {
        return () => h(name, attrs)
      },
    })

  const embedApiStub = {
    getEmbedMessageList: async () => ({
      success: true,
      data: opts.historyResolver ? await opts.historyResolver() : [],
    }),
    getEmbedSuggestedQuestions: async () => ({ success: true, data: [] }),
    ensureEmbedMessageSuggestions: async () => ({ success: true, data: null }),
    getEmbedMessageSuggestions: async () => ({ success: true, data: null }),
    recordEmbedMessageSuggestionEvent: async () => ({ success: true }),
    postEmbedMessageSent: () => {},
    postEmbedMessageReceived: () => {},
    relayEmbedWebhookEvent: () => {},
    stopEmbedSession: async () => ({ success: true }),
  }

  const streamStub = {
    useStream: () => ({
      onChunk: (fn: (data: Record<string, any>) => void) => {
        chunkListener = fn
      },
      error: streamError,
      stopStream: () => {
        stopCount++
      },
      startStream: async (payload: Record<string, any>) => {
        const call: StreamCall = {
          payload,
          emitChunk: (chunk) => chunkListener?.(chunk),
          complete: (replyText = 'ok') => {
            chunkListener?.({
              id: `asst-${streamCalls.length}`,
              response_type: 'answer',
              content: replyText,
              done: false,
            })
            chunkListener?.({
              id: `asst-${streamCalls.length}`,
              response_type: 'complete',
              content: '',
              done: true,
            })
          },
        }
        streamCalls.push(call)
      },
    }),
  }

  const srcRoot = fileURLToPath(new URL('../..', import.meta.url))
  const moduleCache = new Map<string, any>()
  const loadCompiledAbs = (absPath: string) => {
    if (!moduleCache.has(absPath)) {
      moduleCache.set(absPath, compileTsModule(absPath, (id) => customRequire(id, absPath)))
    }
    return moduleCache.get(absPath)
  }

  const resolveTs = (basePath: string): string | null => {
    for (const candidate of [basePath, `${basePath}.ts`, `${basePath}.js`, join(basePath, 'index.ts')]) {
      if (existsSync(candidate)) return candidate
    }
    return null
  }

  const customRequire = (spec: string, fromAbs = embedChatCorePath): any => {
    if (spec === 'vue') return require('vue')
    if (spec === 'vue-i18n') return { useI18n: () => ({ t: (k: string) => k }) }
    if (spec === '@/api/embed') return embedApiStub
    if (spec === '@/views/quality/AnswerFeedback.vue') return passthroughStub('AnswerFeedback')
    if (spec === '@/views/quality/useFeedback') return { feedbackID: () => '', provideFeedback: () => {} }
    if (spec === '@/api/chat/streame') return streamStub
    if (spec === '@/utils/embedToast') return { embedToast: () => {} }
    if (spec === '@/composables/useStickyBottomOnResize') return { useStickyBottomOnResize: () => {} }
    if (spec === '@/components/EmbedInputField.vue') return passthroughStub('EmbedInputField')
    if (spec === '@/views/embed/EmbedBotMessage.vue') return passthroughStub('EmbedBotMessage')
    if (spec === '@/views/embed/EmbedUserMessage.vue') return passthroughStub('EmbedUserMessage')
    if (spec === '@/components/ChatReferencesDrawer.vue') return passthroughStub('ChatReferencesDrawer')
    if (spec === '@/views/chat/components/PendingPromptDock.vue') return passthroughStub('PendingPromptDock')
    if (spec === '@/components/chat/FollowUpSuggestions.vue') return passthroughStub('FollowUpSuggestions')
    if (spec === '@/components/chat/MessageTimestamp.vue') return passthroughStub('MessageTimestamp')
    if (spec.startsWith('@/')) {
      const target = resolveTs(join(srcRoot, spec.slice(2)))
      if (target) return loadCompiledAbs(target)
    }
    if (spec.startsWith('.')) {
      const target = resolveTs(resolve(dirname(fromAbs), spec))
      if (target) return loadCompiledAbs(target)
    }
    throw new Error(`Unexpected import in EmbedChatCore cold-start test: ${spec}`)
  }

  const EmbedChatCore = compileSfc(embedChatCorePath, 'embed-chat-core', customRequire)

  const HostWrapper = defineComponent({
    name: 'HostWrapper',
    setup() {
      return () =>
        h(EmbedChatCore, {
          sessionId: 'sess-1',
          sessionSig: 'sig-1',
          visitorId: 'vis-1',
          channelId: 'ch-1',
          token: 'ems_tok',
          agentId: opts.agentId || 'builtin-quick-answer',
          kbIds: [],
          showSuggestedQuestions: false,
          hostContext: hostContext.value,
          pendingQuery: pendingQueue.value[0] || null,
          onConsumePendingQuery: () => {
            pendingQueue.value = pendingQueue.value.slice(1)
          },
          onClearPendingQueries: () => {
            pendingQueue.value = []
          },
        })
    },
  })

  const renderer = createRenderer<Node, Node>({
    createElement: makeNode,
    createText: () => makeNode('#text'),
    createComment: () => makeNode('#comment'),
    insert(child, parent) {
      child.parent = parent
      parent.children.push(child)
    },
    remove(child) {
      const siblings = child.parent?.children
      if (siblings) siblings.splice(siblings.indexOf(child), 1)
    },
    setElementText() {},
    setText() {},
    patchProp(el, key, _old, value) {
      el.props[key] = value
    },
    parentNode: (el) => el.parent || null,
    nextSibling: () => null,
    insertStaticContent(_content, parent) {
      const staticNode = makeNode('#static')
      staticNode.parent = parent
      parent.children.push(staticNode)
      return [staticNode, staticNode]
    },
  })

  const root = makeNode('root')
  const app = renderer.createApp(HostWrapper)
  app.mount(root)

  const walkNodes = (el: Node = root): Node[] => [el, ...el.children.flatMap(walkNodes)]
  const getInputField = () => walkNodes().find((n) => n.tag === 'EmbedInputField')
  const getUserMessages = () =>
    walkNodes()
      .filter((n) => n.tag === 'EmbedUserMessage')
      .map((n) => String(n.props.content || ''))

  return {
    pendingQueue,
    streamCalls,
    getStopCount: () => stopCount,
    getInputField,
    getUserMessages,
    dispose: () => app.unmount(),
  }
}

test('cold-start EmbedChatCore waits for initial history load, keeps isReplying across mount, preserves per-query context snapshots, and dispatches queued FIFO queries sequentially', async () => {
  let resolveHistory!: (rows: Record<string, any>[]) => void
  const historyPromise = new Promise<Record<string, any>[]>((resolve) => {
    resolveHistory = resolve
  })

  const f = createColdStartFixture({
    initialPending: [
      { query: 'First queued question', context: { step: 1, page: '/cart' } },
      { query: 'Second queued question', context: { step: 2, page: '/checkout' } },
    ],
    historyResolver: () => historyPromise,
  })

  try {
    await flush()

    // While initial session history is still loading, neither queued query may dispatch early.
    assert.equal(f.streamCalls.length, 0, 'must wait until initial historyLoading finishes')
    assert.equal(f.pendingQueue.value.length, 2)

    // Returning visitor's existing history finishes loading.
    resolveHistory([
      {
        id: 'hist-user-1',
        role: 'user',
        content: 'Previous visitor question',
        created_at: '2026-12-01T10:00:00Z',
        is_completed: true,
      },
      {
        id: 'hist-asst-1',
        role: 'assistant',
        content: 'Previous assistant answer',
        created_at: '2026-12-01T10:00:01Z',
        is_completed: true,
      },
    ])
    await flush()

    // Q1 dispatches AFTER history loaded, with its snapshotted { step: 1 } context (not overwritten by step: 2 or 99).
    assert.equal(f.streamCalls.length, 1, 'only Q1 should dispatch while streaming')
    assert.match(f.streamCalls[0].payload.query, /step: 1/)
    assert.match(f.streamCalls[0].payload.query, /page: \/cart/)
    assert.doesNotMatch(f.streamCalls[0].payload.query, /mutatedLater/)
    assert.match(f.streamCalls[0].payload.query, /First queued question/)
    assert.equal(f.pendingQueue.value.length, 1, 'Q2 must remain buffered until Q1 completes')

    // isReplying must remain true (not clobbered by onMounted) and Q2 must NOT abort Q1.
    assert.equal(f.getInputField()?.props.isReplying, true)
    assert.equal(f.getStopCount(), 1, 'only sendMsg(Q1) initial stopStream should have run')

    // History row strictly precedes Q1 in rendered user messages.
    assert.deepEqual(f.getUserMessages(), ['Previous visitor question', 'First queued question'])

    // Once Q1's stream completes, Q2 dispatches automatically with its own { step: 2 } snapshot.
    f.streamCalls[0].complete('Answer to Q1')
    await flush()

    assert.equal(f.streamCalls.length, 2, 'Q2 should dispatch right after Q1 finishes')
    assert.match(f.streamCalls[1].payload.query, /step: 2/)
    assert.match(f.streamCalls[1].payload.query, /page: \/checkout/)
    assert.doesNotMatch(f.streamCalls[1].payload.query, /mutatedLater/)
    assert.match(f.streamCalls[1].payload.query, /Second queued question/)
    assert.equal(f.pendingQueue.value.length, 0)
    assert.equal(f.getInputField()?.props.isReplying, true)
    assert.deepEqual(f.getUserMessages(), [
      'Previous visitor question',
      'First queued question',
      'Second queued question',
    ])

    f.streamCalls[1].complete('Answer to Q2')
    await flush()
    assert.equal(f.getInputField()?.props.isReplying, false)
  } finally {
    f.dispose()
  }
})

test('queued follow-up query waits while previous Agent turn is suspended in awaiting_input and dispatches after resume completes', async () => {
  const f = createColdStartFixture({
    agentId: 'custom-agent',
    initialPending: [
      { query: 'Run tool requiring approval', context: { step: 1 } },
      { query: 'Queued second query', context: { step: 2 } },
    ],
  })

  try {
    await flush()
    assert.equal(f.streamCalls.length, 1)

    // Q1 enters Agent mode, emits tool approval card + run_suspended, then stream completes with isReplying=false.
    f.streamCalls[0].emitChunk({
      id: 'asst-await-1',
      response_type: 'tool_approval_required',
      done: false,
      data: {
        pending_id: 'pend-1',
        tool_name: 'delete_record',
        arguments: { id: '42' },
      },
    })
    f.streamCalls[0].emitChunk({
      id: 'asst-await-1',
      response_type: 'run_suspended',
      done: false,
      data: { pending_id: 'pend-1' },
    })
    f.streamCalls[0].emitChunk({
      id: 'asst-await-1',
      response_type: 'complete',
      content: '',
      done: true,
    })
    await flush()

    assert.equal(f.getInputField()?.props.isReplying, false)
    assert.equal(
      f.streamCalls.length,
      1,
      'Q2 must NOT auto-dispatch while Q1 is awaiting user approval',
    )
    assert.equal(f.pendingQueue.value.length, 1)

    // Once the suspended run resumes and completes, Q2 dispatches automatically.
    f.streamCalls[0].emitChunk({
      id: 'asst-await-1',
      response_type: 'run_resumed',
      done: false,
    })
    f.streamCalls[0].emitChunk({
      id: 'asst-await-1',
      response_type: 'complete',
      content: '',
      done: true,
    })
    await flush()

    assert.equal(f.streamCalls.length, 2, 'Q2 should dispatch once suspended turn clears awaiting_input')
    assert.match(f.streamCalls[1].payload.query, /Queued second query/)
    assert.equal(f.pendingQueue.value.length, 0)
  } finally {
    f.dispose()
  }
})

test('new openWithQuery rechecks server state when blocked by awaiting_input and dispatches if approved in another tab', async () => {
  let serverApproved = false
  const f = createColdStartFixture({
    agentId: 'custom-agent',
    initialPending: [],
    historyResolver: async () => [
      {
        id: 'hist-u1',
        role: 'user',
        content: 'Delete record 42',
        created_at: '2026-12-01T10:00:00Z',
        is_completed: true,
      },
      {
        id: 'hist-a1',
        role: 'assistant',
        content: serverApproved ? 'Record deleted.' : '',
        created_at: '2026-12-01T10:00:01Z',
        is_completed: serverApproved,
        run_state: serverApproved ? '' : 'awaiting_input',
      },
    ],
  })

  try {
    await flush()
    assert.equal(f.streamCalls.length, 0)

    // Still awaiting_input on server -> queued query remains blocked.
    f.pendingQueue.value = [{ query: 'Follow-up while still pending', context: { step: 1 } }]
    await flush()
    assert.equal(f.streamCalls.length, 0, 'must stay paused while server confirms awaiting_input')

    // Another tab approves and completes hist-a1; a fresh openWithQuery rechecks, reloads history, and dispatches.
    serverApproved = true
    f.pendingQueue.value = [{ query: 'Follow-up after cross-tab approval', context: { step: 2 } }]
    await flush()

    assert.equal(f.streamCalls.length, 1, 'should dispatch after server confirms awaiting_input resolved')
    assert.match(f.streamCalls[0].payload.query, /Follow-up after cross-tab approval/)
    assert.match(f.streamCalls[0].payload.query, /step: 2/)
    assert.equal(f.pendingQueue.value.length, 0)
  } finally {
    f.dispose()
  }
})
