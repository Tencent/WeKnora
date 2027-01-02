import assert from 'node:assert/strict'
import test from 'node:test'

import {
  AGENT_USE_ACCESS_MAX_USERS,
  buildUseAccessPayload,
  normalizeUseAccessPolicy,
  useAccessErrorKey,
} from './agentUseAccess.ts'

test('normalizeUseAccessPolicy defaults to workspace and drops grants from workspace policies', () => {
  assert.deepEqual(normalizeUseAccessPolicy(undefined), { mode: 'workspace', userIds: [], roles: [] })
  assert.deepEqual(
    normalizeUseAccessPolicy({ mode: 'workspace', user_ids: ['u1'], roles: ['viewer'] }),
    { mode: 'workspace', userIds: [], roles: [] },
  )
})

test('normalizeUseAccessPolicy keeps explicit restricted grants, dedupes and filters invalid roles', () => {
  assert.deepEqual(
    normalizeUseAccessPolicy({
      mode: 'restricted',
      user_ids: ['u1', 'u1', '', 'u2'],
      roles: ['viewer', 'owner' as never, 'contributor'],
    }),
    { mode: 'restricted', userIds: ['u1', 'u2'], roles: ['viewer', 'contributor'] },
  )
})

test('buildUseAccessPayload emits workspace without grants, and restricted with only non-empty grants', () => {
  assert.deepEqual(buildUseAccessPayload({ mode: 'workspace', userIds: ['u1'], roles: ['viewer'] }), { mode: 'workspace' })
  assert.deepEqual(buildUseAccessPayload({ mode: 'restricted', userIds: [], roles: [] }), { mode: 'restricted' })
  assert.deepEqual(
    buildUseAccessPayload({ mode: 'restricted', userIds: [' u1 ', 'u1', 'u2'], roles: ['contributor', 'viewer'] }),
    { mode: 'restricted', user_ids: ['u1', 'u2'], roles: ['viewer', 'contributor'] },
  )
})

test('buildUseAccessPayload caps user ids at the server limit', () => {
  const many = Array.from({ length: AGENT_USE_ACCESS_MAX_USERS + 5 }, (_, index) => `u-${index}`)
  const payload = buildUseAccessPayload({ mode: 'restricted', userIds: many, roles: [] })
  assert.equal(payload.user_ids?.length, AGENT_USE_ACCESS_MAX_USERS)
})

test('useAccessErrorKey maps API statuses and fallback messages', () => {
  assert.equal(useAccessErrorKey({ status: 403, message: 'workspace administrator required' }), 'forbidden')
  assert.equal(useAccessErrorKey({ status: 404, message: 'agent not found' }), 'notFound')
  assert.equal(useAccessErrorKey({ status: 400, message: 'invalid usage policy' }), 'invalid')
  assert.equal(useAccessErrorKey({ status: 500, message: 'boom' }), 'unknown')
  assert.equal(useAccessErrorKey(null), 'unknown')
})
