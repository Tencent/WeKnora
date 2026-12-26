import assert from 'node:assert/strict'
import test from 'node:test'

import {
  RETRIEVAL_MODES_EXPANDED_KEY,
  loadRetrievalModesExpanded,
  saveRetrievalModesExpanded,
} from './retrievalModeExpansion.ts'

function fakeStorage(initial: Record<string, string> = {}) {
  const items = new Map<string, string>(Object.entries(initial))
  return {
    items,
    getItem: (key: string) => items.get(key) ?? null,
    setItem: (key: string, value: string) => items.set(key, value),
  }
}

test('retrieval modes group is collapsed by default', () => {
  assert.equal(loadRetrievalModesExpanded(fakeStorage()), false)
  assert.equal(loadRetrievalModesExpanded(undefined), false)
})

test('expanded state round-trips through storage', () => {
  const storage = fakeStorage()
  saveRetrievalModesExpanded(true, storage)
  assert.equal(storage.items.get(RETRIEVAL_MODES_EXPANDED_KEY), '1')
  assert.equal(loadRetrievalModesExpanded(storage), true)
  saveRetrievalModesExpanded(false, storage)
  assert.equal(loadRetrievalModesExpanded(storage), false)
})

test('only the exact stored flag counts as expanded', () => {
  assert.equal(loadRetrievalModesExpanded(fakeStorage({ [RETRIEVAL_MODES_EXPANDED_KEY]: 'true' })), false)
  assert.equal(loadRetrievalModesExpanded(fakeStorage({ [RETRIEVAL_MODES_EXPANDED_KEY]: '0' })), false)
  assert.equal(loadRetrievalModesExpanded(fakeStorage({ [RETRIEVAL_MODES_EXPANDED_KEY]: '1' })), true)
})
