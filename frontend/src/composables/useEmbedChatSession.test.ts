import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import { fixture, flush } from '../test-utils/vueFixture'
import * as historyPagination from '../utils/historyPagination'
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

function setup(t: TestContext, load: (session: string) => Promise<Row[]> = async () => []) {
  const f = fixture(t)
  const i18n = { useI18n: () => ({ t: (key: string) => key }) }
  const handler = f.evaluate(readFileSync(new URL('./useChatStreamHandler.ts', import.meta.url), 'utf8'), {
    vue, 'vue-i18n': i18n, '@/utils/assistantDataChange': f.dataChange,
    '@/utils/finalArtifactContent': finalContent, '@/utils/rag-pipeline-history': history,
    '@/utils/messageTimestamp': timestamps, '@/utils/steerStreamFork': steering,
    '@/utils/thinkBlocks': thinkBlocks, '@/views/chat/components/hostApproval': hostApproval,
  })
  const requests: string[][] = [], stops: string[][] = [], errors: string[] = []
  const sessionId = vue.ref('session-1')
  let receive!: (data: Row) => void
  let follow!: (pendingId: string) => void
  const attached = vue.ref(false)
  const chat = f.evaluate(readFileSync(new URL('./useEmbedChatSession.ts', import.meta.url), 'utf8'), {
    vue: { ...vue, provide(key: symbol, value: typeof follow) {
      if (key === suspendedRun.resumeSuspendedRunKey) follow = value
    } },
    'vue-i18n': i18n, '@/composables/useChatStreamHandler': handler,
    '@/utils/historyPagination': historyPagination, '@/utils/suspendedRun': suspendedRun,
    '@/utils/steerStreamFork': steering,
    '@/utils/embedContext': embedContext, '@/utils/embedFile': {}, '@/utils/embedToast': { embedToast: (s: string) => errors.push(s) },
    '@/composables/useStickyBottomOnResize': { useStickyBottomOnResize() {} },
    '@/api/chat/streame': { useStream: () => ({
      onChunk: (callback: typeof receive) => { receive = callback }, error: vue.ref(''), isStreaming: attached,
      startStream: async () => { attached.value = true }, stopStream: () => { attached.value = false },
    }) },
    '@/api/embed': {
      getEmbedMessageList: async (channel: string, token: string, sid: string, _limit: number, _before: string, sig: string) => {
        requests.push([channel, token, sid, sig])
        return { data: await load(sid) }
      },
      stopEmbedSession: async (...args: string[]) => { stops.push(args) },
      postEmbedMessageSent() {}, postEmbedMessageReceived() {}, relayEmbedWebhookEvent() {},
    },
  })
  let session!: ReturnType<typeof useEmbedChatSession>
  const mounted = f.mount(vue.defineComponent({ setup() {
    session = chat.useEmbedChatSession({
      sessionId, sessionSig: vue.ref('signature'), visitorId: vue.ref('visitor'), channelId: 'channel',
      token: vue.ref('token'), agentId: 'agent', kbIds: [],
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
  return { session, sessionId, requests, stops, errors, ask, deliver, follow, close: mounted.close }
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

test('a prompt answered before the old stream completes follows the signed history to the next prompt', async t => {
  const parked = (id: string) => saved({
    is_completed: false, run_state: 'awaiting_input', pending_prompt: { id, kind: 'ask_user', tool_call_id: id, created_at: '2026-10-12T04:02:00Z' },
  })
  const completed = saved({
    is_completed: true, content: '120 units', prompt_history: ['p1', 'p2'].map(id => ({
      id, kind: 'ask_user', status: 'answered', response: { text: 'yes' }, created_at: '2026-10-12T04:02:00Z',
    })),
  })
  const rows = [[], [parked('p1')], [parked('p2')], [completed]]
  const f = setup(t, async () => rows.shift()!)
  await f.ask(true)
  assert.equal(f.session.messagesList.at(-1)!.id, 'steer-cont-s1')
  f.follow('p1')
  f.follow('p1')
  f.deliver({ response_type: 'complete' })
  assert.equal(f.session.isReplying.value, true)
  t.mock.timers.tick(1000)
  await flush()
  assert.equal(f.session.isReplying.value, true, 'old awaiting_input must not settle the resumed run')
  t.mock.timers.tick(2000)
  await flush()
  assert.equal(f.session.isReplying.value, false)
  assert.equal((f.session.messagesList.at(-1)?.pending_prompt as Row)?.id, 'p2')
  f.follow('p2')
  t.mock.timers.tick(1000)
  await flush()
  assert.equal(f.session.messagesList.at(-1)?.content, '120 units')
  assert.equal(f.session.isReplying.value, false)
  assert.deepEqual(f.requests, Array(4).fill(['channel', 'token', 'session-1', 'signature']))
  f.follow('p1')
  f.follow('p2')
  t.mock.timers.tick(2000)
  await flush()
  assert.equal(f.requests.length, 4)
  assert.deepEqual(f.stops, [])
})

for (const cancel of ['switch', 'stop', 'unmount', 'send'] as const) {
  test(`a late signed history poll is ignored after ${cancel}`, async t => {
    let reply!: (value: Row[]) => void
    let count = 0
    const f = setup(t, async sid => {
      if (sid === 'session-2') return page(1, 'new')
      if (++count === 1) return []
      return new Promise(resolve => { reply = resolve })
    })
    await f.ask()
    f.follow('p1')
    t.mock.timers.tick(1000)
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

test('an expired signed history handle releases the composer and retains the visible conversation', async t => {
  let count = 0
  const f = setup(t, async () => {
    if (++count === 1) return []
    throw { $httpStatus: 403 }
  })
  await f.ask()
  f.follow('p1')
  t.mock.timers.tick(1000)
  await flush()
  t.mock.timers.tick(10000)
  await flush()
  assert.equal(count, 2)
  assert.equal(f.session.isReplying.value, false)
  assert.ok(f.session.messagesList.some(m => m.id === 'a1'))
  assert.equal(f.errors.length, 1)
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

test('an open poll for the first prompt cannot finish a newer follow on the same assistant turn', async t => {
  let reply!: (rows: Row[]) => void
  let count = 0
  const f = setup(t, async () => {
    if (++count === 1) return []
    if (count === 2) return new Promise(resolve => { reply = resolve })
    return [saved({ is_completed: true, content: 'answer to p2' })]
  })
  await f.ask()
  f.follow('p1')
  t.mock.timers.tick(1000)
  await flush()
  const assistant = f.session.messagesList.at(-1)!
  ;(assistant.agentEventStream as Row[]).push({ type: 'agent_prompt_required', pending_id: 'p2' })
  f.follow('p2')
  reply([saved({ is_completed: true, content: 'obsolete p1' })])
  await flush()
  assert.equal(f.session.isReplying.value, true)
  t.mock.timers.tick(1000)
  await flush()
  assert.equal(assistant.content, 'answer to p2')
  assert.equal(f.session.isReplying.value, false)
})

test('a transient history failure can recover and a later suspension settles even without prompt metadata', async t => {
  const responses = [
    () => Promise.resolve([]),
    () => Promise.reject({ $httpStatus: 503 }),
    () => Promise.resolve([saved({ is_completed: false })]),
    () => Promise.resolve([saved({ is_completed: false, run_state: 'awaiting_input' })]),
  ]
  const f = setup(t, () => responses.shift()!())
  await f.ask()
  f.follow('p1')
  for (const elapsed of [1000, 2000, 2000]) {
    assert.equal(f.session.isReplying.value, true)
    t.mock.timers.tick(elapsed)
    await flush()
  }
  assert.equal(f.session.isReplying.value, false)
  assert.equal(f.session.messagesList.at(-1)?.run_state, 'awaiting_input')
  assert.deepEqual(f.errors, [])
})
