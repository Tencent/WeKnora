import assert from 'node:assert/strict'
import test from 'node:test'
import { getAgentToolIconName } from './agent-tool-icons.ts'
import {
  getKnowledgeSearchSummaryHtml,
  getQueryText,
  getRagPipelineStepTitle,
  getWikiPageText,
} from './agent-tool-display.ts'
import { synthesizeRagPipelineToolEvents } from './rag-pipeline-history.ts'

const t = (key, params) => {
  if (key === 'agentStream.search.foundResultsFromFiles') {
    return `found ${params?.count} from ${params?.files} files`
  }
  if (key === 'agentStream.search.candidatesBelowThreshold') {
    return `matched ${params?.count}, none relevant`
  }
  if (key === 'agentStream.ragPipeline.searchingWithQuery') {
    return `searching ${params?.query}`
  }
  return key
}

test('getAgentToolIconName maps rag pipeline tools', () => {
  assert.equal(getAgentToolIconName('query_understand'), 'ai-search')
  assert.equal(getAgentToolIconName('knowledge_search'), 'data-search')
})

test('getAgentToolIconName maps the consolidated knowledge tools and their retired names alike', () => {
  assert.equal(getAgentToolIconName('search_knowledge'), 'data-search')
  assert.equal(getAgentToolIconName('search_knowledge', 'web'), 'internet')
  assert.equal(getAgentToolIconName('read_document'), 'file-search')
  assert.equal(getAgentToolIconName('list_documents'), 'file-search')
  assert.equal(getAgentToolIconName('list_knowledge_chunks'), 'file-search')
  assert.equal(getAgentToolIconName('get_document_info'), 'file-search')
})

test('getAgentToolIconName maps sandbox shell tools to the terminal icon', () => {
  assert.equal(getAgentToolIconName('shell_exec'), 'terminal')
})

test('getAgentToolIconName maps skill and sandbox file tools', () => {
  assert.equal(getAgentToolIconName('read_file'), 'file')
  assert.equal(getAgentToolIconName('read_skill'), 'file')
  assert.equal(getAgentToolIconName('list_sandbox_files'), 'folder')
  assert.equal(getAgentToolIconName('read_sandbox_file'), 'file')
  assert.equal(getAgentToolIconName('execute_skill_script'), 'code')
})

test('getAgentToolIconName maps operation and product-doc tools', () => {
  assert.equal(getAgentToolIconName('find_operations'), 'task')
  assert.equal(getAgentToolIconName('run_operation'), 'terminal')
  assert.equal(getAgentToolIconName('search_weknora_docs'), 'search')
  assert.equal(getAgentToolIconName('read_weknora_doc'), 'file')
})

test('getAgentToolIconName maps Wiki tools to semantic search and reading icons', () => {
  assert.equal(getAgentToolIconName('wiki_search'), 'search')
  assert.equal(getAgentToolIconName('wiki_read_page'), 'file-search')
  assert.equal(getAgentToolIconName('wiki_read_source_doc'), 'file-search')
})

test('getQueryText joins unique query strings', () => {
  assert.equal(getQueryText({ query: 'foo', queries: ['foo', 'bar'] }), 'foo，bar')
})

test('getQueryText parses JSON-encoded queries string', () => {
  assert.equal(
    getQueryText({
      queries: '["合力天胜游泳俱乐部介绍", "合力天胜游泳训练机构", "合力天胜游泳队"]',
    }),
    '合力天胜游泳俱乐部介绍，合力天胜游泳训练机构，合力天胜游泳队',
  )
})

test('getWikiPageText supports persisted slugs arrays', () => {
  assert.equal(
    getWikiPageText({ slugs: ['entity/知识助理', 'concept/API管理'] }),
    'entity/知识助理、concept/API管理',
  )
  assert.equal(getWikiPageText('{"slug":"index"}'), 'index')
})

test('getKnowledgeSearchSummaryHtml counts documents, not knowledge bases', () => {
  const html = getKnowledgeSearchSummaryHtml(t, {
    results: [
      { knowledge_id: 'doc-a', knowledge_title: '步步高-数学-讲义.pdf' },
      { knowledge_id: 'doc-b', knowledge_title: '53高中知识清单.pdf' },
      { knowledge_id: 'doc-c', knowledge_title: '精讲册.pdf' },
    ],
    kb_counts: { '8d2ce368-ceff-4f17-9928-038bb9e1a23a': 3 },
  })
  assert.match(html, /found <strong>3<\/strong> from <strong>3<\/strong> files/)
})

