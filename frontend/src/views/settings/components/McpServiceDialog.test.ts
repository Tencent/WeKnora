import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import { createRenderer, h, nextTick, reactive, ref } from 'vue'

const require = createRequire(import.meta.url)
const filename = fileURLToPath(new URL('./McpServiceDialog.vue', import.meta.url))
const { descriptor } = parse(readFileSync(filename, 'utf8'), { filename })
const script = compileScript(descriptor, { id: 'mcp-dialog-test' }).content
  .replace('__expose();', '')
  .replace('return __returned__', '__expose(__returned__); return __returned__')
const compiled = ts.transpileModule(script, { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } }).outputText

function fixture(generate: () => Promise<string> = async () => 'Query logs by module and time.', initialStep: 0 | 1 = 0, oauthApi: Record<string, unknown> = {}, authType = '') {
  const updates: Array<{ id: string; data: Record<string, unknown> }> = []
  const warnings: string[] = []
  const successes: string[] = []
  const errors: string[] = []
  const serviceUpdates: Array<Record<string, any>> = []
  const timers = new Map<number, () => Promise<void>>()
  const popups: Array<{ closed: boolean; close: () => void }> = []
  let nextTimer = 0
  const props = reactive({ visible: true, service: { id: 'one', name: 'Logs', description: 'Legacy usage', transport_type: 'sse', url: 'https://example.com/mcp', auth_config: { auth_type: authType } }, mode: 'edit', initialStep })
  const exports: any = {}
  runInNewContext(compiled, {
    exports,
    require(name: string) {
      if (name === 'vue') return require('vue')
      if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key, locale: ref('zh-CN') }) }
      if (name === 'tdesign-vue-next') return { MessagePlugin: { warning: (text: string) => warnings.push(text), success: (text: string) => successes.push(text), error: (text: string) => errors.push(text) } }
      if (name === '@/api/mcp-service') return {
        MCP_OAUTH_CALLBACK_PATH: '/callback',
        getMCPOAuthAuthorizationStatus: async () => ({ authorized: false, state: 'reauth_required' }),
        getMCPOAuthAuthorizeURL: async () => ({ authorizationUrl: 'https://auth.example/consent', authorizationAttempt: 'attempt' }),
        getMCPOAuthStatus: async () => false,
        revokeMCPOAuthToken: async () => {},
        generateMCPUsageInstructions: generate,
        updateMCPService: async (id: string, data: Record<string, unknown>) => {
          updates.push({ id, data })
          return { ...props.service, ...data }
        },
        ...oauthApi,
      }
      if (name === '@/utils/api-base') return { getApiBaseUrl: () => '/' }
      return { default: {} }
    },
    URL, console,
    window: {
      location: { origin: 'https://weknora.example' },
      setInterval: (callback: () => Promise<void>) => { timers.set(++nextTimer, callback); return nextTimer },
      clearInterval: (id: number) => timers.delete(id),
      open: () => {
        const popup = { closed: false, close() { this.closed = true } }
        popups.push(popup)
        return popup
      },
    },
  })
  const component = exports.default
  component.render = () => null
  const renderer = createRenderer<any, any>({
    createElement: () => ({}), createText: () => ({}), createComment: () => ({}),
    insert() {}, remove() {}, setElementText() {}, setText() {}, patchProp() {},
    parentNode: () => null, nextSibling: () => null,
  })
  const instance = ref<any>()
  const app = renderer.createApp({
    render: () => h(component, {
      ...props,
      onServiceUpdated: (svc: unknown) => serviceUpdates.push(plain(svc)),
      ref: instance,
    }),
  })
  app.mount({})
  let mounted = true
  return { vm: instance.value, props, updates, warnings, successes, errors, serviceUpdates, timers, popups, close: () => { if (mounted) { mounted = false; app.unmount() } } }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: Error) => void
  const promise = new Promise<T>((done, fail) => { resolve = done; reject = fail })
  return { promise, resolve, reject }
}

async function oauthFixture(api: Record<string, unknown> = {}) {
  const f = fixture(undefined, 0, api, 'oauth')
  await nextTick()
  return f
}

function poll(f: Awaited<ReturnType<typeof oauthFixture>>) {
  assert.equal(f.timers.size, 1)
  return Array.from(f.timers.values())[0]!()
}

test('tool shortcut opens the saved service directly without resaving its connection', () => {
  const f = fixture(undefined, 1)
  try {
    assert.equal(f.vm.step, 1)
    assert.equal(f.vm.currentService.id, 'one')
    assert.equal(f.updates.length, 0)
  } finally { f.close() }
})

test('usage instructions are required for final save and legacy description is editable there', async () => {
  const f = fixture()
  try {
    assert.equal(f.vm.formData.usage_instructions, 'Legacy usage')
    assert.equal('description' in f.vm.formData, false)
    f.vm.toolsSynced = true
    f.vm.formData.usage_instructions = '  \n  '
    await f.vm.handleSubmit()
    assert.equal(f.updates.length, 0)
    assert.deepEqual(f.warnings, ['mcpMetadata.instructionsRequired'])
    f.vm.formData.usage_instructions = '  Query logs  '
    await f.vm.handleSubmit()
    assert.equal(f.updates.length, 1)
    assert.deepEqual({ ...f.updates[0]?.data }, { usage_instructions: 'Query logs' })
  } finally { f.close() }
})

