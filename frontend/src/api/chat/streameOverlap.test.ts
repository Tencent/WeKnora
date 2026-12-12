// A queued follow-up attaches via continue-stream while the previous POST may
// still be open (it waits up to 3s for the session title). An older stream
// closing or failing must not cut off the stream that replaced it.
import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createServer, type ViteDevServer } from 'vite'
import { createSSRApp } from 'vue'
import { renderToString } from 'vue/server-renderer'

type Call = {
  url: string
  options: { headers: Record<string, string>, signal: AbortSignal, onmessage: (ev: { data: string }) => void, onclose: () => void, onopen: (response: Response) => Promise<void> }
  resolve: () => void
  reject: (err: unknown) => void
}

let server: ViteDevServer
let useStream: typeof import('./streame').useStream
let transport: { calls: Call[] }
const originalStorage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
before(async () => {
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: (key: string) => key === 'weknora_token' ? 'test-token' : null,
  } })
  // Each request stays pending until the test closes or fails it.
  const mocks: Record<string, string> = {
    '@microsoft/fetch-event-source': `export const calls = [];
      export function fetchEventSource(url, options) {
        return new Promise((resolve, reject) => { calls.push({ url, options, resolve, reject }) })
      }`,
    '@/utils/index': `export const generateRandomString = () => 'test-request';`,
    '@/i18n': `export default { global: { t: key => key, locale: { value: 'zh-CN' } } };`,
  }
  server = await createServer({
    configFile: false,
    plugins: [{ name: 'stream-overlap-test', enforce: 'pre',
      resolveId(id) { if (id.startsWith('\0mock:')) return id },
      load(id) { if (id.startsWith('\0mock:')) return mocks[id.slice(6)] },
    }],
    optimizeDeps: { noDiscovery: true, entries: [] },
    resolve: { alias: [
      ...Object.keys(mocks).map(find => ({ find, replacement: '\0mock:' + find })),
      { find: '@', replacement: fileURLToPath(new URL('../../', import.meta.url)) },
    ] },
    // No file watching needed in tests (also avoids ENOSPC on hosts with few inotify watches).
    server: { middlewareMode: true, hmr: false, watch: null }, appType: 'custom',
  })
  ;({ useStream } = await server.ssrLoadModule('/src/api/chat/streame.ts'))
  transport = await server.ssrLoadModule('\0mock:@microsoft/fetch-event-source') as typeof transport
})
after(async () => {
  await server?.close()
  if (originalStorage) Object.defineProperty(globalThis, 'localStorage', originalStorage)
  else Reflect.deleteProperty(globalThis, 'localStorage')
})

async function nextCall(count: number): Promise<Call> {
  for (let i = 0; i < 100 && transport.calls.length < count; i++) await new Promise(r => setTimeout(r, 5))
  assert.equal(transport.calls.length, count, 'fetchEventSource was not called')
  return transport.calls[count - 1]
}

async function overlapping() {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const chunks: unknown[] = []
  stream.onChunk(data => chunks.push(data))
  const base = transport.calls.length
  // First question: the POST stays open after its answer, waiting for the title.
  const first = stream.startStream({ session_id: 's', query: 'q1', method: 'POST', url: '/api/v1/agent-chat' })
  const a = await nextCall(base + 1)
  // The queued follow-up attaches while that POST is still open.
  const second = stream.startStream({ session_id: 's', query: 'assistant-2', method: 'GET', url: '/api/v1/sessions/continue-stream' })
  const b = await nextCall(base + 2)
  assert.match(b.url, /continue-stream\/s\?message_id=assistant-2$/)
  return { stream, chunks, a, b, first, second }
}

test('an older stream closing does not cut the newer follow-up stream', async () => {
  const { stream, chunks, a, b, first, second } = await overlapping()
  a.options.onclose()
  a.resolve()
  await first
  assert.equal(b.options.signal.aborted, false, 'old onclose aborted the new stream')
  assert.equal(stream.isStreaming.value, true)
  b.options.onmessage({ data: JSON.stringify({ response_type: 'answer', id: 'r2', content: 'hi' }) })
  assert.equal(chunks.length, 1, 'new stream events were dropped after the old one closed')
  // The current stream closing still stops as before.
  b.options.onclose()
  b.resolve()
  await second
  assert.equal(stream.isStreaming.value, false)
  assert.equal(b.options.signal.aborted, true)
  assert.equal(stream.error.value, null)
})

