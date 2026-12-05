import assert from 'node:assert/strict'
import test from 'node:test'
import type { RuntimeTask } from '@/api/system'
import { canSelectPendingTask, matchesPendingTaskScope, selectedPendingTaskIDs } from './runtimeTaskSelection.ts'

function pending(id: string, overrides: Partial<RuntimeTask> = {}): RuntimeTask {
  return {
    id, queue: 'default', type: 'document:process', state: 'pending',
    allowed_actions: ['cancel'], retried: 0, max_retry: 3,
    tenant_id: 7, knowledge_base_id: 'kb-1', knowledge_id: 'doc-1', ...overrides,
  }
}

test('scope filters match exact knowledge bases and documents with surrounding whitespace ignored', () => {
  assert.ok(matchesPendingTaskScope(pending('a'), ' kb-1 ', ' doc-1 '))
  assert.ok(matchesPendingTaskScope(pending('a')))
  assert.equal(matchesPendingTaskScope(pending('a'), 'kb'), false)
  assert.equal(matchesPendingTaskScope(pending('a'), '', 'doc-2'), false)
})

test('only pending document tasks with a server-advertised cancel action can be selected', () => {
  assert.ok(canSelectPendingTask(pending('a')))
  for (const overrides of [
    { state: 'active' as const }, { allowed_actions: [] }, { knowledge_id: undefined }, { tenant_id: 0 },
  ]) assert.equal(canSelectPendingTask(pending('a', overrides)), false)
})

test('submission excludes stale, hidden and newly active selections, deduplicates and bounds the batch', () => {
  const tasks = [pending('valid'), pending('active', { state: 'active' }), pending('valid')]
  assert.deepEqual(selectedPendingTaskIDs(tasks, ['missing', 'valid', 'active', 'hidden']), ['valid'])
  const many = Array.from({ length: 205 }, (_, i) => pending(String(i)))
  assert.deepEqual(selectedPendingTaskIDs(many, many.map(task => task.id)),
    Array.from({ length: 200 }, (_, i) => String(i)))
})
