import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import ts from 'typescript'
import { ref } from 'vue'

const source = readFileSync(new URL('./useSandboxTerminal.ts', import.meta.url), 'utf8')
const compiled = ts.transpileModule(source.replace('import.meta.env.BASE_URL', "'/'"), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText
const flush = () => new Promise(resolve => setImmediate(resolve))

function fixture(initialError: unknown) {
  let failure = initialError
  const requests: string[] = []
  const sockets: string[] = []
  class Socket {
    static OPEN = 1
    readyState = 0
    constructor(url: string) { sockets.push(url) }
    close() {}
  }
  const exports: any = {}
  runInNewContext(compiled, {
    exports,
    require(name: string) {
      if (name === 'vue') return { ref, onUnmounted() {} }
      if (name === '@/utils/request') return { post: async (url: string) => {
        requests.push(url)
        if (failure) throw failure
        return { success: true, data: { ticket: 'retry-ticket' } }
      } }
      if (name === '@/utils/sandboxPtyId') return { readStoredPtyId: () => null, writeStoredPtyId() {} }
      throw new Error(`Unexpected import ${name}`)
    },
    window: { location: { protocol: 'https:', host: 'example.com' } },
    WebSocket: Socket, TextEncoder, URLSearchParams, setTimeout, clearTimeout, setInterval, clearInterval,
  })
  const terminal = exports.useSandboxTerminal(ref('session-1'), ref('agent-1'))
  return { terminal, requests, sockets, recover: () => { failure = null } }
}

function rejected(status: number) {
  // request.ts attaches the real status non-enumerably; JSON status may differ.
  return Object.defineProperty({ message: 'ticket rejected', status: 200 }, '$httpStatus', { value: status })
}

for (const status of [401, 403, 404]) {
  test(`ticket HTTP ${status} stops automatic retries but permits an explicit retry`, async (t) => {
    t.mock.timers.enable({ apis: ['setTimeout', 'setInterval'] })
    const f = fixture(rejected(status))
    t.after(() => f.terminal.dispose())
    f.terminal.connect()
    await flush()
    assert.equal(f.terminal.status.value, status === 404 ? 'error' : 'unauthorized')
    for (let i = 0; i < 3; i++) { t.mock.timers.tick(60000); await flush() }
    assert.equal(f.requests.length, 1)
    assert.deepEqual(f.sockets, [])
    f.recover()
    f.terminal.connect({ provision: false })
    await flush()
    assert.equal(f.requests.length, 2)
    assert.equal(f.sockets.length, 1)
    const url = new URL(f.sockets[0])
    assert.equal(url.searchParams.get('ticket'), 'retry-ticket')
    assert.equal(url.searchParams.has('provision'), false)
  })
}

for (const error of [rejected(500), rejected(429), new Error('network disconnected')]) {
  test(`temporary ticket failure (${String((error as any).$httpStatus ?? 'network')}) still reconnects`, async (t) => {
    t.mock.timers.enable({ apis: ['setTimeout', 'setInterval'] })
    const f = fixture(error)
    t.after(() => f.terminal.dispose())
    f.terminal.connect({ provision: true })
    await flush()
    assert.equal(f.terminal.status.value, 'error')
    f.recover()
    t.mock.timers.tick(1000)
    await flush()
    assert.equal(f.requests.length, 2)
    assert.equal(f.sockets.length, 1)
    assert.equal(new URL(f.sockets[0]).searchParams.has('provision'), false)
  })
}
