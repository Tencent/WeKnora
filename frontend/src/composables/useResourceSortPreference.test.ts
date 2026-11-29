import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { effectScope, nextTick, reactive } from 'vue'
import { DEFAULT_RESOURCE_SORT } from '../utils/resourceSorting'
import { useResourceSortPreference } from './useResourceSortPreference'

function setup(t: TestContext) {
  const entries = new Map<string, string>([
    ['weknora_token', 'alice-token'], ['weknora_user', '{"id":"alice"}'], ['weknora_tenant', '{"id":"1"}'],
  ])
  const getItem = t.mock.fn((key: string) => entries.get(key) ?? null)
  const setItem = t.mock.fn((key: string, value: string) => entries.set(key, value))
  const storage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  const window = Object.getOwnPropertyDescriptor(globalThis, 'window')
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem, setItem } })
  t.after(() => {
    if (storage) Object.defineProperty(globalThis, 'localStorage', storage)
    else Reflect.deleteProperty(globalThis, 'localStorage')
    if (window) Object.defineProperty(globalThis, 'window', window)
    else Reflect.deleteProperty(globalThis, 'window')
  })

  function openTab() {
    const target = new EventTarget()
    const auth = reactive({
      user: { id: 'alice' } as { id: string } | null,
      effectiveTenantId: 1 as number | null,
      isLoggedIn: true,
    })
    const scope = effectScope()
    t.after(() => scope.stop())
    const mount = (list: 'kb' | 'agent' | 'organization') => {
      Object.defineProperty(globalThis, 'window', { configurable: true, value: target })
      return scope.run(() => useResourceSortPreference(auth, list))!
    }
    const notify = (key: string | null) => target.dispatchEvent(Object.assign(new Event('storage'), { key }))
    return { auth, mount, notify, close: () => scope.stop() }
  }
  return { entries, getItem, setItem, openTab }
}

test('sorts stay local until the user and workspace are ready', async t => {
  const { entries, getItem, setItem, openTab } = setup(t)
  const { auth, mount } = openTab()
  entries.set('WeKnora_alice_t1_kb_sort', 'name_asc')
  auth.isLoggedIn = false
  const kb = mount('kb')
  assert.equal(kb.value, DEFAULT_RESOURCE_SORT)
  auth.isLoggedIn = true
  for (const id of [null, 'anon']) {
    auth.user = id === null ? null : { id }
    await nextTick()
    kb.value = 'name_desc'
  }
  auth.user = { id: 'alice' }
  for (const invalid of [null, 0, -1, Infinity]) {
    auth.effectiveTenantId = invalid
    await nextTick()
    kb.value = 'name_desc'
  }
  assert.equal(getItem.mock.callCount(), 0)
  assert.equal(setItem.mock.callCount(), 0)
  auth.effectiveTenantId = 1
  await nextTick()
  assert.equal(kb.value, 'name_asc')
  auth.isLoggedIn = false
  await nextTick()
  assert.equal(kb.value, DEFAULT_RESOURCE_SORT)
  assert.equal(setItem.mock.callCount(), 0)
})

test('each list restores its own sort on remount and same-tab session changes', async t => {
  const { openTab, setItem, entries } = setup(t)
  const { auth, mount } = openTab()
  const kb = mount('kb')
  assert.equal(kb.value, DEFAULT_RESOURCE_SORT)
  kb.value = 'name_asc'
  mount('agent').value = 'created_desc'
  mount('organization').value = 'updated_asc'
  assert.equal(mount('kb').value, 'name_asc')
  assert.equal(mount('agent').value, 'created_desc')
  assert.equal(mount('organization').value, 'updated_asc')

  auth.effectiveTenantId = 2
  entries.set('weknora_selected_tenant_id', '2')
  await nextTick()
  assert.equal(kb.value, DEFAULT_RESOURCE_SORT)
  kb.value = 'created_asc'
  auth.user = { id: 'bob' }
  entries.set('weknora_user', '{"id":"bob"}')
  entries.set('weknora_token', 'bob-token')
  await nextTick()
  assert.equal(kb.value, DEFAULT_RESOURCE_SORT)
  kb.value = 'name_desc'
  assert.equal(entries.get('WeKnora_alice_t1_kb_sort'), 'name_asc')
  assert.equal(entries.get('WeKnora_alice_t2_kb_sort'), 'created_asc')
  assert.equal(entries.get('WeKnora_bob_t2_kb_sort'), 'name_desc')
  auth.user = { id: 'alice' }
  entries.set('weknora_user', '{"id":"alice"}')
  entries.set('weknora_token', 'alice-token')
  await nextTick()
  assert.equal(kb.value, 'created_asc')
  auth.effectiveTenantId = 1
  entries.delete('weknora_selected_tenant_id')
  await nextTick()
  assert.equal(kb.value, 'name_asc')
  assert.equal(setItem.mock.callCount(), 5)
})