test('connection save omits usage instructions so new services can sync tools first', () => {
  const f = fixture()
  try {
    f.vm.formData.usage_instructions = ''
    const body = f.vm.buildPayload(true)
    assert.equal('usage_instructions' in body, false)
    assert.equal('description' in body, false)
    assert.equal(body.url, 'https://example.com/mcp')
  } finally { f.close() }
})

test('AI generation needs synced tools and fills the editor without saving', async () => {
  let calls = 0
  const f = fixture(async () => { calls++; return 'Generated usage' })
  try {
    await f.vm.handleGenerateUsage()
    assert.equal(calls, 0)
    f.vm.toolsSynced = true
    await f.vm.handleGenerateUsage()
    assert.equal(calls, 1)
    assert.equal(f.vm.formData.usage_instructions, 'Generated usage')
    assert.equal(f.updates.length, 0)
    assert.equal(f.vm.generatingUsage, false)
  } finally { f.close() }
})

test('generation failure preserves existing instructions', async () => {
  const f = fixture(async () => { throw new Error('unavailable') })
  try {
    f.vm.toolsSynced = true
    await f.vm.handleGenerateUsage()
    assert.equal(f.vm.formData.usage_instructions, 'Legacy usage')
    assert.equal(f.vm.generatingUsage, false)
    assert.equal(f.updates.length, 0)
  } finally { f.close() }
})

test('closing or switching service prevents a late AI result from overwriting the editor', async () => {
  for (const action of ['close', 'switch']) {
    let resolve!: (value: string) => void
    const pending = new Promise<string>(done => { resolve = done })
    const f = fixture(() => pending)
    try {
      f.vm.toolsSynced = true
      const generation = f.vm.handleGenerateUsage()
      assert.equal(f.vm.generatingUsage, true)
      if (action === 'close') f.props.visible = false
      else f.props.service = { ...f.props.service, id: 'two', description: 'Other service' }
      await nextTick()
      resolve('Stale generated usage')
      await generation
      assert.equal(f.vm.formData.usage_instructions, action === 'close' ? 'Legacy usage' : 'Other service')
      assert.equal(f.vm.generatingUsage, false)
    } finally { f.close() }
  }
})

test('OAuth payload always carries the client ID and sends its secret only on create', () => {
  const f = fixture()
  try {
    f.vm.formData.auth_config.auth_type = 'oauth'
    f.vm.formData.auth_config.client_id = '  pre-registered  '
    f.vm.formData.auth_config.client_secret = 'shh'
    const created = f.vm.buildPayload(true)
    assert.equal(created.auth_config.client_id, 'pre-registered')
    assert.equal(created.auth_config.client_secret, 'shh')
    const edited = f.vm.buildPayload(false)
    assert.equal(edited.auth_config.client_id, 'pre-registered')
    assert.equal('client_secret' in edited.auth_config, false)

    f.vm.formData.auth_config.client_id = ''
    assert.equal(f.vm.buildPayload(false).auth_config.client_id, '', 'clearing returns to dynamic registration')
  } finally { f.close() }
})

test('OAuth client secret is edited through the credentials card', () => {
  const f = fixture()
  try {
    f.vm.formData.auth_config.auth_type = 'oauth'
    assert.deepEqual(Array.from(f.vm.credentialFields, (field: { key: string }) => field.key), ['client_secret'])
    f.vm.formData.auth_config.auth_type = 'api_key'
    assert.deepEqual(Array.from(f.vm.credentialFields, (field: { key: string }) => field.key), ['api_key'])
    f.vm.formData.auth_config.auth_type = ''
    assert.equal(f.vm.credentialFields.length, 0)
  } finally { f.close() }
})

test('API key payload never carries OAuth client fields', () => {
  const f = fixture()
  try {
    f.vm.formData.auth_config.auth_type = 'api_key'
    f.vm.formData.auth_config.client_id = 'left-over'
    f.vm.formData.auth_config.client_secret = 'left-over'
    const body = f.vm.buildPayload(true)
    assert.equal('client_id' in body.auth_config, false)
    assert.equal('client_secret' in body.auth_config, false)
  } finally { f.close() }
})

test('closing and reopening another service discards an in-flight OAuth poll', async () => {
  const status = deferred<boolean>()
  const calls: string[] = []
  const f = await oauthFixture({ getMCPOAuthStatus: (id: string) => { calls.push(id); return status.promise } })
  try {
    await f.vm.startAuthorize('one')
    const pending = poll(f)
    f.props.visible = false
    await nextTick()
    assert.equal(f.timers.size, 0)
    assert.equal(f.vm.oauthAuthorizing, false)
    f.props.service = { ...f.props.service, id: 'two' }
    f.props.visible = true
    await nextTick()
    status.resolve(true)
    await pending
    assert.deepEqual(calls, ['one'])
    assert.equal(f.vm.currentService.id, 'two')
    assert.equal(f.vm.oauthAuthorized, false)
    assert.equal(f.vm.oauthTokenState, 'reauth_required')
    assert.deepEqual(f.successes, [])
    assert.equal(f.popups[0]?.closed, false)
  } finally { f.close() }
})

