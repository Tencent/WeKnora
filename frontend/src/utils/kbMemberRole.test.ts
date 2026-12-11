import assert from 'node:assert/strict'
import test from 'node:test'

import type { KBMember, KBMemberRole } from '../api/knowledge-base/members.ts'
import type { TenantRole } from '../api/tenant/members.ts'
import {
  KB_MEMBER_I18N_KEYS,
  KB_MEMBER_ROLE_LABEL_KEYS,
  KB_MEMBER_ROLE_LEVELS,
  TENANT_ROLE_LEVELS,
  canCopyMove,
  canDeleteKB,
  canEditContent,
  canEditRowRole,
  canManageMembers,
  canOpenKBSettingsTab,
  canOpenMemberManage,
  canRemoveRow,
  canSwitchVisibility,
  capForTenantRole,
  isCreatorRow,
  isKbAdmin,
  isKbEditorOrAbove,
  isKbRoleOnlyManager,
  isTenantContributorOrAbove,
  isTenantOwnerOrAdmin,
  kbRoleLabelKey,
  kbRoleLevel,
  memberDisplayName,
  roleOptionsForMember,
  roleOptionsForSelection,
  tenantRoleLevel,
  type KBVisibilityLike,
} from './kbMemberRole.ts'

type Visibility = 'tenant' | 'members'
type TenantRoleLikeValue = TenantRole | ''
type KbRoleLikeValue = KBMemberRole | ''

const TENANT_ROLES: TenantRole[] = ['owner', 'admin', 'contributor', 'viewer']
const KB_ROLES: KbRoleLikeValue[] = ['admin', 'editor', 'viewer', '']

// ---------------------------------------------------------------------------
// Role ordering / level helpers
// ---------------------------------------------------------------------------

test('tenant role ordering matches the backend: owner > admin > contributor > viewer', () => {
  assert.ok(TENANT_ROLE_LEVELS.owner > TENANT_ROLE_LEVELS.admin)
  assert.ok(TENANT_ROLE_LEVELS.admin > TENANT_ROLE_LEVELS.contributor)
  assert.ok(TENANT_ROLE_LEVELS.contributor > TENANT_ROLE_LEVELS.viewer)
  assert.equal(tenantRoleLevel('owner'), TENANT_ROLE_LEVELS.owner)
  assert.equal(tenantRoleLevel(''), 0)
  assert.equal(tenantRoleLevel(undefined), 0)
})

test('KB role ordering matches the backend: admin > editor > viewer', () => {
  assert.ok(KB_MEMBER_ROLE_LEVELS.admin > KB_MEMBER_ROLE_LEVELS.editor)
  assert.ok(KB_MEMBER_ROLE_LEVELS.editor > KB_MEMBER_ROLE_LEVELS.viewer)
  assert.equal(kbRoleLevel('admin'), KB_MEMBER_ROLE_LEVELS.admin)
  assert.equal(kbRoleLevel(''), 0)
  assert.equal(kbRoleLevel(undefined), 0)
})

test('role predicates respect the tenant floor and the KB editor threshold', () => {
  assert.equal(isTenantOwnerOrAdmin('owner'), true)
  assert.equal(isTenantOwnerOrAdmin('admin'), true)
  assert.equal(isTenantOwnerOrAdmin('contributor'), false)
  assert.equal(isTenantOwnerOrAdmin('viewer'), false)
  assert.equal(isTenantOwnerOrAdmin(''), false)

  assert.equal(isTenantContributorOrAbove('owner'), true)
  assert.equal(isTenantContributorOrAbove('admin'), true)
  assert.equal(isTenantContributorOrAbove('contributor'), true)
  assert.equal(isTenantContributorOrAbove('viewer'), false)
  assert.equal(isTenantContributorOrAbove(''), false)

  assert.equal(isKbEditorOrAbove('admin'), true)
  assert.equal(isKbEditorOrAbove('editor'), true)
  assert.equal(isKbEditorOrAbove('viewer'), false)
  assert.equal(isKbEditorOrAbove(''), false)
  assert.equal(isKbAdmin('admin'), true)
  assert.equal(isKbAdmin('editor'), false)
})

