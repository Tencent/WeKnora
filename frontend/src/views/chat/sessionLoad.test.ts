import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { computed, ref, toRaw } from 'vue'
import ts from 'typescript'
import vm from 'node:vm'
import * as vue from 'vue'
import * as finalContent from '../../utils/finalArtifactContent'
import * as pipelineHistory from '../../utils/rag-pipeline-history'
import * as timestamps from '../../utils/messageTimestamp'
import * as steering from '../../utils/steerStreamFork'
import * as dataChange from '../../utils/assistantDataChange'
import * as thinkBlocks from '../../utils/thinkBlocks'
import * as hostApproval from './components/hostApproval'
import type { useChatStreamHandler as StreamHandler } from '../../composables/useChatStreamHandler'
import { advanceMessageHistoryPosition, createMessageHistoryPosition, captureHistorySnapshot, replaceHistorySnapshot, dedupeHistoryMessages } from '../../utils/historyPagination'
import * as rewindView from './rewindView'
import { rewindSkipMessage } from './rewindNotice'

// Exercise the page's actual load and route handlers with deferred transports.
const source = readFileSync(new URL('./index.vue', import.meta.url), 'utf8')
const streamModules: Record<string, unknown> = {
  vue, 'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
  '@/utils/finalArtifactContent': finalContent, '@/utils/rag-pipeline-history': pipelineHistory,
  '@/utils/messageTimestamp': timestamps, '@/utils/steerStreamFork': steering,
  '@/utils/assistantDataChange': dataChange, '@/utils/thinkBlocks': thinkBlocks,
  '@/views/chat/components/hostApproval': hostApproval,
}
const streamExports: { useChatStreamHandler?: typeof StreamHandler } = {}
vm.runInNewContext(ts.transpileModule(readFileSync(new URL('../../composables/useChatStreamHandler.ts', import.meta.url), 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText, {
  exports: streamExports, console,
  require: (id: string) => { assert(id in streamModules, `Unexpected stream import: ${id}`); return streamModules[id] },
})
function block(from: string, to: string) {
  const start = source.indexOf(from)
  const end = source.indexOf(to, start)
  assert(start >= 0 && end > start, `Missing load boundary: ${from}`)
  return source.slice(start, end)
}
function deferred<T = any>() {
  let resolve!: (value: T) => void
  let reject!: (error: Error) => void
  const promise = new Promise<T>((yes, no) => {
    resolve = yes
    reject = no
  })
  return { promise, resolve, reject }
}
const flush = () => new Promise<void>((resolve) => setImmediate(resolve))
function fixture(
  options: {
    session?: (id: string) => Promise<any>
    messages?: (query: any) => Promise<any>
    queue?: (id: string) => Promise<any>
    embedded?: boolean
    stream?: () => Promise<void>
    rewind?: () => Promise<any>
    recover?: (query: any) => Promise<any>
    realHistory?: boolean
  } = {},
) {
  let change!: (value: { chatid: string }[]) => Promise<void>
  let dispose!: () => void
  let leave!: (...args: any[]) => void
  let update!: (...args: any[]) => void
  const rows: any[] = [],
    hydrated: any[] = [],
    calls: any[] = [],
    streams: any[] = [],
    errors: any[] = [],
    sent: any[] = [],
    timers: (() => void)[] = []
  const context: Record<string, any> = {
    ref,
    computed,
    toRaw,
    advanceMessageHistoryPosition,
    createMessageHistoryPosition,
    captureHistorySnapshot,
    replaceHistorySnapshot,
    dedupeHistoryMessages,
    ...rewindView,
    rewindSkipMessage,
    forkInFlight: false,
    isStreaming: ref(false),
    rewindInFlight: ref(false),
    rewindLockSessionId: ref(''),
    rewindSession: options.rewind ?? (async () => ({ data: {} })),
    getMessageList: options.recover ?? (async () => ({ data: [] })),
    inputFieldRef: ref({ prefill() {} }),
    MessagePlugin: { success() {}, error() {}, warning() {}, info() {} },
    t: (key: string) => key,
    attachStreamDebugToMessage() {},
    buildStreamDebugPayload: () => ({}),
    pendingStreamDebug: ref(null),
    setTimeout: (callback: () => void) => timers.push(callback),
    clearTimeout() {},
    session_id: ref('A'),
    route: {},
    props: { embeddedMode: options.embedded ?? false },
    firstQuery: ref(''),
    messagesList: rows,
    steerQueue: ref([]),
    getSession:
      options.session ?? (async (id: string) => ({ data: { id, last_request_state: id } })),
    fetchMessageList: async (query: any) => {
      calls.push({ ...query })
      return options.messages ? options.messages(query) : { data: [] }
    },
    listSteerSession: options.queue ?? (async () => ({ items: [] })),
    useSettingsStoreInstance: {
      hydrateSessionInputState: (...args: any[]) => hydrated.push(args),
      restoreDefaultsIfSnapshotted() {},
    },
    cancelSuggestedQuestionsFetch() {},
    fetchSuggestedQuestionsIfNeeded() {},
    clearCitationChunkCache() {},
    console: { error: (...args: any[]) => errors.push(args), warn() {}, log() {} },
    watch: (_value: any, callback: typeof change) => {
      change = callback
    },
    onUnmounted: (callback: () => void) => {
      dispose = callback
    },
    onBeforeRouteLeave: (callback: typeof leave) => {
      leave = callback
    },
    onBeforeRouteUpdate: (callback: typeof update) => {
      update = callback
    },
    sessionActivity: { detach() {}, update() {} },
    activitySessionId: ref('A'),
    stopStream() {},
    referencesDrawer: { close() {} },
    fullContent: ref(''),
    recoverPollTimer: null,
    isImRecovering: ref(false),
    window: { removeEventListener() {} },
    SESSION_MUTATION_EVENT: 'mutation',
    backgroundPoller: { dispose() {} },
    clearComposerApproval() {},
    loadFollowUpSuggestions() {},
    findLastMessage: (predicate: (row: any) => boolean) => [...rows].reverse().find(predicate),
    persistedAssistantId: (row: any) => row.id,
    previewSteerMessage: (_rows: any[], item: any) => rows.push({ id: item.steer_id }),
    startStream: async (request: any) => {
      streams.push(request)
      await options.stream?.()
    },
    error: ref(null),
    isAttachingImStream: ref(false),
    composerLocked: ref(false),
    recordSend: (value: string) => sent.push(value),
  }
  for (const name of [
    'isFirstEnter',
    'scrollLock',
    'historyLoading',
    'historyLoadingMore',
    'hasMoreHistory',
    'loading',
    'isReplying',
    'userHasScrolledUp',
  ])
    context[name] = ref(name === 'hasMoreHistory')
  context.created_at = ref('')
  context.currentAssistantMessageId = ref('')
  context.limit = ref(20)
  let afterHistory!: () => Promise<void>
  context.handleMsgList = async (batch: any[]) => {
    rows.push(...batch)
    await afterHistory()
  }
  if (options.realHistory) {
    context.handleMsgList = streamExports.useChatStreamHandler!({
      messagesList: rows, loading: context.loading, isReplying: context.isReplying,
      currentAssistantMessageId: context.currentAssistantMessageId, fullContent: context.fullContent,
      isAgentStreamSession: () => false, scrollToBottom() {}, preserveIncompleteStreamReactive: true,
      onAfterMsgList: () => afterHistory(),
    }).handleMsgList
  }
  const after = block('    onAfterMsgList: async () => {', '    onAgentQuery: ')
    .replace('    onAfterMsgList: ', 'const afterHistory = ')
    .replace(/,\s*$/, ';\n')
  const code =
    block('let historyPosition = ', 'const limit = ') +
    block('const currentSession = ref(null);', 'const isAutomationSession = ') +
    block('const loadSessionAndHydrate = ', 'const inputFieldRef = ref();') +
    block('const hydrateSteerQueue = ', 'const {\n    findLastMessage,') +
    block('watch([() => route.params]', 'const scrollFollow = ') +
    block('const getmsgList = ', '// 发送消息') +
    'const streamCallbacks = {\n' + block('    onAgentQuery: ', '    onUserMessageInjected: ') + '\n};\n' +
    block('async function handleRewind(', 'const sessionArtifacts = ') +
    block('const RECOVER_POLL_INTERVAL = ', '// Watch for stream errors') +
    after +
    block('const handleSessionMutation = ', 'onBeforeMount(') +
    block('const sendMsg = ', '    const reasoningEffort = ') +
    'recordSend(value); };\n' +
    block('const clearData = ', '</script>') +
    '\nreturn { currentSession, loadSessionAndHydrate, getmsgList, afterHistory, hydrateSteerQueue, handleSessionMutation, sendMsg, clearData, handleRewind, recoverIncompleteMessage, streamCallbacks };'
  const page = new Function(...Object.keys(context), code)(...Object.values(context))
  afterHistory = page.afterHistory
  return {
    page,
    context,
    rows,
    hydrated,
    calls,
    streams,
    errors,
    sent,
    timers,
    change: (id: string) => change([{ chatid: id }]),
    dispose: () => dispose(),
    leave: () => leave({}, {}, () => {}),
    update: () => update({}, {}, () => {}),
  }
}

test('returning to A ignores detail and composer settings from its previous visit', async () => {
  const held = deferred()
  let first = true
  const f = fixture({
    session: async (id) => {
      if (id === 'A' && first) {
        first = false
        return held.promise
      }
      return { data: { id, last_request_state: id + '-current' } }
    },
  })
  const old = f.page.loadSessionAndHydrate('A')
  await f.change('B')
  await f.change('A')
  held.resolve({ data: { id: 'A', last_request_state: 'A-stale' } })
  await old
  assert.equal(f.page.currentSession.value.last_request_state, 'A-current')
  assert.equal(
    f.hydrated.some((args) => args[0] === 'A-stale'),
    false,
  )
})

test('returning to A ignores history and cursor from its previous visit', async () => {
  const held = deferred()
  let first = true
  const f = fixture({
    messages: async (query) => {
      if (query.session_id === 'A' && first) {
        first = false
        return held.promise
      }
      return { data: [{ id: query.session_id + '-current', created_at: 'current' }] }
    },
  })
  const old = f.page.getmsgList({ session_id: 'A' })
  await f.change('B')
  await flush()
  await f.change('A')
  await flush()
  held.resolve({ data: [{ id: 'A-stale', created_at: 'stale' }] })
  await old
  assert.deepEqual(
    f.rows.map((row) => row.id),
    ['A-current'],
  )
  assert.equal(f.context.created_at.value, 'current')
})

test('obsolete route hydration does not start another request for the current chat', async () => {
  const held = deferred()
  let first = true
  const f = fixture({
    session: async (id) => {
      if (id === 'B' && first) {
        first = false
        return held.promise
      }
      return { data: { id } }
    },
  })
  const old = f.change('B')
  await f.change('A')
  await flush()
  const before = f.calls.length
  held.resolve({ data: { id: 'B' } })
  await old
  await flush()
  assert.equal(f.calls.length, before)
})

test('an old history completion cannot release the new visit loading flags', async () => {
  const oldPage = deferred(),
    currentPage = deferred()
  const f = fixture({
    messages: async (query) => (query.session_id === 'A' ? oldPage.promise : currentPage.promise),
  })
  const old = f.page.getmsgList({ session_id: 'A' })
  await f.change('B')
  await flush()
  f.context.historyLoadingMore.value = true
  oldPage.resolve({ data: [] })
  await old
  assert.equal(f.context.historyLoading.value, true)
  assert.equal(f.context.historyLoadingMore.value, true)
  currentPage.resolve({ data: [] })
  await flush()
  assert.equal(f.context.historyLoading.value, false)
})

test('an obsolete failed page leaves the current visit and its pagination state alone', async () => {
  const held = deferred()
  const f = fixture({
    messages: async (query) => (query.session_id === 'A' ? held.promise : { data: [] }),
  })
  const old = f.page.getmsgList({ session_id: 'A' }, true)
  await f.change('B')
  await flush()
  f.context.historyLoading.value = true
  f.context.historyLoadingMore.value = true
  held.reject(new Error('Synthetic old failure'))
  await old
  assert.equal(f.context.historyLoading.value, true)
  assert.equal(f.context.historyLoadingMore.value, true)
  assert.equal(f.errors.length, 0)
})

test('leaving or disposing the page invalidates pending detail and history writes', async () => {
  for (const action of ['leave', 'dispose'] as const) {
    const detail = deferred(),
      history = deferred()
    const f = fixture({ session: () => detail.promise, messages: () => history.promise })
    const pending = [f.page.loadSessionAndHydrate('A'), f.page.getmsgList({ session_id: 'A' })]
    f[action]()
    detail.resolve({ data: { id: 'A', last_request_state: 'late' } })
    history.resolve({ data: [{ id: 'late', created_at: 'late' }] })
    await Promise.all(pending)
    assert.equal(f.page.currentSession.value, null, action)
    assert.deepEqual(f.rows, [], action)
    assert.deepEqual(f.hydrated, [], action)
  }
})

test('a stale queue restore cannot inject messages or resume a stream in another visit', async () => {
  const queue = deferred()
  const f = fixture({ queue: () => queue.promise })
  const old = f.page.getmsgList({ session_id: 'A' })
  // Trigger the real post-history callback with an incomplete assistant.
  f.rows.push({ id: 'A-assistant', role: 'assistant', is_completed: false })
  const after = f.page.afterHistory()
  await f.change('B')
  f.rows.push({ id: 'B-assistant', role: 'assistant', is_completed: false })
  queue.resolve({ items: [{ steer_id: 'old-steer', delivery: 'inject', content: 'old' }] })
  await Promise.all([old, after])
  await flush()
  assert.equal(
    f.rows.some((row) => row.id === 'old-steer'),
    false,
  )
  assert.deepEqual(f.streams, [])
  assert.deepEqual(f.context.steerQueue.value, [])
})

test('current failures preserve the history cursor and a later retry can succeed', async () => {
  let failing = true
  const f = fixture({
    messages: async () => {
      if (failing) throw new Error('Synthetic current failure')
      return { data: [{ id: 'older', created_at: 'older' }] }
    },
  })
  f.rows.push({ id: 'existing' })
  f.context.created_at.value = 'cursor'
  await f.page.getmsgList({ session_id: 'A', created_at: 'cursor' }, true)
  assert.equal(f.context.created_at.value, 'cursor')
  assert.equal(f.context.hasMoreHistory.value, true)
  assert.deepEqual(
    f.rows.map((row) => row.id),
    ['existing'],
  )
  failing = false
  await f.page.getmsgList({ session_id: 'A', created_at: 'cursor' }, true)
  assert.deepEqual(
    f.rows.map((row) => row.id),
    ['existing', 'older'],
  )
})

test('current detail retains a new-chat draft and embedded detail skips global settings', async () => {
  const f = fixture()
  f.context.firstQuery.value = 'draft'
  await f.page.loadSessionAndHydrate('A')
  assert.deepEqual(f.hydrated, [['A', true]])
  const embedded = fixture({ embedded: true })
  await embedded.page.loadSessionAndHydrate('A')
  await embedded.change('B')
  assert.deepEqual(embedded.hydrated, [])
  assert.deepEqual(embedded.calls, [])
})

test('a send waiting for old detail hydration cannot continue in the next visit', async () => {
  const held = deferred()
  let first = true
  const f = fixture({
    session: async (id) => {
      if (id === 'A' && first) {
        first = false
        return held.promise
      }
      return { data: { id } }
    },
  })
  const pending = f.page.sendMsg('A draft')
  await f.change('B')
  held.resolve({ data: { id: 'A' } })
  await pending
  assert.deepEqual(f.sent, [])
  await f.page.sendMsg('B draft')
  assert.deepEqual(f.sent, ['B draft'])
})

test('clearing messages invalidates the earlier history response', async () => {
  const held = deferred()
  const f = fixture({ messages: () => held.promise })
  f.context.historyLoading.value = true
  const old = f.page.getmsgList({ session_id: 'A' })
  f.page.handleSessionMutation({ detail: { sessionId: 'A', messagesCleared: true } })
  held.resolve({ data: [{ id: 'cleared', created_at: 'old' }] })
  await old
  assert.deepEqual(f.rows, [])
  assert.equal(f.context.historyLoading.value, false)
  assert.equal(f.context.hasMoreHistory.value, true)
})

test('late detail failures do not report errors against a later visit', async () => {
  const held = deferred()
  const f = fixture({ session: async (id) => (id === 'A' ? held.promise : { data: { id } }) })
  const old = f.page.loadSessionAndHydrate('A')
  await f.change('B')
  held.reject(new Error('Synthetic obsolete denial'))
  await old
  assert.equal(f.page.currentSession.value.id, 'B')
  assert.deepEqual(f.errors, [])
})

test('an obsolete explicit history request does not consume the current pagination lock', async () => {
  const f = fixture()
  await f.change('B')
  await flush()
  const count = f.calls.length
  await f.page.getmsgList({ session_id: 'A' }, true)
  assert.equal(f.calls.length, count)
  assert.equal(f.context.historyLoadingMore.value, false)
})

test('embedded disposal prevents its pending history from resuming a stream', async () => {
  const held = deferred()
  const f = fixture({ embedded: true, messages: () => held.promise })
  const old = f.page.getmsgList({ session_id: 'A' })
  f.dispose()
  held.resolve({
    data: [{ id: 'embedded-old', created_at: 'old', role: 'assistant', is_completed: false }],
  })
  await old
  assert.deepEqual(f.rows, [])
  assert.deepEqual(f.streams, [])
})

test('current history still restores the queue and resumes its incomplete reply', async () => {
  const f = fixture({
    messages: async () => ({
      data: [
        { id: 'reply-A', role: 'assistant', is_completed: false, channel: 'im', created_at: 'now' },
      ],
    }),
    queue: async () => ({
      items: [{ steer_id: 'queued-A', content: 'current', delivery: 'inject' }],
    }),
  })
  await f.page.getmsgList({ session_id: 'A' })
  assert.equal(f.context.steerQueue.value[0].steer_id, 'queued-A')
  assert.deepEqual(f.streams, [
    { session_id: 'A', query: 'reply-A', method: 'GET', url: '/api/v1/sessions/continue-stream' },
  ])
  assert.equal(f.context.isAttachingImStream.value, false)
})

test('old stream completion does not clear the next visit IM attach flag', async () => {
  const held = deferred()
  const f = fixture({
    stream: () => held.promise,
    messages: async (query) => ({
      data:
        query.session_id === 'A'
          ? [
              {
                id: 'reply-A',
                role: 'assistant',
                is_completed: false,
                channel: 'im',
                created_at: 'old',
              },
            ]
          : [],
    }),
  })
  const old = f.page.getmsgList({ session_id: 'A' })
  await flush()
  assert.equal(f.streams.length, 1)
  await f.change('B')
  await flush()
  f.context.isAttachingImStream.value = true
  held.resolve(undefined)
  await old
  assert.equal(f.context.isAttachingImStream.value, true)
})

test('an embedded view keeps its pending history when the host route changes', async () => {
  const held = deferred()
  const f = fixture({ embedded: true, messages: () => held.promise })
  const pending = f.page.getmsgList({ session_id: 'A' })
  f.update()
  f.leave()
  await f.change('B')
  held.resolve({ data: [{ id: 'embedded-current', created_at: 'now' }] })
  await pending
  assert.deepEqual(
    f.rows.map((row) => row.id),
    ['embedded-current'],
  )
})

test('opaque history follows short pages across equal timestamps and stops at explicit EOF', async () => {
  let request = 0
  const f = fixture({ messages: async () => ({
    data: [{ id: String(++request), created_at: 'same' }],
    next_cursor: request === 1 ? 'older+token/=' : '',
  }) })
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  assert.equal(f.context.hasMoreHistory.value, true)
  await f.page.getmsgList({ session_id: 'A', created_at: f.context.created_at.value, limit: 20 }, true)
  assert.equal(f.calls[1].cursor, 'older+token/=')
  assert.equal(f.calls[1].created_at, '')
  assert.deepEqual(f.rows.map((row) => row.id), ['1', '2'])
  assert.equal(f.context.hasMoreHistory.value, false)
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
  assert.equal(f.calls.length, 2, 'EOF cannot reload the latest page')
})

for (const next_cursor of [undefined, null, 'older']) {
  test(`opaque history keeps its token and retry state after invalid metadata: ${next_cursor}`, async () => {
    let request = 0
    const f = fixture({ messages: async () => ({
      data: [{ id: String(++request), created_at: String(request) }],
      next_cursor: request === 1 ? 'older' : request === 2 ? next_cursor : '',
    }) })
    await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
    await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
    assert.deepEqual(f.rows.map((row) => row.id), ['1'])
    assert.equal(f.context.hasMoreHistory.value, true)
    assert.equal(f.context.historyLoadingMore.value, false)
    assert.equal(f.errors.length, 1)
    await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
    assert.equal(f.calls[2].cursor, 'older')
    assert.deepEqual(f.rows.map((row) => row.id), ['1', '3'])
  })
}

test('returning to A ignores an old opaque frontier as well as old rows', async () => {
  const held = deferred()
  let count = 0
  const f = fixture({ messages: async (query) => {
    if (++count === 1) return held.promise
    return { data: [{ id: query.session_id, created_at: 'same' }], next_cursor: `${query.session_id}-current` }
  } })
  const old = f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  await f.change('B')
  await flush()
  await f.change('A')
  await flush()
  held.resolve({ data: [{ id: 'old' }], next_cursor: 'A-stale' })
  await old
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
  assert.equal(f.calls.at(-1).cursor, 'A-current')
  assert.equal(f.rows.some((row) => row.id === 'old'), false)
})

test('rewind reload replaces the history frontier with the server cursor, including short pages', async () => {
  let count = 0
  const f = fixture({ messages: async () => ({
    data: [{ id: 'point', role: 'user', created_at: 'same' }],
    next_cursor: ++count === 1 ? 'before-rewind' : count === 2 ? 'after-rewind' : '',
  }) })
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  await f.page.handleRewind('point')
  assert.equal(f.context.hasMoreHistory.value, true)
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
  assert.equal(f.calls.at(-1).cursor, 'after-rewind')
  assert.equal(f.calls[1].cursor, undefined, 'rewind starts from latest, not the former frontier')
})

test('a failed rewind reload preserves the held prefix frontier for scroll retry', async () => {
  let count = 0
  const f = fixture({ messages: async () => {
    if (++count === 2) throw new Error('reload failed')
    return { data: [{ id: 'point', role: 'assistant', created_at: 'same', is_completed: true }], next_cursor: 'held-frontier' }
  } })
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  await f.page.handleRewind('point')
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
  assert.equal(f.calls.at(-1).cursor, 'held-frontier')
})

test('a late rewind reload cannot replace the history frontier on a later visit to A', async () => {
  const held = deferred()
  let count = 0
  const f = fixture({ messages: async (query) => {
    if (++count === 2) return held.promise
    return { data: [{ id: 'point', role: 'user', created_at: 'same' }], next_cursor: `${query.session_id}-${count}` }
  } })
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  const rewind = f.page.handleRewind('point')
  await flush()
  await f.change('B')
  await flush()
  await f.change('A')
  await flush()
  held.resolve({ data: [{ id: 'stale' }], next_cursor: 'rewind-stale' })
  await rewind
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
  assert.equal(f.calls.at(-1).cursor, 'A-4')
  assert.equal(f.rows.some((row) => row.id === 'stale'), false)
})

test('a late recovery poll cannot clear a new visit or reload its frontier', async () => {
  const held = deferred()
  const f = fixture({
    recover: () => held.promise,
    messages: async (query) => ({ data: [{ id: query.session_id, created_at: 'same' }], next_cursor: `${query.session_id}-current` }),
  })
  f.context.currentAssistantMessageId.value = 'recovering'
  f.page.recoverIncompleteMessage()
  const poll = f.timers.shift()!()
  await f.change('B')
  await flush()
  await f.change('A')
  await flush()
  const calls = f.calls.length
  held.resolve({ data: [{ id: 'recovering', is_completed: true }] })
  await poll
  assert.equal(f.calls.length, calls)
  assert.deepEqual(f.rows.map((row) => row.id), ['A'])
})

test('chat API encodes opaque cursors once and excludes the legacy filter', async () => {
  const api = readFileSync(new URL('../../api/chat/index.ts', import.meta.url), 'utf8')
  const start = api.indexOf('export async function getMessageList(')
  const end = api.indexOf('export async function delSession(', start)
  const code = ts.transpileModule(api.slice(start, end).replace('export ', ''), {
    compilerOptions: { target: ts.ScriptTarget.ES2022 },
  }).outputText
  const urls: string[] = []
  const load = new Function('get', `${code}; return getMessageList;`)((url: string) => { urls.push(url) })
  const beforeTime = '2026-12-02T01:02:03.123456789+08:00'
  await load({ session_id: 'A', limit: 20, created_at: beforeTime, cursor: 'opaque+/=' })
  const modern = new URL(urls[0], 'http://localhost')
  assert.equal(modern.searchParams.get('cursor'), 'opaque+/=')
  assert.equal(modern.searchParams.has('before_time'), false)
  await load({ session_id: 'A', limit: 20, created_at: beforeTime })
  assert.equal(new URL(urls[1], 'http://localhost').searchParams.get('before_time'), beforeTime)
})

test('clearing a session invalidates its opaque frontier and rejects pending pages', async () => {
  const held = deferred()
  let count = 0
  const f = fixture({ messages: async () => ++count === 2 ? held.promise : ({
    data: [{ id: String(count), created_at: 'same' }], next_cursor: count === 1 ? 'old-frontier' : '',
  }) })
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  const old = f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
  f.page.handleSessionMutation({ detail: { sessionId: 'A', messagesCleared: true } })
  held.resolve({ data: [{ id: 'stale' }], next_cursor: 'stale-frontier' })
  await old
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
  assert.equal(f.calls.at(-1).cursor, undefined)
  assert.equal(f.calls.at(-1).created_at, '')
  assert.deepEqual(f.rows.map((row) => row.id), ['3'])
})

test('a failed recovery after EOF retains its complete held history until a fresh retry', async () => {
  let count = 0
  const snapshots: any[] = []
  const f = fixture({
    recover: async (query) => { snapshots.push(query); return { data: [{ id: 'reply', is_completed: true }] } },
    messages: async () => {
      if (++count === 2) throw new Error('temporary reload failure')
      return { data: [{ id: String(count), created_at: 'same' }], next_cursor: count === 1 ? '' : 'recovered-frontier' }
    },
  })
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  assert.equal(f.context.hasMoreHistory.value, false)
  f.context.currentAssistantMessageId.value = 'reply'
  f.page.recoverIncompleteMessage()
  await f.timers.shift()!()
  await flush()
  assert.equal(snapshots[0].cursor, undefined)
  assert.equal(f.context.hasMoreHistory.value, false, 'failure retains the successful EOF rather than inventing an older page')
  assert.deepEqual(f.rows.map((row) => row.id), ['1'])
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  assert.equal(f.calls.at(-1).cursor, undefined)
  assert.equal(f.calls.at(-1).created_at, '')
  assert.deepEqual(f.rows.map((row) => row.id), ['3'])
})

test('rewind full-page EOF prevents a scroll from fetching the latest page again', async () => {
  let count = 0
  const f = fixture({ messages: async () => ({
    data: Array.from({ length: 20 }, (_, i) => ({ id: `point-${i}`, role: 'user', created_at: 'same' })),
    next_cursor: ++count === 1 ? 'old-frontier' : '',
  }) })
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  await f.page.handleRewind('point-0')
  assert.equal(f.context.hasMoreHistory.value, false)
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
  assert.equal(f.calls.length, 2)
})

const numberedHistory = (first: number, last: number) => Array.from({ length: last - first + 1 }, (_, i) => ({
  id: String(first + i), role: 'user', created_at: `time-${first + i}`,
}))

for (const olderFirst of [true, false]) {
  test(`recovery replaces the history chain without accepting its old pending page: olderFirst=${olderFirst}`, async () => {
    const older = deferred(), fresh = deferred()
    let count = 0
    const f = fixture({
      recover: async () => ({ data: [{ id: 'reply', is_completed: true }] }),
      messages: async () => {
        count++
        if (count === 2) return older.promise
        if (count === 3) return fresh.promise
        return count === 1
          ? { data: numberedHistory(21, 40), next_cursor: 'old-frontier' }
          : { data: numberedHistory(1, 21), next_cursor: '' }
      },
    })
    await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
    const old = f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
    f.context.currentAssistantMessageId.value = 'reply'
    f.page.recoverIncompleteMessage()
    await f.timers.shift()!()
    await flush()
    if (olderFirst) {
      older.resolve({ data: numberedHistory(1, 20), next_cursor: '' })
      await old
      assert.equal(f.context.historyLoadingMore.value, true, 'old finally must not release the fresh request lock')
    }
    fresh.resolve({ data: numberedHistory(22, 41), next_cursor: 'fresh-frontier' })
    await flush()
    if (!olderFirst) {
      older.resolve({ data: numberedHistory(1, 20), next_cursor: '' })
      await old
    }
    assert.deepEqual(f.rows.map((row) => row.id), numberedHistory(22, 41).map((row) => row.id))
    assert.equal(f.context.hasMoreHistory.value, true)
    assert.equal(f.context.historyLoadingMore.value, false)
    await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
    assert.equal(f.calls.at(-1).cursor, 'fresh-frontier')
    assert.deepEqual([...new Set(f.rows.map((row) => Number(row.id)))].sort((a, b) => a - b),
      Array.from({ length: 41 }, (_, i) => i + 1), 'the message at the moved page boundary is not lost')
  })
}

test('a failed recovery snapshot retains the successful frontier and owns its retry lock', async () => {
  const older = deferred(), retry = deferred()
  let count = 0
  const f = fixture({
    recover: async () => ({ data: [{ id: 'reply', is_completed: true }] }),
    messages: async () => {
      count++
      if (count === 2) return older.promise
      if (count === 3) throw new Error('fresh snapshot failed')
      if (count === 4) return retry.promise
      return { data: numberedHistory(21, 40), next_cursor: 'old-frontier' }
    },
  })
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  const old = f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
  f.context.currentAssistantMessageId.value = 'reply'
  f.page.recoverIncompleteMessage()
  await f.timers.shift()!()
  await flush()
  assert.deepEqual(f.rows.map((row) => row.id), numberedHistory(21, 40).map((row) => row.id))
  assert.equal(f.context.historyLoadingMore.value, false)
  const pendingRetry = f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
  assert.equal(f.calls.at(-1).cursor, 'old-frontier')
  older.resolve({ data: numberedHistory(1, 20), next_cursor: '' })
  await old
  assert.equal(f.context.historyLoadingMore.value, true, 'a stale finalizer cannot unlock a newer retry')
  retry.resolve({ data: numberedHistory(1, 20), next_cursor: '' })
  await pendingRetry
  assert.equal(f.context.historyLoadingMore.value, false)
  assert.equal(f.rows.length, 40)
})

test('a same-visit rewind snapshot invalidates the old pending history page', async () => {
  const older = deferred()
  let count = 0
  const f = fixture({ messages: async () => {
    count++
    if (count === 2) return older.promise
    return count === 1
      ? { data: numberedHistory(21, 40), next_cursor: 'old-frontier' }
      : { data: numberedHistory(16, 35), next_cursor: 'rewind-frontier' }
  } })
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  const old = f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
  await f.page.handleRewind('35')
  older.resolve({ data: numberedHistory(1, 20), next_cursor: '' })
  await old
  assert.deepEqual(f.rows.map((row) => row.id), numberedHistory(16, 35).map((row) => row.id))
  assert.equal(f.context.hasMoreHistory.value, true)
  assert.equal(f.context.historyLoadingMore.value, false)
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
  assert.equal(f.calls.at(-1).cursor, 'rewind-frontier')
})

test('a failed rewind snapshot releases the replacement lock while preserving its held prefix frontier', async () => {
  const older = deferred()
  let count = 0
  const f = fixture({ messages: async () => {
    count++
    if (count === 2) return older.promise
    if (count === 3) throw new Error('reload failed')
    return { data: numberedHistory(21, 40), next_cursor: 'old-frontier' }
  } })
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  const old = f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
  await f.page.handleRewind('35')
  assert.equal(f.context.historyLoadingMore.value, false, 'rewind owns release after it replaces the older request')
  older.resolve({ data: numberedHistory(1, 20), next_cursor: '' })
  await old
  assert.deepEqual(f.rows.map((row) => row.id), numberedHistory(21, 34).map((row) => row.id))
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
  assert.equal(f.calls.at(-1).cursor, 'old-frontier')
})

test('a same-visit SSE completion remains valid without unlocking a newer history request', async () => {
  const stream = deferred<void>(), older = deferred()
  let count = 0
  const f = fixture({
    stream: () => stream.promise,
    messages: async () => ++count === 1 ? {
      data: [{ id: 'reply', role: 'assistant', channel: 'im', is_completed: false, created_at: 'same' }],
      next_cursor: 'older',
    } : older.promise,
  })
  const initial = f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  await flush()
  assert.equal(f.streams.length, 1)
  assert.equal(f.context.isAttachingImStream.value, true)
  const pending = f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 }, true)
  assert.equal(f.calls.length, 2, 'the valid SSE stream does not hold the page transport lock')
  stream.resolve(undefined)
  await initial
  assert.equal(f.context.isAttachingImStream.value, false, 'a history request does not invalidate the current visit SSE')
  assert.equal(f.context.historyLoadingMore.value, true, 'the old page finally cannot unlock the newer page')
  f.rows[0].is_completed = true
  older.resolve({ data: [{ id: 'earlier', created_at: 'earlier' }], next_cursor: '' })
  await pending
  assert.equal(f.context.historyLoadingMore.value, false)
})

