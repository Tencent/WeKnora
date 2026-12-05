import assert from 'node:assert/strict'
import test from 'node:test'
import { fixture, flush } from '../../../test-utils/vueFixture'

const sample = {
  knowledge_base_id: 'kb', query: 'Acme', entities: [
    { id: 'a', name: 'Acme', attributes: ['Team'], source_chunk_ids: ['c'] },
    { id: 'b', name: 'Catalog', attributes: [], source_chunk_ids: [] },
  ],
  relationships: [{ id: 'r', source_id: 'a', target_id: 'b', type: 'maintains' }],
  source_chunks: [{ id: 'c', title: 'Team handbook', content: 'Acme maintains Catalog.', content_truncated: false }],
  meta: { truncated: false },
}

test('entity graph searches only on action and exposes directed edges and selected sources', async t => {
  const calls: unknown[] = []
  const f = fixture(t)
  const { vm } = f.component(new URL('./EntityGraphSearch.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/api/knowledge-base/graphSearch': { searchEntityGraph: async (...args: unknown[]) => {
      calls.push(args)
      return { success: true, data: sample }
    } },
  }, { kbId: 'kb' })
  assert.equal(calls.length, 0)
  vm.query = '  Acme  '
  await vm.search()
  assert.deepEqual(calls, [['kb', 'Acme']])
  assert.equal(vm.edges[0].source.name, 'Acme')
  assert.equal(vm.edges[0].target.name, 'Catalog')
  assert.equal(vm.sources[0].content, 'Acme maintains Catalog.')
})

test('entity graph rejects blank input and permits retry after a failed query', async t => {
  let calls = 0
  const f = fixture(t)
  const { vm } = f.component(new URL('./EntityGraphSearch.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/api/knowledge-base/graphSearch': { searchEntityGraph: async () => {
      if (++calls === 1) throw new Error('temporarily unavailable')
      return { success: true, data: sample }
    } },
  }, { kbId: 'kb' })
  await vm.search()
  assert.equal(calls, 0)
  vm.query = 'Acme'
  await vm.search()
  assert.equal(vm.error, true)
  await vm.search()
  assert.equal(vm.error, false)
  assert.equal(vm.result.query, 'Acme')
})

test('closed graph dialog discards a late query result', async t => {
  let resolve: (response: unknown) => void = () => {}
  const f = fixture(t)
  const { vm } = f.component(new URL('./EntityGraphSearch.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/api/knowledge-base/graphSearch': { searchEntityGraph: () => new Promise(r => { resolve = r }) },
  }, { kbId: 'kb' })
  vm.visible = true
  await flush()
  vm.query = 'Acme'
  const pending = vm.search()
  vm.visible = false
  await flush()
  resolve({ success: true, data: sample })
  await pending
  assert.equal(vm.result, null)
  assert.equal(vm.loading, false)
})
