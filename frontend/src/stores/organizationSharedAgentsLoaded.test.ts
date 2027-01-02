import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import * as pinia from 'pinia'
import * as vue from 'vue'
import { fixture } from '../test-utils/vueFixture.ts'
import * as localizedResourceCache from './localizedResourceCache.ts'
import type { useOrganizationStore } from './organization'
import * as organizationState from './organizationState.ts'
import * as versionedRequest from './versionedRequest.ts'

function setup(t: TestContext) {
  const f = fixture(t)
  let available = false
  const { useOrganizationStore: createOrganizationStore } = f.evaluate(
    readFileSync(new URL('./organization.ts', import.meta.url), 'utf8'),
    {
      pinia, vue,
      '@/api/organization': {
        listSharedAgents: () => available
          ? Promise.resolve({ success: true, data: [] })
          : Promise.reject(new Error('shared agents unavailable')),
      },
      '@/utils/request': { getCurrentLanguage: () => 'en-US' },
      './versionedRequest': versionedRequest,
      './localizedResourceCache': localizedResourceCache,
      './organizationState': organizationState,
    },
  ) as { useOrganizationStore: typeof useOrganizationStore }
  const root = pinia.createPinia()
  t.after(() => pinia.disposePinia(root))
  return { store: createOrganizationStore(root), makeAvailable: () => { available = true } }
}

// sharedAgentsLoaded tells session-restore correction whether "not in the
// shared list" is a real answer. It must only be true while the store holds a
// list that was actually fetched and has not been dropped or invalidated since.
test('a failed shared-agent fetch leaves the list unloaded', async t => {
  const f = setup(t)
  await f.store.fetchSharedAgents().catch(() => {})
  assert.equal(f.store.sharedAgentsLoaded, false)
})

test('clearing the store unloads the shared list along with its contents', async t => {
  const f = setup(t)
  f.makeAvailable()
  await f.store.fetchSharedAgents()
  assert.equal(f.store.sharedAgentsLoaded, true)

  f.store.clearState()
  assert.equal(f.store.sharedAgents.length, 0)
  assert.equal(f.store.sharedAgentsLoaded, false)
})

test('invalidating the shared list unloads it until it is fetched again', async t => {
  const f = setup(t)
  f.makeAvailable()
  await f.store.fetchSharedAgents()
  f.store.invalidateOrganizationData({ sharedAgents: true })
  assert.equal(f.store.sharedAgentsLoaded, false)

  await f.store.fetchSharedAgents()
  assert.equal(f.store.sharedAgentsLoaded, true)
})
