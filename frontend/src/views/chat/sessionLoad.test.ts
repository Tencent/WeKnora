import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { computed, ref } from 'vue'
import { historyHasMoreAfterAttempt } from '../../utils/historyPagination'
import { agentChatRoute, type AgentChatCheck, type AgentChatIdentity } from '../../utils/agentQuickUse'

// Exercise the page's actual load and route handlers with deferred transports.
const source = readFileSync(new URL('./index.vue', import.meta.url), 'utf8').replace(/\r\n/g, '\n')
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
    suggestions?: (id: string, params: unknown, signal: AbortSignal) => Promise<any>
    embedded?: boolean
    stream?: () => Promise<void>
    quickChatKb?: string
    knowledgeBase?: (id: string) => Promise<any>
    disabledAgentIds?: string[]
    agentQuery?: Record<string, string>
    checkAgent?: (identity: AgentChatIdentity) => Promise<AgentChatCheck>
    files?: (query: string, kb: string) => Promise<any>
    tags?: (kb: string, params: any) => Promise<any>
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
    errors: any[] = []
  const context: Record<string, any> = {
    ref,
    computed,
    historyHasMoreAfterAttempt,
    session_id: ref('A'),
    route: { params: { chatid: 'A' }, query: options.agentQuery },
    agentEntry: ref(null),
    agentChatRoute,
    checkAgentEntry: options.checkAgent,
    isAgentStreamAgentId: (_id: string, mode: boolean) => mode,
    props: { embeddedMode: options.embedded ?? false },
    firstQuery: ref(''),
    sessionLoadFailed: ref(false),
    retryingSessionLoad: ref(false),
    usemenuStore: { firstChatDrafts: new Map() },
    cloneSettings: structuredClone,
    batchQueryKnowledge: options.files,
    validateKnowledgeTags: options.tags,
    uploadTemporaryAttachment: async (_id: string, file: { name: string }) => ({ data: { id: file.name, status: 'completed' } }),
    fileToBase64: async () => 'data:image/png;base64,AA==',
    quickChatEntry: ref(null),
    quickChatContext: () => 'test-workspace',
    chatResources: { disabledOwnAgentIds: options.disabledAgentIds ?? [], ensureAgents: async () => {} },
    getKnowledgeBaseById: options.knowledgeBase ?? (async (id: string) => ({ data: { id, name: 'Selected KB' } })),
    isKbModelReady: () => true,
    BUILTIN_QUICK_ANSWER_ID: 'builtin-quick-answer',
    nextTick: (fn: () => void) => fn(),
    inputFieldRef: ref(null),
    getSuggestedQuestions: options.suggestions ?? (async () => ({ data: { questions: [] } })),
    prepareForNewOutgoingMessage() {},
    scrollToBottom() {},
    messagesList: rows,
    steerQueue: ref([]),
    getSession: async (id: string) => {
      const response = options.session ? await options.session(id) : { data: { id, last_request_state: id } }
      if (id === 'A' && options.quickChatKb && response?.data) {
        response.data.initial_knowledge_base_id = options.quickChatKb
      }
      return response
    },
    fetchMessageList: async (query: any) => {
      calls.push({ ...query })
      return options.messages ? options.messages(query) : { data: [] }
    },
    listSteerSession: options.queue ?? (async () => ({ items: [] })),
    useSettingsStoreInstance: {
      settings: { selectedKnowledgeBases: [], selectedFiles: [], selectedAgentSourceTenantId: null as string | null },
      selectedAgentId: '',
      get selectedAgentSourceTenantId() { return this.settings.selectedAgentSourceTenantId ?? null },
      set selectedAgentSourceTenantId(value: string | null) { this.settings.selectedAgentSourceTenantId = value },
      isAgentStreamMode: false,
      selectAgent(id: string, source: string | null) {
        this.selectedAgentId = id
        this.selectedAgentSourceTenantId = source
        this.settings.selectedKnowledgeBases = []
        this.settings.selectedFiles = []
      },
      toggleAgent(mode: boolean) { this.isAgentStreamMode = mode },
      getSuggestedQuestionsParams() { return {} },
      getSelectedKnowledgeBases() { return this.settings.selectedKnowledgeBases },
      hydrateSessionInputState(state: any, ...options: any[]) {
        hydrated.push([state, ...options])
        this.settings.selectedKnowledgeBases = state?.knowledge_base_ids ?? []
        this.selectedAgentId = state?.agent_id ?? ''
        this.settings.selectedAgentSourceTenantId = state?.agent_source_tenant_id ? String(state.agent_source_tenant_id) : null
      },
      restoreDefaultsIfSnapshotted() {},
      snapshotAsDefaultsIfNeeded() {},
      updateConversationModels() {},
    },
    debouncedFetchSuggestions() {},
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
  const after = block('    onAfterMsgList: async () => {', '    onAgentQuery: ')
    .replace('    onAfterMsgList: ', 'const afterHistory = ')
    .replace(/,\s*$/, ';\n')
  const code =
    block('const suggestedQuestions = ref([]);', "// The suggestion's source") +
    block('const currentSession = ref(null);', 'const isAutomationSession = ') +
    block('async function refreshQuickChatScope(', 'const inputFieldRef = ref();') +
    block('const hydrateSteerQueue = ', 'const {\n    findLastMessage,') +
    block('watch([() => route.params]', 'const scrollFollow = ') +
    block('const getmsgList = ', '// 发送消息') +
    after +
    block('const handleSessionMutation = ', 'onBeforeMount(') +
    block('const sendMsg = ', '// Quietly recover') +
    block('const clearData = ', '</script>') +
    '\nreturn { suggestedQuestions, suggestedQuestionsLoading, fetchSuggestedQuestionsIfNeeded, currentSession, loadSessionAndHydrate, getmsgList, afterHistory, hydrateSteerQueue, handleSessionMutation, sendMsg, retryQuickChatScope, validateQuickChatBeforeSend, validateAgentBeforeSend, retryAgentEntry, enterLoadedSession, retrySessionEntry, clearData };'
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
    change: (id: string, query?: Record<string, string>) => {
      context.route.params.chatid = id
      context.route.query = query
      return change([{ chatid: id }])
    },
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

test('embedded detail skips global settings', async () => {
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
  assert.equal(f.streams.length, 0)
  await f.page.sendMsg('B draft')
  assert.deepEqual(f.streams.map(row => [row.session_id, row.query]), [['B', 'B draft']])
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

test('a verified quick chat sends only its initial KB and yields to persisted session state', async () => {
  let lastRequestState: any
  const f = fixture({
    quickChatKb: 'scoped-kb',
    session: async (id) => ({ data: { id, last_request_state: lastRequestState } }),
    stream: async () => { lastRequestState = { knowledge_base_ids: ['scoped-kb'] } },
  })
  f.context.firstQuery.value = 'unrelated draft'
  f.context.useSettingsStoreInstance.settings.selectedKnowledgeBases = ['stale-kb']
  await f.page.loadSessionAndHydrate('A')
  assert.deepEqual(f.hydrated[0][0].knowledge_base_ids, ['scoped-kb'])
  assert.equal(await f.page.validateQuickChatBeforeSend(), true)
  await f.page.sendMsg('First question')
  assert.deepEqual(f.streams.map(row => [row.knowledge_base_ids, row.agent_id]), [
    [['scoped-kb'], 'builtin-quick-answer'],
  ])
  assert.equal(f.context.quickChatEntry.value, null)
})

test('failure to verify a restored shared KB never sends an unscoped first question', async () => {
  const f = fixture({
    quickChatKb: 'revoked-kb',
    session: async (id) => ({ data: { id } }),
    knowledgeBase: async () => { throw { status: 403 } },
  })
  await f.page.loadSessionAndHydrate('A')
  assert.deepEqual(f.hydrated[0][0].knowledge_base_ids, [])
  assert.equal(f.context.quickChatEntry.value.error, 'knowledgeList.quickChat.unavailable')
  assert.equal(await f.page.validateQuickChatBeforeSend(), false)
  await f.page.sendMsg('First question')
  assert.deepEqual(f.streams, [])
})

test('first-question validation stops a revoked or deselected scope and retry restores it', async () => {
  let allowed = true
  const f = fixture({
    quickChatKb: 'shared-kb',
    session: async (id) => ({ data: { id } }),
    knowledgeBase: async (id) => {
      if (!allowed) throw { status: 404 }
      return { data: { id, name: 'Shared KB' } }
    },
  })
  await f.page.loadSessionAndHydrate('A')
  allowed = false
  assert.equal(await f.page.validateQuickChatBeforeSend(), false)
  await f.page.sendMsg('First question')
  assert.equal(f.streams.length, 0)
  allowed = true
  f.context.useSettingsStoreInstance.settings.selectedKnowledgeBases = []
  assert.equal(await f.page.validateQuickChatBeforeSend(), false)
  assert.equal(f.context.quickChatEntry.value.error, 'knowledgeList.quickChat.sourceRequired')
  await f.page.retryQuickChatScope()
  assert.equal(await f.page.validateQuickChatBeforeSend(), true)
  await f.page.sendMsg('First question')
  assert.deepEqual(f.streams[0].knowledge_base_ids, ['shared-kb'])
})

test('a pending quick-chat permission check cannot update a different conversation', async () => {
  const held = deferred()
  const f = fixture({
    quickChatKb: 'held-kb',
    session: async (id) => ({ data: { id, last_request_state: id === 'B' ? { knowledge_base_ids: ['other-kb'] } : undefined } }),
    knowledgeBase: () => held.promise,
  })
  const old = f.page.loadSessionAndHydrate('A')
  await flush()
  await f.change('B')
  held.resolve({ data: { id: 'held-kb' } })
  await old
  assert.equal(f.page.currentSession.value.id, 'B')
  assert.deepEqual(f.context.useSettingsStoreInstance.getSelectedKnowledgeBases(), ['other-kb'])
  assert.equal(f.context.quickChatEntry.value, null)
})

test('a fresh tab uses server state and leaves completed conversations on their last request', async () => {
  const getServerSession = async (id: string) => ({ data: {
    id,
    initial_knowledge_base_id: 'shared-kb',
    last_request_state: id === 'B' ? { agent_id: 'later-agent', knowledge_base_ids: ['later-kb'] } : undefined,
  } })
  const firstTab = fixture({ session: getServerSession })
  const freshTab = fixture({ session: getServerSession })
  await firstTab.page.loadSessionAndHydrate('A')
  await freshTab.page.loadSessionAndHydrate('A')
  assert.ok(!freshTab.context.sessionStorage)
  assert.deepEqual(freshTab.hydrated[0][0].knowledge_base_ids, ['shared-kb'])
  await freshTab.change('B')
  assert.equal(freshTab.context.quickChatEntry.value, null)
  assert.deepEqual(freshTab.hydrated.at(-1)[0].knowledge_base_ids, ['later-kb'])
})

test('disabled Quick Answer blocks a first turn without changing its initial selection', async () => {
  const disabled = ['builtin-quick-answer']
  const f = fixture({
    quickChatKb: 'shared-kb',
    session: async id => ({ data: { id } }),
    disabledAgentIds: disabled,
  })
  await f.page.loadSessionAndHydrate('A')
  assert.deepEqual(f.hydrated[0][0].knowledge_base_ids, ['shared-kb'])
  assert.equal(f.context.quickChatEntry.value.error, 'knowledgeList.quickChat.agentDisabled')
  assert.equal(await f.page.validateQuickChatBeforeSend(), false)
  await f.page.sendMsg('Do not send')
  assert.equal(f.streams.length, 0)

  disabled.length = 0
  await f.page.retryQuickChatScope()
  assert.equal(await f.page.validateQuickChatBeforeSend(), true)
  await f.page.sendMsg('Send after re-enable')
  assert.deepEqual(f.streams.map(row => [row.agent_id, row.knowledge_base_ids]), [['builtin-quick-answer', ['shared-kb']]])
})

test('a changed agent or broadened KB list cannot pass an initial Quick Answer send', async () => {
  const f = fixture({ quickChatKb: 'shared-kb', session: async id => ({ data: { id } }) })
  await f.page.loadSessionAndHydrate('A')
  const store = f.context.useSettingsStoreInstance
  store.settings.selectedKnowledgeBases = ['shared-kb', 'fallback-kb']
  assert.equal(await f.page.validateQuickChatBeforeSend(), false)
  await f.page.retryQuickChatScope()
  store.selectedAgentId = 'builtin-smart-reasoning'
  assert.equal(await f.page.validateQuickChatBeforeSend(), false)
  assert.deepEqual(f.streams, [])
})


test('ordinary first draft survives detail failure, a route switch and retry', async () => {
  let canLoadDraftSession = false
  const f = fixture({
    session: async id => {
      if (id === 'A' && !canLoadDraftSession) throw new Error('details temporarily unavailable')
      return { data: { id, last_request_state: id === 'B' ? {} : undefined } }
    },
  })
  const draft = {
    query: 'Question kept after detail failure',
    modelId: 'chosen-model',
    mentionedItems: [{ id: 'file-1', type: 'file', kb_id: 'kb-1', name: 'reference.md' }],
    imageFiles: [{ name: 'draft-image.png' }],
    attachmentFiles: [{ name: 'notes.txt', file: { name: 'draft-doc' }, size: 9 }],
    questionOrigin: { source: 'suggested_question' },
    settings: { selectedKnowledgeBases: ['kb-1'], selectedFiles: ['file-1'] },
  }
  const drafts = f.context.usemenuStore.firstChatDrafts
  drafts.set('A', draft)

  await f.page.loadSessionAndHydrate('A')
  f.page.enterLoadedSession('A')
  assert.equal(f.context.sessionLoadFailed.value, true)
  assert.equal(drafts.get('A'), draft)
  await f.change('B')
  assert.equal(f.context.sessionLoadFailed.value, false)
  assert.equal(drafts.get('A'), draft)
  assert.equal(f.streams.length, 0)
  await f.change('A')
  assert.equal(f.context.sessionLoadFailed.value, true)
  assert.equal(f.streams.length, 0)

  canLoadDraftSession = true
  await f.page.retrySessionEntry()
  await flush()
  assert.equal(f.context.sessionLoadFailed.value, false)
  assert.equal(drafts.has('A'), false)
  assert.equal(f.streams.length, 1)
  const sent = f.streams[0]
  assert.equal(sent.session_id, 'A')
  assert.equal(sent.query, draft.query)
  assert.equal(sent.summary_model_id, draft.modelId)
  assert.deepEqual(sent.knowledge_base_ids, ['kb-1'])
  assert.deepEqual(sent.knowledge_ids, ['file-1'])
  assert.deepEqual(sent.mentioned_items, draft.mentionedItems)
  assert.deepEqual(sent.attachment_ids, ['draft-doc', 'draft-image.png'])
  assert.deepEqual(sent.question_origin, draft.questionOrigin)
})

test('first Quick Answer only admits files and tags still belonging to the bound KB', async () => {
  let fileOwner = 'other-kb'
  let tagId = 'scoped-tag'
  const f = fixture({
    quickChatKb: 'scoped-kb',
    session: async id => ({ data: { id } }),
    files: async (query, kb) => {
      assert.equal(kb, 'scoped-kb')
      assert.deepEqual(new URLSearchParams(query).getAll('ids'), ['scoped-file'])
      return { data: [{ id: 'scoped-file', knowledge_base_id: fileOwner }] }
    },
    tags: async (kb, ids) => {
      assert.equal(kb, 'scoped-kb')
      assert.deepEqual(ids, ['scoped-tag'])
      return { data: ids.includes(tagId) }
    },
  })
  await f.page.loadSessionAndHydrate('A')
  const settings = f.context.useSettingsStoreInstance.settings
  settings.selectedFiles = ['scoped-file']
  settings.selectedTags = [{ id: 'scoped-tag', kbId: 'scoped-kb', name: 'Scope tag' }]
  assert.equal(await f.page.validateQuickChatBeforeSend(), false)
  assert.equal(f.context.quickChatEntry.value.error, 'knowledgeList.quickChat.referenceOutsideScope')

  fileOwner = 'scoped-kb'
  tagId = 'different-tag'
  assert.equal(await f.page.validateQuickChatBeforeSend(), false)
  assert.equal(f.context.quickChatEntry.value.error, 'knowledgeList.quickChat.referenceOutsideScope')

  assert.deepEqual(settings.selectedFiles, ['scoped-file'])
  assert.equal(settings.selectedTags[0].id, 'scoped-tag')
  tagId = 'scoped-tag'
  assert.equal(await f.page.validateQuickChatBeforeSend(), true)
  assert.equal(f.context.quickChatEntry.value.error, '')
})


test('first-question tag validation deduplicates batches and preserves the draft for retry', async () => {
  const ids = Array.from({ length: 101 }, (_, i) => `tag-${i}`)
  const batches: string[][] = []
  let offline = true
  const f = fixture({
    quickChatKb: 'kb',
    session: async id => ({ data: { id } }),
    tags: async (_kb, selected) => {
      batches.push(selected)
      if (offline && selected.includes('tag-100')) throw new Error('unavailable')
      return { data: true }
    },
  })
  await f.page.loadSessionAndHydrate('A')
  const settings = f.context.useSettingsStoreInstance.settings
  const tags = [...ids, ids[0]].map(id => ({ id, kbId: 'kb', name: id }))
  settings.selectedTags = tags
  f.context.firstQuery.value = 'draft question'
  assert.equal(await f.page.validateQuickChatBeforeSend(), false)
  assert.deepEqual(batches, [ids.slice(0, 100), ids.slice(100)])
  assert.equal(f.context.quickChatEntry.value.error, 'knowledgeList.quickChat.retry')
  assert.equal(f.context.firstQuery.value, 'draft question')
  assert.deepEqual(settings.selectedTags, tags)
  offline = false
  assert.equal(await f.page.validateQuickChatBeforeSend(), true)
})

test('quick use hydrates the exact shared source and replaces it when opening a local Agent', async () => {
  const accepted = new Set<string>()
  const checked: Array<[string, string | null]> = []
  const f = fixture({
    session: async id => ({ data: { id, last_request_state: accepted.has(id) ? { agent_id: 'same-id' } : undefined } }),
    stream: async () => { accepted.add(accepted.size ? 'B' : 'A') },
    agentQuery: { agent_id: 'same-id', source_tenant_id: '42' },
    checkAgent: async identity => {
      checked.push([identity.id, identity.sourceTenantId])
      return { agent: { id: identity.id, config: { agent_mode: 'smart-reasoning' } } as any }
    },
  })
  await f.page.loadSessionAndHydrate('A')
  assert.equal(await f.page.validateAgentBeforeSend(), true)
  await f.page.sendMsg('shared question')
  await f.change('B', { agent_id: 'same-id' })
  assert.equal(await f.page.validateAgentBeforeSend(), true)
  await f.page.sendMsg('own question')
  assert.deepEqual(checked, [['same-id', '42'], ['same-id', '42'], ['same-id', null], ['same-id', null]])
  assert.deepEqual(f.streams.map(row => [row.agent_id, row.agent_source_tenant_id, row.url, row.knowledge_base_ids]), [
    ['same-id', '42', '/api/v1/agent-chat', []],
    ['same-id', undefined, '/api/v1/agent-chat', []],
  ])
})

test('revoked quick-use Agent keeps its identity and requires validation before sending again', async () => {
  let allowed = true
  const f = fixture({
    session: async id => ({ data: { id } }),
    agentQuery: { agent_id: 'chosen-agent', source_tenant_id: '42' },
    checkAgent: async ({ id }) => allowed
      ? { agent: { id, config: { agent_mode: 'smart-reasoning' } } as any }
      : { problem: 'unavailable' },
  })
  await f.page.loadSessionAndHydrate('A')
  allowed = false
  assert.equal(await f.page.validateAgentBeforeSend(), false)
  assert.equal(f.context.agentEntry.value.error, 'agent.quickUse.unavailable')
  assert.equal(f.context.useSettingsStoreInstance.selectedAgentSourceTenantId, '42')
  await f.page.sendMsg('held draft')
  assert.equal(f.streams.length, 0)
  allowed = true
  await f.page.retryAgentEntry()
  assert.equal(await f.page.validateAgentBeforeSend(), true)
  await f.page.sendMsg('held draft')
  assert.deepEqual(f.streams.map(row => [row.query, row.agent_id, row.agent_source_tenant_id]), [
    ['held draft', 'chosen-agent', '42'],
  ])
})


test('sidebar re-open restores the persisted initial Agent without a route query', async () => {
  const checked: Array<[string, string | null]> = []
  const f = fixture({
    session: async id => ({ data: { id, initial_agent: { agent_id: 'shared', agent_source_tenant_id: 42 } } }),
    checkAgent: async identity => {
      checked.push([identity.id, identity.sourceTenantId])
      return { agent: { id: identity.id, config: { agent_mode: 'smart-reasoning' } } as any }
    },
  })
  await f.page.loadSessionAndHydrate('A')
  assert.deepEqual(checked, [['shared', '42']])
  assert.equal(await f.page.validateAgentBeforeSend(), true)
  await f.page.sendMsg('first question from sidebar')
  assert.deepEqual(f.streams.map(row => [row.agent_id, row.agent_source_tenant_id]), [['shared', '42']])
})

test('persisted request source wins over initial scope, query hints and previous defaults', async () => {
  const f = fixture({
    agentQuery: { agent_id: 'shared', source_tenant_id: '41' },
    session: async id => ({ data: {
      id,
      initial_agent: { agent_id: 'shared', agent_source_tenant_id: 41 },
      last_request_state: { agent_id: 'shared', agent_source_tenant_id: id === 'C' ? 0 : 42 },
    } }),
  })
  await f.page.loadSessionAndHydrate('A')
  assert.equal(f.context.useSettingsStoreInstance.selectedAgentSourceTenantId, '42')
  await f.change('B')
  assert.equal(f.context.useSettingsStoreInstance.selectedAgentSourceTenantId, '42')
  await f.change('C', { agent_id: 'shared', source_tenant_id: '42' })
  assert.equal(f.context.useSettingsStoreInstance.selectedAgentSourceTenantId, null)
})

test('switching to a shared session clears recommendations and rejects late and manual refreshes', async () => {
  const late = deferred()
  const signals: AbortSignal[] = []
  const f = fixture({
    session: async id => ({ data: { id, last_request_state: { agent_id: 'same', agent_source_tenant_id: id === 'B' ? 42 : 0 } } }),
    suggestions: async (_id, _params, signal) => {
      signals.push(signal)
      return signals.length === 1 ? { data: { questions: ['old'] } } : late.promise
    },
  })
  await f.page.loadSessionAndHydrate('A')
  await f.page.fetchSuggestedQuestionsIfNeeded()
  assert.deepEqual(f.page.suggestedQuestions.value, ['old'])
  const pending = f.page.fetchSuggestedQuestionsIfNeeded()
  await f.change('B')
  assert.equal(signals[1].aborted, true)
  assert.deepEqual(f.page.suggestedQuestions.value, [])
  late.resolve({ data: { questions: ['late'] } })
  await pending
  assert.match(source, /@click="fetchSuggestedQuestionsIfNeeded"/)
  await f.page.fetchSuggestedQuestionsIfNeeded()
  assert.equal(signals.length, 2)
  assert.deepEqual(f.page.suggestedQuestions.value, [])
  assert.equal(f.page.suggestedQuestionsLoading.value, false)
})

test('refresh respects a shared initial Agent and an unavailable KB before falling back to local suggestions', async () => {
  let calls = 0
  const f = fixture({ suggestions: async () => ({ data: { questions: [++calls] } }) })
  await f.page.loadSessionAndHydrate('A')
  f.context.useSettingsStoreInstance.selectedAgentId = 'local'
  f.context.agentEntry.value = { id: 'same', sourceTenantId: '42' }
  await f.page.fetchSuggestedQuestionsIfNeeded()
  f.context.agentEntry.value = null
  f.context.quickChatEntry.value = { id: 'kb', knowledgeBase: null, error: 'unavailable' }
  await f.page.fetchSuggestedQuestionsIfNeeded()
  assert.equal(calls, 0)
  f.context.quickChatEntry.value = null
  await f.page.fetchSuggestedQuestionsIfNeeded()
  assert.deepEqual(f.page.suggestedQuestions.value, [1])
})
