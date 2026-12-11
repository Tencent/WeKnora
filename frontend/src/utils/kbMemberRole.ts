import type { KBMember, KBMemberRole, KBVisibility } from '@/api/knowledge-base/members'
import type { TenantRole } from '@/api/tenant/members'

// Pure helpers for the KB-member ACL UI (frontend F1).
//
// No Vue / no i18n runtime dependency: the predicates below implement the
// frontend half of the backend matrix (`WeKnora-KB-ACL-设计修订-v2.md` §5/§6)
// and the component copy is keyed through {@link KB_MEMBER_I18N_KEYS} so
// `regenerate-i18n-locales` can never prune the F2/F3 wording before the tabs
// that consume it land. Every role ordering mirrors the backend:
//   tenant: owner > admin > contributor > viewer
//   KB:     admin > editor > viewer
//
// UI gating is NOT a security boundary — the server (`ResolveKB` + service
// R1/R3/R5) rejects every uncovered request. These helpers only keep dead
// buttons from being rendered; they must agree with the server's 403/404/409.

/** Tenant role or "no tenant role known" (authStore can legitimately return ''). */
export type TenantRoleLike = TenantRole | '' | null | undefined
/** KB role or "no active KB role" (dormant in `tenant` visibility, or non-member). */
export type KBMemberRoleLike = KBMemberRole | '' | null | undefined
/** KB visibility, or undefined when the backend has not deployed the field yet. */
export type KBVisibilityLike = KBVisibility | '' | null | undefined

/** Numeric ordering for tenant roles, aligned with `middleware/rbac.go`. */
export const TENANT_ROLE_LEVELS: Record<TenantRole, number> = {
  viewer: 10,
  contributor: 20,
  admin: 30,
  owner: 40,
}

/** Numeric ordering for KB roles (`admin` > `editor` > `viewer`). */
export const KB_MEMBER_ROLE_LEVELS: Record<KBMemberRole, number> = {
  viewer: 10,
  editor: 20,
  admin: 30,
}

/** KB roles in ascending order — the canonical order of role pickers. */
export const KB_MEMBER_ROLES: readonly KBMemberRole[] = ['viewer', 'editor', 'admin']

/** Existing role labels; reused instead of adding `roleDesc.*` keys (v2 §6.1). */
export const KB_MEMBER_ROLE_LABEL_KEYS: Record<KBMemberRole, string> = {
  viewer: 'organization.role.viewer',
  editor: 'organization.role.editor',
  admin: 'organization.role.admin',
}

export function tenantRoleLevel(role: TenantRoleLike): number {
  return role ? TENANT_ROLE_LEVELS[role] ?? 0 : 0
}

export function kbRoleLevel(role: KBMemberRoleLike): number {
  return role ? KB_MEMBER_ROLE_LEVELS[role] ?? 0 : 0
}

/** True for tenant `owner` / `admin` (they override KB roles). */
export function isTenantOwnerOrAdmin(tenantRole: TenantRoleLike): boolean {
  return tenantRole === 'owner' || tenantRole === 'admin'
}

/** True for tenant `contributor` or above (the members-mode floor). */
export function isTenantContributorOrAbove(tenantRole: TenantRoleLike): boolean {
  return tenantRoleLevel(tenantRole) >= TENANT_ROLE_LEVELS.contributor
}

/** True for KB `editor` or above. */
export function isKbEditorOrAbove(myKbRole: KBMemberRoleLike): boolean {
  return kbRoleLevel(myKbRole) >= KB_MEMBER_ROLE_LEVELS.editor
}

/** True for KB `admin`. */
export function isKbAdmin(myKbRole: KBMemberRoleLike): boolean {
  return myKbRole === 'admin'
}

/** `organization.role.*` label key for a KB role (dynamic template key). */
export function kbRoleLabelKey(role: KBMemberRole): string {
  return KB_MEMBER_ROLE_LABEL_KEYS[role]
}

/**
 * R1 manage authority over KB members (backend v2 §5.1, frontend v2 §3.1):
 * - tenant Owner/Admin: always;
 * - creator: tenant Contributor or above (creator floor);
 * - members-only KB: KB `admin` AND tenant Contributor or above.
 *
 * A tenant Viewer who happens to hold KB `admin` therefore cannot manage — the
 * reviewer P1-7 ④ regression case.
 *
 * Once `GET members` has loaded, `caller.can_manage_members` is authoritative:
 * callers should prefer it (`caller?.can_manage_members ?? canManageMembers(...)`).
 */