test('KB role labels reuse organization.role.* (no new roleDesc keys)', () => {
  assert.equal(kbRoleLabelKey('admin'), 'organization.role.admin')
  assert.equal(kbRoleLabelKey('editor'), 'organization.role.editor')
  assert.equal(kbRoleLabelKey('viewer'), 'organization.role.viewer')
  assert.deepEqual(KB_MEMBER_ROLE_LABEL_KEYS, {
    viewer: 'organization.role.viewer',
    editor: 'organization.role.editor',
    admin: 'organization.role.admin',
  })
})

// ---------------------------------------------------------------------------
// canManageMembers — §3.1 formula / §3.2 matrix A / §3.3 matrix B
// ---------------------------------------------------------------------------

test('canManageMembers: tenant visibility (KB roles dormant)', () => {
  // A1/A2: tenant Owner/Admin always manage, regardless of creator or KB role.
  for (const tenantRole of ['owner', 'admin'] as const) {
    for (const myKbRole of KB_ROLES) {
      assert.equal(canManageMembers(tenantRole, 'tenant', myKbRole, false), true, `${tenantRole}/${myKbRole}/tenant`)
      assert.equal(canManageMembers(tenantRole, 'tenant', myKbRole, true), true, `${tenantRole}/${myKbRole}/tenant/creator`)
    }
  }
  // A2: contributor creator can manage the KB they created.
  assert.equal(canManageMembers('contributor', 'tenant', 'admin', true), true)
  assert.equal(canManageMembers('contributor', 'tenant', '', true), true)
  // A3: contributor non-creator cannot manage (stored KB role is dormant).
  for (const myKbRole of KB_ROLES) {
    assert.equal(canManageMembers('contributor', 'tenant', myKbRole, false), false, `contributor/${myKbRole}`)
  }
  // A4: demoted creator (tenant Viewer) cannot manage even though it created the KB.
  assert.equal(canManageMembers('viewer', 'tenant', 'admin', true), false)
  assert.equal(canManageMembers('viewer', 'tenant', 'admin', false), false)
  assert.equal(canManageMembers('', 'tenant', 'admin', true), false)
})

test('canManageMembers: members visibility (KB roles active)', () => {
  // B1/B2: tenant Owner/Admin and creator keep manage authority.
  for (const tenantRole of ['owner', 'admin'] as const) {
    for (const myKbRole of KB_ROLES) {
      assert.equal(canManageMembers(tenantRole, 'members', myKbRole, false), true)
    }
  }
  assert.equal(canManageMembers('contributor', 'members', 'admin', true), true)
  // B3: KB admin member with tenant Contributor.
  assert.equal(canManageMembers('contributor', 'members', 'admin', false), true)
  // B4/B5/B6: KB editor / viewer / no role cannot manage.
  assert.equal(canManageMembers('contributor', 'members', 'editor', false), false)
  assert.equal(canManageMembers('contributor', 'members', 'viewer', false), false)
  assert.equal(canManageMembers('contributor', 'members', '', false), false)
  // B7 (P1-7 ④ regression): tenant Viewer holding KB admin must NOT manage.
  assert.equal(canManageMembers('viewer', 'members', 'admin', false), false)
  assert.equal(canManageMembers('', 'members', 'admin', false), false)
  // Unknown visibility (backend not deployed) is treated as tenant: roles dormant.
  assert.equal(canManageMembers('contributor', undefined, 'admin', false), false)
  assert.equal(canManageMembers('contributor', '' as KBVisibilityLike, 'admin', false), false)
})

test('canManageMembers: exhaustive tenant x visibility x KB-role matrix (non-creator)', () => {
  const expected: Record<string, boolean> = {}
  for (const tenantRole of TENANT_ROLES) {
    for (const visibility of ['tenant', 'members'] as Visibility[]) {
      for (const myKbRole of KB_ROLES) {
        const key = `${tenantRole}/${visibility}/${myKbRole || 'none'}`
        expected[key] =
          tenantRole === 'owner' ||
          tenantRole === 'admin' ||
          (visibility === 'members' && myKbRole === 'admin' && tenantRole === 'contributor')
      }
    }
  }
  for (const [key, expectedValue] of Object.entries(expected)) {
    const [tenantRole, visibility, kbRole] = key.split('/')
    const actual = canManageMembers(
      tenantRole as TenantRoleLikeValue,
      visibility as Visibility,
      (kbRole === 'none' ? '' : kbRole) as KbRoleLikeValue,
      false,
    )
    assert.equal(actual, expectedValue, key)
  }
})