for (const empty of [true, false]) {
  test(`fresh history preserves outgoing objects added after its request started: empty=${empty}`, async () => {
    const held = deferred()
    const f = fixture({ messages: () => held.promise })
    const pending = f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
    const user = { role: 'user', content: 'new question' }
    const assistant = { id: 'live', role: 'assistant', content: 'live answer', is_completed: false }
    f.rows.push(user, assistant)
    f.context.currentAssistantMessageId.value = 'live'
    f.context.isStreaming.value = true
    f.context.isReplying.value = true
    held.resolve({ data: empty ? [] : [{ id: 'old', role: 'user', created_at: 'old' }], next_cursor: '' })
    await pending
    assert.equal(f.rows.includes(user), true)
    assert.equal(f.rows.includes(assistant), true)
    assert.equal(f.streams.length, 0, 'history must not restart the live SSE stream')
  })
}

test('fresh history does not take ownership of already-active objects while no new chunk arrives', async () => {
  const held = deferred()
  const f = fixture({ messages: () => held.promise })
  const user = { id: 'user', role: 'user', content: 'sent question' }
  const assistant = { id: 'live', role: 'assistant', content: 'live answer', is_completed: false }
  f.rows.push(user, assistant)
  f.context.currentAssistantMessageId.value = 'live'
  f.context.isStreaming.value = true
  f.context.isReplying.value = true
  const pending = f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  held.resolve({ data: [{ id: 'old', role: 'user', created_at: 'old' }], next_cursor: '' })
  await pending
  assert.equal(f.rows.includes(user), true)
  assert.equal(f.rows.includes(assistant), true)
  assert.equal(f.streams.length, 0)
})

