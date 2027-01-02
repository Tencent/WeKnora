import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import { computed, effectScope, reactive, ref, watch } from 'vue'
import { setImmediate as flush } from 'node:timers/promises'

function load(path, imports) {
  const source = readFileSync(new URL(path, import.meta.url), 'utf8')
  const { outputText } = ts.transpileModule(source, { compilerOptions: {
    module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022,
  } })
  const exports = {}
  runInNewContext(outputText, { exports, require: id => imports[id], window: imports.window, Event })
  return exports
}

const provider = { name: 'ChatGPT', model_id: 'plan-test', selected: 'test', available: true, connected: true, allowed: true }

function fixture(t) {
  const window = new EventTarget()
  const storage = new Map()
  const auth = reactive({ user: { id: 'alice' }, effectiveTenantId: 1 })
  const api = load('../api/modelOAuth.ts', {})
  const requests = []
  api.listOAuthProviders = () => new Promise(resolve => requests.push(resolve))
  const { usePersonalChatModels } = load('./usePersonalChatModels.ts', {
    window,
    '@/api/agent': { BUILTIN_QUICK_ANSWER_ID: 'builtin-quick-answer' },
    vue: { computed, ref, watch },
    '@/api/modelOAuth': api,
    '@/stores/auth': { useAuthStore: () => auth },
    './preferenceStorage': {
      safeGetItem: key => storage.get(key),
      safeSetItem: (key, id) => storage.set(key, id),
      safeRemoveItem: key => storage.delete(key),
    },
  })
  const scope = effectScope()
  t.after(() => scope.stop())
  const active = ref(true)
  return {
    open: (id = ref('builtin-quick-answer')) => scope.run(() => usePersonalChatModels(() => active.value, () => id.value)),
    auth, active, requests, storage,
    change: () => window.dispatchEvent(new Event(api.oauthChanged)),
  }
}

test('only an explicit, enabled choice is shared between the editor and composer', async t => {
  const f = fixture(t)
  const composer = f.open()
  const editor = f.open()
  for (const resolve of f.requests.splice(0)) resolve([provider])
  await flush()
  assert.equal(composer.preferred.value, '')
  assert.equal(editor.savePreference(editor.scope.value, 'plan-other'), false)
  assert.equal(editor.savePreference(editor.scope.value, 'plan-test'), true)
  assert.equal(composer.preferred.value, 'plan-test')
  assert.deepEqual([...f.storage.values()], ['plan-test'])
  assert.equal(editor.savePreference(editor.scope.value, ''), true)
  assert.equal(composer.preferred.value, '')
  assert.equal(f.storage.size, 0)
})

test('changing tenant, user or eligibility invalidates pending requests and saves', async t => {
  const f = fixture(t)
  const editor = f.open()
  const old = editor.scope.value
  f.auth.effectiveTenantId = 2
  const otherTenant = editor.scope.value
  f.auth.user.id = 'bob'
  assert.notEqual(editor.scope.value, otherTenant)
  assert.notEqual(old, otherTenant)
  f.requests[2]([{ ...provider, model_id: 'plan-bob' }])
  f.requests[0]([provider])
  f.requests[1]([provider])
  await flush()
  assert.equal(editor.has('plan-test'), false)
  assert.equal(editor.savePreference(old, 'plan-bob'), false)
  assert.equal(editor.savePreference(editor.scope.value, 'plan-bob'), true)
  f.active.value = false
  assert.equal(editor.models.value.length, 0)
  assert.equal(editor.preferred.value, '')
})

test('pausing a provider removes its preference even after it is re-enabled', async t => {
  const f = fixture(t)
  const editor = f.open()
  f.requests.shift()([provider])
  await flush()
  assert.equal(editor.savePreference(editor.scope.value, 'plan-test'), true)
  f.change()
  f.requests.shift()([{ ...provider, allowed: false }])
  await flush()
  assert.equal(editor.preferred.value, '')
  assert.equal(f.storage.size, 0)
  f.change()
  f.requests.shift()([provider])
  await flush()
  assert.equal(editor.preferred.value, '')
})

test('agent selection never inherits another agent’s grant and pending saves stay scoped', async t => {
  const f = fixture(t)
  const id = ref('builtin-quick-answer')
  const composer = f.open(id)
  f.requests.shift()([provider])
  await flush()
  const initial = composer.scope.value
  assert.ok(composer.savePreference(initial, 'plan-test'))
  id.value = 'custom'
  assert.equal(composer.preferred.value, '')
  assert.equal(composer.savePreference(initial, ''), false)
  assert.ok(composer.savePreference(composer.scope.value, 'plan-test'))
  id.value = 'builtin-smart-reasoning'
  assert.equal(composer.preferred.value, '')
  id.value = 'custom'
  assert.equal(composer.preferred.value, 'plan-test')
  id.value = 'builtin-quick-answer'
  assert.equal(composer.preferred.value, 'plan-test')
})
