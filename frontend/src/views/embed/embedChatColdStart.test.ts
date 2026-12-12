import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import { createRenderer, defineComponent, h, inject, nextTick, ref } from 'vue'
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
  drainStream?: () => Promise<boolean>
  resumeError?: string
  historyResolver?: () => Promise<Record<string, any>[]>
}) {
  const pendingQueue = ref<PendingHostQuery[]>(opts.initialPending.slice())
  const hostContext = ref<Record<string, unknown>>({ step: 99, mutatedLater: true })
  const streamCalls: StreamCall[] = []
  let resume!: (pendingId: string) => void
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
      isStreaming: ref(false),
      drainStream: opts.drainStream ?? (async () => true),
      stopStream: () => {
        stopCount++
      },
      startStream: async (payload: Record<string, any>) => {
        let end: (() => void) | undefined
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
            end?.()
          },
        }
        streamCalls.push(call)
        if (payload.method === 'GET') {
          if (opts.resumeError) streamError.value = opts.resumeError
          else await new Promise<void>(resolve => { end = resolve })
        }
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
    if (spec === '@/api/chat/streame') return streamStub
    if (spec === '@/utils/embedToast') return { embedToast: () => {} }
    if (spec === '@/composables/useStickyBottomOnResize') return { useStickyBottomOnResize: () => {} }
    if (spec === '@/components/EmbedInputField.vue') return passthroughStub('EmbedInputField')
    if (spec === '@/views/embed/EmbedBotMessage.vue') return passthroughStub('EmbedBotMessage')
    if (spec === '@/views/embed/EmbedUserMessage.vue') return passthroughStub('EmbedUserMessage')
    if (spec === '@/components/ChatReferencesDrawer.vue') return passthroughStub('ChatReferencesDrawer')
    if (spec === '@/views/chat/components/PendingPromptDock.vue') return defineComponent({
      setup() {
        const { resumeSuspendedRunKey } = loadCompiledAbs(join(srcRoot, 'utils/suspendedRun.ts'))
        resume = inject<typeof resume>(resumeSuspendedRunKey)!
        return () => null
      },
    })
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
    resume,
    streamCalls,
    getStopCount: () => stopCount,
    getInputField,
    getAssistant: () => walkNodes().filter(n => n.tag === 'EmbedBotMessage').at(-1)?.props.session,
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
      // An older interrupted reply must not block the queue behind a later completed turn.
      { id: 'hist-asst-old', role: 'assistant', content: 'Interrupted', is_completed: false },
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

const suspendedReply = (id: string) => ({
  id: 'asst-1', role: 'assistant', run_state: 'awaiting_input', is_completed: false,
  pending_prompt: { id, kind: 'ask_user', status: 'suspended' },
})

async function queueBehindPrompt() {
  let finishRecheck!: (rows: Record<string, unknown>[]) => void
  let finishDrain!: (clean: boolean) => void
  let reads = 0
  const f = createColdStartFixture({
    agentId: 'custom-agent',
    initialPending: [{ query: 'Next question', context: {} }],
    historyResolver: async () => {
      if (++reads === 2) return new Promise(resolve => { finishRecheck = resolve })
      return [suspendedReply(reads === 1 ? 'p1' : 'p2')]
    },
    drainStream: () => new Promise(resolve => { finishDrain = resolve }),
  })
  await flush()
  assert.equal(reads, 2)
  return {
    ...f,
    reads: () => reads,
    drain: () => finishDrain(true),
    recheck: (completed: boolean) => finishRecheck([{ id: 'asst-1', role: 'assistant', is_completed: completed }]),
  }
}

test('a late queue recheck cannot interrupt a local resume while the previous stream drains', async t => {
  const f = await queueBehindPrompt()
  t.after(f.dispose)
  f.resume('p1')
  f.recheck(true)
  await flush()
  assert.equal(f.reads(), 2, 'the stale result must not reload history')
  assert.equal(f.streamCalls.length, 0)
  f.drain()
  await flush()
  assert.equal(f.streamCalls[0].payload.resume_pending_id, 'p1')
  assert.equal(f.pendingQueue.value.length, 1)
  f.streamCalls[0].complete()
  await flush()
  assert.match(f.streamCalls[1].payload.query, /Next question/)
  assert.equal(f.pendingQueue.value.length, 0)
})