// ---------------------------------------------------------------------------
// Visibility / settings-entry / standalone-entry gates
// ---------------------------------------------------------------------------

test('canSwitchVisibility: only creator (contributor+) or tenant owner/admin', () => {
  assert.equal(canSwitchVisibility('owner', false), true)
  assert.equal(canSwitchVisibility('admin', false), true)
  assert.equal(canSwitchVisibility('contributor', true), true)
  assert.equal(canSwitchVisibility('contributor', false), false)
  assert.equal(canSwitchVisibility('viewer', true), false)
  assert.equal(canSwitchVisibility('viewer', false), false)
  assert.equal(canSwitchVisibility('', true), false)
})

test('canOpenKBSettingsTab matches the existing canManage gate', () => {
  assert.equal(canOpenKBSettingsTab('owner', false), true)
  assert.equal(canOpenKBSettingsTab('admin', false), true)
  assert.equal(canOpenKBSettingsTab('contributor', true), true)
  assert.equal(canOpenKBSettingsTab('contributor', false), false)
  assert.equal(canOpenKBSettingsTab('viewer', true), false)
})

test('canOpenMemberManage requires manage && !settings entry', () => {
  // B3: members-mode KB admin contributor -> standalone entry only.
  assert.equal(canOpenMemberManage('contributor', 'members', 'admin', false), true)
  // creator has the settings tab, so no standalone entry.
  assert.equal(canOpenMemberManage('contributor', 'members', 'admin', true), false)
  // tenant owner/admin always have the settings tab.
  assert.equal(canOpenMemberManage('owner', 'members', 'admin', false), false)
  assert.equal(canOpenMemberManage('admin', 'members', 'editor', false), false)
  // B7: tenant viewer + KB admin -> no entry at all.
  assert.equal(canOpenMemberManage('viewer', 'members', 'admin', false), false)
  // tenant visibility: stored KB role dormant, no standalone entry.
  assert.equal(canOpenMemberManage('contributor', 'tenant', 'admin', false), false)
  // members-mode KB editor cannot manage.
  assert.equal(canOpenMemberManage('contributor', 'members', 'editor', false), false)
})

test('isKbRoleOnlyManager includes the tenant floor (tenant viewer + KB admin is excluded)', () => {
  assert.equal(isKbRoleOnlyManager('contributor', 'members', 'admin', false), true)
  assert.equal(isKbRoleOnlyManager('contributor', 'members', 'admin', true), false)
  assert.equal(isKbRoleOnlyManager('owner', 'members', 'admin', false), false)
  assert.equal(isKbRoleOnlyManager('admin', 'members', 'admin', false), false)
  assert.equal(isKbRoleOnlyManager('viewer', 'members', 'admin', false), false)
  assert.equal(isKbRoleOnlyManager('', 'members', 'admin', false), false)
  assert.equal(isKbRoleOnlyManager('contributor', 'tenant', 'admin', false), false)
  assert.equal(isKbRoleOnlyManager('contributor', 'members', 'editor', false), false)
})

// ---------------------------------------------------------------------------
// Content write / delete / copy-move
// ---------------------------------------------------------------------------

test('canEditContent: tenant visibility keeps the legacy creator/admin gate', () => {
  assert.equal(canEditContent('owner', 'tenant', '', false), true)
  assert.equal(canEditContent('admin', 'tenant', '', false), true)
  assert.equal(canEditContent('contributor', 'tenant', '', true), true)
  assert.equal(canEditContent('contributor', 'tenant', 'admin', false), false)
  assert.equal(canEditContent('viewer', 'tenant', 'admin', true), false)
  assert.equal(canEditContent('', 'tenant', 'admin', true), false)
})