for (const sessionChange of ['workspace', 'user'] as const) {
  for (const eventDelivered of [false, true]) {
    test(`a second tab switches ${sessionChange} with storage notification ${eventDelivered ? 'delivered' : 'pending'}`, async t => {
      const { entries, openTab } = setup(t)
      const first = openTab()
      const oldList = first.mount('kb')
      oldList.value = 'name_asc'
      const second = openTab()
      const newList = second.mount('kb')
      const changedKey = sessionChange === 'workspace' ? 'weknora_selected_tenant_id' : 'weknora_user'
      const newKey = sessionChange === 'workspace' ? 'WeKnora_alice_t2_kb_sort' : 'WeKnora_bob_t1_kb_sort'
      if (sessionChange === 'workspace') {
        second.auth.effectiveTenantId = 2
        entries.set(changedKey, '2')
      } else {
        second.auth.user = { id: 'bob' }
        entries.set(changedKey, '{"id":"bob"}')
        entries.set('weknora_token', 'bob-token')
      }
      await nextTick()
      assert.equal(newList.value, DEFAULT_RESOURCE_SORT)
      newList.value = 'created_desc'
      if (eventDelivered) {
        first.notify(changedKey)
        assert.equal(oldList.value, 'created_desc')
      }
      oldList.value = 'updated_asc'
      first.notify(changedKey)
      second.notify(newKey)
      assert.equal(oldList.value, 'updated_asc')
      assert.equal(newList.value, 'updated_asc')
      assert.equal(entries.get(newKey), 'updated_asc')
      assert.equal(entries.get('WeKnora_alice_t1_kb_sort'), 'name_asc')
      assert.equal(first.mount('kb').value, 'updated_asc')
    })
  }
}

test('logout, storage.clear and incomplete stored sessions never write the old preference', t => {
  const { entries, setItem, openTab } = setup(t)
  const tab = openTab()
  const kb = tab.mount('kb')
  kb.value = 'name_asc'
  for (const tenant of ['{', '{}', '{"id":0}']) {
    entries.set('weknora_tenant', tenant)
    tab.notify('weknora_tenant')
    assert.equal(kb.value, DEFAULT_RESOURCE_SORT)
    kb.value = 'created_desc'
  }
  entries.set('weknora_tenant', '{"id":1}')
  entries.delete('weknora_token')
  kb.value = 'created_desc'
  tab.notify('weknora_token')
  assert.equal(kb.value, DEFAULT_RESOURCE_SORT)
  assert.equal(setItem.mock.callCount(), 1)
  assert.equal(entries.get('WeKnora_alice_t1_kb_sort'), 'name_asc')
  entries.set('weknora_token', 'another-token')
  tab.notify('weknora_token')
  assert.equal(kb.value, 'name_asc')
  entries.clear()
  tab.notify(null)
  assert.equal(kb.value, DEFAULT_RESOURCE_SORT)
  kb.value = 'updated_asc'
  tab.close()
  tab.notify(null)
  assert.equal(kb.value, 'updated_asc')
})

test('unknown stored sorts and unavailable storage allow an in-memory selection', t => {
  const { entries, getItem, setItem, openTab } = setup(t)
  const { mount } = openTab()
  entries.set('WeKnora_alice_t1_kb_sort', 'removed-option')
  assert.equal(mount('kb').value, DEFAULT_RESOURCE_SORT)
  setItem.mock.mockImplementation(() => { throw new Error('quota') })
  t.mock.method(console, 'warn', () => {})
  const kb = mount('kb')
  kb.value = 'name_desc'
  assert.equal(kb.value, 'name_desc')
  getItem.mock.mockImplementation(() => { throw new Error('unavailable') })
  const unavailable = mount('agent')
  assert.equal(unavailable.value, DEFAULT_RESOURCE_SORT)
  unavailable.value = 'name_desc'
  assert.equal(unavailable.value, 'name_desc')
})