test('saving and rebinding the same service preserves its active OAuth attempt', async () => {
  const f = await oauthFixture({ getMCPOAuthStatus: async () => true })
  try {
    f.vm.formRef = { validate: async () => true }
    await f.vm.handleAuthorize()
    assert.equal(f.updates.length, 1)
    f.props.service = { ...f.props.service, name: 'Saved service' }
    await nextTick()
    assert.equal(f.vm.oauthAuthorizing, true)
    await poll(f)
    assert.equal(f.vm.oauthTokenState, 'authorized')
    assert.equal(f.timers.size, 0)
  } finally { f.close() }
})

test('switching services discards a late OAuth status refresh', async () => {
  const status = deferred<{ authorized: boolean; state: string }>()
  const f = await oauthFixture({ getMCPOAuthAuthorizationStatus: (id: string) => id === 'one' ? status.promise : Promise.resolve({ authorized: false, state: 'reauth_required' }) })
  try {
    assert.equal(f.vm.oauthChecking, true)
    f.props.service = { ...f.props.service, id: 'two' }
    await nextTick()
    status.resolve({ authorized: true, state: 'authorized' })
    await status.promise
    await nextTick()
    assert.equal(f.vm.currentService.id, 'two')
    assert.equal(f.vm.oauthAuthorized, false)
    assert.equal(f.vm.oauthTokenState, 'reauth_required')
    assert.equal(f.vm.oauthChecking, false)
  } finally { f.close() }
})

test('a new authorization replaces the old poll and ignores its late completion', async () => {
  const oldStatus = deferred<boolean>()
  let attempt = 0
  const calls: string[] = []
  const f = await oauthFixture({
    getMCPOAuthAuthorizeURL: async () => ({ authorizationUrl: 'https://auth.example/consent', authorizationAttempt: `attempt-${++attempt}` }),
    getMCPOAuthStatus: (_id: string, current: string) => { calls.push(current); return current === 'attempt-1' ? oldStatus.promise : Promise.resolve(true) },
  })
  try {
    await f.vm.startAuthorize('one')
    const pending = poll(f)
    await f.vm.startAuthorize('one')
    assert.equal(f.timers.size, 1)
    oldStatus.resolve(true)
    await pending
    assert.equal(f.vm.oauthAuthorized, false)
    assert.equal(f.vm.oauthAuthorizing, true)
    assert.deepEqual(f.successes, [])
    await poll(f)
    assert.deepEqual(calls, ['attempt-1', 'attempt-2'])
    assert.equal(f.vm.oauthAuthorized, true)
    assert.equal(f.vm.oauthTokenState, 'authorized')
    assert.equal(f.vm.oauthAuthorizing, false)
    assert.equal(f.timers.size, 0)
    assert.deepEqual(f.successes, ['mcpServiceDialog.toasts.authorized'])
    assert.equal(f.popups[1]?.closed, true)
  } finally { f.close() }
})

test('late authorization URL responses are ignored after close, service switch, unmount or a new attempt', async () => {
  for (const scenario of ['close', 'switch', 'unmount', 'retry'].flatMap(action => [
    { action, fail: false }, { action, fail: true },
  ])) {
    const { action, fail } = scenario
    const authorization = deferred<{ authorizationUrl: string; authorizationAttempt: string }>()
    let calls = 0
    const f = await oauthFixture({ getMCPOAuthAuthorizeURL: () => ++calls === 1 ? authorization.promise : Promise.resolve({ authorizationUrl: 'https://auth.example/new', authorizationAttempt: 'new' }) })
    try {
      const pending = f.vm.startAuthorize('one')
      if (action === 'close') f.props.visible = false
      if (action === 'switch') f.props.service = { ...f.props.service, id: 'two' }
      if (action === 'unmount') f.close()
      if (action === 'retry') await f.vm.startAuthorize('one')
      await nextTick()
      if (fail) authorization.reject(new Error('old authorization failed'))
      else authorization.resolve({ authorizationUrl: 'https://auth.example/old', authorizationAttempt: 'old' })
      await pending
      assert.equal(f.popups.length, action === 'retry' ? 1 : 0, action)
      assert.equal(f.timers.size, action === 'retry' ? 1 : 0, action)
      assert.equal(f.vm.oauthAuthorizing, action === 'retry', action)
      assert.deepEqual(f.errors, [], action)
    } finally { f.close() }
  }
})

