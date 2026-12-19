import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import { fixture, flush } from '../test-utils/vueFixture'
import * as historyPagination from '../utils/historyPagination'
import * as embedSessionHistory from '../utils/embedSessionHistory'
import * as suspendedRun from '../utils/suspendedRun'
import * as embedContext from '../utils/embedContext'
import * as finalContent from '../utils/finalArtifactContent'
import * as history from '../utils/rag-pipeline-history'
import * as timestamps from '../utils/messageTimestamp'
import * as steering from '../utils/steerStreamFork'
import * as thinkBlocks from '../utils/thinkBlocks'
import * as hostApproval from '../views/chat/components/hostApproval'
import type { useEmbedChatSession } from './useEmbedChatSession'

const page = (count: number, prefix: string) => Array.from({ length: count }, (_, index) => ({
  id: `${prefix}-${index}`, role: index % 2 === 0 ? 'user' : 'assistant',
  content: `${prefix} message ${index}`, created_at: `2026-10-12T04:${String(index).padStart(2, '0')}:00Z`,
}))

type Row = Record<string, unknown>

function setup(t: TestContext, load: (session: string, before?: string) => Promise<Row[]> = async () => []) {
  const f = fixture(t)
  const i18n = { useI18n: () => ({ t: (key: string) => key }) }
  const handler = f.evaluate(readFileSync(new URL('./useChatStreamHandler.ts', import.meta.url), 'utf8'), {
    vue, 'vue-i18n': i18n, '@/utils/assistantDataChange': f.dataChange,
    '@/utils/finalArtifactContent': finalContent, '@/utils/rag-pipeline-history': history,
    '@/utils/messageTimestamp': timestamps, '@/utils/steerStreamFork': steering,
    '@/utils/thinkBlocks': thinkBlocks, '@/views/chat/components/hostApproval': hostApproval,
  })
  const requests: string[][] = [], stops: string[][] = [], errors: string[] = []
  const streams: Row[] = [], received: string[] = [], webhooks: string[] = [], titles: string[] = []
  const sessionId = vue.ref('session-1'), token = vue.ref('token')
  const error = vue.ref<string | null>(null)
  let resolveDrain: ((clean: boolean) => void) | undefined
  let resolveStream: (() => void) | undefined
  let receive!: (data: Row) => void
  let follow!: (pendingId: string) => void
  const attached = vue.ref(false)
  const end = (failure: string | null = null) => {
    error.value = failure
    attached.value = false
    resolveDrain?.(!failure)
    resolveStream?.()
    resolveDrain = undefined
    resolveStream = undefined
  }
  const chat = f.evaluate(readFileSync(new URL('./useEmbedChatSession.ts', import.meta.url), 'utf8'), {
    vue: { ...vue, provide(key: symbol, value: typeof follow) {
      if (key === suspendedRun.resumeSuspendedRunKey) follow = value
    } },
    'vue-i18n': i18n, '@/composables/useChatStreamHandler': handler,
    '@/utils/embedSessionHistory': embedSessionHistory,
    '@/utils/historyPagination': historyPagination, '@/utils/suspendedRun': suspendedRun,
    '@/utils/steerStreamFork': steering,
    '@/utils/embedContext': embedContext, '@/utils/embedFile': {}, '@/utils/embedToast': { embedToast: (s: string) => errors.push(s) },
    '@/composables/useStickyBottomOnResize': { useStickyBottomOnResize() {} },
    '@/api/chat/streame': { useStream: () => ({
      onChunk: (callback: typeof receive) => { receive = callback }, error, isStreaming: attached,
      drainStream: () => attached.value ? new Promise<boolean>(resolve => { resolveDrain = resolve }) : Promise.resolve(!error.value),
      startStream: async (request: Row, behavior?: { retryOnDisconnect: boolean }) => {
        error.value = null
        attached.value = true
        streams.push({ ...request, ...behavior })
        if (request.method === 'GET') await new Promise<void>(resolve => { resolveStream = resolve })
      },
      stopStream: () => { if (attached.value) end() },
    }) },
    '@/api/embed': {
      getEmbedMessageList: async (channel: string, token: string, sid: string, _limit: number, before: string | undefined, sig: string) => {
        requests.push([channel, token, sid, sig])
        return { data: await load(sid, before) }
      },
      stopEmbedSession: async (...args: string[]) => { stops.push(args) },
      postEmbedMessageSent() {},
      postEmbedMessageReceived(_channel: string, _sid: string, content: string) { received.push(content) },
      relayEmbedWebhookEvent(_channel: string, _token: string, _sid: string, _sig: string, event: Row) {
        if (event.type === 'message_received') webhooks.push(String(event.content))
      },
    },
  })
  let session!: ReturnType<typeof useEmbedChatSession>
  const mounted = f.mount(vue.defineComponent({ setup() {
    session = chat.useEmbedChatSession({
      sessionId, sessionSig: vue.ref('signature'), visitorId: vue.ref('visitor'), channelId: 'channel',
      token, agentId: 'agent', kbIds: [], onSessionTitle: (title: string) => titles.push(title),
    })
    return {}
  } }))
  const deliver = (data: Row) => { if (attached.value) receive({ id: 'r1', ...data }) }
  const ask = async (steer = false) => {
    await flush()
    await session.sendMsg('Which warehouse?')
    deliver({ response_type: 'agent_query', assistant_message_id: 'a1' })
    if (steer) deliver({
      response_type: 'user_message_injected', created_at: '2026-10-12T04:01:00Z',
      data: { steer_id: 's1', user_message_id: 'u1', content: 'Check Shanghai' },
    })
    deliver({ response_type: 'agent_prompt_required', data: { pending_id: 'p1', kind: 'ask_user', tool_call_id: 'ask' } })
    deliver({ response_type: 'run_suspended', data: { pending_id: 'p1' } })
  }
  const resume = (pendingId: string, callId: string) => {
    deliver({ response_type: 'agent_query', assistant_message_id: 'a1', data: { resume_pending_id: pendingId, resume_tool_call_id: callId } })
    deliver({ response_type: 'run_resumed', data: { pending_id: pendingId } })
  }
  return { session, sessionId, requests, stops, errors, streams, received, webhooks, titles, token, ask, deliver, resume, follow, end, close: mounted.close }
}