test('canEditContent: members visibility adds KB editor+ with a contributor floor', () => {
  assert.equal(canEditContent('owner', 'members', '', false), true)
  assert.equal(canEditContent('admin', 'members', 'viewer', false), true)
  assert.equal(canEditContent('contributor', 'members', 'editor', false), true)
  assert.equal(canEditContent('contributor', 'members', 'admin', false), true)
  assert.equal(canEditContent('contributor', 'members', 'viewer', false), false)
  assert.equal(canEditContent('contributor', 'members', '', false), false)
  assert.equal(canEditContent('viewer', 'members', 'editor', false), false)
  assert.equal(canEditContent('viewer', 'members', 'admin', false), false)
  assert.equal(canEditContent('contributor', 'members', 'editor', true), true)
})

test('canDeleteKB: creator (contributor+) or tenant owner/admin, never a KB role', () => {
  assert.equal(canDeleteKB('owner', false), true)
  assert.equal(canDeleteKB('admin', false), true)
  assert.equal(canDeleteKB('contributor', true), true)
  assert.equal(canDeleteKB('contributor', false), false)
  assert.equal(canDeleteKB('viewer', true), false)
})

test('canCopyMove: members sources are restricted to creator / tenant admin', () => {
  assert.equal(canCopyMove('owner', 'members', '', false), true)
  assert.equal(canCopyMove('admin', 'members', '', false), true)
  assert.equal(canCopyMove('contributor', 'members', 'admin', true), true)
  assert.equal(canCopyMove('contributor', 'members', 'admin', false), false)
  assert.equal(canCopyMove('viewer', 'members', 'admin', true), false)
  // tenant KBs keep the previous contributor+ floor (isMine/canEdit handled by callers).
  assert.equal(canCopyMove('contributor', 'tenant', '', false), true)
  assert.equal(canCopyMove('viewer', 'tenant', '', true), false)
})

// ---------------------------------------------------------------------------
// R3 grant caps
// ---------------------------------------------------------------------------

test('capForTenantRole: viewer->[viewer], contributor->[viewer,editor], owner/admin->all', () => {
  assert.deepEqual(capForTenantRole('owner'), ['viewer', 'editor', 'admin'])
  assert.deepEqual(capForTenantRole('admin'), ['viewer', 'editor', 'admin'])
  assert.deepEqual(capForTenantRole('contributor'), ['viewer', 'editor'])
  assert.deepEqual(capForTenantRole('viewer'), ['viewer'])
  // Missing / unknown target tenant role degrades to the strictest cap.
  assert.deepEqual(capForTenantRole(''), ['viewer'])
  assert.deepEqual(capForTenantRole(undefined), ['viewer'])
  assert.deepEqual(capForTenantRole(null), ['viewer'])
})

test('roleOptionsForMember uses the row tenant role as the cap', () => {
  assert.deepEqual(roleOptionsForMember({ tenant_role: 'owner' }), ['viewer', 'editor', 'admin'])
  assert.deepEqual(roleOptionsForMember({ tenant_role: 'contributor' }), ['viewer', 'editor'])
  assert.deepEqual(roleOptionsForMember({ tenant_role: 'viewer' }), ['viewer'])
  assert.deepEqual(roleOptionsForMember({}), ['viewer'])
  assert.deepEqual(roleOptionsForMember(null), ['viewer'])
})

test('roleOptionsForSelection intersects every candidate cap', () => {
  assert.deepEqual(
    roleOptionsForSelection([{ tenant_role: 'owner' }, { tenant_role: 'contributor' }]),
    ['viewer', 'editor'],
  )
  assert.deepEqual(
    roleOptionsForSelection([{ tenant_role: 'contributor' }, { tenant_role: 'viewer' }]),
    ['viewer'],
  )
  assert.deepEqual(
    roleOptionsForSelection([{ tenant_role: 'owner' }, { tenant_role: 'admin' }]),
    ['viewer', 'editor', 'admin'],
  )
  assert.deepEqual(roleOptionsForSelection([]), ['viewer', 'editor', 'admin'])
  // Missing tenant_role caps at the strictest option.
  assert.deepEqual(
    roleOptionsForSelection([{ tenant_role: 'owner' }, {}]),
    ['viewer'],
  )
  // Returned arrays are fresh copies, not shared constants.
  const cap = capForTenantRole('owner')
  cap.push('viewer' as KBMemberRole)
  assert.deepEqual(capForTenantRole('owner'), ['viewer', 'editor', 'admin'])
})

