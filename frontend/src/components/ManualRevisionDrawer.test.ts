import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { fixture, flush } from '../test-utils/vueFixture.ts'
import * as revisionDiff from '../utils/wikiRevisionDiff.ts'

function deferred() {
  let resolve!: (value: any) => void
  const promise = new Promise<any>(yes => { resolve = yes })
  return { promise, resolve }
}
function row(version: number, content = `Body ${version}`) {
  return { knowledge_id: 'a', version, title: 'Runbook', content, status: 'draft', editor_id: 'editor', created_at: '2026-12-05T00:00:00Z' }
}
function setup(t: TestContext, api: Record<string, unknown> = {}) {
  return fixture(t).component(new URL('./ManualRevisionDrawer.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/utils/wikiRevisionDiff': revisionDiff,
    '@/api/knowledge-base': {
      listManualKnowledgeRevisions: async () => ({ data: { items: [row(3), row(2)], next_cursor: 2 } }),
      getManualKnowledgeRevision: async (_id: string, version: number) => ({ data: row(version) }),
      ...api,
    },
  }, { visible: true, knowledgeId: 'a' })
}

test('history compares complete stored sources and pages older versions', async t => {
  const cursors: number[] = []
  const p = setup(t, { listManualKnowledgeRevisions: async (_id: string, before: number) => {
    cursors.push(before)
    return { data: { items: before ? [row(1)] : [row(3), row(2)], next_cursor: before ? 0 : 2 } }
  } })
  await flush()
  assert.equal(p.vm.fromVersion, 2)
  assert.equal(p.vm.toVersion, 3)
  assert.equal(p.vm.toSnapshot.content, 'Body 3')
  assert.equal(p.vm.sections[0].field, 'content')
  assert.equal(p.vm.sections[0].lines.find((line: any) => line.type === 'del').text, 'Body 2')
  await p.vm.loadPage(2)
  assert.deepEqual(cursors, [0, 2])
  assert.equal(p.vm.revisions.length, 3)
  assert.equal(p.vm.nextCursor, 0)
})

test('a late comparison cannot replace the currently selected pair', async t => {
  const old = deferred()
  const p = setup(t, { getManualKnowledgeRevision: async (_id: string, version: number) =>
    version === 2 ? old.promise : { data: row(version) } })
  await flush()
  p.vm.fromVersion = 1
  p.vm.toVersion = 1
  await flush()
  assert.equal(p.vm.toSnapshot.version, 1)
  old.resolve({ data: row(2) })
  await flush()
  assert.equal(p.vm.fromSnapshot.version, 1)
  assert.equal(p.vm.toSnapshot.version, 1)
})

test('history from another document cannot appear after switching documents', async t => {
  const old = deferred()
  const p = setup(t, { listManualKnowledgeRevisions: async (id: string) =>
    id === 'a' ? old.promise : { data: { items: [], next_cursor: 0 } } })
  p.vm.$.props.knowledgeId = 'b'
  await flush()
  old.resolve({ data: { items: [row(99)], next_cursor: 0 } })
  await flush()
  assert.equal(p.vm.revisions.length, 0)
  assert.equal(p.vm.toSnapshot, undefined)
})

test('a failed history read stays retryable instead of appearing empty', async t => {
  let fail = true
  const p = setup(t, { listManualKnowledgeRevisions: async () => {
    if (fail) throw new Error('offline')
    return { data: { items: [row(1)], next_cursor: 0 } }
  } })
  await flush()
  assert.equal(p.vm.failed, true)
  fail = false
  await p.vm.loadPage()
  await flush()
  assert.equal(p.vm.failed, false)
  assert.equal(p.vm.view, 'source')
  assert.equal(p.vm.toSnapshot.content, 'Body 1')
})