test('a second suspension of the same message invalidates the first queue recheck', async t => {
  const f = await queueBehindPrompt()
  t.after(f.dispose)
  f.resume('p1')
  f.drain()
  await flush()
  const stream = f.streamCalls[0]
  stream.emitChunk({ id: 'asst-1', response_type: 'agent_prompt_required', data: { pending_id: 'p2', kind: 'ask_user' } })
  stream.emitChunk({ id: 'asst-1', response_type: 'run_suspended', data: { pending_id: 'p2' } })
  stream.complete()
  await flush()
  assert.equal(f.reads(), 3)
  f.recheck(true)
  await flush()
  assert.equal(f.reads(), 3, 'P1 must not reload P2')
  assert.equal(f.pendingQueue.value.length, 1)
  assert.equal(f.streamCalls.length, 1)
})

test('leaving the session discards a pending queue recheck', async () => {
  const f = await queueBehindPrompt()
  f.dispose()
  f.recheck(true)
  await flush()
  assert.equal(f.reads(), 2)
  assert.equal(f.streamCalls.length, 0)
})

test('a cross-tab resume in progress keeps the queued host query until the answer completes', async t => {
  const f = await queueBehindPrompt()
  t.after(f.dispose)
  f.recheck(false)
  await flush()
  f.drain()
  await flush()
  assert.equal(f.pendingQueue.value.length, 1)
  assert.equal(f.streamCalls[0].payload.resume_pending_id, 'p1')
  f.streamCalls[0].complete()
  await flush()
  assert.match(f.streamCalls[1].payload.query, /Next question/)
  assert.equal(f.pendingQueue.value.length, 0)
})

for (const state of ['awaiting_input', 'running']) {
  test(`the queue waits for a saved reply without a prompt card (${state})`, async t => {
    t.mock.timers.enable({ apis: ['setTimeout'] })
    let reads = 0
    let completed = false
    const f = createColdStartFixture({
      agentId: 'custom-agent',
      initialPending: [{ query: 'Next question', context: {} }],
      historyResolver: async () => [{
        id: 'asst-1', role: 'assistant', run_state: ++reads === 1 ? state : '', is_completed: completed,
      }],
    })
    t.after(f.dispose)
    await flush()
    assert.equal(f.streamCalls.length, 0)
    assert.equal(f.pendingQueue.value.length, 1)
    completed = true
    t.mock.timers.tick(2000)
    await flush()
    assert.equal(f.streamCalls.length, 1)
    assert.match(f.streamCalls[0].payload.query, /Next question/)
  })
}

test('a cross-tab second prompt replaces the first without dispatching the queue or looping', async t => {
  let reads = 0
  const f = createColdStartFixture({
    agentId: 'custom-agent',
    initialPending: [{ query: 'Next question', context: {} }],
    historyResolver: async () => {
      if (++reads > 4) return [] // Bound a regression that reloads the same prompt forever.
      return [suspendedReply(reads === 1 ? 'p1' : 'p2')]
    },
  })
  t.after(f.dispose)
  await flush()
  assert.equal(f.getAssistant().agentEventStream[0].pending_id, 'p2')
  assert.equal(f.streamCalls.length, 0)
  assert.equal(f.pendingQueue.value.length, 1)
  assert.equal(reads, 4, 'load P1, detect P2, reload and confirm P2 once')
})

test('losing access to a resumed turn does not send the queued question or mark the turn stopped', async t => {
  let reads = 0
  const f = createColdStartFixture({
    agentId: 'custom-agent',
    initialPending: [{ query: 'Next question', context: {} }],
    resumeError: 'HTTP 403',
    historyResolver: async () => {
      if (++reads > 2) throw { response: { status: 403 } }
      return [suspendedReply('p1')]
    },
  })
  t.after(f.dispose)
  await flush()
  f.resume('p1')
  await flush()
  assert.equal(reads, 3)
  assert.deepEqual(f.streamCalls.map(s => s.payload.method), ['GET'])
  assert.equal(f.pendingQueue.value.length, 1)
  assert.equal(f.getAssistant().is_completed, false)
  assert.equal(f.getInputField()?.props.isReplying, false)
})