// ---------------------------------------------------------------------------
// Creator rows / display name
// ---------------------------------------------------------------------------

function memberRow(overrides: Partial<KBMember> = {}): KBMember {
  return {
    user_id: 'u_member',
    username: 'bob',
    email: 'bob@example.com',
    role: 'viewer',
    source: 'member',
    ...overrides,
  }
}

test('isCreatorRow matches source or kbCreatorId', () => {
  assert.equal(isCreatorRow(memberRow({ source: 'creator' })), true)
  assert.equal(isCreatorRow(memberRow({ user_id: 'u_creator' }), 'u_creator'), true)
  assert.equal(isCreatorRow(memberRow({ user_id: 'u_member' }), 'u_creator'), false)
  assert.equal(isCreatorRow(memberRow(), ''), false)
  assert.equal(isCreatorRow(null), false)
})

test('canEditRowRole / canRemoveRow reject creator rows and read-only callers', () => {
  const normal = memberRow()
  const creator = memberRow({ source: 'creator', user_id: 'u_creator' })
  assert.equal(canEditRowRole(true, normal), true)
  assert.equal(canRemoveRow(true, normal), true)
  assert.equal(canEditRowRole(false, normal), false)
  assert.equal(canRemoveRow(false, normal), false)
  assert.equal(canEditRowRole(true, creator), false)
  assert.equal(canRemoveRow(true, creator), false)
  assert.equal(canEditRowRole(true, memberRow({ user_id: 'u_creator' }), 'u_creator'), false)
  assert.equal(canRemoveRow(true, memberRow({ user_id: 'u_creator' }), 'u_creator'), false)
})

test('memberDisplayName falls back username -> email -> creatorUnavailable', () => {
  assert.equal(memberDisplayName(memberRow({ username: 'alice' })), 'alice')
  assert.equal(memberDisplayName(memberRow({ username: '  ', email: 'a@b.c' })), 'a@b.c')
  assert.equal(memberDisplayName(memberRow({ username: '', email: '' }), 'Creator (unavailable)'), 'Creator (unavailable)')
  assert.equal(memberDisplayName(null), '')
})

// ---------------------------------------------------------------------------
// i18n key registry (frontend v2 §6.2, 63 keys + the F3 override-banner key)
// ---------------------------------------------------------------------------

test('KB member i18n registry contains exactly the spec keys and no duplicates', () => {
  const values = Object.values(KB_MEMBER_I18N_KEYS)
  // 63 keys from the revision doc §6.2 plus `tenantAdminOverrideHint`, which
  // PR-F2 found missing from the table and PR-F3 adds for the tenant-admin
  // override banner (§2.10).
  assert.equal(values.length, 64)
  assert.equal(new Set(values).size, values.length, 'duplicate key in KB_MEMBER_I18N_KEYS')
  for (const key of values) {
    assert.match(
      key,
      /^(knowledgeEditor|knowledgeList)\./,
      `unexpected namespace for ${key}`,
    )
  }
  // Spot-check the top-level entries required by the revision doc §6.2.
  assert.equal(KB_MEMBER_I18N_KEYS.sidebarMembers, 'knowledgeEditor.sidebar.members')
  assert.equal(KB_MEMBER_I18N_KEYS.title, 'knowledgeEditor.members.title')
  assert.equal(KB_MEMBER_I18N_KEYS.listMembersOnly, 'knowledgeList.membersOnly')
  const membersPrefix = 'knowledgeEditor.members.'
  assert.equal(values.filter((key) => key.startsWith(membersPrefix)).length, 62)
  assert.equal(
    KB_MEMBER_I18N_KEYS.tenantAdminOverrideHint,
    'knowledgeEditor.members.tenantAdminOverrideHint',
  )
})
