import assert from 'node:assert/strict'
import test from 'node:test'

import {
  canChangeKBVisibility,
  canManageKBMembers,
  canWriteKBContent,
  permissionCanEditKB,
  permissionCanManageKB,
  resolveKBEffectiveRole,
} from './kbPermission.ts'

test('editor-level grants allow knowledge mutations', () => {
  assert.equal(permissionCanEditKB('owner'), true)
  assert.equal(permissionCanEditKB('admin'), true)
  assert.equal(permissionCanEditKB('editor'), true)
})

test('viewer grant (read-only share) never allows mutations (#3098)', () => {
  assert.equal(permissionCanEditKB('viewer'), false)
})

test('missing permission does not answer the question', () => {
  // Callers must fall through to their own-tenant logic for '' / null.
  assert.equal(permissionCanEditKB(''), false)
  assert.equal(permissionCanEditKB(null), false)
  assert.equal(permissionCanEditKB(undefined), false)
})

test('manage requires admin-level grant', () => {
  assert.equal(permissionCanManageKB('owner'), true)
  assert.equal(permissionCanManageKB('admin'), true)
  assert.equal(permissionCanManageKB('editor'), false)
  assert.equal(permissionCanManageKB('viewer'), false)
  assert.equal(permissionCanManageKB(''), false)
  assert.equal(permissionCanManageKB(undefined), false)
})

// ---------------------------------------------------------------------------
// KB ACL v2: visibility-aware derivation (same-tenant)
// ---------------------------------------------------------------------------

test('resolveKBEffectiveRole: creator and tenant Owner/Admin are effective admins', () => {
  assert.deepEqual(
    resolveKBEffectiveRole({ tenantRole: 'contributor', visibility: 'tenant', myKbRole: '', isCreator: true }),
    { role: 'admin', source: 'creator', adminOverride: false },
  )
  assert.deepEqual(
    resolveKBEffectiveRole({ tenantRole: 'admin', visibility: 'tenant', myKbRole: '' }),
    { role: 'admin', source: 'tenantAdmin', adminOverride: true },
  )
  assert.deepEqual(
    resolveKBEffectiveRole({ tenantRole: 'owner', visibility: 'members', myKbRole: 'viewer' }),
    { role: 'admin', source: 'tenantAdmin', adminOverride: true },
  )
})

test('resolveKBEffectiveRole: KB roles are dormant in tenant visibility', () => {
  assert.deepEqual(
    resolveKBEffectiveRole({ tenantRole: 'contributor', visibility: 'tenant', myKbRole: 'admin' }),
    { role: '', source: 'none', adminOverride: false },
  )
  assert.deepEqual(
    resolveKBEffectiveRole({ tenantRole: 'viewer', visibility: 'members', myKbRole: 'admin' }),
    { role: 'admin', source: 'member', adminOverride: false },
  )
})

test('resolveKBEffectiveRole: cross-tenant shares and lite mode resolve to no local role', () => {
  for (const flags of [{ isViaShare: true }, { isLiteMode: true }]) {
    assert.deepEqual(
      resolveKBEffectiveRole({ tenantRole: 'owner', visibility: 'members', myKbRole: 'admin', ...flags }),
      { role: '', source: 'none', adminOverride: false },
    )
  }
})

test('canManageKBMembers follows the R1 formula and trusts the server flag', () => {
  // members-mode KB admin + tenant contributor: manage, but not settings.
  assert.equal(
    canManageKBMembers({ tenantRole: 'contributor', visibility: 'members', myKbRole: 'admin' }),
    true,
  )
  // P1-7 ④ regression: tenant viewer + KB admin cannot manage members.
  assert.equal(
    canManageKBMembers({ tenantRole: 'viewer', visibility: 'members', myKbRole: 'admin' }),
    false,
  )
  // Server `caller.can_manage_members` wins once the list has loaded.
  assert.equal(
    canManageKBMembers({ tenantRole: 'viewer', visibility: 'members', myKbRole: 'admin' }, true),
    true,
  )
  assert.equal(
    canManageKBMembers({ tenantRole: 'owner', visibility: 'members', myKbRole: 'admin' }, false),
    false,
  )
  // Shared / lite KBs never expose member management.
  assert.equal(
    canManageKBMembers({ tenantRole: 'owner', visibility: 'members', myKbRole: 'admin', isViaShare: true }, true),
    false,
  )
  assert.equal(
    canManageKBMembers({ tenantRole: 'owner', visibility: 'members', myKbRole: 'admin', isLiteMode: true }),
    false,
  )
})

test('canChangeKBVisibility: creator (contributor+) or tenant Owner/Admin only', () => {
  assert.equal(canChangeKBVisibility({ tenantRole: 'owner', visibility: 'members', isCreator: false }), true)
  assert.equal(canChangeKBVisibility({ tenantRole: 'contributor', visibility: 'members', isCreator: true }), true)
  assert.equal(canChangeKBVisibility({ tenantRole: 'contributor', visibility: 'members', isCreator: false }), false)
  assert.equal(canChangeKBVisibility({ tenantRole: 'viewer', visibility: 'members', isCreator: true }), false)
  assert.equal(
    canChangeKBVisibility({ tenantRole: 'owner', visibility: 'members', isViaShare: true }),
    false,
  )
})

test('canWriteKBContent is state-aware: tenant keeps creator/admin, members adds KB editor+', () => {
  assert.equal(
    canWriteKBContent({ tenantRole: 'contributor', visibility: 'tenant', myKbRole: '', isCreator: true }),
    true,
  )
  assert.equal(
    canWriteKBContent({ tenantRole: 'contributor', visibility: 'tenant', myKbRole: 'admin', isCreator: false }),
    false,
  )
  assert.equal(
    canWriteKBContent({ tenantRole: 'contributor', visibility: 'members', myKbRole: 'editor' }),
    true,
  )
  assert.equal(
    canWriteKBContent({ tenantRole: 'contributor', visibility: 'members', myKbRole: 'viewer' }),
    false,
  )
  assert.equal(
    canWriteKBContent({ tenantRole: 'viewer', visibility: 'members', myKbRole: 'editor' }),
    false,
  )
  assert.equal(
    canWriteKBContent({ tenantRole: 'contributor', visibility: 'members', myKbRole: 'editor', isViaShare: true }),
    false,
  )
})
