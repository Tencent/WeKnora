import assert from 'node:assert/strict'
import test from 'node:test'
import { GraphExampleError, MAX_GRAPH_EXAMPLE_BYTES, parseGraphExample, serializeGraphExample } from './graphExample.ts'

const example = () => ({
  text: 'Ada wrote Notes.', tags: ['Author'],
  nodes: [{ name: 'Ada', attributes: ['Mathematician'] }, { name: 'Notes', attributes: [] }],
  relations: [{ node1: 'Ada', node2: 'Notes', type: 'Author' }],
})

const rejects = (value: unknown, code: string) => assert.throws(
  () => parseGraphExample(JSON.stringify(value)), (error: unknown) => error instanceof GraphExampleError && error.code === code,
)

test('JSON examples round-trip without runtime flags or aliases to source state', () => {
  const source = { ...example(), enabled: false, customInstructions: 'keep out', extra: { ignored: true } }
  const encoded = serializeGraphExample(source)
  assert.deepEqual(JSON.parse(encoded), example())
  const result = parseGraphExample('\uFEFF' + encoded)
  result.nodes[0]!.attributes.push('Changed')
  assert.deepEqual(source.nodes[0]!.attributes, ['Mathematician'])
  assert.ok(!encoded.includes('enabled'))
  assert.ok(!encoded.includes('customInstructions'))
})

test('non-JSON JavaScript is never evaluated', () => {
  for (const script of ['export default {}', 'window.example = {}', '({text: "x"})', 'alert("test")']) {
    assert.throws(() => parseGraphExample(script), (error: unknown) =>
      error instanceof GraphExampleError && error.code === 'invalidJson')
  }
})

test('rejects malformed structures and invalid field types before applying them', () => {
  for (const value of [null, [], {}, { ...example(), text: ' ' }, { ...example(), text: 1 },
    { ...example(), tags: [] }, { ...example(), tags: [''] }, { ...example(), tags: [1] },
    { ...example(), nodes: [] }, { ...example(), nodes: [null] },
    { ...example(), nodes: [{ name: 'Ada', attributes: [1] }] },
    { ...example(), relations: [] }, { ...example(), relations: [{ node1: 'Ada', node2: 'Notes', type: '' }] },
  ]) rejects(value, 'invalidShape')
})

test('rejects duplicate entity names and dangling relation endpoints', () => {
  rejects({ ...example(), nodes: [...example().nodes, { name: 'Ada' }] }, 'invalidReferences')
  rejects({ ...example(), relations: [{ node1: 'Unknown', node2: 'Notes', type: 'Author' }] }, 'invalidReferences')
  rejects({ ...example(), relations: [{ node1: 'Ada', node2: 'Unknown', type: 'Author' }] }, 'invalidReferences')
})

test('accepts omitted attributes and relation types outside the tag list like the current backend', () => {
  const value = { ...example(), nodes: [{ name: 'Ada' }, { name: 'Notes' }], tags: ['Other'] }
  const parsed = parseGraphExample(JSON.stringify(value))
  assert.deepEqual(parsed.nodes[0]!.attributes, [])
  assert.equal(parsed.relations[0]!.type, 'Author')
})

test('bounds file size, text length and collections before rendering editor controls', () => {
  assert.throws(() => parseGraphExample(' '.repeat(MAX_GRAPH_EXAMPLE_BYTES + 1)), (error: unknown) =>
    error instanceof GraphExampleError && error.code === 'tooLarge')
  rejects({ ...example(), text: 'x'.repeat(5001) }, 'tooLarge')
  rejects({ ...example(), tags: Array(51).fill('Author') }, 'tooLarge')
  rejects({ ...example(), nodes: Array(101).fill({ name: 'Ada' }) }, 'tooLarge')
  rejects({ ...example(), relations: Array(201).fill(example().relations[0]) }, 'tooLarge')
  assert.equal(parseGraphExample(JSON.stringify({ ...example(), text: 'x'.repeat(5000) })).text.length, 5000)
})
