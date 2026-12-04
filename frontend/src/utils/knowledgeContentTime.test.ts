import assert from 'node:assert/strict'
import test from 'node:test'
import { formatKnowledgeTime, knowledgeContentTimeHint, knowledgeContentTimeLabel } from './knowledgeContentTime'

test('content clock uses Beijing minute precision independently of browser timezone', () => {
  assert.equal(formatKnowledgeTime('2026-12-04T18:05:31Z'), '2026-12-05 02:05')
  assert.equal(formatKnowledgeTime('broken'), '')
})

test('historical document addition is displayed with explicit provenance in the tooltip', () => {
  const kb = { knowledge_count: 3, content_updated_at: '2026-10-29T00:15:00Z', content_updated_at_source: 'document_added', created_at: '2026-10-25T00:00:00Z' }
  assert.equal(knowledgeContentTimeLabel(kb), '更新于 2026-10-29 08:15')
  assert.equal(knowledgeContentTimeHint(kb), '创建于 2026-10-25 08:00（北京时间）；按最近文档添加时间计算')
  assert.doesNotMatch(knowledgeContentTimeHint({ ...kb, content_updated_at_source: 'content_change' }), /按最近文档/)
})
test('empty and historical knowledge bases never fabricate a precise update time', () => {
  assert.equal(knowledgeContentTimeLabel({knowledge_count: 0, content_updated_at: '2026-12-01T00:00:00Z'}), '暂无文档')
  assert.equal(knowledgeContentTimeLabel({knowledge_count: 2, created_at: '2026-12-01T00:00:00Z'}), '内容更新时间未知')
  assert.equal(knowledgeContentTimeLabel({type: 'faq', chunk_count: 0}), '暂无文档')
  assert.equal(knowledgeContentTimeLabel({knowledge_count: 2, content_updated_at: '2026-12-01T00:00:00Z'}), '更新于 2026-12-01 08:00')
})
