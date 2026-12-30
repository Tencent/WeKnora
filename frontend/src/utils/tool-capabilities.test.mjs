import assert from 'node:assert/strict'
import test from 'node:test'
import { deriveKbFilterFromTools, evaluateToolRequirement, toolsConsumeFiles } from './tool-capabilities.ts'

const wikiOnly = { vector: false, keyword: false, wiki: true, graph: false, faq: false }

test('document readers are usable on a wiki-only knowledge base', () => {
  for (const tool of ['read_document', 'list_documents']) {
    assert.deepEqual(evaluateToolRequirement(tool, wikiOnly, true), { ok: true, missKind: 'none' })
  }
  assert.equal(evaluateToolRequirement('search_knowledge', wikiOnly, true).ok, false)
})

test('document readers do not widen a RAG agent KB filter to wiki-only bases', () => {
  const rag = deriveKbFilterFromTools(['search_knowledge', 'read_document', 'list_documents'])
  assert.deepEqual([...rag.any_of].sort(), ['keyword', 'vector'])

  const wiki = deriveKbFilterFromTools(['wiki_search', 'wiki_read_page', 'read_document'])
  assert.deepEqual(wiki.any_of, ['wiki'])

  const readerOnly = deriveKbFilterFromTools(['read_document'])
  assert.deepEqual([...readerOnly.any_of].sort(), ['keyword', 'vector', 'wiki'])

  assert.equal(deriveKbFilterFromTools(['thinking']), null)
})

test('retired database_query does not restrict knowledge base selection', () => {
  assert.equal(deriveKbFilterFromTools(['database_query']), null)
  assert.deepEqual(deriveKbFilterFromTools(['database_query', 'wiki_search']).any_of, ['wiki'])
  assert.equal(toolsConsumeFiles(['database_query', 'wiki_search']), false)
  assert.equal(toolsConsumeFiles(['database_query', 'read_document']), true)
  assert.equal(toolsConsumeFiles(['database_query']), toolsConsumeFiles([]))
})

test('structured and legacy table tool settings require a chunk index', () => {
  for (const name of ['query_table', 'data_analysis', 'data_schema']) {
    assert.equal(evaluateToolRequirement(name, wikiOnly, true).ok, false)
    assert.equal(evaluateToolRequirement(name, { ...wikiOnly, keyword: true }, true).ok, true)
    assert.deepEqual([...deriveKbFilterFromTools([name]).any_of].sort(), ['keyword', 'vector'])
  }
})
