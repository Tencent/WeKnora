import assert from 'node:assert/strict'
import test from 'node:test'
import { embedRequestToken } from './useEmbedRequestToken'

test('uses the on-demand resolver instead of the stale prop token', async () => {
  assert.equal(await embedRequestToken(async () => 'ems_fresh', 'ems_stale'), 'ems_fresh')
})

test('falls back to the prop token when no resolver is provided', async () => {
  assert.equal(await embedRequestToken(undefined, 'ems_prop'), 'ems_prop')
  assert.equal(await embedRequestToken(undefined, undefined), '')
})

test('propagates resolver failures instead of falling back to the stale prop', async () => {
  await assert.rejects(
    () => embedRequestToken(async () => { throw new Error('exchange failed') }, 'ems_stale'),
    /exchange failed/,
  )
})