export function canManageMembers(
  tenantRole: TenantRoleLike,
  visibility: KBVisibilityLike,
  myKbRole: KBMemberRoleLike,
  isCreator = false,
): boolean {
  if (isTenantOwnerOrAdmin(tenantRole)) return true
  if (isCreator && isTenantContributorOrAbove(tenantRole)) return true
  return (
    visibility === 'members' &&
    isKbAdmin(myKbRole) &&
    isTenantContributorOrAbove(tenantRole)
  )
}

/**
 * Visibility switch authority: creator (tenant Contributor+) or tenant
 * Owner/Admin. KB roles never grant it (backend v2 §5.1 #8).
 */
export function canSwitchVisibility(tenantRole: TenantRoleLike, isCreator = false): boolean {
  if (isTenantOwnerOrAdmin(tenantRole)) return true
  return isCreator && isTenantContributorOrAbove(tenantRole)
}

/**
 * Existing KB settings (`canManage` in `KnowledgeBase.vue`) entry, i.e. who can
 * open the settings modal at all: creator (tenant Contributor+) or tenant
 * Owner/Admin. Kept separate from {@link canManageMembers}: a KB admin member
 * may manage members without being allowed to change KB settings.
 */
export function canOpenKBSettingsTab(tenantRole: TenantRoleLike, isCreator = false): boolean {
  return canSwitchVisibility(tenantRole, isCreator)
}

/**
 * Standalone "manage members" entry: manage authority WITHOUT the settings
 * entry (a members-mode KB `admin` who is a tenant Contributor — matrix B3).
 */
export function canOpenMemberManage(
  tenantRole: TenantRoleLike,
  visibility: KBVisibilityLike,
  myKbRole: KBMemberRoleLike,
  isCreator = false,
): boolean {
  return (
    canManageMembers(tenantRole, visibility, myKbRole, isCreator) &&
    !canOpenKBSettingsTab(tenantRole, isCreator)
  )
}

/**
 * Content write authority, state-aware `KBContentWrite` (backend v2 §2.2):
 * - `tenant`  KB: creator (tenant Contributor+) or tenant Owner/Admin;
 * - `members` KB: the above, plus KB `editor`+ members whose tenant role is
 *   Contributor or above (KB admin is included).
 *
 * `visibility` undefined means the backend has not deployed the field yet; the
 * stored default is `tenant`, so the tenant branch is used.
 */
export function canEditContent(
  tenantRole: TenantRoleLike,
  visibility: KBVisibilityLike,
  myKbRole: KBMemberRoleLike,
  isCreator = false,
): boolean {
  if (isTenantOwnerOrAdmin(tenantRole)) return true
  if (isCreator && isTenantContributorOrAbove(tenantRole)) return true
  if (visibility !== 'members') return false
  return isTenantContributorOrAbove(tenantRole) && isKbEditorOrAbove(myKbRole)
}

/**
 * Delete authority: unchanged from `OwnedKBOrAdmin` + handler triple check —
 * creator (tenant Contributor+) or tenant Owner/Admin. KB roles never grant it.
 */
export function canDeleteKB(tenantRole: TenantRoleLike, isCreator = false): boolean {
  return isTenantOwnerOrAdmin(tenantRole) || (isCreator && isTenantContributorOrAbove(tenantRole))
}

/**
 * Copy / move guard (backend v2 §9.5):
 * - `members` source: only creator (tenant Contributor+) or tenant Owner/Admin;
 *   a KB `admin` member cannot copy/move the KB to another visibility;
 * - `tenant` source: previous behaviour — the caller must be tenant Contributor
 *   or above, with the existing per-KB `isMine`/`canEdit` gates applied by the
 *   caller (unchanged by this feature).
 */
export function canCopyMove(
  tenantRole: TenantRoleLike,
  visibility: KBVisibilityLike,
  _myKbRole: KBMemberRoleLike,
  isCreator = false,
): boolean {
  if (visibility === 'members') {
    return (
      isTenantOwnerOrAdmin(tenantRole) ||
      (isCreator && isTenantContributorOrAbove(tenantRole))
    )
  }
  return isTenantContributorOrAbove(tenantRole)
}

/**
 * "KB-role-only manager": a members-mode KB `admin` whose tenant role is
 * Contributor — the standalone-entry user. The tenant floor is explicit (the
 * v1 formula missed it and mis-classified tenant Viewers + KB admin).
 */
export function isKbRoleOnlyManager(
  tenantRole: TenantRoleLike,
  visibility: KBVisibilityLike,
  myKbRole: KBMemberRoleLike,
  isCreator = false,
): boolean {
  if (isCreator || isTenantOwnerOrAdmin(tenantRole)) return false
  return (
    isTenantContributorOrAbove(tenantRole) &&
    visibility === 'members' &&
    isKbAdmin(myKbRole)
  )
}