test('unmount clears the OAuth poll and ignores its in-flight result', async () => {
  const status = deferred<boolean>()
  const f = await oauthFixture({ getMCPOAuthStatus: () => status.promise })
  await f.vm.startAuthorize('one')
  const pending = poll(f)
  f.close()
  assert.equal(f.timers.size, 0)
  status.resolve(true)
  await pending
  assert.equal(f.vm.oauthAuthorized, false)
  assert.equal(f.vm.oauthAuthorizing, false)
  assert.deepEqual(f.successes, [])
})

test('OAuth success invalidates overlapping polls from the completed attempt', async () => {
  const lateStatus = deferred<boolean>()
  let calls = 0
  const f = await oauthFixture({ getMCPOAuthStatus: () => ++calls === 1 ? lateStatus.promise : Promise.resolve(true) })
  try {
    await f.vm.startAuthorize('one')
    const pending = poll(f)
    await poll(f)
    lateStatus.resolve(false)
    await pending
    assert.equal(f.vm.oauthAuthorized, true)
    assert.equal(f.vm.oauthTokenState, 'authorized')
    assert.equal(f.timers.size, 0)
    assert.deepEqual(f.successes, ['mcpServiceDialog.toasts.authorized'])
  } finally { f.close() }
})

test('transient poll errors cannot report an existing token as a new authorization', async () => {
  const f = await oauthFixture({ getMCPOAuthStatus: async () => { throw new Error('offline') } })
  try {
    f.vm.oauthAuthorized = true
    f.vm.oauthTokenState = 'authorized'
    await f.vm.startAuthorize('one')
    await poll(f)
    assert.equal(f.timers.size, 1)
    assert.equal(f.vm.oauthAuthorizing, true)
    assert.deepEqual(f.successes, [])
    f.popups[0]!.closed = true
    await poll(f)
    assert.equal(f.timers.size, 0)
    assert.equal(f.vm.oauthAuthorizing, false)
    assert.deepEqual(f.successes, [])
  } finally { f.close() }
})

test('revoking OAuth invalidates an old poll and ignores a revoke response for another service', async () => {
  const status = deferred<boolean>()
  const revoke = deferred<void>()
  const revoked: string[] = []
  const f = await oauthFixture({
    getMCPOAuthStatus: () => status.promise,
    getMCPOAuthAuthorizationStatus: async (id: string) => ({ authorized: id === 'two', state: id === 'two' ? 'authorized' : 'reauth_required' }),
    revokeMCPOAuthToken: (id: string) => { revoked.push(id); return revoke.promise },
  })
  try {
    await f.vm.startAuthorize('one')
    const pending = poll(f)
    const revoking = f.vm.handleRevokeOAuth()
    assert.equal(f.timers.size, 0)
    f.props.service = { ...f.props.service, id: 'two' }
    await nextTick()
    status.resolve(false)
    revoke.resolve()
    await Promise.all([pending, revoking])
    assert.deepEqual(revoked, ['one'])
    assert.equal(f.vm.oauthAuthorized, true)
    assert.equal(f.vm.oauthTokenState, 'authorized')
    assert.deepEqual(f.successes, [])
  } finally { f.close() }
})

const plain = (value: unknown) => JSON.parse(JSON.stringify(value))
const storedMappings = [
  { header: 'X-Scope-Token', source: 'session_secret', name: 'scope_token', required: true },
  { header: 'X-Tenant', source: 'session_secret', name: 'tenant' },
]

async function dynamicFixture(authConfig: Record<string, unknown> = { auth_type: '', dynamic_headers: storedMappings }, extra: Record<string, unknown> = {}) {
  const f = fixture()
  f.props.service = { ...f.props.service, id: 'two', auth_config: authConfig, ...extra } as any
  await nextTick()
  f.vm.formRef = { validate: async () => true }
  return f
}

const sentDynamicHeaders = (f: ReturnType<typeof fixture>) => {
  const auth = f.updates.at(-1)?.data.auth_config as Record<string, unknown>
  return 'dynamic_headers' in auth ? plain(auth.dynamic_headers) : undefined
}

// Follows the server's update rules: an omitted list keeps the stored one, a
// list replaces it, a move clears it, and a stale version is refused.
function fakeServer(mappings: Array<Record<string, unknown>> = storedMappings, url = 'https://example.com/mcp') {
  let version = 1
  const stamp = () => `2026-01-01T00:00:${String(version).padStart(2, '0')}Z`
  const stored: any = {
    id: 'two', name: 'Logs', transport_type: 'sse', url,
    auth_config: { auth_type: '', dynamic_headers: plain(mappings) }, updated_at: stamp(),
  }
  const sent: Array<Record<string, any>> = []
  const read = () => plain(stored)
  async function update(_id: string, data: Record<string, any>) {
    sent.push(plain(data))
    const { auth_config: auth = {}, expected_updated_at: expected, ...rest } = data
    if (expected && expected !== stored.updated_at) {
      throw { status: 409, message: 'MCP service changed, reload it before saving' }
    }
    const moved = (rest.url !== undefined && rest.url !== stored.url) ||
      (rest.transport_type !== undefined && rest.transport_type !== stored.transport_type)
    const kept = moved ? [] : (auth.dynamic_headers ?? stored.auth_config.dynamic_headers)
    version++
    Object.assign(stored, rest, { auth_config: { ...stored.auth_config, ...auth, dynamic_headers: kept }, updated_at: stamp() })
    return read()
  }
  // Another editor saving on top of the current version.
  const other = async (data: Record<string, any>) => {
    await update('two', { ...data, expected_updated_at: stored.updated_at })
    sent.pop()
  }
  // Credential writes go through their own endpoint but still bump the version.
  const putMCPCredentials = async () => { version++; stored.updated_at = stamp(); return { fields: {} } }
  return {
    read, sent, update, other, stored, putMCPCredentials,
    getMCPService: async () => read(),
    mappings: () => plain(stored.auth_config.dynamic_headers),
  }
}

