import assert from 'node:assert/strict'
import test from 'node:test'
import { formatKnowledgeTime, knowledgeContentTimeLabel } from './knowledgeContentTime'

test('content clock uses Beijing minute precision independently of browser timezone', () => {
  assert.equal(formatKnowledgeTime('2026-12-04T18:05:31Z'), '2026-12-05 02:05')
  assert.equal(formatKnowledgeTime('broken'), '')
})
test('empty and historical knowledge bases never fabricate a precise update time', () => {
  assert.equal(knowledgeContentTimeLabel({knowledge_count: 0, content_updated_at: '2026-12-01T00:00:00Z'}), '暂无文档')
  assert.equal(knowledgeContentTimeLabel({knowledge_count: 2, created_at: '2026-12-01T00:00:00Z'}), '内容更新时间未知')
  assert.equal(knowledgeContentTimeLabel({type: 'faq', chunk_count: 0}), '暂无文档')
  assert.equal(knowledgeContentTimeLabel({knowledge_count: 2, content_updated_at: '2026-12-01T00:00:00Z'}), '更新于 2026-12-01 08:00')
})
