import assert from 'node:assert/strict'
import test from 'node:test'
import { findReferenceConflicts } from './referenceConflicts.ts'

const document = (knowledge_id: string, content: string) => ({
  id: knowledge_id + '-chunk',
  knowledge_id,
  knowledge_title: knowledge_id,
  chunk_type: 'text',
  content,
})

test('shows both original passages once, even with repeated hits from the same document', () => {
  const a = document('Manual', '售后服务\n商品签收后支持７天无理由退货。运费自理。')
  const b = document('Policy', '商品签收后支持 3 天无理由退货。')
  assert.deepEqual(findReferenceConflicts([a, a, b, b]), [[
    { ref: a, excerpt: '商品签收后支持７天无理由退货。' },
    { ref: b, excerpt: '商品签收后支持 3 天无理由退货。' },
  ]])
})

test('recognizes explicit permissions and quantities in otherwise identical statements', () => {
  for (const [left, right] of [
    ['定制商品支持退款。', '定制商品不支持退款。'],
    ['签收后7天内允许退货。', '签收后7天内不允许退货。'],
    ['本场馆允许携带宠物', '本场馆禁止携带宠物'],
    ['Returns are permitted.', 'Returns are not permitted.'],
    ['Refunds within 1 day.', 'Refunds within 7 days.'],
    ['服务费率为2.5%。', '服务费率为2.75%。'],
    ['每日补贴上限为200元。', '每日补贴上限为300元。'],
  ]) {
    const a = document('A', left)
    const b = document('B', right)
    assert.equal(findReferenceConflicts([a, b]).length, 1, left)
    assert.equal(findReferenceConflicts([b, a]).length, 1, right)
  }
})

test('keeps scope, units, dates and distinct conditions apart', () => {
  for (const [left, right] of [
    ['费率 5.00 %', '费率 5％'],
    ['会员支持7天退货', '普通会员支持3天退货'],
    ['签收后7天内允许退货。', '签收后14天内不允许退货。'],
    ['退换货限7天', '退换货限7个工作日'],
    ['限时优惠7天', '限时优惠5小时'],
    ['2025年退货期为3天', '2026年退货期为7天'],
    ['售后服务期为3至7天', '售后服务期为3至8天'],
    ['休息日允许带宠物', '工作日禁止带宠物'],
    ['购买3天后允许退货', '购买7天后允许退货的条件不同'],
    ['3天', '7天'],
    ['第3条', '第7条'],
    ['退款政策见第3页', '退款政策见第7页'],
  ]) {
    assert.deepEqual(findReferenceConflicts([document('A', left), document('B', right)]), [], left)
  }
})

test('bounds the number of comparisons shown per answer and ignores questions', () => {
  const a = document('A', '允许退款？\n退货期为7天。手续费5%。允许外带。支持邮寄。')
  const b = document('B', '不允许退款。\n退货期为3天。手续费10%。禁止外带。不支持邮寄。')
  const pairs = findReferenceConflicts([a, b])
  assert.deepEqual(pairs.map(([first]) => first.excerpt), ['退货期为7天。', '手续费5%。', '允许外带。'])
})

test('requires distinct, identified knowledge sources, never web or tool output', () => {
  const a = document('A', '退货期为7天')
  const b = document('B', '退货期为3天')
  for (const other of [
    { ...b, knowledge_id: 'A' },
    { ...b, knowledge_id: '' },
    { ...b, chunk_type: 'web_search' },
    { ...b, chunk_type: 'tool_result' },
    { ...b, content: '' },
  ]) {
    assert.deepEqual(findReferenceConflicts([a, other]), [])
  }
})

test('finds a cross-document disagreement even when the first fact agrees with both documents', () => {
  const a = document('A', '退货期为7天')
  const b = document('B', '退货期为7天')
  const updated = { ...document('A', '退货期为3天'), id: 'second-chunk' }
  const expected = [{ ref: updated, excerpt: updated.content }, { ref: b, excerpt: b.content }]
  assert.deepEqual(findReferenceConflicts([a, updated, b]), [expected])
  assert.deepEqual(findReferenceConflicts([a, b, updated]), [expected.reverse()])
  assert.deepEqual(findReferenceConflicts([a, updated]), [])
})
