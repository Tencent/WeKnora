import assert from 'node:assert/strict'
import { test } from 'node:test'
import { fixture } from '../test-utils/vueFixture.ts'
import * as knowledgeUsageFormat from '../utils/knowledgeUsageFormat.ts'

function dependencies() {
  return {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, locale: { value: 'en-US' } }) },
    '@/utils/knowledgeUsageFormat': knowledgeUsageFormat,
  }
}

test('usage report fills the trend, totals counters and formats time in the reported timezone', async t => {
  const f = fixture(t)
  const { vm } = f.component(new URL('./KnowledgeUsageReport.vue', import.meta.url), dependencies(), {
    stats: {
      knowledge_base_id: 'kb',
      from: '2026-12-01',
      to: '2026-12-03',
      timezone: 'Asia/Shanghai',
      document_total: 2,
      active_document_total: 1,
      zero_usage_total: 1,
      top: [{
        knowledge_id: 'doc', knowledge_title: 'Doc', knowledge_base_id: 'kb',
        retrieve_requests: 2, retrieve_chunk_hits: 4, cited_answers: 1, cited_chunks: 2,
        avg_score: 0.8, last_used_at: '2026-12-22T20:30:00Z',
      }],
      zero_usage: [{ knowledge_id: 'idle', knowledge_title: 'Idle', knowledge_base_id: 'kb' }],
      trend: [
        { date: '2026-12-02', retrieve_requests: 5, retrieve_chunk_hits: 8, cited_answers: 2, cited_chunks: 2 },
      ],
    },
  })
  assert.equal(vm.rows.length, 3)
  assert.equal(vm.rows[0].date, '2026-12-01')
  assert.equal(vm.rows[1].retrieve_requests, 5)
  assert.equal(vm.rows[2].retrieve_requests, 0)
  assert.equal(vm.hasTrend, true)
  assert.equal(vm.totals.retrieveRequests, 5)
  assert.equal(vm.totals.citedAnswers, 2)
  assert.equal(vm.barHeight(5), '100%')
  assert.equal(vm.barHeight(0), '0%')
  assert.match(vm.timestampText('2026-12-22T20:30:00Z'), /Dec 23, 2026/)
})

test('usage report treats an empty trend as no activity', async t => {
  const f = fixture(t)
  const { vm } = f.component(new URL('./KnowledgeUsageReport.vue', import.meta.url), dependencies(), {
    stats: {
      knowledge_base_id: 'kb',
      from: '2026-12-01',
      to: '2026-12-02',
      timezone: 'UTC',
      document_total: 0,
      active_document_total: 0,
      zero_usage_total: 0,
      top: [],
      zero_usage: [],
      trend: [],
    },
  })
  assert.equal(vm.hasTrend, false)
  assert.equal(vm.rows.length, 2)
  assert.equal(vm.timestampText('bad'), '—')
})
