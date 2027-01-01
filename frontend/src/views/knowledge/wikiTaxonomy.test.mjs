import assert from 'node:assert/strict'
import test from 'node:test'
import { parseTaxonomy, taxonomyFields } from './wikiTaxonomy.ts'

test('Wiki categories round-trip with a shared fallback and can be cleared', () => {
  const fields = taxonomyFields()
  assert.equal(parseTaxonomy(fields), undefined)
  fields.taxonomyCategories = '[{"name":"升级","description":"OS"},{"name":"未分类"}]'
  fields.taxonomyFallback = ' 未分类 '
  const saved = parseTaxonomy(fields)
  assert.equal(saved.fallback, '未分类')
  const reopened = taxonomyFields(saved)
  assert.deepEqual(parseTaxonomy(reopened), saved)
  for (const text of ['', '[]']) {
    reopened.taxonomyCategories = text
    assert.deepEqual(parseTaxonomy(reopened), { categories: [], fallback: '' })
  }
})

test('Wiki categories reject malformed JSON, missing names and non-text descriptions', () => {
  for (const text of ['[', '{}', '[null]', '[{"name":" "}]', '[{"name":"OS","description":1}]']) {
    assert.throws(() => parseTaxonomy({ ...taxonomyFields(), taxonomyCategories: text }))
  }
})
