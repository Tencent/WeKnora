import assert from 'node:assert/strict'
import test from 'node:test'
import { ref } from 'vue'
import { createUploadTasks } from './uploadTasksCore.ts'
import { createUploadQueue, type UploadBatch, type UploadQueueDeps } from './uploadQueue.ts'
import { itemPhase, summarizeItems, type UploadItem } from './uploadTasksState.ts'
import { filterUploadFiles } from '../views/knowledge/utils/uploadSources.ts'

const file = (i: number) => ({ name: `file-${i}.txt`, size: 100 + i, webkitRelativePath: `folder-${i}/file-${i}.txt` }) as File
const timers = { setTimer: () => 0, clearTimer: () => {} }
const flush = () => new Promise(resolve => setImmediate(resolve))
const batch = { kbId: 'kb', kbName: 'KB', targetFolder: 'destination', tagIds: ['tag'], processConfig: { chunking_config: {} } } as UploadBatch

for (const [total, success] of [[11, 10], [67, 66], [67, 5]]) {
  test(`${total} files: ${success} ready, ${total - success} HTTP failures with diagnostics`, async () => {
    let sent = 0
    const refreshes: boolean[] = []
    const tasks = createUploadTasks({
      upload: async (_batch, payload, progress) => {
        const index = sent++
        progress(0.5)
        if (index >= success) throw { status: 500, error: { code: 'storage_error', message: `failed ${payload.file.name}` }, request_id: `request-${index}` }
        progress(1)
        return { success: true, data: { id: `k-${index}`, parse_status: 'completed' } }
      },
      queryStatus: async () => [], owner: [], timers,
      emitListRefresh: (_kb, settled) => refreshes.push(settled),
    })
    tasks.enqueue({ ...batch, uploads: Array.from({ length: total }, (_, i) => ({ file: file(i) })) })
    await flush()
    const summary = tasks.summary.value
    assert.equal(summary.total, total)
    assert.equal(summary.ready, success)
    assert.equal(summary.upload_failed, total - success)
    assert.equal(summary.parse_failed, 0)
    assert.equal(summary.retryable, total - success)
    for (const item of tasks.items.filter(item => item.transfer === 'failed')) {
      assert.match(item.error!, new RegExp(item.name))
      assert.equal(item.httpStatus, 500)
      assert.equal(item.businessCode, 'storage_error')
      assert.ok(item.requestId)
      assert.ok(item.relativePath)
    }
    assert.ok(refreshes.length > 0, 'first created file refreshes immediately')
    tasks.dismiss()
    assert.equal(tasks.items.length, total, 'closing preserves history')
    assert.equal(tasks.collapsed.value, true)
  })
}

for (const [total, eligible] of [[67, 54], [219, 190], [13, 0]]) {
  test(`preflight retains all ${total} originals, including ${total - eligible} skipped files`, async () => {
    const originals = Array.from({ length: total }, (_, i) => ({ ...file(i), name: i < eligible ? `ok-${i}.txt` : `skip-${i}.docx` }) as File)
    const checked = filterUploadFiles(originals, { supportedFileTypes: ['txt'] })
    const tasks = createUploadTasks({ upload: async () => ({ success: true, data: { id: 'k', parse_status: 'completed' } }), queryStatus: async () => [], owner: [], emitListRefresh: () => {}, timers })
    tasks.enqueue({ ...batch, uploads: checked.validFiles.map(file => ({ file })), rejectedFiles: checked.rejectedFiles })
    await flush()
    const summary = tasks.summary.value
    assert.equal(summary.total, total)
    assert.equal(summary.eligible, eligible)
    assert.equal(summary.skipped, total - eligible)
    assert.equal(summary.ready, eligible)
    assert.equal(tasks.items.filter(item => item.transfer === 'skipped').length, total - eligible)
    assert.ok(checked.rejectedFiles.every(entry => entry.reason === 'no_engine'))
    assert.equal(summary.upload_failed, 0)
  })
}

test('an explicitly empty engine list never falls back to a whitelist', () => {
  assert.equal(filterUploadFiles([file(0)], { supportedFileTypes: [] }).validFiles.length, 0)
})

test('saving and uploading have distinct counts while both occupy a request slot', () => {
  const base = { id: 'a', batchId: 'batch', name: 'a.txt', relativePath: '', size: 100, transfer: 'uploading' as const }
  const summary = summarizeItems([{ ...base, loaded: 100 }, { ...base, id: 'b', loaded: 50 }])
  assert.equal(summary.saving, 1)
  assert.equal(summary.uploading, 1)
  assert.equal(summary.stage, 'uploading')
})

test('files removed in confirmation remain cancelled and retain their retry payload', async () => {
  const sent: string[] = []
  const tasks = createUploadTasks({
    upload: async (actualBatch, payload) => {
      assert.equal(actualBatch.targetFolder, batch.targetFolder)
      assert.deepEqual(actualBatch.tagIds, batch.tagIds)
      assert.deepEqual(actualBatch.processConfig, batch.processConfig)
      sent.push(payload.fileName!)
      return { success: true, data: { id: payload.file.name, parse_status: 'completed' } }
    },
    queryStatus: async () => [], emitListRefresh: () => {}, owner: [], timers,
  })
  tasks.enqueue({ ...batch, uploads: [{ file: file(0), fileName: 'destination/0.txt' }], cancelledUploads: [{ file: file(1), fileName: 'destination/1.txt' }] })
  await flush()
  assert.equal(tasks.summary.value.total, 2)
  assert.equal(tasks.summary.value.cancelled, 1)
  assert.deepEqual(sent, ['destination/0.txt'])
  await tasks.retryItem(tasks.items.find(item => item.transfer === 'cancelled')!.id)
  assert.deepEqual(sent, ['destination/0.txt', 'destination/1.txt'])
})