test('embedded history remains retryable after a transient page failure', async t => {
  const responses = [
    () => Promise.resolve(page(20, 'latest')), () => Promise.reject(new Error('temporary network failure')),
    () => Promise.resolve(page(19, 'older')),
  ]
  const { session, requests } = setup(t, () => responses.shift()!())
  session.scrollContainer.value = { scrollTop: 0, scrollHeight: 400, clientHeight: 200 } as HTMLElement
  await flush()
  for (let count = 1; count <= 2; count++) {
    assert.equal(requests.length, count)
    session.scrollContainer.value!.scrollTop = 0
    session.handleScroll()
    t.mock.timers.tick(500)
    await flush()
  }
  assert.equal(requests.length, 3)
})

test('getUserQuery strips injected host context from the preceding user message', t => {
  const { session } = setup(t)
  const rawContent = '[Host context]\nuserId: 21\npage: /ai-agent\n\n我的userId是多少'
  session.messagesList.push({ id: 'u-0', role: 'user', content: rawContent, created_at: '2026-11-04T04:00:00Z' })
  assert.equal(session.getUserQuery(1), '我的userId是多少')
  assert.equal(session.getUserQuery(0), '')
})

const saved = (fields: Row) => ({
  id: 'a1', request_id: 'r1', role: 'assistant', created_at: '2026-10-12T04:00:00Z', ...fields,
})

