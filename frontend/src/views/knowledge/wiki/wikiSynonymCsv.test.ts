import assert from 'node:assert/strict'
import test from 'node:test'
import { parseWikiSynonymCsv } from './wikiSynonymCsv'

test('imports UTF-8 CSV groups with quoted fields and repeated pairs', () => {
  assert.deepEqual(parseWikiSynonymCsv('\uFEFF标准名称,别名\r\n"雷霆,之刃", 雷刃 \r\n"雷霆,之刃",风暴之刃\r\n"雷霆,之刃",雷刃\r\n'), {
    groups: [{ canonical: '雷霆,之刃', aliases: ['雷刃', '风暴之刃'] }],
  })
})

test('reports invalid CSV rows and conflicts between groups', () => {
  assert.deepEqual(parseWikiSynonymCsv('"canonical,alias"\nA,B'), { error: 'header' })
  assert.deepEqual(parseWikiSynonymCsv('canonical,alias\nA,B\ninvalid'), { error: 'row', row: 3 })
  assert.deepEqual(parseWikiSynonymCsv('canonical,alias\nA,X\nB,x'), { error: 'conflict', row: 3 })
  assert.deepEqual(parseWikiSynonymCsv('canonical,alias\nA,X\nx,Y'), { error: 'conflict', row: 3 })
  assert.deepEqual(parseWikiSynonymCsv('canonical,alias\n '), { error: 'empty' })
})

test('imports 10,000 aliases with deterministic order', () => {
  const rows = Array.from({ length: 10_000 }, (_, i) => `Topic ${i % 2},Alias ${i}`)
  const result = parseWikiSynonymCsv(['canonical,alias', ...rows].join('\n'))
  assert('groups' in result)
  assert.deepEqual(result.groups.map(group => group.aliases.length), [5000, 5000])
  assert.equal(result.groups[1].aliases.at(-1), 'Alias 9999')
})