test('an older stream failing does not report an error or cut the newer stream', async () => {
  const { stream, chunks, a, b, first, second } = await overlapping()
  a.reject(new Error('old connection reset'))
  await first
  assert.equal(stream.error.value, null, 'old stream error leaked into the current one')
  assert.equal(b.options.signal.aborted, false)
  b.options.onmessage({ data: JSON.stringify({ response_type: 'complete', id: 'r2' }) })
  assert.equal(chunks.length, 1)
  b.options.onclose()
  b.resolve()
  await second
})

test('the current stream failing still reports the error and stops', async () => {
  const { stream, a, b, first, second } = await overlapping()
  b.reject(new Error('current connection reset'))
  await second
  assert.match(String(stream.error.value), /current connection reset/)
  assert.equal(stream.isStreaming.value, false)
  assert.equal(b.options.signal.aborted, true)
  a.resolve()
  await first
})

test('a disconnected accepted agent POST resumes by GET without executing the query twice', async () => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const base = transport.calls.length
  const run = stream.startStream({ session_id: 'parent', query: 'spawn children', method: 'POST', url: '/api/v1/agent-chat' })
  const post = await nextCall(base + 1)
  post.options.onmessage({ data: JSON.stringify({ response_type: 'agent_query', id: 'r1', assistant_message_id: 'answer-1' }) })
  post.reject(new Error('server restarted'))
  await new Promise(r => setTimeout(r, 1050))
  const resumed = await nextCall(base + 2)
  assert.match(resumed.url, /\/sessions\/continue-stream\/parent\?message_id=answer-1$/)
  assert.equal((resumed.options as any).method, 'GET')
  assert.equal((resumed.options as any).body, null)
  assert.equal(stream.isStreaming.value, true)
  assert.equal(stream.error.value, null)
  resumed.options.onmessage({ data: JSON.stringify({ response_type: 'complete', id: 'r1' }) })
  resumed.options.onclose()
  resumed.resolve()
  await run
  assert.equal(stream.isStreaming.value, false)
})

test('stop during reconnect backoff prevents the old parent from attaching again', async () => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const base = transport.calls.length
  const run = stream.startStream({ session_id: 'parent', query: 'spawn children', method: 'POST', url: '/api/v1/agent-chat' })
  const post = await nextCall(base + 1)
  post.options.onmessage({ data: JSON.stringify({ response_type: 'agent_query', assistant_message_id: 'answer-1' }) })
  post.reject(new Error('connection reset'))
  await new Promise(r => setTimeout(r, 20))
  stream.stopStream()
  await run
  await new Promise(r => setTimeout(r, 1050))
  assert.equal(transport.calls.length, base + 1)
  assert.equal(stream.isStreaming.value, false)
  assert.equal(stream.error.value, null)
})

test('EOF without complete attaches to the original message rather than declaring completion', async () => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const base = transport.calls.length
  const run = stream.startStream({ session_id: 'parent', query: 'work', method: 'POST', url: '/api/v1/agent-chat' })
  const post = await nextCall(base + 1)
  post.options.onmessage({ data: JSON.stringify({ response_type: 'agent_query', assistant_message_id: 'answer-1' }) })
  try { post.options.onclose(); assert.fail('an incomplete EOF must request recovery') }
  catch (error) { post.reject(error) }
  await new Promise(r => setTimeout(r, 1050))
  const resumed = await nextCall(base + 2)
  assert.equal((resumed.options as any).method, 'GET')
  resumed.options.onmessage({ data: JSON.stringify({ response_type: 'complete' }) })
  resumed.options.onclose()
  resumed.resolve()
  await run
  assert.equal(stream.error.value, null)
})

