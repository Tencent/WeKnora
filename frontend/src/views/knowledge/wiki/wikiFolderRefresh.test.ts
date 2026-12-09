import assert from 'node:assert/strict'
import test from 'node:test'
import { mergeWikiFolderLevel, wikiFolderCount, wikiFolderListed, wikiFolderOriginIcon } from './wikiFolderRefresh.ts'

test('retains manual zero counts and rejects absent or corrupt server counts', () => {
  assert.equal(wikiFolderCount(0), 0)
  for (const invalid of [undefined, null, '', '3', -1, NaN, Infinity, 1.5]) {
    assert.throws(() => wikiFolderCount(invalid))
  }
})

test('refreshes a loaded level without dropping expanded descendants or siblings', () => {
  const sibling = { path: ['Other'], count: 10 }
  const descendant = { path: ['A', 'Keep', 'Expanded'], count: 2 }
  const old = [{ path: ['A'], count: 4 }, { path: ['A', 'Keep'], count: 2 },
    descendant, { path: ['A', 'Gone'], count: 0 }, { path: ['A', 'Gone', 'Child'], count: 0 }, sibling]
  const next = mergeWikiFolderLevel(old, [{ path: ['A', 'Keep'], count: 5 },
    { path: ['A', 'Manual empty'], count: 0 }], ['A'])
  assert.equal(next.find(x => x.path.join('/') === 'A/Keep')?.count, 5)
  assert.equal(next.find(x => x.path.join('/') === 'A/Keep/Expanded'), descendant)
  assert.equal(next.find(x => x.path.join('/') === 'Other'), sibling)
  assert.equal(next.some(x => x.path.includes('Gone')), false)
  assert.equal(next.find(x => x.path.join('/') === 'A/Manual empty')?.count, 0)
})

test('lists a zero only for an intentional knowledge folder and never paints an unknown icon', () => {
  assert.equal(wikiFolderListed('knowledge', 0, 'unknown'), false)
  assert.equal(wikiFolderListed('knowledge', 0, 'manual'), true)
  assert.equal(wikiFolderListed('knowledge', 0, 'ai'), true)
  assert.equal(wikiFolderListed('knowledge', 4, 'unknown'), true)
  assert.equal(wikiFolderListed('summary', 0, 'manual'), false)
  assert.equal(wikiFolderListed('summary', 0, 'ai'), false)
  assert.equal(wikiFolderListed('summary', 2, 'unknown'), true)
  assert.equal(wikiFolderOriginIcon('ai'), 'robot')
  assert.equal(wikiFolderOriginIcon('manual'), 'user')
  assert.equal(wikiFolderOriginIcon('unknown'), null)
  assert.equal(wikiFolderOriginIcon(undefined), null)
})

test('root refresh removes deleted branches and an authoritative empty response clears them', () => {
  const old = [{ path: ['Old'], count: 0 }, { path: ['Old', 'Child'], count: 0 }]
  assert.deepEqual(mergeWikiFolderLevel(old, [{ path: ['New'], count: 1 }], []), [{ path: ['New'], count: 1 }])
  assert.deepEqual(mergeWikiFolderLevel(old, [], []), [])
})