test('recovery fresh history preserves messages sent while its snapshot is pending', async () => {
  const fresh = deferred()
  let count = 0
  const f = fixture({
    recover: async () => ({ data: [{ id: 'reply', is_completed: true }] }),
    messages: async () => ++count === 1
      ? { data: [{ id: 'old', role: 'user', created_at: 'old' }], next_cursor: 'old-frontier' }
      : fresh.promise,
  })
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  f.context.currentAssistantMessageId.value = 'reply'
  f.page.recoverIncompleteMessage()
  await f.timers.shift()!()
  await flush()
  const user = { role: 'user', content: 'new turn' }
  const assistant = { id: 'live', role: 'assistant', content: 'live', is_completed: false }
  f.rows.push(user, assistant)
  f.context.currentAssistantMessageId.value = 'live'
  f.context.isStreaming.value = true
  fresh.resolve({ data: [{ id: 'reply', role: 'assistant', is_completed: true, created_at: 'now' }], next_cursor: 'fresh-frontier' })
  await flush()
  assert.equal(f.rows.includes(user), true)
  assert.equal(f.rows.includes(assistant), true)
  assert.equal(f.rows.some((row) => row.id === 'old'), false)
  assert.equal(f.context.hasMoreHistory.value, true)
})

test('a stream update during fresh loading transfers the existing object out of snapshot ownership', async () => {
  const held = deferred()
  const f = fixture({ messages: () => held.promise })
  const assistant = { id: 'existing', role: 'assistant', content: 'before refresh', is_completed: true }
  f.rows.push(assistant)
  const pending = f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  assistant.content = 'updated by stream'
  f.page.streamCallbacks.onMessageUpdated(assistant, {})
  held.resolve({ data: [], next_cursor: '' })
  await pending
  assert.equal(f.rows[0], assistant)
  assert.equal(f.rows[0].content, 'updated by stream')
})

