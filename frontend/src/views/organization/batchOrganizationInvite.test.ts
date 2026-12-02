import assert from 'node:assert/strict'
import test from 'node:test'
import { inviteWorkspaceBatch, MAX_BATCH_WORKSPACES, parseBatchWorkspaceIds } from './batchOrganizationInvite'

test('parses mixed separators, preserves order, and avoids duplicate workspace IDs', () => {
  assert.deepEqual(parseBatchWorkspaceIds('  820, 920\n820 120，100  '), {
    ids: [820, 920, 120, 100], error: null,
  })
  assert.deepEqual(parseBatchWorkspaceIds('  \n , '), { ids: [], error: null })
})

test('rejects misplaced values or integers that cannot be represented exactly', () => {
  for (const value of ['0', '-1', '23.9', '1e3', '0002', 'abc', '9007199254740993']) {
    assert.deepEqual(parseBatchWorkspaceIds(`123,${value}`), { ids: [], error: 'invalid' })
  }
})

test('caps the number of distinct workspaces', () => {
  const maximum = Array.from({ length: MAX_BATCH_WORKSPACES }, (_, index) => index + 1).join(' ')
  assert.equal(parseBatchWorkspaceIds(`${maximum} 1`).ids.length, MAX_BATCH_WORKSPACES)
  assert.deepEqual(parseBatchWorkspaceIds(`${maximum} 21`), { ids: [], error: 'limit' })
})

test('invites in order and retains successful, rejected, and thrown outcomes', async () => {
  const sent: number[] = []
  let pending = false
  const result = await inviteWorkspaceBatch([10, 20, 30], async id => {
    assert.equal(pending, false)
    pending = true
    sent.push(id)
    await Promise.resolve()
    pending = false
    if (id === 20) return { success: false, message: 'Already a member' }
    if (id === 30) throw new Error('Network unavailable')
    return { success: true }
  }, () => true)
  assert.deepEqual(sent, [10, 20, 30])
  assert.deepEqual(result.map(({ id, success, message }) => [id, success, message]), [
    [10, true, undefined], [20, false, 'Already a member'], [30, false, 'Network unavailable'],
  ])
})

test('closing the batch stops subsequent requests after the current request settles', async () => {
  let active = true
  const sent: number[] = []
  const result = await inviteWorkspaceBatch([10, 20], async id => {
    sent.push(id)
    active = false
    return { success: true }
  }, () => active)
  assert.deepEqual(sent, [10])
  assert.equal(result.length, 1)
})