test('a new stream supersedes an old reconnect without being stopped or receiving old output', async () => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const base = transport.calls.length
  const first = stream.startStream({ session_id: 'parent', query: 'old', method: 'POST', url: '/api/v1/agent-chat' })
  const post = await nextCall(base + 1)
  post.options.onmessage({ data: JSON.stringify({ response_type: 'agent_query', assistant_message_id: 'old-answer' }) })
  post.reject(new Error('server restarted'))
  await new Promise(r => setTimeout(r, 20))
  const second = stream.startStream({ session_id: 'another-session', query: 'new', method: 'POST', url: '/api/v1/agent-chat' })
  const current = await nextCall(base + 2)
  await first
  assert.equal(transport.calls.length, base + 2)
  assert.equal(current.options.signal.aborted, false)
  assert.equal(stream.isStreaming.value, true)
  assert.equal(stream.error.value, null)
  current.options.onmessage({ data: JSON.stringify({ response_type: 'complete' }) })
  current.options.onclose()
  current.resolve()
  await second
})

test('a silent broken proxy connection times out and resumes by GET; heartbeats stay out of chat', async (t) => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const chunks: unknown[] = []
  stream.onChunk(value => chunks.push(value))
  const base = transport.calls.length
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const run = stream.startStream({ session_id: 'parent', query: 'work', method: 'POST', url: '/api/v1/agent-chat' })
  const post = transport.calls[base]
  post.options.onmessage({ data: JSON.stringify({ response_type: 'agent_query', assistant_message_id: 'answer-1' }) })
  t.mock.timers.tick(20000)
  post.options.onmessage({ data: JSON.stringify({ response_type: 'heartbeat' }) })
  assert.equal(chunks.length, 1)
  t.mock.timers.tick(20000)
  assert.equal(post.options.signal.aborted, false)
  t.mock.timers.tick(10001)
  for (let i = 0; i < 20; i++) await Promise.resolve()
  assert.equal(post.options.signal.aborted, true)
  t.mock.timers.tick(1000)
  for (let i = 0; i < 20; i++) await Promise.resolve()
  const resumed = transport.calls[base + 1]
  assert.ok(resumed)
  assert.equal((resumed.options as any).method, 'GET')
  resumed.options.onmessage({ data: JSON.stringify({ response_type: 'complete' }) })
  resumed.options.onclose()
  resumed.resolve()
  await run
  assert.equal(stream.isStreaming.value, false)
  assert.equal(stream.error.value, null)
})


test('a reopened turn recovers when its replay connection drops before the first event', async () => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const chunks: unknown[] = []
  stream.onChunk(data => chunks.push(data))
  const base = transport.calls.length
  const initial = stream.startStream({ session_id: 's', query: 'question', method: 'POST', url: '/api/v1/agent-chat' })
  const post = await nextCall(base + 1)
  post.options.onmessage({ data: JSON.stringify({ response_type: 'agent_query', id: 'r1', assistant_message_id: 'a1' }) })
  post.options.onmessage({ data: JSON.stringify({ response_type: 'tool_call', id: 'r1', data: { tool_call_id: 'call-1', tool_name: 'search', arguments: {} } }) })
  post.options.onmessage({ data: JSON.stringify({ response_type: 'tool_result', id: 'r1', data: { tool_call_id: 'call-1', tool_name: 'search', success: true, output: 'found source' } }) })
  assert.equal(chunks.length, 3)
  // Route leave aborts only the browser stream. The server's turn continues.
  stream.stopStream()
  post.resolve()
  await initial
  const reopened = stream.startStream({ session_id: 's', query: 'a1', method: 'GET', url: '/api/v1/sessions/continue-stream', resume_pending_id: 'approved/a+b' })
  const replay = await nextCall(base + 2)
  await replay.options.onopen(new Response('', { status: 200 }))
  replay.reject(new Error('connection reset before first replay event'))
  await new Promise(resolve => setTimeout(resolve, 1050))
  try {
    const retry = await nextCall(base + 3)
    assert.equal(retry.url, replay.url, 'reattach must preserve its approval segment')
    assert.equal((retry.options as any).method, 'GET')
    assert.equal((retry.options as any).body, null)
    retry.options.onmessage({ data: JSON.stringify({ response_type: 'agent_query', id: 'r1', assistant_message_id: 'a1' }) })
    retry.options.onmessage({ data: JSON.stringify({ response_type: 'tool_call', id: 'r1', data: { tool_call_id: 'call-1', tool_name: 'search', arguments: {} } }) })
    retry.options.onmessage({ data: JSON.stringify({ response_type: 'tool_result', id: 'r1', data: { tool_call_id: 'call-1', tool_name: 'search', success: true, output: 'found source' } }) })
    retry.options.onmessage({ data: JSON.stringify({ response_type: 'answer', id: 'r1', content: 'continued answer' }) })
    retry.options.onmessage({ data: JSON.stringify({ response_type: 'complete', id: 'r1' }) })
    retry.resolve()
    await reopened
    assert.equal(stream.error.value, null)
    assert.equal(transport.calls.length, base + 3, 'recovery must not repeat the question POST')
    assert.equal(chunks.length, 8)
  } finally { stream.stopStream(); transport.calls.at(-1)?.resolve(); await reopened }
})