async function openEditor(server: ReturnType<typeof fakeServer>) {
  const f = fixture(undefined, 0, {
    updateMCPService: server.update, getMCPService: server.getMCPService, putMCPCredentials: server.putMCPCredentials,
  })
  f.props.service = server.read()
  await nextTick()
  f.vm.formRef = { validate: async () => true }
  return f
}

test('a save that leaves the mappings untouched does not send them', async () => {
  const server = fakeServer()
  const f = await openEditor(server)
  try {
    f.vm.formData.name = 'Renamed'
    assert.notEqual(await f.vm.saveConnection(), null)
    assert.equal('dynamic_headers' in server.sent[0].auth_config, false)
    assert.equal('expected_updated_at' in server.sent[0], false)
    assert.deepEqual(plain(f.vm.formData.dynamic_headers), [
      { header: 'X-Scope-Token', source: 'session_secret', name: 'scope_token', required: true },
      { header: 'X-Tenant', source: 'session_secret', name: 'tenant', required: false },
    ])
  } finally { f.close() }
})

test('removing every dynamic header sends an empty list once, tied to the loaded version', async () => {
  const server = fakeServer()
  const f = await openEditor(server)
  try {
    f.vm.removeDynamicHeader(1)
    f.vm.removeDynamicHeader(0)
    await f.vm.saveConnection()
    assert.deepEqual(server.sent[0].auth_config.dynamic_headers, [])
    assert.equal(server.sent[0].expected_updated_at, '2026-01-01T00:00:01Z')
    await f.vm.saveConnection()
    assert.equal('dynamic_headers' in server.sent[1].auth_config, false, 'nothing left to clear after the save')
  } finally { f.close() }
})

test('mappings added in this drawer can be cleared again before it closes', async () => {
  const server = fakeServer([])
  const f = await openEditor(server)
  try {
    f.vm.addDynamicHeader()
    Object.assign(f.vm.formData.dynamic_headers[0], { header: ' X-Scope-Token ', name: ' scope_token ' })
    await f.vm.saveConnection()
    assert.deepEqual(server.mappings(), [{ header: 'X-Scope-Token', source: 'session_secret', name: 'scope_token', required: false }])
    f.vm.removeDynamicHeader(0)
    await f.vm.saveConnection()
    assert.equal(server.sent[1].expected_updated_at, '2026-01-01T00:00:02Z', 'the base moves with each save')
    assert.deepEqual(server.mappings(), [])
  } finally { f.close() }
})

test('an editor opened before another save neither restores nor overwrites its mappings', async () => {
  const server = fakeServer()
  const [first, second, third] = [await openEditor(server), await openEditor(server), await openEditor(server)]
  try {
    second.vm.removeDynamicHeader(1)
    second.vm.removeDynamicHeader(0)
    assert.notEqual(await second.vm.saveConnection(), null)

    first.vm.formData.name = 'Renamed'
    assert.notEqual(await first.vm.saveConnection(), null)
    assert.deepEqual(server.mappings(), [], 'an unrelated save keeps the removal')
    assert.deepEqual(plain(first.vm.formData.dynamic_headers), [], 'and shows it')

    third.vm.formData.dynamic_headers[0].required = false
    assert.equal(await third.vm.saveConnection(), null)
    assert.deepEqual(third.warnings, ['mcpServiceDialog.toasts.conflict'])
    assert.deepEqual(third.errors, [])
    assert.deepEqual(server.mappings(), [], 'an edit of the old list is refused')
    assert.deepEqual(plain(third.vm.formData.dynamic_headers), [], 'the drawer reloads what the server holds')
    third.vm.addDynamicHeader()
    Object.assign(third.vm.formData.dynamic_headers[0], { header: 'X-Tenant', name: 'tenant' })
    assert.notEqual(await third.vm.saveConnection(), null, 'and its next edit goes through')
    assert.equal(server.mappings()[0].header, 'X-Tenant')
  } finally { first.close(); second.close(); third.close() }
})

