import assert from 'node:assert/strict'
import test from 'node:test'
import { GRAPH_EXAMPLE_PRESET_IDS, graphExamplePreset } from './graphExamplePresets.ts'

for (const id of GRAPH_EXAMPLE_PRESET_IDS) {
  for (const locale of ['en-US', 'zh-CN', 'zh-TW', 'ja-JP', 'ko-KR', 'ru-RU']) {
    test(`${id} / ${locale} produces a complete, internally consistent example`, () => {
      const value = graphExamplePreset(id, locale)
      assert.ok(value.text.length > 0 && value.text.length <= 5000)
      assert.ok(value.tags.length > 0 && value.tags.every(tag => !!tag.trim()))
      const names = new Set(value.nodes.map(node => node.name))
      assert.equal(names.size, value.nodes.length)
      assert.ok(value.nodes.every(node => !!node.name && Array.isArray(node.attributes)))
      assert.ok(value.relations.length > 0)
      for (const relation of value.relations) {
        assert.ok(names.has(relation.node1) && names.has(relation.node2))
        assert.ok(value.tags.includes(relation.type))
      }
      for (const name of names) assert.ok(value.text.includes(name))
      assert.deepEqual(JSON.parse(JSON.stringify(value)), value)
    })
  }
  test(`${id} is freshly cloned for every load`, () => {
    const first = graphExamplePreset(id, 'en-US')
    const saved = structuredClone(first)
    first.tags.push('New relation')
    first.nodes[0]!.attributes.push('Edited attribute')
    first.relations[0]!.node1 = 'Edited entity'
    assert.deepEqual(graphExamplePreset(id, 'en-US'), saved)
  })
}