test('getKnowledgeSearchSummaryHtml collapses chunks of one document', () => {
  const html = getKnowledgeSearchSummaryHtml(t, {
    results: [
      { knowledge_id: 'doc-a', knowledge_title: 'A.pdf' },
      { knowledge_id: 'doc-a', knowledge_title: 'A.pdf' },
    ],
    kb_counts: { kb1: 1, kb2: 1 },
  })
  assert.match(html, /found <strong>2<\/strong> from <strong>1<\/strong> files/)
})

test('getKnowledgeSearchSummaryHtml uses the title when knowledge_id is blank', () => {
  const html = getKnowledgeSearchSummaryHtml(t, {
    results: [
      { knowledge_id: '  ', knowledge_title: 'A.pdf' },
      { knowledge_title: 'B.pdf' },
    ],
    kb_counts: { only: 2 },
  })
  assert.match(html, /found <strong>2<\/strong> from <strong>2<\/strong> files/)
})

test('getKnowledgeSearchSummaryHtml omits a file count it cannot derive from results', () => {
  const html = getKnowledgeSearchSummaryHtml(t, {
    results: [{}, {}],
    kb_counts: { a: 1, b: 2 },
  })
  assert.equal(html, 'agentStream.search.foundResults')
})

// History puts web hits in results (knowledge_id is the URL) and used to leave
// them out of kb_counts. A mixed step must still count only documents.
test('mixed history counts documents and skips web pages', () => {
  const events = synthesizeRagPipelineToolEvents({
    knowledge_references: [
      { knowledge_id: 'doc-a', knowledge_title: '步步高-数学-讲义.pdf', chunk_type: 'text' },
      { knowledge_id: 'doc-b', knowledge_title: '53高中知识清单.pdf', chunk_type: 'text' },
      { knowledge_id: 'doc-b', knowledge_title: '53高中知识清单.pdf', chunk_type: 'text' },
      { chunk_type: 'web_search', knowledge_id: 'https://example.com/page', knowledge_title: 'A page' },
    ],
  })
  const search = events.find((event) => event.tool_name === 'knowledge_search')
  const html = getKnowledgeSearchSummaryHtml(t, search.tool_data)
  assert.match(html, /found <strong>4<\/strong> from <strong>2<\/strong> files/)
})

// Candidates that all fell below the relevance threshold never reached the
// answer, so the row must not read like a plain empty search: the difference
// points at the threshold rather than at the knowledge base.
test('getKnowledgeSearchSummaryHtml distinguishes filtered candidates from an empty search', () => {
  assert.match(
    getKnowledgeSearchSummaryHtml(t, { count: 0, candidate_count: 10 }),
    /matched <strong>10<\/strong>, none relevant/,
  )
  assert.equal(
    getKnowledgeSearchSummaryHtml(t, { count: 0, candidate_count: 0 }),
    'agentStream.search.noResults',
  )
})

test('getRagPipelineStepTitle uses query-aware search labels', () => {
  const title = getRagPipelineStepTitle(t, {
    tool_name: 'knowledge_search',
    pending: true,
    arguments: { query: '讯飞开放平台' },
  })
  assert.equal(title, 'searching 讯飞开放平台')
})

test('getRagPipelineStepTitle uses web labels when search_source is web', () => {
  const title = getRagPipelineStepTitle(t, {
    tool_name: 'knowledge_search',
    pending: false,
    success: true,
    arguments: { search_source: 'web' },
  })
  assert.equal(title, 'agentStream.toolStatus.webSearch')
})

test('getRagPipelineStepTitle keeps the web label for JSON-string tool arguments', () => {
  assert.equal(
    getRagPipelineStepTitle(t, {
      tool_name: 'knowledge_search',
      arguments: '{"search_source":"web"}',
    }),
    'agentStream.toolStatus.webSearch',
  )
  assert.equal(
    getRagPipelineStepTitle(t, {
      tool_name: 'knowledge_search',
      arguments: '{"search_source":"knowledge"}',
      tool_data: { search_source: 'web' },
    }),
    'agentStream.toolStatus.webSearch',
  )
})

test('getRagPipelineStepTitle uses attachment parsing labels', () => {
  assert.equal(
    getRagPipelineStepTitle(t, { tool_name: 'attachment_parsing', pending: true }),
    'agentStream.toolStatus.attachmentParsing',
  )
  assert.equal(
    getRagPipelineStepTitle(t, { tool_name: 'attachment_parsing', pending: false, success: true }),
    'agentStream.toolStatus.attachmentParsingDone',
  )
})
