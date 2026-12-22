import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createServer, type ViteDevServer } from 'vite'
import { createSSRApp } from 'vue'
import { renderToString } from 'vue/server-renderer'

let server: ViteDevServer
let useStream: typeof import('./streame').useStream
let transport: {
  requests: Array<{ url: string; options: { body: string; headers: Record<string, string> } }>
  statuses: number[]
}
const originalStorage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
before(async () => {
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: (key: string) => key === 'weknora_token' ? 'test-token' : null,
  } })
  const mocks: Record<string, string> = {
    '@microsoft/fetch-event-source': `
      export const requests = [];
      export const statuses = [];
      export async function fetchEventSource(url, options) {
        requests.push({ url, options });
        const status = statuses.shift();
        if (status === undefined) return;
        const headers = { 'Content-Type': status === 200 ? 'text/event-stream' : 'application/json' };
        try {
          await options.onopen(new Response(null, { status, headers }));
        } catch (error) {
          options.onerror(error);
        }
      }
    `,
    '@/utils/index': `export const generateRandomString = () => 'test-request';`,
    '@/i18n': `export default { global: { t: key => key, locale: { value: 'zh-CN' } } };`,
  }
  server = await createServer({
    configFile: false,
    plugins: [{ name: 'stream-request-test', enforce: 'pre',
      resolveId(id) { if (id.startsWith('\0mock:')) return id },
      load(id) { if (id.startsWith('\0mock:')) return mocks[id.slice(6)] },
    }],
    optimizeDeps: { noDiscovery: true, entries: [] },
    resolve: { alias: [
      ...Object.keys(mocks).map(find => ({ find, replacement: '\0mock:' + find })),
      { find: '@', replacement: fileURLToPath(new URL('../../', import.meta.url)) },
    ] },
    server: { middlewareMode: true, hmr: false }, appType: 'custom',
  })
  ;({ useStream } = await server.ssrLoadModule('/src/api/chat/streame.ts'))
  transport = await server.ssrLoadModule('\0mock:@microsoft/fetch-event-source') as typeof transport
})
after(async () => {
  await server?.close()
  if (originalStorage) Object.defineProperty(globalThis, 'localStorage', originalStorage)
  else Reflect.deleteProperty(globalThis, 'localStorage')
})

test('approval reattach identifies the resumed segment without changing ordinary replay', async () => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  try {
    for (const pendingId of [undefined, 'pending/a+b']) {
      await stream.startStream({
        session_id: 'session', query: 'message', method: 'GET',
        url: '/api/v1/sessions/continue-stream', resume_pending_id: pendingId,
      })
      assert.equal(stream.error.value, null)
      const request = transport.requests.at(-1)!
      assert.equal(request.url, '/api/v1/sessions/continue-stream/session?message_id=message' +
        (pendingId ? '&resume_pending_id=pending%2Fa%2Bb' : ''))
    }
  } finally { stream.stopStream() }
})

for (const effort of [undefined, '', 'off', 'auto', 'high', 'max']) {
  test(`SSE body carries only explicit reasoning overrides: ${effort}`, async () => {
    let stream!: ReturnType<typeof useStream>
    await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
    try {
      await stream.startStream({
        session_id: 'session', query: 'question', method: 'POST', url: '/api/v1/agent-chat',
        reasoning_effort: effort,
      })
      assert.equal(stream.error.value, null)
      const body = JSON.parse(transport.requests.at(-1)!.options.body)
      assert.equal(body.reasoning_effort, effort || undefined)
      assert.equal(Object.hasOwn(body, 'reasoning_effort'), !!effort)
    } finally { stream.stopStream() }
  })
}

for (const selected of [true, false, undefined]) {
  test(`SSE HTTP body preserves browser selection ${selected} alongside other tools`, async () => {
    let stream!: ReturnType<typeof useStream>
    await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
    try {
      await stream.startStream({
        session_id: 'new-session', query: '查一下腾讯股价', method: 'POST', url: '/api/v1/agent-chat',
        agent_enabled: true, local_browser_enabled: selected, web_search_enabled: true,
        mcp_service_ids: ['mcp-1'], skill_names: ['report'],
      })
      assert.equal(stream.error.value, null)
      const request = transport.requests.at(-1)!
      assert.equal(request.url, '/api/v1/agent-chat/new-session')
      const body = JSON.parse(request.options.body)
      assert.equal(body.local_browser_enabled, selected)
      assert.equal(Object.hasOwn(body, 'local_browser_enabled'), selected !== undefined)
      assert.equal(body.web_search_enabled, true)
      assert.deepEqual(body.mcp_service_ids, ['mcp-1'])
      assert.deepEqual(body.skill_names, ['report'])
      assert.equal(stream.lastStreamRequest.value?.body?.local_browser_enabled, selected)
    } finally { stream.stopStream() }
  })
}

