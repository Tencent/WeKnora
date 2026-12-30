import assert from 'node:assert/strict'
import { test } from 'node:test'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

const usage = {
  knowledge_base_id: 'kb',
  from: '2026-12-01',
  to: '2026-12-30',
  timezone: 'Asia/Shanghai',
  top: [],
  zero_usage: [],
  zero_usage_total: 0,
  document_total: 0,
  active_document_total: 0,
  trend: [],
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => { resolve = done })
  return { promise, resolve }
}

function dependencies(getKnowledgeUsageStats: (kbId: string, params: object) => Promise<any>) {
  return {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, locale: { value: 'en-US' } }) },
    '@/api/knowledge-base/knowledgeUsage': { getKnowledgeUsageStats },
  }
}

test('knowledge usage panel loads defaults, fills dates and sends filters on apply', async t => {
  const f = fixture(t)
  const calls: Array<{ kbId: string; params: object }> = []
  const { vm } = f.component(new URL('./KnowledgeUsagePanel.vue', import.meta.url), dependencies(async (kbId, params) => {
    calls.push({ kbId, params: JSON.parse(JSON.stringify(params)) })
    return { data: usage }
  }), { knowledgeBaseId: 'kb' })
  await flush()
  assert.deepEqual(calls, [{ kbId: 'kb', params: { top_limit: 50 } }])
  assert.equal(vm.from, '2026-12-01')
  assert.equal(vm.to, '2026-12-30')
  assert.equal(vm.stats.timezone, 'Asia/Shanghai')

  vm.from = '2026-12-02'
  vm.to = '2026-12-03'
  vm.topLimit = 100
  await vm.apply()
  assert.deepEqual(calls[1], {
    kbId: 'kb',
    params: { top_limit: 100, from: '2026-12-02', to: '2026-12-03' },
  })
})

test('knowledge usage panel ignores stale responses', async t => {
  const f = fixture(t)
  const first = deferred<any>()
  const second = deferred<any>()
  let count = 0
  const { vm } = f.component(new URL('./KnowledgeUsagePanel.vue', import.meta.url), dependencies(() => {
    count++
    return count === 1 ? first.promise : second.promise
  }), { knowledgeBaseId: 'kb' })
  const refresh = vm.apply()
  second.resolve({ data: { ...usage, timezone: 'UTC' } })
  await refresh
  first.resolve({ data: { ...usage, timezone: 'Asia/Shanghai' } })
  await flush()
  assert.equal(vm.stats.timezone, 'UTC')
  assert.equal(vm.loading, false)
})