/**
 * R3 grant cap: the KB role may never exceed the target's tenant role.
 * Missing / unknown target tenant role degrades to the strictest cap
 * (`['viewer']`, backend v2 §9.7-3 defensive rule).
 */
export function capForTenantRole(tenantRole: TenantRoleLike): KBMemberRole[] {
  if (isTenantOwnerOrAdmin(tenantRole)) return ['viewer', 'editor', 'admin']
  if (tenantRole === 'contributor') return ['viewer', 'editor']
  return ['viewer']
}

/** Grant cap for one member row (rows without `tenant_role` get the strictest cap). */
export function roleOptionsForMember(
  member: Pick<KBMember, 'tenant_role'> | { tenant_role?: TenantRoleLike } | null | undefined,
): KBMemberRole[] {
  return capForTenantRole(member?.tenant_role)
}

/**
 * Batch-add cap: intersection of every selected candidate's cap, preserving the
 * canonical role order. An empty selection returns every role (the dialog's
 * confirm stays disabled until something is selected).
 */
export function roleOptionsForSelection(
  members: ReadonlyArray<
    Pick<KBMember, 'tenant_role'> | { tenant_role?: TenantRoleLike } | null | undefined
  >,
): KBMemberRole[] {
  if (members.length === 0) return [...KB_MEMBER_ROLES]
  const allowed = new Set<KBMemberRole>(KB_MEMBER_ROLES)
  for (const member of members) {
    const cap = roleOptionsForMember(member)
    for (const role of [...allowed]) {
      if (!cap.includes(role)) allowed.delete(role)
    }
  }
  return KB_MEMBER_ROLES.filter((role) => allowed.has(role))
}

/** True when a row is the creator row (by `source`, or by matching `kbCreatorId`). */
export function isCreatorRow(
  member: Pick<KBMember, 'user_id' | 'source'> | null | undefined,
  kbCreatorId?: string,
): boolean {
  if (!member) return false
  if (member.source === 'creator') return true
  return Boolean(kbCreatorId) && member.user_id === kbCreatorId
}

/**
 * Row-level role editing: creator rows are locked, everything else follows the
 * page-level manage authority (the server still enforces `creator_protected`).
 */
export function canEditRowRole(
  canManage: boolean,
  member: Pick<KBMember, 'user_id' | 'source'> | null | undefined,
  kbCreatorId?: string,
): boolean {
  return canManage && !isCreatorRow(member, kbCreatorId)
}

/** Row-level removal: same shape as {@link canEditRowRole}. */
export function canRemoveRow(
  canManage: boolean,
  member: Pick<KBMember, 'user_id' | 'source'> | null | undefined,
  kbCreatorId?: string,
): boolean {
  return canManage && !isCreatorRow(member, kbCreatorId)
}

/**
 * Row display name: username -> email -> caller-provided fallback (the
 * "Creator (unavailable)" copy for deleted/deactivated accounts).
 */
export function memberDisplayName(
  member: Pick<KBMember, 'username' | 'email'> | null | undefined,
  fallback = '',
): string {
  const username = member?.username?.trim()
  if (username) return username
  const email = member?.email?.trim()
  if (email) return email
  return fallback
}

/**
 * Static key registry for every KB-member UI string (frontend v2 §6.2, 63 keys).
 *
 * Why a registry: F1 lands the wording before F2/F3 land the components. Without
 * a source reference the locale audit treats these as unused and
 * `npm run regenerate-i18n-locales` prunes them (`pruneLocaleTree`), so the keys
 * would silently disappear between PR-F1 and PR-F2. `localeKeyAudit.test.ts`
 * asserts every value below is referenced AND present in all six locales.
 *
 * `sidebar`/`knowledgeList` keys live in the same object because they belong to
 * the same feature; components may use these constants or the literal keys.
 */
