import assert from 'node:assert/strict'
import test from 'node:test'
import { createArtifactAttachmentLoader } from './artifactAttachment.ts'
import type { ArtifactLibraryItem } from '../api/artifacts'

const artifact: ArtifactLibraryItem = {
  session_id: 'source', message_id: 'message', index: 2, file_name: 'report.md',
  file_type: 'text/markdown', file_size: 6, source_path: '/workspace/report.md',
  session_title: 'A previous conversation', created_at: '', version_count: 1,
}
function fixture(download = async () => new Blob(['report'], { type: 'text/markdown' })) {
  const files: File[] = []
  const loading: boolean[] = []
  let scope = 'first'
  let count = 0
  let downloads = 0
  const loader = createArtifactAttachmentLoader({
    scope: () => scope, count: () => count, maxFiles: 5, maxBytes: 10,
    download: async item => { assert.equal(item, artifact); downloads++; return download() },
    attach: async file => { files.push(file); count++ }, loading: value => loading.push(value),
  })
  return { loader, files, loading, count: (value: number) => { count = value },
    scope: (value: string) => { scope = value }, downloads: () => downloads }
}

test('copies actual artifact bytes and name into the existing attachment pipeline', async () => {
  const f = fixture()
  assert.equal(await f.loader.add(artifact), true)
  assert.equal(f.files[0]?.name, 'report.md')
  assert.equal(f.files[0]?.type, 'text/markdown')
  assert.equal(await f.files[0]?.text(), 'report')
  assert.deepEqual(f.loading, [true, false])
})

test('full attachment capacity is rejected before downloading', async () => {
  const f = fixture(); f.count(5)
  await assert.rejects(f.loader.add(artifact), /too_many/)
  assert.equal(f.downloads(), 0)
})

test('oversized artifact metadata is rejected before downloading', async () => {
  const f = fixture()
  await assert.rejects(f.loader.add({ ...artifact, file_size: 11 }), /too_large/)
  assert.equal(f.downloads(), 0)
})

test('the downloaded size is checked even when metadata understates it', async () => {
  const f = fixture(async () => new Blob(['a'.repeat(11)]))
  await assert.rejects(f.loader.add(artifact), /too_large/)
  assert.equal(f.files.length, 0)
  assert.deepEqual(f.loading, [true, false])
})

test('a duplicate click does not launch a second download', async () => {
  let resolve!: (value: Blob) => void
  const f = fixture(() => new Promise<Blob>(r => { resolve = r }))
  const first = f.loader.add(artifact)
  assert.equal(await f.loader.add(artifact), false)
  assert.equal(f.downloads(), 1)
  resolve(new Blob(['report']))
  assert.equal(await first, true)
})

for (const cancel of [false, true]) {
  test(`${cancel ? 'unmount/cancellation' : 'session, agent or tenant change'} discards a late download`, async () => {
    let resolve!: (value: Blob) => void
    const f = fixture(() => new Promise<Blob>(r => { resolve = r }))
    const pending = f.loader.add(artifact)
    if (cancel) f.loader.cancel()
    else f.scope('another context')
    resolve(new Blob(['report']))
    assert.equal(await pending, false)
    assert.equal(f.files.length, 0)
    assert.equal(f.loading.at(-1), false)
  })
}

test('download authorization failures reach the caller without attaching bytes', async () => {
  const f = fixture(async () => { throw new Error('session not found') })
  await assert.rejects(f.loader.add(artifact), /session not found/)
  assert.equal(f.files.length, 0)
  assert.deepEqual(f.loading, [true, false])
})

test('attachment capacity is rechecked after the download', async () => {
  let resolve!: (value: Blob) => void
  const f = fixture(() => new Promise<Blob>(r => { resolve = r }))
  const pending = f.loader.add(artifact); f.count(5); resolve(new Blob(['report']))
  await assert.rejects(pending, /too_many/)
  assert.equal(f.files.length, 0)
})