test('an editor opened before another editor moved the service does not move it back', async () => {
  const server = fakeServer([])
  const stale = await openEditor(server)
  try {
    await server.other({ url: 'https://moved.example.com/mcp', transport_type: 'http-streamable' })
    await server.other({ auth_config: { dynamic_headers: storedMappings } })
    stale.vm.formData.name = 'Renamed'
    assert.notEqual(await stale.vm.saveConnection(), null)
    assert.equal('url' in server.sent[0] || 'transport_type' in server.sent[0], false)
    assert.equal(server.stored.url, 'https://moved.example.com/mcp')
    assert.equal(server.mappings().length, 2, 'the mappings added after the move survive')
    assert.equal(stale.vm.formData.url, 'https://moved.example.com/mcp', 'untouched URL follows the saved service')
    assert.equal(stale.vm.formData.transport_type, 'http-streamable', 'untouched transport follows the saved service')
    assert.equal(stale.vm.endpointChanged, false)

    stale.vm.formData.name = 'Renamed again'
    assert.notEqual(await stale.vm.saveConnection(), null)
    assert.equal('url' in server.sent[1] || 'transport_type' in server.sent[1], false)
    assert.equal(server.stored.url, 'https://moved.example.com/mcp')
    assert.equal(server.mappings().length, 2, 'a second save in the same drawer does not roll back the move')
  } finally { stale.close() }
})

test('a 409 conflict after another editor moved the service reloads untouched endpoint before retry', async () => {
  const server = fakeServer()
  const stale = await openEditor(server)
  try {
    await server.other({ url: 'https://moved.example.com/mcp', transport_type: 'http-streamable' })
    await server.other({ auth_config: { dynamic_headers: [{ header: 'X-New', source: 'session_secret', name: 'new_secret' }] } })
    stale.vm.formData.dynamic_headers[0].required = false
    assert.equal(await stale.vm.saveConnection(), null)
    assert.deepEqual(stale.warnings, ['mcpServiceDialog.toasts.conflict'])
    assert.equal(stale.vm.formData.url, 'https://moved.example.com/mcp')
    assert.equal(stale.vm.formData.transport_type, 'http-streamable')
    assert.equal(stale.vm.endpointChanged, false)
    assert.equal(stale.serviceUpdates.at(-1)?.updated_at, server.stored.updated_at)

    stale.vm.addDynamicHeader()
    Object.assign(stale.vm.formData.dynamic_headers[1], { header: 'X-Extra', name: 'extra' })
    assert.notEqual(await stale.vm.saveConnection(), null)
    assert.equal('url' in server.sent[1] || 'transport_type' in server.sent[1], false)
    assert.equal(server.stored.url, 'https://moved.example.com/mcp')
    assert.deepEqual(server.mappings().map((m: any) => m.header), ['X-New', 'X-Extra'])
  } finally { stale.close() }
})

test('moving the service from a stale drawer is refused like a stale mapping edit', async () => {
  const server = fakeServer([])
  const stale = await openEditor(server)
  try {
    await server.other({ auth_config: { dynamic_headers: storedMappings } })
    stale.vm.formData.url = 'https://other.example.com/mcp'
    assert.equal(await stale.vm.saveConnection(), null)
    assert.equal(server.sent[0].expected_updated_at, '2026-01-01T00:00:01Z')
    assert.equal(server.mappings().length, 2)
    assert.deepEqual(stale.warnings, ['mcpServiceDialog.toasts.conflict'])
    assert.equal(stale.vm.formData.url, 'https://other.example.com/mcp', 'an edited URL stays intact after conflict reload')
    assert.equal(stale.vm.dynamicHeadersClearedOnMove, true)
  } finally { stale.close() }
})

test('a stored URL with stray spaces is not treated as a move', async () => {
  const server = fakeServer(storedMappings, 'https://example.com/mcp ')
  const f = await openEditor(server)
  try {
    assert.equal(f.vm.endpointChanged, false)
    await f.vm.saveConnection()
    assert.equal('url' in server.sent[0], false)
    assert.equal(server.mappings().length, 2)
  } finally { f.close() }
})

test('a credential saved in the drawer does not make its next mapping edit conflict', async () => {
  const server = fakeServer()
  const f = await openEditor(server)
  try {
    await f.vm.credentialApi.save({ api_key: 'k' })
    assert.equal(f.serviceUpdates.at(-1)?.updated_at, server.stored.updated_at, 'parent list gets the fresh version')
    f.vm.removeDynamicHeader(1)
    assert.notEqual(await f.vm.saveConnection(), null)
    assert.equal(server.mappings().length, 1)
  } finally { f.close() }
})

