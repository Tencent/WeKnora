import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { fixture } from '../../test-utils/vueFixture.ts'

test('document progress API keeps administrator defaults and binds scoped endpoints', async t => {
  const calls: Array<{ method: string; path: string; body?: unknown }> = []
  const source = readFileSync(new URL('./documentProgress.ts', import.meta.url), 'utf8')
  const api = fixture(t).evaluate(source, {
    '@/utils/request': {
      get: async (path: string, body?: unknown) => { calls.push({ method: 'GET', path, body }); return {} },
      post: async (path: string, body?: unknown) => { calls.push({ method: 'POST', path, body }); return {} },
    },
  })
  const query = { page: 1, page_size: 25, status: 'unfinished' }
  await api.listDocumentProgress(query)
  await api.startDocumentWiki({ count: 1 })
  await api.listDocumentProgress(query, 'kb-owned')
  await api.getDocumentProgress('doc one', 'kb-owned')
  await api.startDocumentWiki({ count: 1, knowledge_id: 'doc' }, 'kb-owned')
  assert.deepEqual(calls.map(c => c.path), [
    '/api/v1/system/admin/runtime/documents',
    '/api/v1/system/admin/runtime/documents/wiki-start',
    '/api/v1/knowledgebase/kb-owned/wiki/document-progress',
    '/api/v1/knowledgebase/kb-owned/wiki/document-progress/doc%20one',
    '/api/v1/knowledgebase/kb-owned/wiki/document-progress/start',
  ])
  const before = calls.length
  for (const scope of ['', ' kb ', 'k'.repeat(65)]) {
    assert.throws(() => api.listDocumentProgress(query, scope), /Invalid knowledge base scope/)
    assert.throws(() => api.getDocumentProgress('doc', scope), /Invalid knowledge base scope/)
    assert.throws(() => api.startDocumentWiki({ count: 1 }, scope), /Invalid knowledge base scope/)
  }
  assert.equal(calls.length, before, 'invalid KB scope must never fall back to a platform-wide endpoint')
})
