import assert from 'node:assert/strict'
import test from 'node:test'
import { effectScope } from 'vue'
import type { WikiPage } from '@/api/wiki'
import { useWikiPageSearch } from './useWikiPageSearch.ts'

test('typing, clearing, submitting and leaving a view invalidate earlier Wiki queries', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const scope = effectScope()
  t.after(() => scope.stop())
  const pending = new Map<string, (value: { pages: WikiPage[] }) => void>()
  const lookup = t.mock.fn((query: string) =>
    new Promise<{ pages: WikiPage[] }>(resolve => pending.set(query, resolve)))
  const { search, results, loading } = scope.run(() => useWikiPageSearch(lookup, 300))!
  const deliver = async (query: string) => {
    pending.get(query)!({ pages: [{ title: query } as WikiPage] })
    await Promise.resolve()
  }

  search('知识')
  t.mock.timers.tick(300)
  search('知识库')
  await deliver('知识')
  assert.equal(results.value, null)
  assert.equal(loading.value, true)
  search('知识库', true)
  t.mock.timers.tick(300)
  assert.equal(lookup.mock.callCount(), 2, 'Enter cancels the pending debounce')
  await deliver('知识库')
  assert.deepEqual(results.value, [{ title: '知识库' }])
  assert.equal(loading.value, false)

  search('旧页面', true)
  search('')
  await deliver('旧页面')
  assert.equal(results.value, null)
  assert.equal(loading.value, false)

  search('切换前', true)
  search('即将离开')
  scope.stop()
  t.mock.timers.tick(300)
  await deliver('切换前')
  assert.equal(lookup.mock.callCount(), 4)
  assert.equal(results.value, null)
})
