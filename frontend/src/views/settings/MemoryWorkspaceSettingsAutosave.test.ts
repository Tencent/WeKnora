import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'
import type { MemoryConfig } from '../../api/memory'
import { fixture, flush } from '../../test-utils/vueFixture'

type ConfigResponse = { data?: MemoryConfig }
type SettingsState = {
  config: MemoryConfig
  canEdit: boolean
  debouncedSave: () => void
  handleModelChange: (modelId: string) => void
  handleEmbeddingModelChange: (modelId: string) => void
  handleAddModel: (type: 'chat' | 'embedding') => void
}

const baseConfig: MemoryConfig = {
  enabled: false,
  write_mode: 'explicit_only',
  extract_model_id: 'extract-model',
  max_items: 300,
  extract_delay_seconds: 120,
  extract_min_interval_seconds: 420,
  extract_instructions: 'keep approved project notes',
  interest_threshold: 4,
  retrieval_conditioning: false,
  embedding_model_id: 'embedding-model',
  vector_recall: false,
}
const source = readFileSync(new URL('./MemoryWorkspaceSettings.vue', import.meta.url), 'utf8')
const script = compileScript(parse(source).descriptor, { id: 'memory-autosave-test' }).content
  .replace('__expose();', '')
  .replace('return __returned__', '__expose(__returned__); return __returned__')

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: Error) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

function settingsFixture(t: TestContext, options: { deferLoad?: boolean; canEdit?: boolean } = {}) {
  const f = fixture(t)
  const load = deferred<ConfigResponse>()
  const isAdmin = vue.ref(options.canEdit ?? true)
  const auth = vue.reactive({ effectiveTenantId: 1, hasRole: () => isAdmin.value })
  const reads: number[] = []
  const writes: { tenantId: number; body: MemoryConfig; response: ReturnType<typeof deferred<ConfigResponse>> }[] = []
  const successMessages: string[] = []
  const errorMessages: string[] = []
  const navigation: string[] = []
  const saved = new Map<number, MemoryConfig>([
    [1, { ...baseConfig }],
    [2, { ...baseConfig, max_items: 400 }],
  ])
  let activeWrites = 0
  let maxActiveWrites = 0
  // Reopening uses another instance of this same compiled production module.
  const compiled = f.evaluate(script, {
    vue,
    '@/components/ModelSelector.vue': { default: {} },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': {
      MessagePlugin: {
        success: (message: string) => successMessages.push(message),
        error: (message: string) => errorMessages.push(message),
      },
    },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/stores/ui': { useUIStore: () => ({ openSettings: (...args: string[]) => navigation.push(args.join('/')) }) },
    '@/api/memory': {
      getTenantMemoryConfig: () => {
        reads.push(auth.effectiveTenantId)
        if (options.deferLoad && reads.length === 1) return load.promise
        return Promise.resolve({ data: { ...saved.get(auth.effectiveTenantId)! } })
      },
      updateTenantMemoryConfig: (config: MemoryConfig) => {
        // HTTP serializes now: later edits cannot mutate an in-flight payload.
        const body: MemoryConfig = JSON.parse(JSON.stringify(config))
        const response = deferred<ConfigResponse>()
        writes.push({ tenantId: auth.effectiveTenantId, body, response })
        activeWrites++
        maxActiveWrites = Math.max(maxActiveWrites, activeWrites)
        return response.promise.finally(() => { activeWrites-- })
      },
    },
  })
  const mounted = f.mount(compiled.default)
  const state = mounted.vm as SettingsState
  const advance = async (milliseconds = 500) => { t.mock.timers.tick(milliseconds); await flush() }
  const edit = (patch: Partial<MemoryConfig>) => {
    Object.assign(state.config, patch)
    state.debouncedSave()
  }
  const succeed = async (index: number, normalized: Partial<MemoryConfig> = {}) => {
    const request = writes[index]
    assert.ok(request, `Expected PUT request ${index}`)
    const data = { ...request.body, ...normalized }
    saved.set(request.tenantId, data)
    request.response.resolve({ data: { ...data } })
    await flush()
  }
  const fail = async (index: number, committed = false) => {
    const request = writes[index]
    assert.ok(request, `Expected PUT request ${index}`)
    if (committed) saved.set(request.tenantId, { ...request.body })
    request.response.reject(new Error('save acknowledgement lost'))
    await flush()
  }
  return {
    state, auth, load, reads, writes, succeed, fail, edit, advance, successMessages, errorMessages, navigation,
    close: mounted.close,
    ready: async () => { await flush(); await advance(100); assert.equal(writes.length, 0) },
    open: () => {
      const next = f.mount(compiled.default)
      return { state: next.vm as SettingsState, close: next.close }
    },
    setAdmin: (allowed: boolean) => { isAdmin.value = allowed },
    savedConfig: (tenantId = 1) => saved.get(tenantId)!,
    maxActiveWrites: () => maxActiveWrites,
    enabledWrites: () => writes.map(request => request.body.enabled),
  }
}

