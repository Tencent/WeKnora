import assert from 'node:assert/strict'
import test from 'node:test'
import { filesHaveSameContents } from './uploadVerification.ts'

test('matching size never substitutes for checking content, including after the chunk boundary', async () => {
  const content = new Uint8Array(1024 * 1024 + 7).fill(42)
  const changed = content.slice()
  changed[1024 * 1024 + 6] = 43
  assert.equal(await filesHaveSameContents(new Blob([content]), new Blob([content])), true)
  assert.equal(await filesHaveSameContents(new Blob([content]), new Blob([changed])), false)
  assert.equal(await filesHaveSameContents(new Blob([]), new Blob([])), true)
  assert.equal(await filesHaveSameContents(new Blob([]), new Blob(['x'])), false)
})
