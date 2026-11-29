import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { effectScope, reactive } from 'vue'
import { DEFAULT_RESOURCE_SORT } from '../utils/resourceSorting'
import { useResourceSortPreference } from './useResourceSortPreference'

function setup(t: TestContext) {
  const entries = new Map<string, string>()
  const getItem = t.mock.fn((key: string) => entries.get(key) ?? null)
  const setItem = t.mock.fn((key: string, value: string) => entries.set(key, value))
  const original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem, setItem } })
  t.after(() => {
    if (original) Object.defineProperty(globalThis, 'localStorage', original)
    else Reflect.deleteProperty(globalThis, 'localStorage')
  })

  const auth = reactive({
    user: { id: 'alice' } as { id: string } | null,
    effectiveTenantId: 1 as number | null,
    isLoggedIn: true,
  })
  const scope = effectScope()
  t.after(() => scope.stop())
  const mount = (list: 'kb' | 'agent' | 'organization') => scope.run(() => useResourceSortPreference(auth, list))!
  return { entries, getItem, setItem, auth, mount }
}

test('sorts stay local until the user and workspace are ready', t => {
  const { entries, getItem, setItem, auth, mount } = setup(t)
  entries.set('WeKnora_alice_t1_kb_sort', 'name_asc')
  auth.isLoggedIn = false
  const kb = mount('kb')
  assert.equal(kb.value, DEFAULT_RESOURCE_SORT)
  auth.user = null
  auth.isLoggedIn = true
  auth.user = { id: 'anon' }
  auth.effectiveTenantId = null
  auth.user = { id: 'alice' }
  for (const invalid of [0, -1, Infinity]) auth.effectiveTenantId = invalid
  kb.value = 'name_desc'
  assert.equal(getItem.mock.callCount(), 0)
  assert.equal(setItem.mock.callCount(), 0)
  auth.effectiveTenantId = 1
  assert.equal(kb.value, 'name_asc')
  auth.isLoggedIn = false
  assert.equal(kb.value, DEFAULT_RESOURCE_SORT)
  assert.equal(setItem.mock.callCount(), 0)
})

test('each list restores its own sort on remount and user or workspace switches', t => {
  const { auth, mount, setItem } = setup(t)
  const kb = mount('kb')
  assert.equal(kb.value, DEFAULT_RESOURCE_SORT)
  kb.value = 'name_asc'
  mount('agent').value = 'created_desc'
  mount('organization').value = 'updated_asc'
  assert.equal(mount('kb').value, 'name_asc')
  assert.equal(mount('agent').value, 'created_desc')
  assert.equal(mount('organization').value, 'updated_asc')

  auth.effectiveTenantId = 2
  assert.equal(kb.value, DEFAULT_RESOURCE_SORT)
  kb.value = 'created_asc'
  auth.user = { id: 'bob' }
  assert.equal(kb.value, DEFAULT_RESOURCE_SORT)
  kb.value = 'name_desc'
  auth.effectiveTenantId = 1
  assert.equal(kb.value, DEFAULT_RESOURCE_SORT)
  auth.user = { id: 'alice' }
  assert.equal(kb.value, 'name_asc')
  auth.effectiveTenantId = 2
  assert.equal(kb.value, 'created_asc')
  auth.user = { id: 'bob' }
  assert.equal(kb.value, 'name_desc')
  assert.equal(setItem.mock.callCount(), 5)
})

test('unknown stored sorts and unavailable storage allow an in-memory selection', t => {
  const { entries, getItem, setItem, mount } = setup(t)
  entries.set('WeKnora_alice_t1_kb_sort', 'removed-option')
  assert.equal(mount('kb').value, DEFAULT_RESOURCE_SORT)
  getItem.mock.mockImplementation(() => { throw new Error('unavailable') })
  setItem.mock.mockImplementation(() => { throw new Error('quota') })
  t.mock.method(console, 'warn', () => {})
  const kb = mount('kb')
  assert.equal(kb.value, DEFAULT_RESOURCE_SORT)
  kb.value = 'name_desc'
  assert.equal(kb.value, 'name_desc')
})