test('loading and unchanged change events do not write memory defaults', async t => {
  const h = settingsFixture(t)
  await h.ready()
  assert.deepEqual(JSON.parse(JSON.stringify(h.state.config)), baseConfig)
  h.state.debouncedSave()
  await h.advance()
  assert.deepEqual(h.writes, [])
  assert.deepEqual(h.successMessages, [])
})

test('memory controls and model handlers stay readonly through loading and the 100ms settle window', async t => {
  const h = settingsFixture(t, { deferLoad: true })
  const before = JSON.parse(JSON.stringify(h.state.config))
  assert.equal(h.state.canEdit, false)
  h.state.handleModelChange('unloaded-model')
  h.state.handleEmbeddingModelChange('unloaded-embedding')
  h.state.handleAddModel('chat')
  assert.deepEqual(JSON.parse(JSON.stringify(h.state.config)), before)
  assert.deepEqual(h.navigation, [])
  h.load.resolve({ data: { ...baseConfig } })
  await flush()
  await h.advance(99)
  assert.equal(h.state.canEdit, false)
  h.state.debouncedSave()
  await h.advance(1)
  assert.equal(h.state.canEdit, true)
  await h.advance()
  assert.deepEqual(h.writes, [])
})

for (const outcome of ['failed', 'missing data']) {
  test(`a ${outcome} memory load cannot enable saving the default configuration`, async t => {
    t.mock.method(console, 'error', () => {})
    const h = settingsFixture(t, { deferLoad: true })
    if (outcome === 'failed') h.load.reject(new Error('load unavailable'))
    else h.load.resolve({})
    await flush()
    await h.advance(60_000)
    assert.equal(h.state.canEdit, false)
    h.edit({ enabled: true })
    await h.advance()
    assert.deepEqual(h.writes, [])
  })
}

test('rapid memory edits coalesce into the latest complete snapshot after 500ms', async t => {
  const h = settingsFixture(t)
  await h.ready()
  h.edit({ enabled: true })
  await h.advance(300)
  h.edit({ max_items: 450 })
  await h.advance(499)
  assert.equal(h.writes.length, 0)
  await h.advance(1)
  assert.deepEqual(h.writes[0]?.body, { ...baseConfig, enabled: true, max_items: 450 })
  await h.succeed(0)
})

test('turning memory back off during a slow save persists off without concurrent PUTs', async t => {
  const h = settingsFixture(t)
  await h.ready()
  h.edit({ enabled: true })
  await h.advance()
  assert.equal(h.state.canEdit, true, 'saving must not block further user edits')
  h.edit({ enabled: false })
  await h.advance()
  assert.deepEqual(h.enabledWrites(), [true])
  await h.succeed(0)
  assert.deepEqual(h.enabledWrites(), [true, false])
  assert.deepEqual(h.successMessages, [], 'the old save must not acknowledge the unsaved off choice')
  await h.succeed(1)
  assert.equal(h.savedConfig().enabled, false)
  assert.equal(h.state.config.enabled, false)
  assert.equal(h.maxActiveWrites(), 1)
  assert.equal(h.successMessages.length, 1)
})

test('a response before the new debounce expires cannot acknowledge or send the newer memory edit', async t => {
  const h = settingsFixture(t)
  await h.ready()
  h.edit({ enabled: true })
  await h.advance()
  h.edit({ enabled: false })
  await h.advance(100)
  await h.succeed(0)
  assert.deepEqual(h.successMessages, [])
  assert.deepEqual(h.enabledWrites(), [true])
  await h.advance(399)
  assert.deepEqual(h.enabledWrites(), [true])
  await h.advance(1)
  assert.deepEqual(h.enabledWrites(), [true, false])
  await h.succeed(1)
})

