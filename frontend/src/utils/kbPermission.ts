/**
 * Decision table for org-share / shared-agent permission grants on
 * knowledge bases.
 *
 * Cross-tenant KBs always carry an explicit effective permission
 * (`min(share.permission, org_role, tenant_role_cap)` resolved server-side,
 * surfaced as `permission` on shared cards and `my_permission` on the KB
 * detail payload). When such a grant exists it is the ONLY thing that
 * counts: the browsing user's local tenant role (e.g. being an admin of
 * their own personal workspace) must never upgrade it, because the
 * backend RBAC cap would 403 the mutation anyway — showing the buttons
 * just produces dead ends (#3098).
 */

import {
  canEditContent,
  canManageMembers,
  canSwitchVisibility,
  isTenantOwnerOrAdmin,
  type KBMemberRoleLike,
  type KBVisibilityLike,
  type TenantRoleLike,
} from './kbMemberRole'

/** Editor-level grant: knowledge/chunk mutations (upload, edit, delete chunks). */
export function permissionCanEditKB(permission: string | null | undefined): boolean {
  return permission === 'owner' || permission === 'admin' || permission === 'editor'
}

/** Admin-level grant: KB settings and destructive KB operations (delete). */
export function permissionCanManageKB(permission: string | null | undefined): boolean {
  return permission === 'owner' || permission === 'admin'
}

// ---------------------------------------------------------------------------
// KB ACL v2: same-tenant role derivation.
//
// Everything below is UI gating only. For KBs reached through an org share /
// shared agent, the resolved `permission` above still wins and the member
// feature is hidden entirely (`isViaShare` gate, frontend v2 §3.4).
// ---------------------------------------------------------------------------

/** Effective KB role used for display / read-only decisions. */
export type KBEffectiveRoleName = 'admin' | 'editor' | 'viewer' | ''

/** Where the effective KB role came from (drives the override banner). */
export type KBEffectiveRoleSource = 'creator' | 'tenantAdmin' | 'member' | 'none'

export interface KBEffectiveRole {
  role: KBEffectiveRoleName
  source: KBEffectiveRoleSource
  /** True when a tenant Owner/Admin (not the creator) overrides KB roles. */
  adminOverride: boolean
}

/** Inputs shared by the visibility-aware KB permission helpers. */
export interface KBVisibilityPermissionInput {
  tenantRole: TenantRoleLike
  /** Omitted when the backend has not deployed `visibility` (legacy = tenant). */
  visibility?: KBVisibilityLike
  /** KB role from the KB list/detail payload (`my_kb_role`). */
  myKbRole?: KBMemberRoleLike
  isCreator?: boolean
  /** KB reached through an org share / shared agent: member UI is hidden. */
  isViaShare?: boolean
  /** Lite mode hides the whole KB settings modal. */
  isLiteMode?: boolean
}

/**
 * Effective KB role (frontend v2 §3.1):
 *   creator / tenant Owner-Admin -> `admin`
 *   members-mode KB member       -> stored KB role
 *   otherwise                    -> `''` (tenant-mode KB roles are dormant)
 *
 * Cross-tenant (`isViaShare`) and lite-mode KBs resolve to no local role: the
 * caller must rely on the resolved share permission and must not render member
 * entry points (frontend v2 §3.4).
 */
export function resolveKBEffectiveRole(input: KBVisibilityPermissionInput): KBEffectiveRole {
  if (input.isViaShare || input.isLiteMode) {
    return { role: '', source: 'none', adminOverride: false }
  }
  if (input.isCreator) {
    return { role: 'admin', source: 'creator', adminOverride: false }
  }
  if (isTenantOwnerOrAdmin(input.tenantRole)) {
    return { role: 'admin', source: 'tenantAdmin', adminOverride: true }
  }
  if (input.visibility === 'members' && input.myKbRole) {
    return { role: input.myKbRole, source: 'member', adminOverride: false }
  }
  return { role: '', source: 'none', adminOverride: false }
}

/**
 * Whether the KB settings / standalone "manage members" entry should render.
 * Same-tenant only; `caller.can_manage_members` from `GET members` overrides
 * this once loaded (pass it as `serverCanManageMembers`).
 */
export function canManageKBMembers(
  input: KBVisibilityPermissionInput,
  serverCanManageMembers?: boolean,
): boolean {
  if (input.isViaShare || input.isLiteMode) return false
  if (serverCanManageMembers !== undefined) return serverCanManageMembers
  return canManageMembers(
    input.tenantRole,
    input.visibility,
    input.myKbRole,
    input.isCreator,
  )
}

/** Whether the visibility radio is editable (creator / tenant Owner-Admin). */
export function canChangeKBVisibility(input: KBVisibilityPermissionInput): boolean {
  if (input.isViaShare || input.isLiteMode) return false
  return canSwitchVisibility(input.tenantRole, input.isCreator)
}

/**
 * Whether the caller may write KB content (documents/chunks/FAQ), state-aware
 * per the backend `KBContentWrite` guard (backend v2 §2.2).
 */
export function canWriteKBContent(input: KBVisibilityPermissionInput): boolean {
  if (input.isViaShare || input.isLiteMode) return false
  return canEditContent(input.tenantRole, input.visibility, input.myKbRole, input.isCreator)
}