test('answering a suspended question follows its signed stream and immediately renders the next hot question', async t => {
  const f = setup(t)
  await f.ask(true)
  assert.equal(f.session.messagesList.at(-1)!.id, 'steer-cont-s1')
  f.follow('p1')
  f.follow('p1')
  f.deliver({ response_type: 'complete', data: { suspended: { pending_id: 'p1' }, final_content: 'Shanghai warehouse: ' } })
  f.deliver({ response_type: 'session_title', content: 'Stock' })
  assert.deepEqual(f.titles, ['Stock'])
  assert.deepEqual(f.received, [])
  assert.equal(f.streams.length, 1)
  f.token.value = 'refreshed'
  f.end()
  await flush()
  assert.deepEqual(f.streams[1], {
    session_id: 'session-1', query: 'a1', method: 'GET', url: '/api/v1/embed/channel/continue-stream',
    resume_pending_id: 'p1', embed_token: 'refreshed', embed_session_sig: 'signature', embed_visitor_id: 'visitor',
    retryOnDisconnect: false,
  })
  f.resume('p1', 'ask')
  f.deliver({ response_type: 'agent_prompt_required', data: { kind: 'ask_user', pending_id: 'p2', tool_call_id: 'sku' } })
  const stream = f.session.messagesList.at(-1)?.agentEventStream as Row[]
  assert.ok(stream.some(e => e.pending_id === 'p2' && !e.resolved))
  // The card receives resumed:false: it stays on this same GET and consumes the live resolution.
  f.deliver({ response_type: 'agent_prompt_resolved', data: { pending_id: 'p2', answered: true } })
  for (const content of ['120 ', 'units']) f.deliver({ response_type: 'answer', content, data: { event_id: 'result' } })
  assert.equal(f.session.messagesList.at(-1)?.content, 'Shanghai warehouse: 120 units')
  assert.deepEqual(f.received, [])
  f.deliver({ response_type: 'complete', data: { final_content: 'Shanghai warehouse: 120 units' } })
  f.deliver({ response_type: 'complete' })
  f.end()
  await flush()
  assert.deepEqual(f.received, ['Shanghai warehouse: 120 units'])
  assert.deepEqual(f.webhooks, f.received)
  assert.equal(f.streams.length, 2)
  assert.equal(f.requests.length, 1, 'healthy follow does not poll history')
})

test('a second suspension on the same message opens its own segment after the first one drains', async t => {
  const f = setup(t)
  await f.ask()
  f.follow('p1')
  f.end()
  await flush()
  f.resume('p1', 'ask')
  f.deliver({ response_type: 'agent_prompt_required', data: { kind: 'ask_user', pending_id: 'p2', tool_call_id: 'sku' } })
  f.deliver({ response_type: 'run_suspended', data: { pending_id: 'p2' } })
  f.follow('p2')
  f.deliver({ response_type: 'complete', data: { final_content: 'Which SKU?' } })
  f.end()
  await flush()
  f.resume('p2', 'sku')
  f.deliver({ response_type: 'complete', data: { final_content: '120 units' } })
  f.end()
  await flush()
  f.follow('p1')
  f.follow('p2')
  assert.deepEqual(f.streams.map(s => s.resume_pending_id), [undefined, 'p1', 'p2'])
  assert.deepEqual(f.received, ['120 units'])
  assert.deepEqual(f.webhooks, f.received)
})

for (const cancel of ['switch', 'stop', 'unmount', 'send'] as const) {
  test(`a late signed history recovery is ignored after ${cancel}`, async t => {
    let reply!: (value: Row[]) => void
    let count = 0
    const f = setup(t, async sid => {
      if (sid === 'session-2') return page(1, 'new')
      if (++count === 1) return []
      return new Promise(resolve => { reply = resolve })
    })
    await f.ask()
    f.follow('p1')
    f.end('connection lost')
    await flush()
    assert.equal(count, 2)
    if (cancel === 'switch') f.sessionId.value = 'session-2'
    if (cancel === 'stop') f.session.handleStopGeneration()
    if (cancel === 'unmount') f.close()
    if (cancel === 'send') await f.session.sendMsg('new turn')
    await flush()
    reply([saved({ is_completed: true, content: 'obsolete result' })])
    await flush()
    t.mock.timers.tick(5000)
    assert.equal(count, 2)
    assert.ok(!f.session.messagesList.some(m => m.content === 'obsolete result'))
    if (cancel === 'switch') assert.equal(f.session.messagesList[0].id, 'new-0')
    if (cancel === 'stop') assert.deepEqual(f.stops, [['channel', 'token', 'session-1', 'a1', 'signature']])
    if (cancel === 'send') assert.equal(f.session.isReplying.value, true)
  })
}

test('an answer for a different message leaves the active embed stream attached', async t => {
  const f = setup(t)
  await f.ask()
  f.session.messagesList.unshift({ role: 'assistant', id: 'older', agentEventStream: [
    { type: 'agent_prompt_required', pending_id: 'old' },
  ] })
  f.follow('old')
  f.deliver({ response_type: 'complete' })
  assert.equal(f.session.isReplying.value, false)
  t.mock.timers.tick(2000)
  await flush()
  assert.equal(f.requests.length, 1)
})