test('queued memory model and policy edits preserve every unedited field and zero-as-default input', async t => {
  const h = settingsFixture(t)
  await h.ready()
  h.edit({ enabled: true })
  await h.advance()
  h.state.handleModelChange('replacement-extractor')
  h.state.handleEmbeddingModelChange('replacement-embedding')
  h.edit({ write_mode: 'auto', max_items: 450, extract_min_interval_seconds: 0, extract_instructions: 'stable facts only' })
  await h.advance()
  assert.deepEqual(h.writes[0]?.body, { ...baseConfig, enabled: true })
  assert.equal(h.writes.length, 1)
  await h.succeed(0)
  assert.deepEqual(h.writes[1]?.body, {
    ...baseConfig, enabled: true, write_mode: 'auto', max_items: 450,
    extract_model_id: 'replacement-extractor', embedding_model_id: 'replacement-embedding',
    extract_min_interval_seconds: 0, extract_instructions: 'stable facts only',
  })
  await h.succeed(1, { extract_min_interval_seconds: 300 })
  h.state.debouncedSave()
  await h.advance()
  assert.equal(h.writes.length, 2, 'server normalization must not turn an acknowledged default into another save')
})

test('a fresh debounce supersedes an earlier queued edit without being sent early', async t => {
  const h = settingsFixture(t)
  await h.ready()
  h.edit({ enabled: true })
  await h.advance()
  h.edit({ max_items: 400 })
  await h.advance()
  h.edit({ max_items: 500 })
  await h.succeed(0)
  assert.equal(h.writes.length, 1)
  await h.advance(499)
  assert.equal(h.writes.length, 1)
  await h.advance(1)
  assert.equal(h.writes[1]?.body.max_items, 500)
  await h.succeed(1)
})

test('returning to the successful in-flight snapshot does not duplicate the memory save', async t => {
  const h = settingsFixture(t)
  await h.ready()
  h.edit({ enabled: true })
  await h.advance()
  h.edit({ enabled: false })
  h.edit({ enabled: true })
  await h.advance()
  await h.succeed(0)
  await h.advance()
  assert.deepEqual(h.enabledWrites(), [true])
  assert.equal(h.successMessages.length, 1)
})

test('a failed memory save does not retry without a new edit', async t => {
  const h = settingsFixture(t)
  await h.ready()
  h.edit({ enabled: true })
  await h.advance()
  await h.fail(0)
  await h.advance(60_000)
  assert.deepEqual(h.enabledWrites(), [true])
  assert.equal(h.errorMessages.length, 1)
  assert.deepEqual(h.successMessages, [])
  h.state.debouncedSave()
  await h.advance()
  assert.deepEqual(h.enabledWrites(), [true, true])
  await h.succeed(1)
})

for (const debounceExpired of [true, false]) {
  test(`a possibly committed failure cannot discard the latest off choice (${debounceExpired ? 'queued' : 'debouncing'})`, async t => {
    const h = settingsFixture(t)
    await h.ready()
    h.edit({ enabled: true })
    await h.advance()
    h.edit({ enabled: false })
    if (debounceExpired) await h.advance()
    await h.fail(0, true)
    if (!debounceExpired) {
      assert.deepEqual(h.enabledWrites(), [true])
      await h.advance()
    }
    assert.deepEqual(h.enabledWrites(), [true, false])
    assert.equal(h.savedConfig().enabled, true, 'the server committed the failed request before losing its reply')
    await h.succeed(1)
    assert.equal(h.savedConfig().enabled, false)
    assert.equal(h.maxActiveWrites(), 1)
    assert.equal(h.successMessages.length, 1)
  })
}

test('an old successful save cannot hide a later failure or its explicit retry', async t => {
  const h = settingsFixture(t)
  await h.ready()
  h.edit({ enabled: true })
  await h.advance()
  await h.succeed(0)
  h.edit({ max_items: 500 })
  await h.advance()
  await h.fail(1)
  await h.advance(60_000)
  assert.equal(h.writes.length, 2)
  h.state.debouncedSave()
  await h.advance()
  assert.equal(h.writes[2]?.body.max_items, 500)
  await h.succeed(2)
})

test('unmounting cancels a memory debounce that has not expired', async t => {
  const h = settingsFixture(t)
  await h.ready()
  h.edit({ enabled: true })
  h.close()
  await h.advance(60_000)
  assert.deepEqual(h.writes, [])
})