test('a reopened stream with no first event times out and keeps its approval segment', async (t) => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const base = transport.calls.length
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const run = stream.startStream({ session_id: 's', query: 'a1', method: 'GET', url: '/api/v1/sessions/continue-stream', resume_pending_id: 'pending-1' })
  const replay = transport.calls[base]
  await replay.options.onopen(new Response('', { status: 200 }))
  t.mock.timers.tick(30001)
  for (let i = 0; i < 20; i++) await Promise.resolve()
  assert.equal(replay.options.signal.aborted, true)
  t.mock.timers.tick(1000)
  for (let i = 0; i < 20; i++) await Promise.resolve()
  const retry = transport.calls[base + 1]
  assert.ok(retry)
  assert.equal(retry.url, replay.url)
  retry.options.onmessage({ data: JSON.stringify({ response_type: 'complete' }) })
  retry.resolve()
  await run
  assert.equal(stream.error.value, null)
})

test('an unavailable replay buffer still reports its initial HTTP error', async () => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const base = transport.calls.length
  const run = stream.startStream({ session_id: 's', query: 'missing', method: 'GET', url: '/api/v1/sessions/continue-stream' })
  const replay = await nextCall(base + 1)
  await assert.rejects(replay.options.onopen(new Response('', { status: 404 })), /HTTP 404/)
  replay.reject(new Error('HTTP 404'))
  await run
  assert.equal(transport.calls.length, base + 1)
  assert.match(String(stream.error.value), /HTTP 404/)
  assert.equal(stream.isStreaming.value, false)
})

test('draining a suspended stream delivers its title after complete and waits for EOF', async () => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const base = transport.calls.length
  const events: Array<string | undefined> = []
  stream.onChunk(data => events.push(data.response_type))
  const run = stream.startStream({ session_id: 's', query: 'q', method: 'POST', url: '/api/v1/agent-chat' })
  const post = await nextCall(base + 1)
  const drained = stream.drainStream(5000)
  for (const response_type of ['complete', 'session_title']) {
    post.options.onmessage({ data: JSON.stringify({ response_type }) })
  }
  assert.equal(post.options.signal.aborted, false)
  post.options.onclose()
  post.resolve()
  assert.equal(await drained, true)
  await run
  assert.deepEqual(events, ['complete', 'session_title'])
})

test('a failed draining POST leaves reconnecting to the pending-specific GET', async () => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const base = transport.calls.length
  const run = stream.startStream({ session_id: 's', query: 'q', method: 'POST', url: '/api/v1/agent-chat' })
  const post = await nextCall(base + 1)
  post.options.onmessage({ data: JSON.stringify({ response_type: 'agent_query', assistant_message_id: 'm' }) })
  const drained = stream.drainStream(5000)
  post.reject(new Error('connection reset'))
  assert.equal(await drained, false)
  await run
  assert.equal(transport.calls.length, base + 1)
})

test('a heartbeat cannot extend the grace period for a suspended stream', async t => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const base = transport.calls.length
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const run = stream.startStream({ session_id: 's', query: 'q', method: 'POST', url: '/api/v1/agent-chat' })
  const post = transport.calls[base]
  const drained = stream.drainStream(5000)
  t.mock.timers.tick(4900)
  post.options.onmessage({ data: JSON.stringify({ response_type: 'heartbeat' }) })
  t.mock.timers.tick(100)
  assert.equal(await drained, false)
  stream.stopStream()
  post.resolve()
  await run
})