test('a final signed history result after a broken connection updates the widget and notifies the host once', async t => {
  const responses = [[], [saved({ is_completed: true, content: '120 units' })]]
  const f = setup(t, async () => responses.shift()!)
  await f.ask()
  f.follow('p1')
  f.end('connection lost')
  await flush()
  assert.deepEqual(f.requests.at(-1), ['channel', 'token', 'session-1', 'signature'])
  assert.equal(f.session.messagesList.at(-1)?.content, '120 units')
  assert.deepEqual(f.received, ['120 units'])
  assert.deepEqual(f.webhooks, f.received)
  assert.equal(f.streams.length, 1)
})

for (const cancel of ['switch', 'unmount', 'stop'] as const) {
  test(`a late resume response after ${cancel} cannot restart the original embed turn`, async t => {
    const f = setup(t)
    await f.ask(true)
    if (cancel === 'switch') f.sessionId.value = 'session-2'
    if (cancel === 'unmount') f.close()
    if (cancel === 'stop') f.session.handleStopGeneration()
    // A card's resolve POST can settle after its view or generation is gone.
    f.follow('p1')
    t.mock.timers.tick(2000)
    await flush()
    assert.equal(f.requests.length, cancel === 'switch' ? 2 : 1)
  })
}

test('missing prompt details do not settle a resumed run, and a later actionable prompt does not notify the host', async t => {
  const pending = { id: 'p2', kind: 'ask_user', tool_call_id: 'sku', status: 'suspended', request: { question: 'Which SKU?' } }
  const responses = [[], [saved({ run_state: 'awaiting_input', is_completed: false })],
    [saved({ run_state: 'awaiting_input', is_completed: false, pending_prompt: pending, content: 'checking...' })]]
  const f = setup(t, async () => responses.shift()!)
  await f.ask()
  f.follow('p1')
  f.end('connection lost')
  await flush()
  assert.equal(f.session.isReplying.value, true)
  assert.equal(f.streams.at(-1)?.resume_pending_id, 'p1')
  f.end('HTTP 409')
  await flush()
  assert.equal(f.session.isReplying.value, false)
  assert.equal((f.session.messagesList.at(-1)?.pending_prompt as Row).id, 'p2')
  assert.deepEqual(f.received, [])
  assert.deepEqual(f.webhooks, [])
})

test('a failed signed handle releases the composer with an error and no host notification', async t => {
  let count = 0
  const f = setup(t, async () => {
    if (++count === 1) return []
    throw { response: { status: 403 } }
  })
  await f.ask()
  f.follow('p1')
  f.end('connection lost')
  await flush()
  assert.equal(f.requests.length, 2)
  assert.equal(f.session.isReplying.value, false)
  assert.ok(f.session.messagesList.some(m => m.id === 'a1'))
  assert.equal(f.errors.length, 1)
  assert.deepEqual(f.received, [])
})

test('a broken old stream can recover from signed history and resume streaming without a duplicate callback', async t => {
  const responses = [[], [saved({ is_completed: false })], [saved({ is_completed: true, content: '120 units' })]]
  const f = setup(t, async () => responses.shift()!)
  await f.ask()
  f.follow('p1')
  f.end('connection lost')
  await flush()
  f.resume('p1', 'ask')
  f.deliver({ response_type: 'complete', data: { final_content: '120 units' } })
  f.end()
  await flush()
  assert.deepEqual(f.received, ['120 units'])
  assert.deepEqual(f.webhooks, f.received)
  assert.equal(f.requests.length, 3)
})

test('a completed initial reply still notifies its host without following a prompt', async t => {
  const f = setup(t)
  await flush()
  await f.session.sendMsg('Check Shanghai')
  f.deliver({ response_type: 'agent_query', assistant_message_id: 'a1' })
  f.deliver({ response_type: 'complete', data: { final_content: '120 units' } })
  assert.deepEqual(f.received, ['120 units'])
  assert.deepEqual(f.webhooks, f.received)
})

test('a completion arriving while the visitor switches chats cannot notify the new host session', async t => {
  const f = setup(t)
  await f.ask()
  f.follow('p1')
  f.end()
  await flush()
  f.resume('p1', 'ask')
  f.sessionId.value = 'session-2'
  f.deliver({ response_type: 'complete', data: { final_content: 'old reply' } })
  await flush()
  assert.deepEqual(f.received, [])
  assert.deepEqual(f.webhooks, [])
})

