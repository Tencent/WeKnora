import assert from 'node:assert/strict'
import test from 'node:test'

import { fillUsageTrend, formatUsageTimestamp } from './knowledgeUsageFormat.ts'

test('fillUsageTrend emits every calendar day and zero-fills missing days', () => {
  const points = fillUsageTrend('2026-12-01', '2026-12-04', [
    { date: '2026-12-02', retrieve_requests: 3, cited_answers: 1, retrieve_chunk_hits: 5, cited_chunks: 1 },
    { date: '2026-12-04', retrieve_requests: 2, cited_answers: 0, retrieve_chunk_hits: 2, cited_chunks: 0 },
  ])
  assert.deepEqual(points.map(point => point.date), [
    '2026-12-01', '2026-12-02', '2026-12-03', '2026-12-04',
  ])
  assert.deepEqual(points.map(point => point.retrieve_requests), [0, 3, 0, 2])
  assert.deepEqual(points.map(point => point.cited_answers), [0, 1, 0, 0])
})

test('fillUsageTrend tolerates missing dates and keeps the trend bounded', () => {
  assert.deepEqual(fillUsageTrend('', '', []), [])
  const points = fillUsageTrend('2026-12-01', '2026-12-03', undefined)
  assert.equal(points.length, 3)
  assert.equal(points[0].retrieve_requests, 0)
})

test('formatUsageTimestamp renders in the supplied timezone', () => {
  const shanghai = formatUsageTimestamp('2026-12-22T20:30:00Z', 'Asia/Shanghai', 'en-US')
  assert.match(shanghai, /Dec 23, 2026/)
  assert.match(shanghai, /4:30/)
  const utc = formatUsageTimestamp('2026-12-22T20:30:00Z', 'UTC', 'en-US')
  assert.match(utc, /Dec 22, 2026/)
  assert.equal(formatUsageTimestamp('', 'UTC', 'en-US'), '—')
  assert.equal(formatUsageTimestamp('not-a-date', 'UTC', 'en-US'), '—')
})