test('rewind deliberately truncates write-owned tail objects rather than preserving them as a fresh merge', async () => {
  let count = 0
  const f = fixture({ messages: async () => ({
    data: [{ id: ++count === 1 ? 'point' : 'kept', role: 'user', created_at: 'same' }], next_cursor: '',
  }) })
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  const tail = { role: 'user', content: 'local tail' }
  f.rows.push(tail)
  f.page.streamCallbacks.onMessageCreated(tail)
  await f.page.handleRewind('point')
  assert.deepEqual(f.rows.map(row => row.id), ['kept'])
  f.page.streamCallbacks.onAgentQuery({}, tail)
  assert.deepEqual(f.rows.map(row => row.id), ['kept'])
})

test('known live IDs retain snapshot order before the real web normalizer awaits its business callback', async () => {
  const queue = deferred()
  const f = fixture({ realHistory: true, queue: () => queue.promise, messages: async () => ({ data: [
    { id: 'old', role: 'assistant', content: '<think>history thought</think>old answer', is_completed: true },
    { id: 'user', role: 'user', content: 'snapshot question' },
    { id: 'assistant', role: 'assistant', content: 'stale answer', is_completed: false },
    { id: 'remote', role: 'user', content: 'later remote question' },
  ], next_cursor: '' }) })
  const user = { id: 'user', role: 'user', content: 'live question' }
  const assistant = { id: 'assistant', role: 'assistant', content: 'live answer', is_completed: false }
  f.rows.push(user, assistant)
  f.context.currentAssistantMessageId.value = 'assistant'
  f.context.isStreaming.value = true
  const pending = f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  await flush()
  assert.deepEqual(f.rows.map(row => row.id), ['old', 'user', 'assistant', 'remote'])
  assert.equal(f.rows[1], user)
  assert.equal(f.rows[2], assistant)
  assert.equal(f.rows[0].thinkContent, 'history thought')
  queue.resolve({ items: [] })
  await pending
  assert.equal(f.streams.length, 0)
})