test('a long visitor turn survives an unavailable SSE and exposes its next hot question through signed history', async t => {
  let clock = Date.now()
  t.mock.method(Date, 'now', () => clock)
  let rows: Row[] = []
  const f = setup(t, async () => rows)
  await f.ask()
  f.follow('p1')
  f.end()
  await flush()
  assert.equal(f.streams.at(-1)?.resume_pending_id, 'p1')

  const p1 = { id: 'p1', kind: 'ask_user', tool_call_id: 'ask', status: 'answered', response: { text: 'Shanghai' } }
  rows = [saved({ is_completed: false, prompt_history: [p1] })]
  clock += 31_000
  f.end('HTTP 409')
  await flush()
  assert.equal(f.session.isReplying.value, true)
  const p2 = { id: 'p2', kind: 'ask_user', tool_call_id: 'sku', status: 'pending', request: { question: 'Which SKU?' } }
  rows = [saved({ is_completed: false, content: 'Checking inventory', prompt_history: [p1, p2] })]
  t.mock.timers.tick(2_000)
  await flush()
  const events = f.session.messagesList.at(-1)?.agentEventStream as Row[]
  assert.ok(events.some(e => e.pending_id === 'p2' && !e.resolved), 'the hot question must be visible before suspension')
  assert.equal(f.session.isReplying.value, true)
  assert.deepEqual(f.received, [])
  // Visitor answers P2 during its hot wait (resumed:false), so P1's follow still owns the final reply.
  rows = [saved({ is_completed: true, content: '120 units', prompt_history: [p1, { ...p2, status: 'answered' }] })]
  t.mock.timers.tick(2_000)
  await flush()
  assert.equal(f.session.messagesList.at(-1)?.content, '120 units')
  assert.equal(f.session.isReplying.value, false)
  assert.deepEqual(f.received, ['120 units'])
  assert.deepEqual(f.webhooks, f.received)
  assert.deepEqual(f.errors, [])
  assert.ok(f.requests.every(([channel, token, sid, sig]) =>
    channel === 'channel' && token === 'token' && sid === 'session-1' && sig === 'signature'))
})

test('an obsolete buffered segment rejected by the server resolves to the already saved final answer', async t => {
  const responses = [[], [saved({ is_completed: true, content: 'Saved final answer' })]]
  const f = setup(t, async () => responses.shift()!)
  await f.ask()
  f.follow('p1')
  f.deliver({ response_type: 'complete', data: { suspended: { pending_id: 'p1' }, final_content: 'Partial answer' } })
  f.end()
  await flush()
  f.end('HTTP 409')
  await flush()
  assert.deepEqual(f.received, ['Saved final answer'])
  assert.deepEqual(f.webhooks, f.received)
  assert.equal(f.session.messagesList.at(-1)?.content, 'Saved final answer')
  assert.deepEqual(f.errors, [])
})

test('a failed visitor stream keeps tracking through a transient read but releases after signed history exhausts all pages', async t => {
  let clock = Date.now()
  t.mock.method(Date, 'now', () => clock)
  const cursors: Array<string | undefined> = []
  const otherMessages = page(20, 'other')
  const f = setup(t, async (_sid, before) => {
    cursors.push(before)
    if (cursors.length === 1) return []
    if (cursors.length === 2) throw { $httpStatus: 503 }
    return before ? [] : otherMessages
  })
  await f.ask()
  f.follow('p1')
  f.end()
  await flush()
  clock += 31_000
  f.end('HTTP 404')
  await flush()
  assert.equal(f.session.isReplying.value, true)
  assert.deepEqual(f.errors, [])

  t.mock.timers.tick(2_000)
  await flush()
  assert.deepEqual(cursors.slice(2), [undefined, otherMessages[0].created_at])
  assert.equal(f.session.isReplying.value, false)
  assert.equal(f.errors.length, 1)
  assert.deepEqual(f.received, [])
  assert.deepEqual(f.webhooks, [])
  t.mock.timers.tick(2_000)
  await flush()
  assert.equal(cursors.length, 4, 'a missing persisted turn stops history recovery')
})