test('the owner of a resumed prompt sees both a missing handshake and a partial replay failure', async t => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  t.mock.timers.enable({ apis: ['setTimeout'] })
  for (const opened of [false, true]) {
    const base = transport.calls.length
    const run = stream.startStream({ session_id: 's', query: 'm', method: 'GET',
      url: '/api/v1/sessions/continue-stream', resume_pending_id: 'p' }, { retryOnDisconnect: false })
    const replay = transport.calls[base]
    if (opened) {
      await replay.options.onopen(new Response('', { status: 200 }))
      replay.options.onmessage({ data: JSON.stringify({ response_type: 'agent_query', assistant_message_id: 'm' }) })
      replay.reject(new Error('partial replay'))
    } else {
      t.mock.timers.tick(30000)
    }
    await run
    assert.match(String(stream.error.value), opened ? /partial replay/ : /timed out/)
    assert.equal(replay.options.signal.aborted, true)
    assert.equal(transport.calls.length, base + 1)
  }
})

test('the visitor resume GET keeps its signed identity and reports premature EOF to its owner', async () => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const base = transport.calls.length
  const run = stream.startStream({
    method: 'GET', url: '/api/v1/embed/channel/continue-stream', session_id: 's', query: 'm',
    resume_pending_id: 'p/1', embed_token: 'visitor', embed_session_sig: 'signed', embed_visitor_id: 'v',
  }, { retryOnDisconnect: false })
  const get = transport.calls[base]
  try {
    assert.match(get.url, /embed\/channel\/continue-stream\/s\?message_id=m&resume_pending_id=p%2F1$/)
    assert.equal(get.options.headers.Authorization, 'Embed visitor')
    assert.equal(get.options.headers['X-Embed-Session'], 'signed')
    assert.equal(get.options.headers['X-Embed-Visitor'], 'v')
    assert.equal(get.options.headers['X-Tenant-ID'], undefined)
    await get.options.onopen(new Response('', { status: 200 }))
    get.options.onmessage({ data: JSON.stringify({ response_type: 'agent_query', assistant_message_id: 'm' }) })
    assert.throws(() => get.options.onclose(), /closed before/)
    get.reject(new Error('stream closed before completion'))
    await run
    assert.match(String(stream.error.value), /closed before/)
    assert.equal(transport.calls.length, base + 1)
  } finally { stream.stopStream(); get.resolve(); await run }
})

test('a visitor resume GET requires both the visitor token and the signed session', async () => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const base = transport.calls.length
  for (const credentials of [{ embed_token: '', embed_session_sig: 'signed' }, { embed_token: 'visitor', embed_session_sig: '' }]) {
    await stream.startStream({ method: 'GET', url: '/api/v1/embed/channel/continue-stream', session_id: 's',
      query: 'm', resume_pending_id: 'p', ...credentials }, { retryOnDisconnect: false })
    assert.equal(transport.calls.length, base)
    assert.ok(stream.error.value)
  }
})

test('a silent visitor replay yields to signed recovery after its last heartbeat', async t => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const base = transport.calls.length
  const run = stream.startStream({ method: 'GET', url: '/api/v1/embed/channel/continue-stream', session_id: 's',
    query: 'm', resume_pending_id: 'p', embed_token: 'visitor', embed_session_sig: 'signed' }, { retryOnDisconnect: false })
  const get = transport.calls[base]
  await get.options.onopen(new Response('', { status: 200 }))
  get.options.onmessage({ data: JSON.stringify({ response_type: 'agent_query', assistant_message_id: 'm' }) })
  t.mock.timers.tick(25_000)
  get.options.onmessage({ data: JSON.stringify({ response_type: 'heartbeat' }) })
  t.mock.timers.tick(25_000)
  assert.equal(get.options.signal.aborted, false)
  t.mock.timers.tick(5000)
  await run
  assert.match(String(stream.error.value), /timed out/)
  assert.equal(transport.calls.length, base + 1)
})

test('an embed POST closed before its terminal event asks for a history check when the answer arrives', async () => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const base = transport.calls.length
  const run = stream.startStream({ method: 'POST', url: '/api/v1/embed/channel/agent-chat', session_id: 's',
    query: 'stock?', embed_token: 'visitor', embed_session_sig: 'signed' })
  const post = transport.calls[base]
  post.options.onmessage({ data: JSON.stringify({ response_type: 'agent_query', assistant_message_id: 'm' }) })
  post.options.onclose()
  post.resolve()
  await run
  assert.equal(await stream.drainStream(5000), false)
})
