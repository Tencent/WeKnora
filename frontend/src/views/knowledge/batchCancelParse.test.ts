import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import { cancelParseRequests, MAX_BATCH_CANCEL_PARSE, selectedActiveParses } from './batchCancelParse'

test('selects only loaded, active documents, keeping one entry per ID', () => {
  const rows = [
    { id: 'queued', parse_status: 'pending' },
    { id: 'parsing', parse_status: 'processing' },
    { id: 'finishing', parse_status: 'finalizing' },
    { id: 'finishing', parse_status: 'finalizing' },
    { id: 'done', parse_status: 'completed' },
    { id: 'stopped', parse_status: 'cancelled' },
    { id: 'unknown' },
    { id: 'not-selected', parse_status: 'processing' },
  ]
  const selected = new Set(['queued', 'parsing', 'finishing', 'done', 'stopped', 'unknown', 'not-loaded'])
  assert.deepEqual(selectedActiveParses(rows, selected), ['queued', 'parsing', 'finishing'])
})

test('submits in order and distinguishes rejected responses and exceptions from successful stops', async () => {
  let inFlight = false
  const calls: string[] = []
  const result = await cancelParseRequests(['a','b','c'], async id => {
    assert.equal(inFlight, false)
    inFlight = true
    calls.push(id)
    await Promise.resolve()
    inFlight = false
    if (id === 'c') throw new Error('Already finished')
    return { success: id === 'a' }
  }, () => true)
  assert.deepEqual(calls, ['a','b','c'])
  assert.deepEqual(result, { cancelled: ['a'], failed: ['b','c'] })
})

test('leaving the knowledge base prevents remaining requests', async () => {
  let current = true
  const result = await cancelParseRequests(['a','b'], async id => {
    assert.equal(id, 'a')
    current = false
    return { success: true }
  }, () => current)
  assert.deepEqual(result, { cancelled: ['a'], failed: [] })
})

function stopActionFixture() {
  const source = readFileSync(new URL('./KnowledgeBase.vue', import.meta.url), 'utf8')
  const start = source.indexOf('const confirmBatchStopParses =')
  const end = source.indexOf('};', source.indexOf('  } finally', start)) + 2
  const calls: string[] = []
  const reloaded: string[] = []
  const notices: Array<[number, number, number]> = []
  const ctx = {
    canStopSelectedParses: { value: true },
    batchCancellingParse: { value: false },
    batchDeleting: { value: false },
    batchReparsing: { value: false },
    batchDownloading: { value: false },
    batchTagging: { value: false },
    selectedActiveParseIds: { value: ['ok', 'failed'] },
    selectedIds: { value: new Set(['ok', 'failed', 'completed']) },
    MAX_BATCH_CANCEL_PARSE,
    statusPollGeneration: 0,
    statusPollingDisposed: false,
    kbId: { value: 'kb-active' },
    cancelParseRequests,
    cancelKnowledgeParse: async (id: string) => {
      calls.push(id)
      return { success: id === 'ok' }
    },
    loadKnowledgeFiles: (kbId: string) => reloaded.push(kbId),
    t: (_key: string, { cancelled, failed, skipped }: { cancelled: number; failed: number; skipped: number }) =>
      [cancelled, failed, skipped],
    MessagePlugin: { warning: (message: [number, number, number]) => notices.push(message) },
  }
  const submit = runInNewContext(`${source.slice(start, end)}\nconfirmBatchStopParses`, ctx) as () => Promise<void>
  return { ctx, submit, calls, reloaded, notices }
}

test('real stop action preserves failed and completed selections and reloads the original knowledge base', async () => {
  const { ctx, submit, calls, reloaded, notices } = stopActionFixture()
  await submit()
  assert.deepEqual(calls, ['ok', 'failed'])
  assert.deepEqual([...ctx.selectedIds.value], ['failed', 'completed'])
  assert.deepEqual(reloaded, ['kb-active'])
  assert.equal(ctx.batchCancellingParse.value, false)
  assert.deepEqual(JSON.parse(JSON.stringify(notices)), [[1, 1, 0]])
})

test('real stop action skips read-only and oversized selections', async () => {
  const { ctx, submit, calls } = stopActionFixture()
  ctx.canStopSelectedParses.value = false
  await submit()
  ctx.canStopSelectedParses.value = true
  ctx.selectedActiveParseIds.value = Array.from({ length: MAX_BATCH_CANCEL_PARSE + 1 }, (_, index) => String(index))
  await submit()
  assert.deepEqual(calls, [])
})

test('permissions lost mid-batch stop further requests and count unattempted documents as skipped', async () => {
  const { ctx, submit, calls, reloaded, notices } = stopActionFixture()
  ctx.cancelKnowledgeParse = async id => {
    calls.push(id)
    ctx.canStopSelectedParses.value = false
    return { success: true }
  }
  await submit()
  assert.deepEqual(calls, ['ok'])
  assert.deepEqual([...ctx.selectedIds.value], ['failed', 'completed'])
  assert.deepEqual(reloaded, ['kb-active'])
  assert.deepEqual(JSON.parse(JSON.stringify(notices)), [[1, 0, 1]])
})