export const KB_MEMBER_I18N_KEYS = {
  sidebarMembers: 'knowledgeEditor.sidebar.members',
  title: 'knowledgeEditor.members.title',
  manageAction: 'knowledgeEditor.members.manageAction',
  tenantModeHint: 'knowledgeEditor.members.tenantModeHint',
  loading: 'knowledgeEditor.members.loading',
  loadFailed: 'knowledgeEditor.members.loadFailed',
  retry: 'knowledgeEditor.members.retry',
  emptyDesc: 'knowledgeEditor.members.emptyDesc',
  emptySearch: 'knowledgeEditor.members.emptySearch',
  clearSearch: 'knowledgeEditor.members.clearSearch',
  searchPlaceholder: 'knowledgeEditor.members.searchPlaceholder',
  count: 'knowledgeEditor.members.count',
  columnMember: 'knowledgeEditor.members.columns.member',
  columnRole: 'knowledgeEditor.members.columns.role',
  columnSource: 'knowledgeEditor.members.columns.source',
  columnActions: 'knowledgeEditor.members.columns.actions',
  you: 'knowledgeEditor.members.you',
  creatorUnavailable: 'knowledgeEditor.members.creatorUnavailable',
  tenantAdminTag: 'knowledgeEditor.members.tenantAdminTag',
  tenantAdminOverrideHint: 'knowledgeEditor.members.tenantAdminOverrideHint',
  sourceCreator: 'knowledgeEditor.members.sourceCreator',
  sourceMember: 'knowledgeEditor.members.sourceMember',
  forbidden: 'knowledgeEditor.members.forbidden',
  notFound: 'knowledgeEditor.members.notFound',
  backToList: 'knowledgeEditor.members.backToList',
  visibilityLabel: 'knowledgeEditor.members.visibility.label',
  visibilityTenant: 'knowledgeEditor.members.visibility.tenant',
  visibilityMembers: 'knowledgeEditor.members.visibility.members',
  visibilityTenantDesc: 'knowledgeEditor.members.visibility.tenantDesc',
  visibilityMembersDesc: 'knowledgeEditor.members.visibility.membersDesc',
  visibilityCreatorOnlyHint: 'knowledgeEditor.members.visibility.creatorOnlyHint',
  visibilityShareBlockedHint: 'knowledgeEditor.members.visibility.shareBlockedHint',
  confirmToMembersTitle: 'knowledgeEditor.members.visibility.confirmToMembersTitle',
  confirmToMembersBody: 'knowledgeEditor.members.visibility.confirmToMembersBody',
  confirmToTenantBody: 'knowledgeEditor.members.visibility.confirmToTenantBody',
  visibilityUpdated: 'knowledgeEditor.members.visibility.updated',
  blockedTitle: 'knowledgeEditor.members.visibility.blockedTitle',
  blockedKbSharedToOrg: 'knowledgeEditor.members.visibility.blockedKbSharedToOrg',
  blockedSharedAgent: 'knowledgeEditor.members.visibility.blockedSharedAgent',
  blockedEmbed: 'knowledgeEditor.members.visibility.blockedEmbed',
  blockedIm: 'knowledgeEditor.members.visibility.blockedIm',
  blockedAutomation: 'knowledgeEditor.members.visibility.blockedAutomation',
  blockedUnknown: 'knowledgeEditor.members.visibility.blockedUnknown',
  roleChangeSuccess: 'knowledgeEditor.members.roleChange.success',
  roleChangeCreatorLocked: 'knowledgeEditor.members.roleChange.creatorLocked',
  removeButton: 'knowledgeEditor.members.remove.button',
  removeConfirmBody: 'knowledgeEditor.members.remove.confirmBody',
  removeConfirmSelfBody: 'knowledgeEditor.members.remove.confirmSelfBody',
  removeSuccess: 'knowledgeEditor.members.remove.success',
  removeAlreadyRemoved: 'knowledgeEditor.members.remove.alreadyRemoved',
  moveVisibilityMismatch: 'knowledgeEditor.members.moveVisibilityMismatch',
  addButton: 'knowledgeEditor.members.add.button',
  addConfirm: 'knowledgeEditor.members.add.confirm',
  addRoleHint: 'knowledgeEditor.members.add.roleHint',
  addSuccess: 'knowledgeEditor.members.add.success',
  addPartial: 'knowledgeEditor.members.add.partial',
  addSkippedToast: 'knowledgeEditor.members.add.skippedToast',
  addSelectRequired: 'knowledgeEditor.members.add.selectRequired',
  addCreator: 'knowledgeEditor.members.add.creator',
  addSelf: 'knowledgeEditor.members.add.self',
  addNotActive: 'knowledgeEditor.members.add.notActive',
  addUserNotFound: 'knowledgeEditor.members.add.userNotFound',
  addNoCandidates: 'knowledgeEditor.members.add.noCandidates',
  listMembersOnly: 'knowledgeList.membersOnly',
} as const

/** Union of the registry values, handy for component props and tests. */
export type KBMemberI18nKey = (typeof KB_MEMBER_I18N_KEYS)[keyof typeof KB_MEMBER_I18N_KEYS]