test('parse failure returned directly by upload retains error and counts as uploaded', async () => {
  const items: UploadItem[] = []
  const queue = createUploadQueue(items, [], {
    concurrency: 3, pollIntervalMs: 1, pollChunkSize: 40, timers,
    upload: async () => ({ success: true, data: { id: 'k', parse_status: 'failed', error_message: 'parser crashed' } }),
    queryStatus: async () => null, onTransferEnd: () => {},
  })
  queue.add(batch, [{ file: file(0) }])
  await flush()
  assert.equal(items[0].parseError, 'parser crashed')
  assert.equal(itemPhase(items[0]), 'parse_failed')
  const summary = summarizeItems(items)
  assert.equal(summary.uploaded, 1)
  assert.equal(summary.parse_failed, 1)
  assert.equal(summary.upload_failed, 0)
})

test('polling uses at most four requests and a failed query never becomes an upload failure', async () => {
  let active = 0, peak = 0, calls = 0
  const items: UploadItem[] = []
  const queue = createUploadQueue(items, [], {
    concurrency: 3, pollIntervalMs: 1, pollChunkSize: 1, pollConcurrency: 4, timers,
    upload: async (_batch, payload) => ({ success: true, data: { id: payload.file.name, parse_status: 'processing' } }),
    queryStatus: async () => { active++; calls++; peak = Math.max(peak, active); await flush(); active--; throw new Error('offline') },
    onTransferEnd: () => {},
  })
  queue.add(batch, Array.from({ length: 219 }, (_, i) => ({ file: file(i) })))
  await flush()
  await queue.pollNow()
  assert.equal(calls, 219)
  assert.equal(peak, 4)
  assert.equal(summarizeItems(items).upload_failed, 0)
  assert.ok(items.every(item => item.statusError && itemPhase(item) === 'parsing'))
})

test('retry of a timeout verifies the saved result and never sends another copy', async () => {
  let sends = 0, verifications = 0
  const items: UploadItem[] = []
  const deps: UploadQueueDeps = {
    concurrency: 3, pollIntervalMs: 1, pollChunkSize: 40, timers,
    upload: async () => { sends++; throw { kind: 'timeout', code: 'ECONNABORTED', request_id: 'timeout-request' } },
    verifyUpload: async (actualBatch, payload) => { verifications++; assert.equal(actualBatch.targetFolder, batch.targetFolder); assert.equal(payload.file.name, file(0).name); await flush(); return { id: 'saved', parse_status: 'completed' } },
    queryStatus: async () => [], onTransferEnd: () => {},
  }
  const queue = createUploadQueue(items, [], deps)
  queue.add(batch, [{ file: file(0), fileName: 'destination/file-0.txt' }])
  await flush()
  await Promise.all([queue.retry(items[0].id), queue.retry(items[0].id)])
  assert.equal(sends, 1)
  assert.equal(verifications, 1)
  assert.equal(items[0].knowledgeId, 'saved')
  assert.equal(itemPhase(items[0]), 'ready')
})

test('a timeout matching an older duplicate does not inflate the uploaded count', async () => {
  const items: UploadItem[] = []
  let uploadId = '', sends = 0
  const queue = createUploadQueue(items, [], {
    concurrency: 3, pollIntervalMs: 1, pollChunkSize: 40, timers,
    upload: async (_batch, payload, progress) => {
      uploadId = payload.uploadId!
      sends++
      progress(0.5)
      throw { kind: 'timeout' }
    },
    verifyUpload: async (_batch, payload) => {
      assert.equal(payload.uploadId, uploadId)
      assert.match(uploadId, /^[a-f0-9]{32}$/)
      return { id: 'older-existing-file', parse_status: 'completed', verification: 'duplicate' }
    },
    queryStatus: async () => [], onTransferEnd: () => {},
  })
  queue.add(batch, [{ file: file(0) }])
  await flush()
  await queue.retry(items[0].id)
  assert.equal(sends, 1)
  assert.equal(summarizeItems(items).duplicate, 1)
  assert.equal(summarizeItems(items).uploaded, 0)
  assert.equal(items[0].loaded, 50, 'verification must not invent sent bytes for a duplicate')
})

test('account changes discard history and in-flight verification cannot restore it', async () => {
  const owner = ref('u1')
  let resolve!: (value: any) => void
  const tasks = createUploadTasks({
    upload: async () => { throw { kind: 'timeout' } },
    verifyUpload: () => new Promise(done => { resolve = done }), queryStatus: async () => [],
    emitListRefresh: () => {}, owner: [owner], timers,
  })
  tasks.enqueue({ ...batch, uploads: [{ file: file(0) }] })
  await flush()
  const pending = tasks.retryItem(tasks.items[0].id)
  owner.value = 'u2'
  resolve({ id: 'old-owner-record', parse_status: 'completed' })
  await pending
  assert.equal(tasks.items.length, 0)
  assert.equal(tasks.visible.value, false)
})