test('SSE body carries an agent-only page context', async () => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  try {
    await stream.startStream({
      session_id: 'session', query: 'Check', method: 'POST', url: '/api/v1/agent-chat',
      agent_enabled: true, page_context: { agent_id: 'agent-a' },
    })
    assert.equal(stream.error.value, null)
    const body = JSON.parse(transport.requests.at(-1)!.options.body)
    assert.deepEqual(body.page_context, { agent_id: 'agent-a' })
    assert.equal(body.assistant_scope, undefined)
  } finally { stream.stopStream() }
})

for (const replayStatus of [200, 401]) {
  test(`embedded SSE accepts only a successful handshake after a 401 (replay ${replayStatus})`, async () => {
    let stream!: ReturnType<typeof useStream>
    await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
    const requestOffset = transport.requests.length
    const rejectedTokens: Array<string | undefined> = []
    const acceptedTokens: string[] = []
    transport.statuses.push(401, replayStatus)
    try {
      await stream.startStream({
        session_id: 'session', query: 'question', method: 'POST', url: '/api/v1/embed/channel/agent-chat',
        embed_token: 'ems_snapshot', embed_session_sig: 'signed-session',
        get_embed_token: async (rejectedToken) => {
          rejectedTokens.push(rejectedToken)
          return rejectedToken ? 'ems_renewed' : 'ems_expired'
        },
        on_embed_accepted: (token) => acceptedTokens.push(token),
      })

      assert.deepEqual(rejectedTokens, [undefined, 'ems_expired'])
      const requests = transport.requests.slice(requestOffset)
      assert.deepEqual(requests.map(({ options }) => options.headers.Authorization), ['Embed ems_expired', 'Embed ems_renewed'])
      assert.deepEqual(requests.map(({ options }) => options.headers['X-Embed-Session']), ['signed-session', 'signed-session'])
      assert.deepEqual(requests.map(({ url }) => url), Array(2).fill('/api/v1/embed/channel/agent-chat/session'))
      assert.deepEqual(acceptedTokens, replayStatus === 200 ? ['ems_renewed'] : [])
      assert.equal(stream.error.value, replayStatus === 200 ? null : 'HTTP 401')
    } finally {
      transport.statuses.length = 0
      stream.stopStream()
    }
  })
}

test('a canceled embedded preflight does not open a stream when its token arrives', async () => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const requestOffset = transport.requests.length
  const acceptedTokens: string[] = []
  let signalTokenRequested!: () => void
  let resolveToken!: (token: string) => void
  const tokenRequested = new Promise<void>((resolve) => { signalTokenRequested = resolve })
  const pendingToken = new Promise<string>((resolve) => { resolveToken = resolve })

  const pendingStream = stream.startStream({
    session_id: 'session', query: 'question', method: 'POST', url: '/api/v1/embed/channel/agent-chat',
    embed_token: 'ems_snapshot',
    get_embed_token: () => {
      signalTokenRequested()
      return pendingToken
    },
    on_embed_accepted: (token) => acceptedTokens.push(token),
  })
  await Promise.race([tokenRequested, pendingStream])
  stream.stopStream()
  resolveToken('ems_renewed')
  await pendingStream

  assert.equal(transport.requests.length, requestOffset)
  assert.deepEqual(acceptedTokens, [])
  assert.equal(stream.error.value, null)
})

test('embedded preflight failure with a plain axios error shows the server message', async () => {
  let stream!: ReturnType<typeof useStream>
  await renderToString(createSSRApp({ setup() { stream = useStream(); return () => null } }))
  const requestOffset = transport.requests.length
  try {
    await stream.startStream({
      session_id: 'session', query: 'question', method: 'POST', url: '/api/v1/embed/channel/agent-chat',
      embed_token: 'ems_expired',
      get_embed_token: () => Promise.reject({ status: 503, message: 'embed channel disabled' }),
    })
    assert.equal(transport.requests.length, requestOffset)
    assert.equal(stream.error.value, 'embed channel disabled')
  } finally {
    stream.stopStream()
  }
})