test('an old normalizer callback cannot restore removed live objects after history is cleared and loaded again', async () => {
  const oldQueue = deferred()
  let queues = 0, loads = 0
  const f = fixture({ realHistory: true, queue: async () => ++queues === 1 ? oldQueue.promise : { items: [] },
    messages: async () => ({ data: [
      { id: ++loads === 1 ? 'old-user' : 'new-user', role: 'user', content: 'snapshot question' },
      { id: loads === 1 ? 'old-assistant' : 'new-assistant', role: 'assistant', is_completed: false },
      { id: `remote-${loads}`, role: 'user' },
    ], next_cursor: '' }),
  })
  f.rows.push({ id: 'old-user', role: 'user' }, { id: 'old-assistant', role: 'assistant', is_completed: false })
  f.context.isStreaming.value = true
  f.context.currentAssistantMessageId.value = 'old-assistant'
  const old = f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  await flush()
  f.page.handleSessionMutation({ detail: { sessionId: 'A', messagesCleared: true } })
  const user = { id: 'new-user', role: 'user' }, assistant = { id: 'new-assistant', role: 'assistant', is_completed: false }
  f.rows.push(user, assistant)
  f.context.currentAssistantMessageId.value = 'new-assistant'
  await f.page.getmsgList({ session_id: 'A', created_at: '', limit: 20 })
  oldQueue.resolve({ items: [] })
  await old
  assert.deepEqual(f.rows.map(row => row.id), ['new-user', 'new-assistant', 'remote-2'])
  assert.equal(f.rows[0], user)
  assert.equal(f.rows[1], assistant)
})
