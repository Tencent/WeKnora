import test from 'node:test'
import assert from 'node:assert/strict'
import { retryArchivedSnapshot } from './retryArchived'
import type { RuntimeTask, RuntimeTasksResponse } from '../../api/system/index'

const task = (id: string): RuntimeTask => ({ id, queue: 'summary', type: 'datatable:summary', state: 'archived', retried: 3, max_retry: 3, allowed_actions: ['run_now'] })
const page = (tasks: RuntimeTask[], next_cursor = ''): RuntimeTasksResponse => ({ available: true, tasks, page_size: 100, has_more: Boolean(next_cursor), next_cursor })

test('collects all pages before retrying and reports individual failures', async () => {
  const trace: string[] = []
  const result = await retryArchivedSnapshot('summary', async (_, cursor) => {
    trace.push(`read:${cursor}`)
    return cursor ? page([task('c')]) : page([task('a'), task('b')], 'next')
  }, async (_, id) => { trace.push(`retry:${id}`); if (id === 'b') throw new Error('429') }, () => {})
  assert.deepEqual(trace, ['read:', 'read:next', 'retry:a', 'retry:b', 'retry:c'])
  assert.equal(result.succeeded, 2)
  assert.deepEqual(result.failures, [{ id: 'b', reason: '429' }])
})

test('does not mutate if snapshot pagination fails', async () => {
  let mutations = 0
  await assert.rejects(retryArchivedSnapshot('summary', async (_, cursor) => {
    if (cursor) throw new Error('cursor expired')
    return page([task('a')], 'next')
  }, async () => { mutations++ }, () => {}), /cursor expired/)
  assert.equal(mutations, 0)
})

test('stops remaining retries when the operator leaves', async () => {
  let stopped = false
  const calls: string[] = []
  const result = await retryArchivedSnapshot('summary', async () => page([task('a'), task('b')]),
    async (_, id) => { calls.push(id); stopped = true }, () => {}, () => stopped)
  assert.deepEqual(calls, ['a'])
  assert.equal(result.stopped, true)
})