for (const outcome of ['success', 'failure']) {
  test(`unmounting during a save suppresses its late ${outcome} and queued write`, async t => {
    const h = settingsFixture(t)
    await h.ready()
    h.edit({ enabled: true })
    await h.advance()
    h.edit({ enabled: false })
    await h.advance()
    h.close()
    if (outcome === 'success') await h.succeed(0)
    else await h.fail(0)
    await h.advance(60_000)
    assert.deepEqual(h.enabledWrites(), [true])
    assert.deepEqual(h.successMessages, [])
    assert.deepEqual(h.errorMessages, [])
  })
}

for (const boundary of ['unmount', 'workspace change']) {
  test(`a delayed memory load cannot populate the view after ${boundary}`, async t => {
    const h = settingsFixture(t, { deferLoad: true })
    const before = JSON.parse(JSON.stringify(h.state.config))
    if (boundary === 'unmount') h.close()
    else h.auth.effectiveTenantId = 2
    h.load.resolve({ data: { ...baseConfig, enabled: true } })
    await flush()
    await h.advance(60_000)
    assert.deepEqual(JSON.parse(JSON.stringify(h.state.config)), before)
    assert.equal(h.state.canEdit, false)
    assert.deepEqual(h.writes, [])
  })
}

test('a workspace change cancels an unexpired memory debounce', async t => {
  const h = settingsFixture(t)
  await h.ready()
  h.edit({ enabled: true })
  h.auth.effectiveTenantId = 2
  await h.advance(60_000)
  assert.deepEqual(h.writes, [])
  assert.equal(h.state.canEdit, false)
})

test('switching away and back cannot revive a memory view or its queued write', async t => {
  const h = settingsFixture(t)
  await h.ready()
  h.edit({ enabled: true })
  await h.advance()
  h.edit({ enabled: false })
  await h.advance()
  h.auth.effectiveTenantId = 2
  h.auth.effectiveTenantId = 1
  await h.succeed(0)
  await h.advance(60_000)
  assert.equal(h.state.canEdit, false)
  assert.deepEqual(h.enabledWrites(), [true])
  assert.deepEqual(h.successMessages, [])
})

for (const canEdit of [false, true]) {
  test(`model handlers and pending timers respect ${canEdit ? 'revoked' : 'missing'} admin permission`, async t => {
    const h = settingsFixture(t, { canEdit })
    await h.ready()
    if (canEdit) {
      h.edit({ enabled: true })
      h.setAdmin(false)
    }
    const before = JSON.parse(JSON.stringify(h.state.config))
    h.state.handleModelChange('forbidden-extractor')
    h.state.handleEmbeddingModelChange('forbidden-embedding')
    h.state.handleAddModel('embedding')
    h.state.debouncedSave()
    await h.advance(60_000)
    assert.deepEqual(JSON.parse(JSON.stringify(h.state.config)), before)
    assert.deepEqual(h.navigation, [])
    assert.deepEqual(h.writes, [])
  })
}

for (const outcome of ['success', 'failure']) {
  test(`reopening waits for the previous memory save ${outcome} before GET`, async t => {
    const h = settingsFixture(t)
    await h.ready()
    h.edit({ enabled: true })
    await h.advance()
    h.close()
    const next = h.open()
    await flush()
    assert.deepEqual(h.reads, [1], 'the new view must not read before the old write settles')
    assert.equal(next.state.canEdit, false)
    if (outcome === 'success') await h.succeed(0)
    else await h.fail(0, true)
    await h.advance(100)
    assert.deepEqual(h.reads, [1, 1])
    assert.equal(next.state.config.enabled, true)
    assert.equal(next.state.canEdit, true)
    assert.deepEqual(h.successMessages, [])
    assert.deepEqual(h.errorMessages, [])
    next.state.config.enabled = false
    next.state.debouncedSave()
    await h.advance()
    assert.deepEqual(h.enabledWrites(), [true, false])
    await h.succeed(1)
    assert.equal(h.savedConfig().enabled, false)
  })
}

test('a save in one workspace does not block a newly mounted view of another workspace', async t => {
  const h = settingsFixture(t)
  await h.ready()
  h.edit({ enabled: true })
  await h.advance()
  h.close()
  h.auth.effectiveTenantId = 2
  const next = h.open()
  await flush()
  await h.advance(100)
  assert.deepEqual(h.reads, [1, 2])
  assert.equal(next.state.config.max_items, 400)
  next.state.config.max_items = 500
  next.state.debouncedSave()
  await h.advance()
  assert.deepEqual(h.writes.map(request => request.tenantId), [1, 2])
  await h.succeed(1)
  await h.succeed(0)
  assert.equal(h.savedConfig(2).max_items, 500)
  assert.equal(h.successMessages.length, 1)
})
