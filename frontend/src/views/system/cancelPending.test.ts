import test from 'node:test'
import assert from 'node:assert/strict'
import { cancelPendingSnapshot } from './cancelPending'
import type { RuntimeTask, RuntimeTasksResponse } from '../../api/system/index'
const task = (id: string, knowledge: string, can = true): RuntimeTask => ({ id, queue: 'graph', type: 'chunk:extract', state: 'pending', retried: 0, max_retry: 3, tenant_id: 1, knowledge_id: knowledge, allowed_actions: can ? ['cancel'] : [] })
const page = (tasks: RuntimeTask[], next_cursor = ''): RuntimeTasksResponse => ({ available: true, page_size: 100, tasks, has_more: Boolean(next_cursor), next_cursor })
test('scans all pages first, deduplicates documents, reports unsupported tasks', async () => {
 const calls: string[] = []
 const out = await cancelPendingSnapshot(['graph', 'wiki'], async (q, c) => { calls.push(`read:${q}:${c}`); return q === 'wiki' ? page([]) : c ? page([task('3','b'), task('4','c',false)]) : page([task('1','a'),task('2','a')], 'next') }, async (_, id) => { calls.push(`cancel:${id}`) }, () => {}, () => false)
 assert.deepEqual(calls, ['read:graph:', 'read:graph:next', 'read:wiki:', 'cancel:1','cancel:3'])
 assert.deepEqual([out.succeeded, out.grouped, out.skipped, out.failures.length, out.total], [2,1,1,0,4])
})
test('page failure causes no cancellation', async () => {
 let calls = 0
 await assert.rejects(cancelPendingSnapshot(['graph'], async (_, c) => { if (c) throw new Error('expired'); return page([task('1','a')], 'next') }, async () => { calls++ }, () => {}, () => false), /expired/)
 assert.equal(calls, 0)
})
test('failed cancellation can try another task for same document', async () => {
 const out = await cancelPendingSnapshot(['graph'], async () => page([task('1','a'),task('2','a')]), async (_, id) => { if (id === '1') throw new Error('conflict') }, () => {}, () => false)
 assert.equal(out.succeeded, 1); assert.equal(out.failures.length, 1)
})
test('leaving stops subsequent document cancellations', async () => {
 let stop = false; const calls: string[] = []
 const out = await cancelPendingSnapshot(['graph'], async () => page([task('1','a'),task('2','b')]), async (_, id) => { calls.push(id); stop = true }, () => {}, () => stop)
 assert.deepEqual(calls, ['1']); assert.equal(out.stopped, true)
})
