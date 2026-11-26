import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'

const require = createRequire(import.meta.url)
const source = readFileSync(fileURLToPath(new URL('./useMcpOAuth.ts', import.meta.url)), 'utf8')
const compiled = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } }).outputText

function load(api: Record<string, unknown> = {}) {
  const timers = new Map<number, () => Promise<void>>()
  const popups: Array<{ closed: boolean; close: () => void }> = []
  const calls: string[] = []
  let next = 0
  const exports: any = {}
  runInNewContext(compiled, {
    exports, console: { error() {} },
    require(name: string) {
      if (name === 'vue') return require('vue')
      if (name === '@/utils/api-base') return { getApiBaseUrl: () => '/kb' }
      if (name === '@/api/mcp-service') return {
        MCP_OAUTH_CALLBACK_PATH: '/api/v1/mcp-oauth/callback',
        getMCPOAuthAuthorizationStatus: async (id: string) => { calls.push(`status:${id}`); return { state: 'refreshable' } },
        getMCPOAuthAuthorizeURL: async (id: string, body: any) => {
          calls.push(`authorize:${id}:${body.redirect_uri}:${body.frontend_redirect}`)
          return { authorizationUrl: 'https://auth.example/consent', authorizationAttempt: 'attempt-1' }
        },
        getMCPOAuthStatus: async (_id: string, attempt: string) => attempt === 'attempt-1',
        revokeMCPOAuthToken: async (id: string) => { calls.push(`revoke:${id}`) },
        ...api,
      }
      return { default: {} }
    },
    window: {
      location: { origin: 'https://weknora.example' },
      setInterval: (callback: () => Promise<void>) => { timers.set(++next, callback); return next },
      clearInterval: (id: number) => timers.delete(id),
      open: () => { const popup = { closed: false, close() { this.closed = true } }; popups.push(popup); return popup },
    },
  })
  return { useMcpOAuth: exports.useMcpOAuth, timers, popups, calls }
}

test('authorize polls its own attempt, closes the popup and reports success', async () => {
  const env = load()
  const authorized: string[] = []
  const oauth = env.useMcpOAuth({ onAuthorized: (id: string) => authorized.push(id) })
  await oauth.authorize('builtin-oauth')
  assert.deepEqual(env.calls, ['authorize:builtin-oauth:https://weknora.example/kb/api/v1/mcp-oauth/callback:/kb/'])
  assert.equal(oauth.entries['builtin-oauth'].busy, true)
  await [...env.timers.values()][0]!()
  assert.equal(env.timers.size, 0)
  assert.equal(env.popups[0]!.closed, true)
  assert.equal(oauth.entries['builtin-oauth'].state, 'authorized')
  assert.equal(oauth.entries['builtin-oauth'].busy, false)
  assert.deepEqual(authorized, ['builtin-oauth'])
})

test('closing the popup without consent re-reads the stored state', async () => {
  const env = load({ getMCPOAuthStatus: async () => false })
  const oauth = env.useMcpOAuth()
  await oauth.authorize('one')
  env.popups[0]!.closed = true
  await [...env.timers.values()][0]!()
  await new Promise<void>(resolve => setImmediate(resolve))
  assert.equal(env.timers.size, 0)
  assert.equal(oauth.entries.one.state, 'refreshable')
  assert.equal(oauth.entries.one.busy, false)
})

test('revoke cancels a pending authorization and marks the service not connected', async () => {
  const env = load()
  const oauth = env.useMcpOAuth()
  await oauth.refresh('one')
  assert.equal(oauth.entries.one.state, 'refreshable')
  await oauth.authorize('one')
  await oauth.revoke('one')
  assert.equal(env.timers.size, 0)
  assert.equal(oauth.entries.one.state, 'reauth_required')
  assert.equal(oauth.entries.one.busy, false)
})

test('failures are reported to the caller and leave the card usable', async () => {
  const errors: string[] = []
  const env = load({
    getMCPOAuthAuthorizeURL: async () => { throw new Error('down') },
    revokeMCPOAuthToken: async () => { throw new Error('down') },
  })
  const oauth = env.useMcpOAuth({ onError: (action: string) => errors.push(action) })
  await oauth.authorize('one')
  await oauth.revoke('one')
  assert.deepEqual(errors, ['authorize', 'revoke'])
  assert.equal(oauth.entries.one.busy, false)
  assert.equal(env.popups.length, 0)
})