test('a late credential refresh or conflict reload cannot overwrite a switched service', async () => {
  const pending = deferred<any>()
  const server = fakeServer([])
  const f = fixture(undefined, 0, {
    updateMCPService: server.update,
    putMCPCredentials: server.putMCPCredentials,
    getMCPService: () => pending.promise,
  })
  try {
    f.props.service = server.read()
    await nextTick()
    f.vm.formRef = { validate: async () => true }

    const savingCred = f.vm.credentialApi.save({ api_key: 'k' })
    f.props.service = {
      id: 'three', name: 'Other', transport_type: 'sse', url: 'https://example.com/mcp',
      auth_config: { auth_type: '', dynamic_headers: [] }, updated_at: '2026-01-01T00:00:99Z',
    } as any
    await nextTick()
    pending.resolve({ ...server.read(), updated_at: '2026-01-01T00:00:02Z' })
    await savingCred

    assert.equal(f.vm.loaded.updatedAt, '2026-01-01T00:00:99Z')
    assert.equal(f.serviceUpdates.at(-1)?.id, 'two')
  } finally { f.close() }
})

test('a credential save does not hide a mapping change made by someone else', async () => {
  const server = fakeServer()
  const f = await openEditor(server)
  try {
    await server.other({ auth_config: { dynamic_headers: [] } })
    await f.vm.credentialApi.save({ api_key: 'k' })
    f.vm.removeDynamicHeader(1)
    assert.equal(await f.vm.saveConnection(), null)
    assert.deepEqual(f.warnings, ['mcpServiceDialog.toasts.conflict'])
    assert.deepEqual(server.mappings(), [])
  } finally { f.close() }
})

test('a service returned without dynamic headers never sends the field', async () => {
  const f = await dynamicFixture({ auth_type: 'api_key', api_key_header: 'X-Key' })
  try {
    assert.equal('dynamic_headers' in f.vm.buildPayload(false).auth_config, false)
    assert.equal('dynamic_headers' in f.vm.buildPayload(true).auth_config, false)
    f.vm.addDynamicHeader()
    await f.vm.saveConnection()
    assert.equal(sentDynamicHeaders(f), undefined, 'a blank row is not a mapping')
  } finally { f.close() }
})

test('built-in services hide dynamic headers and never send them', async () => {
  const f = await dynamicFixture(undefined, { is_builtin: true })
  try {
    assert.equal(f.vm.showDynamicHeaders, false)
    assert.equal('dynamic_headers' in f.vm.buildPayload(false).auth_config, false)
  } finally { f.close() }
})

test('invalid dynamic headers are reported before anything is saved', async () => {
  const cases: Array<[Array<Record<string, unknown>>, string]> = [
    [[{ header: 'X-Scope-Token', name: '' }], 'incomplete'],
    [[{ header: 'X Scope', name: 'scope' }], 'invalidHeader'],
    [[{ header: 'X-Scope', name: 'Scope-Token' }], 'invalidSecretName'],
    [[{ header: 'X-Scope', name: 'a' }, { header: 'x-scope', name: 'b' }], 'duplicate'],
    [Array.from({ length: 17 }, (_, i) => ({ header: `X-H${i}`, name: `s${i}` })), 'tooMany'],
  ]
  for (const [rows, error] of cases) {
    const f = await dynamicFixture({ auth_type: '' })
    try {
      f.vm.formData.dynamic_headers = rows.map(row => ({ source: 'session_secret', required: false, ...row }))
      assert.equal(await f.vm.saveConnection(), null, error)
      assert.equal(f.updates.length, 0, error)
      assert.deepEqual(f.warnings, [`mcpServiceDialog.dynamicHeaders.errors.${error}`])
    } finally { f.close() }
  }
})

test('moving the endpoint warns that mappings are cleared and shows what the server kept', async () => {
  const server = fakeServer()
  const f = await openEditor(server)
  try {
    assert.equal(f.vm.dynamicHeadersClearedOnMove, false)
    f.vm.formData.url = 'https://other.example.com/mcp'
    assert.equal(f.vm.dynamicHeadersClearedOnMove, true)
    assert.notEqual(await f.vm.saveConnection(), null)
    assert.deepEqual(plain(f.vm.formData.dynamic_headers), [], 'rows follow the saved service')
  } finally { f.close() }
})

test('the URL is trimmed once for the move warning and the save', async () => {
  const server = fakeServer()
  const f = await openEditor(server)
  try {
    f.vm.formData.url = ' https://example.com/mcp '
    assert.equal(f.vm.endpointChanged, false)
    f.vm.formData.url = 'https://other.example.com/mcp '
    assert.equal(f.vm.dynamicHeadersClearedOnMove, true)
    await f.vm.saveConnection()
    assert.equal(server.sent[0].url, 'https://other.example.com/mcp')
  } finally { f.close() }
})

test('a mapping the server rejects is named and marked on its row', async () => {
  const cases: Array<[string, string, string]> = [
    ['invalid dynamic_headers: header "Authorization" is reserved', 'reserved', 'Authorization'],
    ['invalid dynamic_headers: header "X-Static" is already set by this service\'s static headers', 'staticConflict', 'X-Static'],
    ['invalid dynamic_headers: not supported for stdio transport', 'rejected', ''],
  ]
  for (const [message, key, header] of cases) {
    const f = fixture(undefined, 0, { updateMCPService: async () => { throw { status: 400, message } } })
    try {
      f.props.service = { ...f.props.service, id: 'two', auth_config: { auth_type: '' } } as any
      await nextTick()
      f.vm.formRef = { validate: async () => true }
      f.vm.addDynamicHeader()
      Object.assign(f.vm.formData.dynamic_headers[0], { header: header ? ` ${header.toLowerCase()} ` : 'X-Other', name: 'scope_token' })
      await nextTick()
      assert.equal(await f.vm.saveConnection(), null)
      assert.deepEqual(f.warnings, [`mcpServiceDialog.dynamicHeaders.errors.${key}`], key)
      assert.equal(f.vm.isRejectedRow(f.vm.formData.dynamic_headers[0]), header !== '', key)
      f.vm.formData.dynamic_headers[0].name = 'other'
      await nextTick()
      assert.equal(f.vm.dynamicHeaderRejection, null, 'an edit clears the mark')
    } finally { f.close() }
  }
})

test('the next save clears the rejection mark even when it fails for another reason', async () => {
  const errors = [
    { status: 400, message: 'invalid dynamic_headers: header "Authorization" is reserved' },
    { status: 500, message: 'internal error' },
  ]
  const f = fixture(undefined, 0, { updateMCPService: async () => { throw errors.shift() } })
  try {
    f.props.service = { ...f.props.service, id: 'two', auth_config: { auth_type: '' } } as any
    await nextTick()
    f.vm.formRef = { validate: async () => true }
    f.vm.addDynamicHeader()
    Object.assign(f.vm.formData.dynamic_headers[0], { header: 'Authorization', name: 'scope_token' })
    await nextTick()
    await f.vm.saveConnection()
    assert.equal(f.vm.isRejectedRow(f.vm.formData.dynamic_headers[0]), true)
    f.vm.formData.name = 'Renamed'
    await f.vm.saveConnection()
    assert.equal(f.vm.dynamicHeaderRejection, null)
  } finally { f.close() }
})

test('a built-in value row does not block saving other settings and keeps its source', async () => {
  const builtin = { header: 'X-Caller-Id', source: 'builtin', name: 'principal.id' }
  const server = fakeServer([...storedMappings, builtin])
  const f = await openEditor(server)
  try {
    assert.equal(f.vm.hasBuiltinDynamicHeaders, true)
    f.vm.formData.name = 'Renamed'
    assert.notEqual(await f.vm.saveConnection(), null)
    assert.deepEqual(f.warnings, [])
    assert.equal('dynamic_headers' in server.sent[0].auth_config, false)
    f.vm.removeDynamicHeader(1)
    assert.notEqual(await f.vm.saveConnection(), null)
    assert.deepEqual(server.mappings(), [storedMappings[0], { ...builtin, required: false }])
  } finally { f.close() }
})

test('switching a row to a built-in value picks a value and drops required', async () => {
  const f = await dynamicFixture({ auth_type: '' })
  try {
    assert.equal(f.vm.hasBuiltinDynamicHeaders, false)
    f.vm.addDynamicHeader()
    const row = f.vm.formData.dynamic_headers[0]
    Object.assign(row, { header: 'X-Caller-Type', name: 'scope_token', required: true })
    f.vm.setDynamicHeaderSource(row, 'builtin')
    assert.deepEqual(plain(row), { header: 'X-Caller-Type', source: 'builtin', name: 'principal.id', required: false })
    row.name = 'principal.type'
    f.vm.setDynamicHeaderSource(row, 'builtin')
    assert.deepEqual(plain(row), { header: 'X-Caller-Type', source: 'builtin', name: 'principal.type', required: false })
    assert.equal(f.vm.hasBuiltinDynamicHeaders, true)
    await f.vm.saveConnection()
    assert.deepEqual(sentDynamicHeaders(f), [{ header: 'X-Caller-Type', source: 'builtin', name: 'principal.type', required: false }])
    f.vm.setDynamicHeaderSource(row, 'session_secret')
    assert.deepEqual(plain(row), { header: 'X-Caller-Type', source: 'session_secret', name: '', required: false })
  } finally { f.close() }
})

test('authorizing a builtin service opens consent without saving the read-only row', async () => {
  const f = await oauthFixture()
  try {
    f.props.service = { ...f.props.service, id: 'builtin-oauth', is_builtin: true } as any
    await nextTick()
    await f.vm.handleAuthorize()
    assert.equal(f.updates.length, 0)
    assert.equal(f.popups.length, 1)
    assert.equal(f.timers.size, 1)
  } finally { f.close() }
})

test('builtin service opens on tools and usage and never saves the read-only row', async () => {
  const f = fixture()
  try {
    f.props.service = { ...f.props.service, id: 'builtin-docs', is_builtin: true } as any
    await nextTick()
    assert.equal(f.vm.step, 1)
    assert.equal(f.vm.isBuiltin, true)
    f.vm.toolsSynced = true
    f.vm.formData.usage_instructions = 'Search docs'
    await f.vm.handleSubmit()
    await f.vm.handleNext()
    assert.equal(f.updates.length, 0)
    assert.deepEqual(f.errors, [])
  } finally { f.close() }
})
